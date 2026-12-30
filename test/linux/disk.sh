# The disk limit on a server whose Docker is on XFS: "hard" and, after a restart of Docker, "again" with pquota; "soft"
# mounted without. AGENTRUNTIME_INSTANCE_DISK_GB is 1.
. /src/test/linux/lib.sh
GB=1073741824

# use <id> <jar>: open it from the portal and sign in to Pi Roam, as the bridge page does
use() {
	open_instance "$1" "$2" || return 1
	web -b "$2" -H "Origin: https://$1.$DOMAIN" -H 'Content-Type: application/json' -d "{\"note\":\"$note\"}" \
		"https://$1.$DOMAIN/_pi-roam/sign-in/agentruntime/" | grep -q '"token"'
}
# fill <id> <file> [bytes]: write until it is all there or nothing more fits, and print the file's size
fill() { inst "$1" "head -c ${3:-3000000000} /dev/urandom >$2 2>/dev/null; stat -c %s $2"; }
# the size of the disk a folder of an instance is on
size_of() { inst "$1" "df -B1 --output=size $2 | tail -1 | tr -d ' '"; }
backups() { ls "$(docker volume inspect -f '{{.Mountpoint}}' agentruntime-backups)" | grep "^$1-.*tar.gz$" | tail -1; }
remove() { docker rm -f "ar-i-$1" >/dev/null && docker volume rm "ar-v-$1" >/dev/null; }
audited() { web -b /root/alice.jar "https://$DOMAIN/admin/audit" | grep -q "$1"; }
logged() { docker logs "agentruntime-$1" 2>&1 | grep -q "$2"; }
# admin_shows <text...>: the instance list, once it has measured, says all of this
admin_shows() {
	login alice /root/alice.jar
	web -b /root/alice.jar -o /dev/null "https://$DOMAIN/admin/instances"
	wait_until 90 sh -c '. /src/test/linux/lib.sh; web -b /root/alice.jar "https://$DOMAIN/admin/instances" | grep -q "Disk use measured"' || return 1
	page=$(web -b /root/alice.jar "https://$DOMAIN/admin/instances")
	for text in "$@"; do echo "$page" | grep -q "$text" || { echo "missing: $text"; return 1; }; done
	echo "$page" | sed -n 's/.*data-label="Instance".*admin\/instances\/\([a-z]*\)".*/      \1:/p;s/.*data-label="Disk used">\(.*\)<\/td>/        used \1/p;s/.*data-label="Limit"><div>\(.*\)<\/div>.*/        limit \1/p' |
		sed 's/<small>/, /;s/<\/small>//' >/root/admin.txt
}

