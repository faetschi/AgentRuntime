# kill -9 of the manager in the middle of a backup, a restore and a start. (edge: test/load, scenario K.)
. /src/test/linux/lib.sh
backups=$(docker volume inspect -f '{{.Mountpoint}}' agentruntime-backups)
manager_pid() { docker inspect -f '{{.State.Pid}}' agentruntime-manager; }
kill_manager() {
	old=$(manager_pid)
	kill -9 "$old"
	# until Docker has seen the exit, the container still shows the old process as healthy
	wait_until 60 sh -c "p=\$(docker inspect -f '{{.State.Pid}}' agentruntime-manager); [ \$p != 0 ] && [ \$p != $old ]"
}
# wait for a condition without the half second wait_until takes
spin() {
	n=0
	until eval "$1" >/dev/null 2>&1; do
		n=$((n + 1))
		[ $n -lt ${2:-3000} ] || return 1
		sleep 0.02
	done
}
sum() { (cd "$(files_of it)" && find kill -type f -exec sha256sum {} + | sort -k2 | sha256sum); }
one_home() { [ "$(volumes_of it | wc -l)" = 1 ]; }
recovered() {
	check "the manager comes back healthy" wait_until 90 healthy
	check "no helper container is left" wait_until 60 sh -c '! docker ps -a --format "{{.Names}}" | grep -q -e ar-h- -e ar-rm-'
	check "one volume with the data is left" wait_until 60 one_home
	check "nothing of an unfinished backup is left" wait_until 60 sh -c "! ls '$backups' | grep -q tmp"
}

ar instance keep-running it off >/dev/null
check "login" login alice /root/alice.jar
check "open" open_instance it /root/alice.jar
inst it 'mkdir -p ~/kill && head -c 600000000 /dev/urandom > ~/kill/big && for i in $(seq 2000); do echo $i > ~/kill/f$i; done && sync'
before=$(sum)

echo "--- during a backup"
ar instance backup it >/root/cmd.log 2>&1 &
check "backup is running" spin "docker ps --format '{{.Names}}' | grep -q ar-h-"
sleep 2
kill_manager
wait
echo "      the command said: $(tail -1 /root/cmd.log)"
recovered
echo "      instance afterwards: $(docker inspect -f '{{.State.Status}}' ar-i-it)"
[ "$(sum)" = "$before" ] && echo "PASS  data unchanged" || { echo "FAIL  data changed"; FAILED=1; }
check "the next backup works" ar instance backup it
good=$(ls "$backups" | grep 'tar.gz$' | tail -1)

echo "--- during a restore, while unpacking"
echo changed >"$(files_of it)/kill/f1"
changed=$(sum)
home=$(volumes_of it)
new_home() { docker volume inspect -f '{{.Mountpoint}}' "$(volumes_of it | grep -v "^$home$")"; }
ar instance restore it "$good" >/root/cmd.log 2>&1 &
check "unpacking" spin '[ -s "$(new_home)/kill/big" ]'
kill_manager
check "the containers can be pruned" docker container prune -f
wait
recovered
[ "$(volumes_of it)" = "$home" ] && [ "$(sum)" = "$changed" ] && echo "PASS  data unchanged" ||
	{ echo "FAIL  data changed: $home, now $(volumes_of it), $(cat "$(files_of it)/kill/f1"), the command said: $(cat /root/cmd.log)"; FAILED=1; }

echo "--- during a restore, while the old data is removed"
(cd "$(files_of it)" && mkdir many && seq 1 300000 | sed 's/^/many\/f/' | xargs touch) # so that it takes a while
ar instance restore it "$good" >/root/cmd.log 2>&1 &
check "removing" spin "docker ps --format '{{.Names}}' | grep -q ar-rm-" 20000
kill_manager
wait
recovered
[ "$(volumes_of it)" != "$home" ] && [ "$(sum)" = "$before" ] && echo "PASS  restored data is complete" || { echo "FAIL  restored data differs"; FAILED=1; }
check "the instance opens" open_instance it /root/alice.jar

echo "--- a removal of the data"
ar instance restore it "$good" >/dev/null
wait_until 60 one_home
gone=$(volumes_of it)
check "volume rm" docker exec agentruntime-manager agentruntime volume rm "$gone"
kill_manager
check "the manager comes back healthy" wait_until 90 healthy
check "it is removed" wait_until 60 sh -c "! docker volume inspect '$gone'"
check "the instance opens, empty" open_instance it /root/alice.jar
check "without the old data" inst it '[ ! -e ~/kill ]'
check "restore" ar instance restore it "$good"
check "one volume with the data is left" wait_until 60 one_home
[ "$(sum)" = "$before" ] && echo "PASS  restored data is complete" || { echo "FAIL  restored data differs"; FAILED=1; }

ar instance stop it >/dev/null
rm -rf "$(files_of it)/kill"
rm -f "$backups"/*

echo "--- half a restore that a version until 2026-12 left when it was updated"
# It restored inside the home: here in the middle of moving the old data away and the new in.
home=$(volumes_of it)
echo new >"$(files_of it)/f" && chown 1000:1000 "$(files_of it)/f"
file=$(ar instance backup it | grep -o 'it-[^ ]*gz')
mkdir "$(files_of it)/.agentruntime-old" && mv "$(files_of it)/f" "$(files_of it)/.agentruntime-old/" && echo a mix >"$(files_of it)/mix"
docker create --name ar-h-it --label agentruntime.instance=it --label agentruntime.helper=restore --label "agentruntime.file=$file" \
	-v "$home:/data" agentruntime-instance:dev true >/dev/null
kill_manager
recovered
check "it is restored again, whole" sh -c "[ '$home' != \"$(volumes_of it)\" ] && [ \"\$(cat '$(files_of it)/f')\" = new ] && [ ! -e '$(files_of it)/mix' ]"
rm -f "$backups"/*

echo "--- during an instance start"
open_instance it /root/alice.jar >/root/cmd.log 2>&1 &
check "container started, not yet ready" spin "[ \"\$(docker inspect -f '{{.State.Running}}' ar-i-it)\" = true ]"
kill_manager
wait $! && echo "      the person opening it got in" || echo "      the person opening it got: $(sed -n 's/.*<h1>\(.*\)<\/h1>.*/\1/p' /root/cmd.log | head -1)"
recovered
check "opening again works" open_instance it /root/alice.jar
check "the page answers" page_ok it /root/alice.jar
# the page only says "not available right now"; the reason is in the logs
[ $FAILED = 0 ] || for c in edge manager; do docker logs "agentruntime-$c" 2>&1 | grep -E 'ERROR|WARN' | tail -30 | sed "s/^/      $c: /"; done
finish
