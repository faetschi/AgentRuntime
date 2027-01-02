#!/usr/bin/env bash
# A native Docker Engine in one privileged container stands in for a Linux server. It shares the host's kernel;
# networks and firewall rules are its own. Everything AgentRuntime makes lives inside it.
#   test/linux/run.sh                        everything on HEAD, then clean up
#   test/linux/run.sh -v <commit> up setup   that version, only these steps; the server stays
# Steps: up copy integration e2e setup isolation perms nftables restart kill backup disk remove logs down
# AR_CPUS: the server's CPUs, 12 by default; Docker refuses more than the machine has.
# disk runs in a second server of its own, <server>-disk, which it removes again. backup restores on one, <server>-new.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash would rewrite the paths inside the server
cd "$(dirname "$0")/../.."
rev=${AR_VERSION:-HEAD}
if [ "${1:-}" = -v ]; then
	rev=$2
	shift 2
fi

image=docker:29.9.2-dind@sha256:9e79b879b177fbd72c34376a3dd3d91747da5db49e1f560f76aea59561471977
server=${AR_SERVER:-ar-linux-server}
volume=$server-data

inside() { docker exec -i "$server" sh "/src/test/linux/$1.sh" "${@:2}"; }

wait_for_docker() {
	for _ in $(seq 60); do
		docker exec "$server" docker info >/dev/null 2>&1 && return
		sleep 1
	done
	docker logs --tail 40 "$server"
	return 1
}

# The product as committed in $rev, and these test folders as they are now.
copy() {
	docker exec "$server" sh -c 'rm -rf /src && mkdir /src'
	git -c core.autocrlf=false archive "$rev" | docker exec -i "$server" tar -xf - -C /src
	# What the images are built from gets ACLs as bad as a clone can inherit from its folder: closed to the instance's
	# user, open to others. No instance of an earlier version starts with them.
	[ "$rev" != HEAD ] || docker exec "$server" sh -c 'apk add --no-cache -q acl && cd /src &&
		setfacl -R -m u:1000:---,u:1001:rwx,g::rwx,o::--- deploy/instance deploy/trust-ca.sh plugins/bridge cmd internal'
	harness
}
harness() { tar -cf - test/linux test/load | docker exec -i "$server" tar -xf - -C /src; }

up() {
	if ! docker container inspect "$server" >/dev/null 2>&1; then
		docker volume create "$volume" >/dev/null
		docker run -d --privileged --name "$server" --hostname "$server" --restart no \
			--memory 20g --memory-swap 20g --cpus "${AR_CPUS:-12}" -e DOCKER_TLS_CERTDIR= \
			-v "$volume:/var/lib/docker" "$image" >/dev/null
	fi
	wait_for_docker
	docker exec "$server" apk add --no-cache -q curl python3 nftables
	copy
}

# A reboot: everything in the server ends, cleanly (restart) or like a power cut (kill).
reboot_server() {
	if [ "$1" = clean ]; then docker restart -t 120 "$server" >/dev/null; else
		docker kill "$server" >/dev/null
		docker start "$server" >/dev/null
	fi
	wait_for_docker
}

restart() {
	for how in clean power-cut; do
		inside restart before
		reboot_server "$how"
		inside restart after "$how"
		inside isolation "after $how reboot"
	done
}

# Docker 29's other firewall backend: the same isolation checks with nftables, then back to iptables.
nftables() {
	docker exec "$server" sh -c 'mkdir -p /etc/docker && echo "{\"firewall-backend\":\"nftables\"}" > /etc/docker/daemon.json'
	# with nftables, Docker no longer switches forwarding on by itself
	docker restart -t 120 "$server" >/dev/null
	if wait_for_docker >/dev/null 2>&1; then
		docker exec "$server" sysctl -q -w net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
		inside nftables-up && inside isolation || failed=1
	else
		echo "SKIP  dockerd does not start with nftables on this kernel: $(docker logs --tail 40 "$server" 2>&1 | grep -m1 -o 'Error: Could not process rule.*')"
	fi
	# a stopped server takes no exec: copy an empty config over it
	tmp=$(mktemp -d)
	(cd "$tmp" && echo '{}' >daemon.json && docker cp daemon.json "$server:/etc/docker/daemon.json")
	rm -r "$tmp"
	docker restart -t 120 "$server" >/dev/null && wait_for_docker
}