hard() {
	cp .env.example .env
	sed -i "s/^AGENTRUNTIME_SECRET=.*/AGENTRUNTIME_SECRET=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')/" .env
	sed -i 's/^OPENCODE_API_KEY=.*/OPENCODE_API_KEY=real-company-key/' .env
	echo 'AGENTRUNTIME_INSTANCE_DISK_GB=1' >>.env
	check "the stack starts" stack up -d --build --wait
	check "user add" sh -c "echo '$PASSWORD' | docker exec -i agentruntime-edge agentruntime user add alice"
	ar user admin alice on >/dev/null
	for i in it alice ops; do
		check "instance $i" sh -c ". /src/test/linux/lib.sh; ar instance create $i && ar member add $i alice"
	done
	# ops has its data from before there were limits: a volume made without one
	docker volume create --label agentruntime.instance=ops ar-v-ops >/dev/null
	login alice /root/alice.jar
	check "open it" use it /root/alice.jar
	check "open alice" use alice /root/alice.jar
	check "the manager says that the server enforces the limit" logged manager "enforces the disk limit"
	check "/home/pi and /tmp are 1 GB each" sh -c "[ $(size_of it /home/pi) = $GB ] && [ $(size_of it /tmp) = $GB ]"

	echo "--- tools with /tmp on a volume of its own"
	check "npm installs and runs" inst it 'cd /tmp && npm install --no-audit --no-fund --cache /tmp/npm cowsay@1.6.0 && ./node_modules/.bin/cowsay hi && rm -rf npm node_modules package*.json'
	check "pip installs into a venv in /var/tmp" inst it 'python3 -m venv /var/tmp/v && /var/tmp/v/bin/pip install -q --no-cache-dir six==1.17.0 && /var/tmp/v/bin/python -c "import six" && rm -rf /tmp/v'
	check "go builds and runs from /tmp" inst it 'mkdir /tmp/g && cd /tmp/g && printf "package main\nfunc main() { println(1) }\n" >main.go && GOCACHE=/tmp/g/cache go run main.go && rm -rf /tmp/g'
	refute "writing to /run/lock" inst it 'touch /run/lock/x'
	refute "writing to /var/lib" inst it 'touch /var/lib/x'

	echo "--- a member fills /home/pi and /tmp"
	n=$(fill it /home/pi/big)
	echo "      /home/pi took $n bytes, then: $(inst it 'head -c 100000000 /dev/zero 2>&1 >/home/pi/more; rm /home/pi/more')"
	check "/home/pi stops at the limit" sh -c "[ $n -gt $((GB * 8 / 10)) ] && [ $n -lt $GB ]"
	n=$(fill it /var/tmp/big)
	echo "      /tmp (through /var/tmp) took $n bytes"
	check "/tmp stops at the limit" sh -c "[ $n -gt $((GB * 8 / 10)) ] && [ $n -le $GB ]"
	check "another instance can write" sh -c "[ $(fill alice /home/pi/work 300000000) = 300000000 ]"
	check "and works" use alice /root/alice.jar
	echo "      the server: $(df -h /disk | tail -1)"
	check "the full one answers" page_ok it /root/alice.jar

	echo "--- the full instance after a stop"
	check "stop" ar instance stop it
	check "it opens again and signs in" use it /root/alice.jar
	echo "      after the start: $(inst it 'df -h --output=used,avail /home/pi /tmp | tail -2 | tr "\n" " "; ls -s --block-size=1M .agentruntime-spare 2>/dev/null')"
	check "the full /tmp was emptied at the start" inst it '[ ! -e /tmp/big ]'
	check "the member deletes files" inst it 'rm ~/big'
	check "and writes again" sh -c "[ $(fill it /home/pi/again 100000000) = 100000000 ]"

	echo "--- backup, and restore with a nearly full home"
	fill it /home/pi/big >/dev/null
	check "backup of the full instance" ar instance backup it
	check "it runs and signs in again" use it /root/alice.jar
	file=$(backups it)
	ar instance restore it "$file" >/root/restore.log 2>&1 && echo "FAIL  restore fitted" && FAILED=1
	sed 's/^/      /' /root/restore.log
	check "the refusal names the limit and the way out" grep -q "limit of 1 GB.*docker rm ar-i-it.*docker volume rm ar-v-it.*restart Docker" /root/restore.log
	check "nothing was changed" sh -c ". /src/test/linux/lib.sh; open_instance it /root/alice.jar && inst it '[ -f ~/big ] && [ -f ~/again ]'"
	inst it 'sha256sum ~/big ~/again' >/root/sums
	check "way out: stop, then remove container and volume" sh -c ". /src/test/linux/lib.sh; ar instance stop it && docker rm ar-i-it && docker volume rm ar-v-it"
	echo "$file" >/root/file

	echo "--- the admin page"
	check "shows use, limit and who enforces it" admin_shows "enforced by the server" "not enforced"
	sed 's/^/  /' /root/admin.txt
	finish
}

