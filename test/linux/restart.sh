# A reboot of the server (run.sh restarts it between "before" and "after").
. /src/test/linux/lib.sh
backups() { ls "$(docker volume inspect -f '{{.Mountpoint}}' agentruntime-backups)"; }
state() {
	ar user list
	ar member list it
	ar instance list | awk '{print $1, $NF}'
	backups
}
if [ "$1" = before ]; then
	ar instance keep-running it on >/dev/null
	check "login" login alice /root/alice.jar
	check "open both" sh -c '. /src/test/linux/lib.sh; open_instance it /root/alice.jar && open_instance alice /root/alice.jar'
	head -c 50000000 /dev/urandom | docker exec -i ar-i-it sh -c 'cat > ~/reboot.bin; sync'
	inst it 'sha256sum ~/reboot.bin' >/root/sum.txt
	inst alice 'echo mine > ~/note; sync'
	state >/root/state.txt
	finish
fi

how=$2
start=$(date +%s)
check "$how: the services come back healthy by themselves" wait_until 180 healthy
check "$how: the keep-running instance starts again" wait_until 180 is_running ar-i-it
echo "      after $(($(date +%s) - start)) s; alice (not keep-running): $(docker inspect -f '{{.State.Status}}' ar-i-alice)"
check "$how: users, members, instances and backups are unchanged" sh -c '. /src/test/linux/lib.sh; [ "$({ ar user list; ar member list it; ar instance list | awk "{print \$1, \$NF}"; ls "$(docker volume inspect -f "{{.Mountpoint}}" agentruntime-backups)"; })" = "$(cat /root/state.txt)" ]'
check "$how: the data in the instance" sh -c '[ "$(docker exec ar-i-it bash -c "sha256sum ~/reboot.bin")" = "$(cat /root/sum.txt)" ]'
check "$how: the portal session from before works" sh -c '. /src/test/linux/lib.sh; web -b /root/alice.jar https://$DOMAIN/ | grep -q "<ul>"'
check "$how: the instance session from before works" wait_until 90 page_ok it /root/alice.jar
check "$how: a new login" login alice /root/alice.jar
check "$how: open both" sh -c '. /src/test/linux/lib.sh; open_instance it /root/alice.jar && open_instance alice /root/alice.jar'
check "$how: the personal data" sh -c '[ "$(docker exec ar-i-alice cat /home/pi/note)" = mine ]'
finish