# A second server whose Docker keeps everything on an XFS image, mounted with pquota and, for the last part, without.
xfs_boot='command -v mkfs.xfs >/dev/null || apk add -q xfsprogs || exit 1
d=/var/lib/docker
[ -f $d/xfs.img ] || { truncate -s 24G $d/xfs.img && mkfs.xfs -q -m crc=1,finobt=1,reflink=1,rmapbt=0,bigtime=0,inobtcount=0 -i nrext64=0,exchange=0 -n parent=0 $d/xfs.img; } || exit 1
mkdir -p /disk && mount -t xfs -o "loop,$(cat $d/options 2>/dev/null || echo pquota)" $d/xfs.img /disk || exit 1
exec dockerd-entrypoint.sh dockerd --data-root /disk'

reboot_disk() { docker restart -t 120 "$server" >/dev/null && wait_for_docker; }

disk() (
	server=$server-disk
	volume=$server-data
	trap down EXIT
	down
	docker volume create "$volume" >/dev/null
	docker run -d --privileged --name "$server" --hostname "$server" --restart no --memory 20g --memory-swap 20g --cpus "${AR_CPUS:-12}" \
		-e DOCKER_TLS_CERTDIR= -v "$volume:/var/lib/docker" --entrypoint sh "$image" -c "$xfs_boot" >/dev/null
	wait_for_docker
	docker exec "$server" apk add --no-cache -q curl python3
	copy
	ok=0
	inside disk hard || ok=1
	reboot_disk
	inside disk again || ok=1
	docker exec "$server" sh -c 'echo noquota >/var/lib/docker/options'
	reboot_disk
	inside disk soft || ok=1
	[ $ok = 0 ] || logs
	exit $ok
)

# The nightly backup, a power cut in the middle of it, and everything restored on an empty server.
backup() (
	old=$server
	ok=0
	inside backup rules || ok=1
	inside backup cut || ok=1
	reboot_server power-cut
	inside backup saved || ok=1
	server=$old-new
	volume=$server-data
	trap down EXIT
	down
	up
	docker exec "$server" mkdir -p /var/backups
	docker exec "$old" tar -cf - -C /var/backups agentruntime | docker exec -i "$server" tar -xpf - -C /var/backups
	docker stop -t 120 "$old" >/dev/null
	inside backup restored || ok=1
	[ $ok = 0 ] || logs
	docker start "$old" >/dev/null
	exit $ok
)

# What to read after a failure. Not the instances' logs: they show a sign-in link.
logs() {
	docker exec "$server" sh -c 'df -h /var/lib/docker; df -i /var/lib/docker; docker ps -a
		for c in caddy edge manager egress; do echo "--- agentruntime-$c"; docker logs --tail 200 agentruntime-$c 2>&1; done
		for f in /root/integration.log /root/e2e.log; do [ ! -f $f ] || { echo "--- $f"; grep -E -B20 -A5 -e "--- FAIL|^panic" $f | head -300; }; done'
}

down() {
	docker rm -f "$server" >/dev/null 2>&1 || true
	docker volume rm "$volume" >/dev/null 2>&1 || true
}

steps=("$@")
if [ ${#steps[@]} = 0 ]; then
	steps=(up integration e2e setup isolation perms restart kill nftables disk backup remove down)
	trap down EXIT
fi
failed=0
for step in "${steps[@]}"; do
	echo "=== $step"
	case $step in
	up | down | restart | nftables | copy | harness | logs) "$step" ;;
	disk | backup) "$step" || failed=1 ;;
	remove) [ $failed = 1 ] || inside remove || failed=1 ;; # after a failure the containers stay, for their logs
	integration | e2e) inside gotests "$step" || failed=1 ;;
	*) inside "$step" || failed=1 ;;
	esac
done
exit $failed