# after the restart of Docker that the way out asks for
again() {
	check "the services come back" wait_until 120 healthy
	login alice /root/alice.jar
	check "way out: restore" ar instance restore it "$(cat /root/file)"
	[ $FAILED = 0 ] || docker logs agentruntime-manager 2>&1 | grep -E 'level=(ERROR|WARN)| (ERROR|WARN) ' | tail -8
	check "it opens" use it /root/alice.jar
	check "the data is back" sh -c "[ \"\$(docker exec ar-i-it bash -c 'sha256sum ~/big ~/again')\" = \"\$(cat /root/sums)\" ]"
	check "and limited" sh -c "[ $(size_of it /home/pi) = $GB ]"

	echo "--- a volume from before the limits"
	check "open ops" use ops /root/alice.jar
	check "it has no limit" sh -c "[ $(fill ops /home/pi/old 1500000000) = 1500000000 ]"
	inst ops 'truncate -s 200000000 ~/old'
	check "backup" ar instance backup ops
	check "stop, remove container and volume" sh -c ". /src/test/linux/lib.sh; ar instance stop ops && docker rm ar-i-ops && docker volume rm ar-v-ops"
	check "restore" ar instance restore ops "$(backups ops)"
	check "open it" use ops /root/alice.jar
	check "now it has the limit, without a restart" sh -c "[ $(size_of ops /home/pi) = $GB ] && [ $(fill ops /home/pi/more) -lt $GB ]"

	echo "--- Docker's fault: a limited volume removed and made again, without a restart"
	ar instance stop ops >/dev/null && remove ops
	check "open ops" use ops /root/alice.jar
	echo "      /home/pi is now $(size_of ops /home/pi) bytes, the volume says: $(docker volume inspect -f '{{.Options}}' ar-v-ops)"
	check "the admin page does not call it enforced" admin_shows "not enforced"
	sed 's/^/  /' /root/admin.txt
	check "/tmp of a new container is limited all the same" sh -c "docker rm -f ar-i-ops >/dev/null; . /src/test/linux/lib.sh; open_instance ops /root/alice.jar && [ \$(docker exec ar-i-ops df -B1 --output=size /tmp | tail -1) = $GB ]"

	# for "soft": a server without quotas can't mount volumes that have one
	for i in it alice ops; do
		ar instance stop $i >/dev/null
		docker rm -f ar-i-$i >/dev/null 2>&1
	done
	docker volume ls -q | grep '^ar-[vt]-' | xargs -r docker volume rm >/dev/null
	finish
}

soft() {
	check "the services come back" wait_until 120 healthy
	login alice /root/alice.jar
	check "open it" use it /root/alice.jar
	check "open alice" use alice /root/alice.jar
	check "the manager says that the server can't limit volumes" logged manager "can't limit volumes"
	check "it writes 1.5 GB, over its limit" sh -c "[ $(fill it /home/pi/big 1500000000) = 1500000000 ]"
	fill alice /home/pi/work 100000000 >/dev/null
	check "with room on the disk it keeps running" sh -c 'sleep 75; [ "$(docker inspect -f "{{.State.Running}}" ar-i-it)" = true ]'

	# less than the 10% at which the admin page warns, more than the 5% at which nothing starts
	total=$(df -B1 --output=size /disk 2>/dev/null | tail -1)
	[ -n "$total" ] || total=$(($(df -Pk /disk | tail -1 | awk '{print $2}') * 1024))
	avail=$(($(df -Pk /disk | tail -1 | awk '{print $4}') * 1024))
	fallocate -l $((avail - total * 8 / 100)) /disk/filler
	echo "      the disk: $(df -h /disk | tail -1)"
	start=$(date +%s)
	check "edge stops the one over its limit" wait_until 200 sh -c '[ "$(docker inspect -f "{{.State.Running}}" ar-i-it)" = false ]'
	echo "      after $(($(date +%s) - start)) s"
	check "with its reason in the audit log" wait_until 120 audited "stop over its disk limit"
	check "the one under its limit goes on" is_running ar-i-alice
	page=$(web -b /root/alice.jar -H "Origin: https://$DOMAIN" -X POST "https://$DOMAIN/open/it")
	for _ in $(seq 30); do
		case $page in *'http-equiv="refresh"'*) sleep 2; page=$(web -b /root/alice.jar "https://$DOMAIN/open/it") ;; *) break ;; esac
	done
	echo "      opening it says: $(echo "$page" | sed -n 's/.*<h1>\(.*\)<\/h1>.*/\1/p')"
	check "it is not started while the disk is low" sh -c "echo \"\$1\" | grep -q 'disk limit' && ! docker inspect -f '{{.State.Running}}' ar-i-it | grep -q true" sh "$page"
	check "the admin page says so" admin_shows "not enforced"
	sed 's/^/  /' /root/admin.txt
	rm /disk/filler # XFS frees the space in the background
	check "with room again it opens" wait_until 90 use it /root/alice.jar
	check "its data is all there" inst it '[ $(stat -c %s ~/big) = 1500000000 ]'
	check "and can be cleaned up" inst it 'rm ~/big'
	finish
}

"$1"
