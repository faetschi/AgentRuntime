# kill -9 of the manager in the middle of a backup, a restore and a start. (edge: test/load, scenario K.)
. /src/test/linux/lib.sh
data=$(docker volume inspect -f '{{.Mountpoint}}' ar-v-it)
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
sum() { (cd "$data" && find . -type f ! -path './.agentruntime-*' -path './kill/*' -exec sha256sum {} + | sort -k2 | sha256sum); }
recovered() {
	check "the manager comes back healthy" wait_until 90 healthy
	check "no helper container is left" wait_until 60 sh -c '! docker ps -a --format "{{.Names}}" | grep -q ar-h-'
}

ar instance keep-running it off >/dev/null
check "login" login alice /root/alice.jar
check "open" open_instance it /root/alice.jar
inst it 'mkdir -p ~/kill && head -c 600000000 /dev/urandom > ~/kill/big && for i in $(seq 2000); do echo $i > ~/kill/f$i; done && sync'
before=$(sum)

echo "--- during a backup"
ar instance backup it >/root/cmd.log 2>&1 &
check "backup is running" spin "docker ps --format '{{.Names}}' | grep -q ar-h-it"
sleep 2
kill_manager
wait
echo "      the command said: $(tail -1 /root/cmd.log)"
recovered
echo "      instance afterwards: $(docker inspect -f '{{.State.Status}}' ar-i-it); left in the backup volume: $(ls -l "$backups" | grep '\.tmp' | awk '{print $5, $NF}')"
[ "$(sum)" = "$before" ] && echo "PASS  data unchanged" || { echo "FAIL  data changed"; FAILED=1; }
check "the next backup works" ar instance backup it
good=$(ls "$backups" | grep 'tar.gz$' | tail -1)

echo "--- during a restore, while unpacking"
ar instance restore it "$good" >/root/cmd.log 2>&1 &
check "unpacking" spin "[ -s '$data/.agentruntime-new/kill/big' ]"
kill_manager
wait
recovered
[ "$(sum)" = "$before" ] && echo "PASS  data unchanged" || { echo "FAIL  data changed"; FAILED=1; }
echo "      left in the instance's home: $(ls -A "$data" | grep agentruntime | tr '\n' ' ') $(du -shx "$data"/.agentruntime-new 2>/dev/null | cut -f1)"
check "restore again" ar instance restore it "$good"
[ "$(sum)" = "$before" ] && echo "PASS  restored data is complete" || { echo "FAIL  restored data differs"; FAILED=1; }

# Many top-level files make the swap last long enough to stop the helper in the middle of it (docker pause),
# which is where a crash or a power cut would leave it.
echo "--- during a restore, while the new data is moved into place"
(cd "$data" && seq 1 60000 | sed 's/^/top/' | xargs touch && chown 1000:1000 top*)
check "backup with many files" ar instance backup it
wide=$(ls "$backups" | grep 'tar.gz$' | tail -1)
count=$(ls -A "$data" | wc -l)
ar instance restore it "$wide" >/root/cmd.log 2>&1 &
check "stopped in the swap" spin "[ -n \"\$(ls -A '$data/.agentruntime-old' | head -1)\" ] && docker pause ar-h-it" 20000
kill_manager
wait
recovered
echo "      top-level entries: $count before, $(ls -A "$data" | wc -l) now; hidden away: $(ls -A "$data/.agentruntime-old" 2>/dev/null | wc -l) old, $(ls -A "$data/.agentruntime-new" 2>/dev/null | wc -l) new"
check "the instance still opens" open_instance it /root/alice.jar
check "the data is complete (else: an interrupted restore is not finished or undone)" sh -c "[ -f '$data/kill/big' ] && [ -f '$data/top1' ] && [ -f '$data/top60000' ]"
# repair, so that the rest of the run has a whole instance again
check "restore again repairs it" ar instance restore it "$wide"
[ "$(sum)" = "$before" ] && echo "PASS  restored data is complete" || { echo "FAIL  restored data differs"; FAILED=1; }
ar instance stop it >/dev/null
(cd "$data" && rm -rf kill && find . -maxdepth 1 -name 'top*' -delete)
rm -f "$backups"/*

echo "--- during an instance start"
open_instance it /root/alice.jar >/root/cmd.log 2>&1 &
check "container started, not yet ready" spin "[ \"\$(docker inspect -f '{{.State.Running}}' ar-i-it)\" = true ]"
kill_manager
wait $! && echo "      the person opening it got in" || echo "      the person opening it got: $(sed -n 's/.*<h1>\(.*\)<\/h1>.*/\1/p' /root/cmd.log | head -1)"
recovered
check "opening again works" open_instance it /root/alice.jar
check "the page answers" page_ok it /root/alice.jar
finish
