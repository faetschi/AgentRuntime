# deploy/backup.sh and the guide's restore on a new server. run.sh cuts the power between "cut" and "saved", and runs
# "restored" on a second, empty server.
. /src/test/linux/lib.sh
to=/var/backups/agentruntime
volume=$(docker volume inspect -f '{{.Mountpoint}}' other-backups 2>/dev/null)
data=$(docker volume inspect -f '{{.Mountpoint}}' agentruntime_data 2>/dev/null)
run() { sh deploy/backup.sh >/root/backup.log 2>&1; }
last() { tail -n 1 /root/backup.log | grep -q "$1"; }
paused() { [ "$(docker inspect -f '{{.State.Paused}}' agentruntime-edge)" = true ]; }
edge_ok() { # not its health: Docker asks for that again only half a minute after a pause
	[ "$(docker inspect -f '{{.State.Status}}' agentruntime-edge)" = running ] && web -f -m 10 -o /dev/null "https://$DOMAIN/"
}
all_good() { for f in "$to"/*.tar.gz; do gzip -t "$f" || return 1; done; }
in_docker() { ls "$(docker volume inspect -f '{{.Mountpoint}}' other-backups)" | grep -c "^it-[0-9TZ.]*[.]tar[.]gz$"; } # how many of "it"
newest() { ls "$to" | grep "^$1-[0-9TZ.]*[.]tar[.]gz$" | tail -n 1; }
gateway() { curl -sf -u "admin:gateway-test-password" -H 'Content-Type: application/json' "http://127.0.0.1:8090/api/governance/virtual-keys" "$@"; }
# what must be the same on the new server
state() {
	ar user list
	ar member list it
	ar instance list | awk '{print $1, $NF}'
	docker exec agentruntime-egress agentruntime key list
	sha256sum <"$(files_of it)/backup.bin"
	sha256sum <"$(files_of it)/holes"
	cat "$(files_of alice)/note"
	docker exec agentruntime-caddy sha256sum /data/caddy/pki/authorities/local/root.crt
	gateway | grep -o '"name":"backup-test"'
}
begin_paused() { # a backup, until edge is paused for it
	wait_until 120 flock -n .env true
	sh deploy/backup.sh >/root/backup.log 2>&1 &
	pid=$!
	check "a backup is under way" wait_until 30 paused
}

case $1 in
rules)
	docker volume create other-backups >/dev/null # not the usual name, so that the restore has to look
	volume=$(docker volume inspect -f '{{.Mountpoint}}' other-backups)
	echo AGENTRUNTIME_BACKUP_VOLUME=other-backups >>.env
	key=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')
	# The company key is a wrong one now, so the AI answers only with the key assigned to "it".
	sed -i "s/^OPENCODE_API_KEY=.*/OPENCODE_API_KEY=not-a-good-key/" .env
	printf 'COMPOSE_PROFILES=gateway\nAGENTRUNTIME_GATEWAY_PASSWORD=gateway-test-password\nAGENTRUNTIME_GATEWAY_KEY=%s\n' "$key" >>.env
	check "with the gateway" stack up -d --wait
	check "a virtual key" gateway -X POST -d '{"name":"backup-test","is_active":true}'
	check "a named key" sh -c 'echo real-company-key | docker exec -i agentruntime-egress agentruntime key add team --provider opencode'
	check "assigned" docker exec agentruntime-egress agentruntime key assign it team
	ar instance keep-running it off
	ar instance stop it
	ar user admin alice on
	ar instance create new --name "Never opened"
	check "login" login alice /root/alice.jar
	check "open both" sh -c '. /src/test/linux/lib.sh; open_instance it /root/alice.jar && open_instance alice /root/alice.jar'
	head -c 50000000 /dev/urandom | docker exec -i ar-i-it sh -c 'cat >~/backup.bin; truncate -s 5M ~/holes; sync'
	inst alice 'echo mine >~/note; sync'
	check "a chat" sh -c "sh test/load/node.sh chat.mjs new >/root/chat.log 2>&1 && grep -q '^SESSION' /root/chat.log || { tail -5 /root/chat.log; false; }"

	echo "--- a good run"
	check "exit code 0" run
	check "the last line says OK" last ' OK, '
	check "server, gateway and both instances are there" sh -c "cd $to && ls _server-* _gateway-* it-* alice-*"
	check "every file can be read to its end" all_good
	check "edge runs" edge_ok
	check "only root can read them" sh -c "[ \$(stat -c %a%U $to) = 700root ] && [ -z \"\$(find $to -type f ! -perm 600)\" ]"
	refute "a secret in the output" grep -q -e "$key" -e "$(sed -n 's/^AGENTRUNTIME_SECRET=//p' .env)" -e real-company-key -e gateway-test /root/backup.log
	rm -rf /root/look && mkdir /root/look && tar -xzf "$to/$(newest _server)" -C /root/look
	check "the saved database is whole" python3 -c 'import sqlite3
assert sqlite3.connect("/root/look/data/agentruntime.db").execute("PRAGMA integrity_check").fetchone()[0] == "ok"'
	rm -r /root/look

	echo "--- weeks of failed backups"
	for d in "$to" "$volume"; do
		good=$(ls "$d"/it-*.tar.gz | tail -n 1)
		cp "$good" "$d/it-20191231T000000.000Z.tar.gz"
		cp "$good" "$d/it-20200101T000000.000Z.tar.gz"
		cp "$good" "$d/it-20200102T000000.000Z.tar.gz"
		head -c 1000000 "$good" >"$d/it-20200103T000000.000Z.tar.gz" # cut off
		gzip -dc "$good" | head -c 1000000 | gzip >"$d/it-20200104T000000.000Z.tar.gz" # tar was cut off, gzip was not
		: | gzip >"$d/it-20200105T000000.000Z.tar.gz"
		cp "$good" "$d/it-20990101T000000.000Z.tar.gz" # made while the clock was wrong
		cp "$good" "$d/gone-20200101T000000.000Z.tar.gz"             # an instance deleted since
		cp "$good" "$d/it-2-20200101T000000.000Z.tar.gz"             # another ID that begins the same
		for f in "$d"/it-202[1-9]*; do rm "$f"; done
	done
	find "$to" "$volume" -name '*.tar.gz' -exec touch -d '2020-01-04 00:00' {} +
	docker stop agentruntime-manager >/dev/null
	refute "exit code 0 with failed instances" run
	check "the last line names them" last 'FAILED.*instance it'
	check "and the backup from the future" last 'clock first.*future.*it-20990101'
	check "the server's files are saved all the same" sh -c "[ \$(ls $to/_server-* | wc -l) = 1 ] && [ -z \"\$(find $to -name '_server-*' -mtime +1)\" ]"
	docker start agentruntime-manager >/dev/null
	check "healthy again" wait_until 90 healthy
	check "the admin overview names the failed backup" sh -c '. /src/test/linux/lib.sh; login alice /root/alice.jar && web -b /root/alice.jar "https://$DOMAIN/admin" | grep -q "actions* failed"'
	for d in "$to" "$volume"; do
		check "the 2 last good ones are kept in $d" sh -c "ls $d/it-20200101* $d/it-20200102*"
		check "an older one is deleted" test ! -e "$d/it-20191231T000000.000Z.tar.gz"
	done
	refute "exit code 0 with a backup from the future" run
	rm "${to:?}/it-20990101T000000.000Z.tar.gz" "${volume:?}/it-20990101T000000.000Z.tar.gz"
	refute "exit code 0 with old damaged ones" run
	check "the last line says it" last 'FAILED.*copies of the instances'
	check "the log names them" grep -q 'stays in Docker.*it-20200105' /root/backup.log
	check "they stay" sh -c "ls $volume/it-20200103* $volume/it-20200104* $volume/it-20200105*"
	rm "$to"/it-2020010[345]* "$volume"/it-2020010[345]*
	check "exit code 0 again" run
	for d in "$to" "$volume"; do
		check "with 2 new good ones, the old ones are deleted" sh -c "! ls $d/it-2020*"
		check "the last ones of deleted instances are kept" sh -c "ls $d/gone-2020* $d/it-2-2020*"
	done
	rm "$to"/it-2-2020* "$volume"/it-2-2020*
	refute "a failed backup on the overview now" sh -c '. /src/test/linux/lib.sh; web -b /root/alice.jar "https://$DOMAIN/admin" | grep "actions* failed"'

	echo "--- Docker keeps the 2 newest, the folder all"
	good=$to/$(newest it)
	for n in 1 2 3 4; do cp "$good" "$volume/it-2021010${n}T000000.000Z.tar.gz"; done
	head -c 1000000 "$good" >"$volume/it-20210105T000000.000Z.tar.gz"
	cp "$good" "$to/it-20210101T000000.000Z.tar.gz"
	head -c 1000000 "$good" >"$to/it-20210103T000000.000Z.tar.gz"
	echo half >"$to/it-20210102T000000.000Z.tar.gz.tmp" # from a run that was killed
	cp "$to/$(newest alice)" "$to/it-20210104T000000.000Z.tar.gz"
	refute "exit code 0 with copies that are not the same" run
	check "the last line says it" last 'FAILED.*copies of the instances'
	check "one that is the same in the folder leaves Docker" test ! -e "$volume/it-20210101T000000.000Z.tar.gz"
	check "also one that was copied just now" test ! -e "$volume/it-20210102T000000.000Z.tar.gz"
	check "nothing unfinished is left" sh -c "! ls $to/*.tmp"
	check "one with a damaged copy stays" test -f "$volume/it-20210103T000000.000Z.tar.gz"
	check "one with a different copy stays" test -f "$volume/it-20210104T000000.000Z.tar.gz"
	check "a damaged one without a copy stays" test -f "$volume/it-20210105T000000.000Z.tar.gz"
	check "the log names these 3" [ "$(grep -c 'stays in Docker.*it-2021010[345]' /root/backup.log)" = 3 ]
	rm "$to"/it-2021010[34]* "$volume"/it-20210105*
	check "without the bad copies it says OK" run
	check "Docker has the 2 newest" [ "$(in_docker)" = 2 ]
	check "they are the newest" test -f "$volume/$(newest it)"
	check "the folder has all" sh -c "cd $to && ls it-20210101* it-20210102* it-20210103* it-20210104* && sha256sum it-2021* | awk '{ print \$1 }' | uniq | wc -l | grep -qx 1"

	echo "--- an old one from the folder"
	touch "$(files_of it)/made-later"
	old=it-20210101T000000.000Z.tar.gz
	refute "a restore of one that is only in the folder" ar instance restore it $old
	check "guide: copy it back into Docker" docker run --rm -v other-backups:/b -v "$to:/in:ro" alpine cp /in/$old /b/
	check "guide: restore it" ar instance restore it $old
	check "the old home is removed" wait_until 60 files_of it # in the background
	check "the instance is as it was then" sh -c "[ -s $(files_of it)/backup.bin ] && [ ! -e $(files_of it)/made-later ]"

	echo "--- the folder is Docker's volume itself"
	ls "$volume" >/root/before
	check "it says OK" sh -c "BACKUP_DIR=$volume sh deploy/backup.sh >/root/backup.log 2>&1"
	check "nothing was deleted" sh -c "ls $volume | sort - /root/before | uniq -d | diff - /root/before"
	rm "${volume:?}"/_*
	check "with the usual folder again" run
	check "Docker has the 2 newest" [ "$(in_docker)" = 2 ]

	echo "--- a full disk"
	mkdir -p /root/small && mount -t tmpfs -o size=20m tmpfs /root/small
	refute "exit code 0 on a full disk" sh -c 'BACKUP_DIR=/root/small sh deploy/backup.sh >/root/backup.log 2>&1'
	check "the last line says it" last 'FAILED.*copy of it-'
	check "nothing there looks good but is not" sh -c 'cd /root/small && ! ls *.tmp 2>/dev/null && ! ls it-* 2>/dev/null && for f in *.tar.gz; do gzip -t $f || exit 1; done'
	check "what could not be copied stays in Docker" [ "$(in_docker)" = 3 ]
	check "edge runs" edge_ok
	umount /root/small

	echo "--- a disk on which everything fits, but with too little room left"
	small() { BACKUP_DIR=/root/small sh deploy/backup.sh >/root/backup.log 2>&1; }
	mount -t tmpfs -o size=4g tmpfs /root/small
	check "with enough room it says OK" small
	check "the last line says so" last ' OK, '
	ls /root/small >/root/before
	used=$(du -sk /root/small | cut -f 1)
	next=$(cd /root/small && du -ck $(for i in _server _gateway it alice; do ls $i-2* | tail -n 1; done) | tail -n 1 | cut -f 1)
	size=$(((used + next) * 100 / 95)) # the next run would leave 5% free
	check "a smaller disk" mount -t tmpfs -o remount,size=${size}k tmpfs /root/small
	refute "exit code 0" small
	check "the last line says it" last 'FAILED.*copies of the instances.*copy of it-'
	check "the log says why" grep -q 'too little room for it-.*must stay free' /root/backup.log
	check "a tenth stays free" sh -c "df -Pk /root/small | awk 'END { print; exit \$4 < \$2 / 10 }'"
	check "the older backups are all there" sh -c 'ls /root/small | sort - /root/before | uniq -d | diff - /root/before'
	check "nothing unfinished is left, and all files are whole" sh -c 'cd /root/small && ! ls *.tmp && for f in *.tar.gz; do gzip -t $f || exit 1; done'
	check "a larger disk" mount -t tmpfs -o remount,size=4g tmpfs /root/small
	check "with room again it says OK" small
	umount /root/small

	echo "--- a disk that takes files and then fails to write them, as full thin storage does"
	bad() { BACKUP_DIR=/root/bad sh deploy/backup.sh >/root/backup.log 2>&1; }
	apk add --no-cache -q e2fsprogs
	mkdir -p /root/bad
	mount -t tmpfs -o size=50m tmpfs /root/small
	truncate -s 2G /root/small/disk
	# Without a journal, as an error there would only make the disk read-only.
	check "a disk in a file" mkfs.ext4 -q -F -N 1000 -O ^has_journal -E lazy_itable_init=0,nodiscard /root/small/disk
	check "mount it" mount -o loop,errors=continue /root/small/disk /root/bad
	sync
	head -c 100000000 /dev/zero >/root/small/full 2>/dev/null # no new block gets room now
	cp "$to/$(newest it)" /root/bad/probe
	refute "writing to it for good" sync /root/bad/probe
	rm /root/bad/probe
	cp "$to/$(newest it)" "$volume/it-20210101T000000.000Z.tar.gz"
	cp -p "$volume"/it-* /root/bad/ && sync # as copied by the script before 2027-01-02, which did not see the error
	check "they look good" sh -c 'for f in /root/bad/it-*; do gzip -t $f || exit 1; done'
	ls "$volume" >/root/before
	for n in 1 2; do
		refute "exit code 0, run $n" bad
		check "the last line says it" last 'FAILED.*copies of the instances'
		check "all stay in Docker" sh -c "ls $volume | sort - /root/before | uniq -d | diff - /root/before"
	done
	umount /root/bad /root/small
	check "on a good disk it says OK" run
	check "Docker has the 2 newest" [ "$(in_docker)" = 2 ]

	echo "--- wrong settings, and a Docker that does not answer"
	refute "BACKUP_DAYS=two" sh -c 'BACKUP_DAYS=two sh deploy/backup.sh >/root/backup.log 2>&1'
	check "the last line says it" last 'FAILED.*BACKUP_DAYS'
	refute "a folder on a disk that is not mounted" sh -c 'BACKUP_DIR=/mnt/other/agentruntime sh deploy/backup.sh >/root/backup.log 2>&1'
	check "it was not made" test ! -e /mnt/other
	mkdir -p /root/fake
	printf '#!/bin/sh\ncase "$*" in "volume ls"*) exit 1 ;; esac\nexec %s "$@"\n' "$(command -v docker)" >/root/fake/docker
	chmod +x /root/fake/docker
	refute "exit code 0 when the volumes can't be listed" sh -c 'PATH=/root/fake:$PATH sh deploy/backup.sh >/root/backup.log 2>&1'
	check "the last line names them" last 'FAILED.*gateway.*instance it'

	echo "--- two at once, and kill -9"
	head -c 400000000 /dev/urandom >"$data/ballast" # so that saving takes a while
	mount -t tmpfs -o size=400m tmpfs /root/small # the server's files would fit and leave less than 5%
	refute "exit code 0 where the server's files leave too little room" small
	check "the last line names them" last 'FAILED.*the database'
	check "the log says why" grep -q 'too little room for _server-' /root/backup.log
	check "no part of them is left" sh -c '! ls /root/small/_server-*'
	check "edge runs" edge_ok
	umount /root/small
	begin_paused
	refute "a second one" sh -c 'sh deploy/backup.sh >/root/second.log 2>&1'
	check "it says why" grep -q 'another backup is running' /root/second.log
	mkdir -p /root/other
	refute "a second one to another folder" sh -c 'BACKUP_DIR=/root/other sh deploy/backup.sh >/root/second.log 2>&1'
	check "it says why" grep -q 'another backup is running' /root/second.log
	wait_until 60 sh -c '[ "$(docker inspect -f "{{.State.Paused}}" agentruntime-edge)" = false ]'
	check "edge goes on before the copy is checked" sh -c "ls $to/_server-*.tmp"
	wait $pid
	check "the first one ends well" [ $? = 0 ]
	before=$(ls "$to"/_server-*.tar.gz)
	begin_paused
	wait_until 30 sh -c "ls $to/_server-*.tmp"
	pkill -9 -f 'docker run --rm --name agentruntime-backup'
	wait $pid
	check "it fails when its docker command dies" [ $? != 0 ]
	wait_until 60 sh -c '! docker inspect agentruntime-backup'
	check "the copy made while edge ran has no name" [ "$(ls "$to"/_server-*.tar.gz)" = "$before" ]
	begin_paused
	kill -9 $pid
	check "edge goes on after kill -9" wait_until 90 edge_ok
	refute "OK in the last line" last ' OK, '
	check "every file can be read to its end" all_good
	;;
cut)
	begin_paused
	# With cgroup v1 a paused process can't even be killed, and run.sh could not cut the power. Docker still has it as paused.
	for f in /sys/fs/cgroup/freezer/docker/*/freezer.state; do [ ! -e "$f" ] || echo THAWED >"$f"; done
	;;
saved)
	check "healthy after the power cut" wait_until 180 healthy
	refute "OK in the last line" last ' OK, '
	check "every file can be read to its end" all_good
	rm -f "$data/ballast"
	check "the next backup" run
	check "nothing unfinished is left" sh -c "! ls $to/*.tmp"
	state >/root/state.txt
	cp /root/state.txt /root/chat.log "$to/"
	;;
restored)
	mv "$to/state.txt" "$to/chat.log" /root/
	# the guide's own commands
	awk '/^## Restore everything on a new server/ { on = 1; next } /^##/ { on = 0 } on && /^```/ { code = !code; next } on && code' docs/backup.md >/root/restore.sh
	check "the guide has the commands" grep -q 'instance restore' /root/restore.sh
	: >"$to/it-20990101T000000.000Z.tar.gz"
	refute "a restore with a backup from the future" sh -c 'sh /root/restore.sh >/root/restore.log 2>&1'
	check "it names it and touches nothing" sh -c 'grep -q "future.*it-20990101" /root/restore.log && [ ! -e .env ]'
	rm "${to:?}/it-20990101T000000.000Z.tar.gz"
	damaged=$to/$(newest alice)
	mv "$damaged" /root/whole && head -c 1000000 /root/whole >"$damaged"
	refute "exit code 0 with a damaged backup" sh -c 'sh /root/restore.sh >/root/restore.log 2>&1'
	check "the last line names it, and nobody can get in" sh -c 'tail -n 1 /root/restore.log | grep -q "NOT RESTORED: alice" && [ "$(docker inspect -f "{{.State.Running}}" agentruntime-caddy)" = false ]'
	mv /root/whole "$damaged"
	sh /root/restore.sh >/root/restore.log 2>&1
	check "guide: restore everything on a new server" [ $? = 0 ]
	grep -e '^server:' -e '^gateway:' -e ': restored' -e 'NOT RESTORED' -e 'no backup' /root/restore.log | sed 's/^/      /'
	[ $FAILED = 0 ] || tail -20 /root/restore.log
	check "with the fake AI" stack up -d --wait
	state >/root/now.txt
	check "people, members, instances, keys, files, the gateway and Caddy's authority are the same" diff /root/state.txt /root/now.txt
	check "login" login alice /root/alice.jar
	check "open it" open_instance it /root/alice.jar
	check "the page" page_ok it /root/alice.jar
	check "the old chat is there and goes on, with the assigned key" sh -c "sh test/load/node.sh chat.mjs again \"\$(sed -n 's/^SESSION //p' /root/chat.log)\" >/root/chat2.log 2>&1 || { tail -5 /root/chat2.log; false; }"
	check "a backup of the new server" run
	check "Docker has the 2 newest" [ "$(in_docker)" = 2 ]
	;;
esac
finish
