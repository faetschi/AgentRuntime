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
audited() { web -b /root/alice.jar "https://$DOMAIN/admin/audit" | grep -q "$1"; }
# leave_room <percent>: below 10% the admin page warns and backups are refused, below 5% nothing starts
leave_room() {
	total=$(($(df -Pk /disk | tail -1 | awk '{print $2}') * 1024))
	avail=$(($(df -Pk /disk | tail -1 | awk '{print $4}') * 1024))
	fallocate -l $((avail - total * $1 / 100)) /disk/filler
	echo "      the disk: $(df -h /disk | tail -1)"
}
# refusal <id>: the page that opening it ends with
refusal() {
	page=$(web -b /root/alice.jar -H "Origin: https://$DOMAIN" -X POST "https://$DOMAIN/open/$1")
	for _ in $(seq 30); do
		case $page in *'http-equiv="refresh"'*) sleep 2; page=$(web -b /root/alice.jar "https://$DOMAIN/open/$1") ;; *) break ;; esac
	done
	echo "$page"
}
is_stopped() { [ "$(docker inspect -f '{{.State.Running}}' "ar-i-$1")" = false ]; }
# nest <id> <folder>: more folders in each other than Docker can have open, so it would block for minutes removing them
nest() {
	docker exec -i "ar-i-$1" perl - "$2" <<'EOF'
chdir shift or die $!;
mkdir "top";
for (2 .. 1_100_000) { mkdir "t" or die $!; rename "top", "t/d" or die $!; rename "t", "top" or die $! }
EOF
}
one_home() { [ "$(volumes_of "$1" | wc -l)" = 1 ]; }
tmp_of() { docker inspect -f '{{range .Mounts}}{{if eq .Destination "/tmp"}}{{.Name}}{{end}}{{end}}' "ar-i-$1"; }
is_gone() { ! docker volume inspect "$1" >/dev/null 2>&1; }
logged() { docker logs "agentruntime-$1" 2>&1 | grep -q "$2"; }
# admin_shows <text...>: the instance list, once it has measured, says all of this
admin_shows() {
	login alice /root/alice.jar
	web -b /root/alice.jar -o /dev/null "https://$DOMAIN/admin/instances"
	wait_until 90 sh -c '. /src/test/linux/lib.sh; web -b /root/alice.jar "https://$DOMAIN/admin/instances" | grep -q "Disk use measured"' || return 1
	page=$(web -b /root/alice.jar "https://$DOMAIN/admin/instances")
	for text in "$@"; do echo "$page" | grep -q "$text" || { echo "missing: $text"; return 1; }; done
	echo "$page" | sed -n 's/.*data-label="Instance".*admin\/instances\/\([a-z]*\)".*/      \1:/p;s/.*data-label="Disk">\(.*\)<\/td>/        disk \1/p' |
		sed 's/<small>/, /;s/<[^>]*>//g' >/root/admin.txt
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
	check "git clones" inst it 'git clone -q --depth 1 https://github.com/octocat/Hello-World.git /tmp/h && [ -f /tmp/h/README ] && rm -rf /tmp/h'
	check "a terminal has a size" inst it '[ "$(script -qc "stty rows 30 cols 90; stty size" /dev/null | tr -d "\r")" = "30 90" ]'
	check "for Python too" inst it 'script -qc "stty rows 30 cols 90; python3 -c \"import os; print(os.get_terminal_size())\"" /dev/null | grep -q "columns=90, lines=30"'
	check "/tmp has no files of root's" inst it '[ -z "$(find /tmp -mindepth 1 -user root)" ]'
	refute "writing to /run/lock" inst it 'touch /run/lock/x'
	refute "writing to /var/lib" inst it 'touch /var/lib/x'

	echo "--- a member takes files out of the project that XFS counts the limit by"
	docker exec -i ar-i-it sh -c 'cat >/tmp/project.c && gcc -o /tmp/project /tmp/project.c' <test/linux/project.c
	check "every way is refused, and no other ioctl command" inst it '/tmp/project refused ~'
	set -- $(inst it 'mkdir ~/out && /tmp/project escape ~/out 1500000000; rm -rf ~/out')
	echo "      it wrote $1 and $2 bytes"
	check "the write stops at the limit" sh -c "[ $1 -gt $((GB * 8 / 10)) ] && [ $(($1 + $2)) -lt $GB ]"
	# without AgentRuntime's seccomp profile both ways work: into the data of alice, for the low disk below
	set -- $(docker run --rm -i --user 1000:1000 --cap-drop ALL --security-opt no-new-privileges -v "$(volumes_of alice)":/home/pi agentruntime-instance:dev \
		sh -c 'cat >/tmp/project.c && gcc -o /tmp/project /tmp/project.c && mkdir ~/out && /tmp/project escape ~/out 1500000000' <test/linux/project.c)
	echo "      without the profile $1 and $2 bytes"
	check "control: without the profile each way passes the limit" sh -c "[ $1 -gt $GB ] && [ $2 -gt $GB ]"

	echo "--- a member fills /home/pi and /tmp"
	inst it 'mkdir -p /tmp/mod/x && touch /tmp/mod/x/f && chmod 555 /tmp/mod /tmp/mod/x' # like Go's module cache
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

	echo "--- the disk runs low"
	leave_room 8
	check "edge stops the one that holds more than the server counts" wait_until 200 is_stopped alice
	check "with its reason in the audit log" wait_until 120 audited "stop over its disk limit"
	check "the full one is not over it and goes on" is_running ar-i-it
	rm /disk/filler
	docker run --rm -v "$(volumes_of alice)":/d agentruntime-instance:dev rm -rf /d/out
	check "with room again it opens" wait_until 90 use alice /root/alice.jar

	echo "--- a member makes many empty files, on a disk with room for few"
	apk add -q xfsprogs-extra # xfs_growfs
	inst it 'rm /tmp/big'
	percent=$((24 * 1024 * 1024 * 1024 / 100 / 512)) # files in 1% of the disk
	used=$(df -Pi /disk | tail -1 | awk '{print $3}')
	xfs_growfs -m $(((used + 400000) / percent + 1)) /disk >/dev/null
	set -- $(df -Pi /disk | tail -1)
	echo "      room for $4 files of $2"
	start=$(date +%s)
	inst it "mkdir /tmp/many && cd /tmp/many && seq $(($4 - $2 * 8 / 100)) | xargs touch"
	set -- $(df -Pi /disk | tail -1)
	echo "      room for $4 files of $2, after $(($(date +%s) - start)) s"
	login alice /root/alice.jar
	check "the admin overview says so" sh -c '. /src/test/linux/lib.sh; web -b /root/alice.jar "https://$DOMAIN/admin" | tr "\n" " " | grep -q "The disk is nearly full.*more files"'
	check "edge stops it" wait_until 200 logged edge "over its disk limit.*instance=it"
	check "the other one goes on and can make files" inst alice 'touch ~/new'
	check "the admin page says why" wait_until 120 admin_shows "too many files"
	page=$(refusal it)
	check "it is not started" sh -c 'echo "$1" | grep -q "more files than its disk limit allows"' sh "$page"
	xfs_growfs -m 25 /disk >/dev/null
	check "with room again it opens" wait_until 90 use it /root/alice.jar
	inst it 'rm -rf /tmp/many; head -c 3000000000 /dev/zero >/tmp/big 2>/dev/null'

	echo "--- the full instance after a stop"
	check "stop" ar instance stop it
	check "it opens again and signs in" use it /root/alice.jar
	echo "      after the start: $(inst it 'df -h --output=used,avail /home/pi /tmp | tail -2 | tr "\n" " "; ls -s --block-size=1M .agentruntime-spare 2>/dev/null')"
	check "the full /tmp was emptied at the start" inst it '[ ! -e /tmp/big ] && [ ! -e /tmp/mod ]'
	check "the member deletes files" inst it 'rm ~/big'
	check "and writes again" sh -c "[ $(fill it /home/pi/again 100000000) = 100000000 ]"

	echo "--- a member nests folders in /tmp, and gets a new container"
	inst it 'rm -rf /tmp/*'
	check "1.1 million folders in each other" nest it /tmp
	inst it 'head -c 3000000000 /dev/zero >/tmp/big 2>/dev/null' # emptying needs no room
	old=$(tmp_of it)
	ar instance stop it >/dev/null
	ar instance stop alice >/dev/null
	docker rm ar-i-it >/dev/null
	start=$(date +%s)
	check "it opens" use it /root/alice.jar
	check "another instance opens meanwhile" use alice /root/alice.jar
	check "and a volume is made" docker volume create other
	took=$(($(date +%s) - start))
	echo "      all three after $took s; the old /tmp is $(is_gone "$old" || echo not) gone"
	check "nobody waited for the old /tmp" [ $took -lt 60 ]
	check "/tmp is empty" inst it '[ -z "$(ls /tmp | grep -e top -e big)" ]'
	check "the old one goes" wait_until 900 is_gone "$old"
	echo "      after $(($(date +%s) - start)) s"
	docker volume rm other >/dev/null

	echo "--- backup, and restore with a full home"
	inst it 'rm -f ~/again'
	fill it /home/pi/big >/dev/null
	inst it 'sha256sum ~/big' >/root/sums
	echo "      the home: $(inst it 'df -h --output=used,pcent /home/pi | tail -1')"
	check "backup of the full instance" ar instance backup it
	file=$(backups it)
	check "it runs and signs in again" use it /root/alice.jar
	inst it 'echo x >/tmp/x; rm ~/big; head -c 3000000000 /dev/urandom >~/other 2>/dev/null'
	for n in first second; do
		check "$n restore, without a restart of Docker" ar instance restore it "$file"
		check "it opens" use it /root/alice.jar
		check "the data is back, and only that" inst it "[ \"\$(sha256sum ~/big)\" = \"$(cat /root/sums)\" ] && [ ! -e ~/other ]"
		check "and limited" sh -c "[ $(size_of it /home/pi) = $GB ]"
	done
	check "the old volumes go" wait_until 300 one_home it

	echo "--- a restore that does not fit"
	sed -i 's/^AGENTRUNTIME_INSTANCE_DISK_GB=.*/AGENTRUNTIME_INSTANCE_DISK_GB=2/' .env
	check "a larger limit" stack up -d --wait
	check "restore gives it to the instance" ar instance restore it "$file"
	check "it opens" use it /root/alice.jar
	check "and has it" sh -c "[ $(size_of it /home/pi) = $((2 * GB)) ] && [ $(fill it /home/pi/more 600000000) = 600000000 ]"
	check "backup" ar instance backup it
	sed -i 's/^AGENTRUNTIME_INSTANCE_DISK_GB=.*/AGENTRUNTIME_INSTANCE_DISK_GB=1/' .env
	check "the smaller limit again" stack up -d --wait
	home=$(volumes_of it)
	ar instance restore it "$(backups it)" >/root/restore.log 2>&1 && echo "FAIL  restore fitted" && FAILED=1
	sed 's/^/      /' /root/restore.log
	check "the refusal names the limit" grep -q "does not fit.*AGENTRUNTIME_INSTANCE_DISK_GB.*nothing was changed" /root/restore.log
	check "nothing is left of it" wait_until 60 one_home it
	check "nothing was changed" sh -c "[ $(volumes_of it) = $home ]"
	check "it opens" use it /root/alice.jar
	check "with its data" inst it '[ -f ~/big ] && [ $(stat -c %s ~/more) = 600000000 ]'

	echo "--- a backup and a restore while the disk is nearly full"
	leave_room 4
	refute "backup" ar instance backup it
	refute "restore" ar instance restore it "$file"
	check "the instance was not even stopped" is_running ar-i-it
	rm /disk/filler
	leave_room 7
	refute "a backup of 0.3 GB, after which instances could still start" ar instance backup alice
	check "it was not stopped" is_running ar-i-alice
	ar instance stop alice >/dev/null
	check "and it can start" use alice /root/alice.jar
	rm /disk/filler
	leave_room 15 # of 24 GB: the home holds 1.5 GB that gzip can't make smaller, so 9% would be left
	before=$(backups it)
	refute "a backup that leaves less than 10%" ar instance backup it
	echo "      the disk afterwards: $(df -h /disk | tail -1)"
	check "nothing is left of it" sh -c "[ $(backups it) = $before ] && ! ls $(docker volume inspect -f '{{.Mountpoint}}' agentruntime-backups)/*.tmp"
	check "the instance can start" use it /root/alice.jar
	rm /disk/filler
	leave_room 7 # 1.7 GB: more than the level at which nothing starts, which a restore of 1 GB passes
	refute "a restore that fills it" ar instance restore it "$file"
	echo "      the disk afterwards: $(df -h /disk | tail -1)"
	rm /disk/filler
	check "nothing is left of it" wait_until 60 one_home it
	check "nothing was changed" sh -c "[ $(volumes_of it) = $home ]"
	check "it opens" use it /root/alice.jar

	echo "--- the admin page"
	check "shows use, limit and where it is not enforced" admin_shows "of 1 GB" "<small>not enforced</small>"
	check "and who enforces it" sh -c '. /src/test/linux/lib.sh; web -b /root/alice.jar "https://$DOMAIN/admin/instances/it" | grep -q "The limit is enforced by the server"'
	sed 's/^/  /' /root/admin.txt
	finish
}

# after a restart of Docker
again() {
	check "the services come back" wait_until 120 healthy
	login alice /root/alice.jar

	echo "--- a volume from before the limits"
	check "open ops" use ops /root/alice.jar
	check "it has no limit" sh -c "[ $(fill ops /home/pi/old 1500000000) = 1500000000 ]"
	inst ops 'truncate -s 200000000 ~/old'
	check "backup" ar instance backup ops
	check "restore" ar instance restore ops "$(backups ops)"
	check "open it" use ops /root/alice.jar
	check "now it has the limit" sh -c "[ $(size_of ops /home/pi) = $GB ] && [ $(fill ops /home/pi/more) -lt $GB ]"

	echo "--- a removal of the data"
	inst ops 'rm ~/more'
	check "a member nests folders in the home" nest ops /home/pi
	home=$(volumes_of ops)
	refute "removing the volume while the container is there" docker exec agentruntime-manager agentruntime volume rm "$home"
	ar instance stop ops >/dev/null
	docker rm ar-i-ops >/dev/null
	start=$(date +%s)
	check "volume rm" docker exec agentruntime-manager agentruntime volume rm "$home"
	check "a volume is made while that one is removed" timeout 20 docker volume create other
	docker volume rm other >/dev/null
	check "open ops meanwhile" use ops /root/alice.jar
	check "it is empty and has the limit" sh -c "[ $(size_of ops /home/pi) = $GB ] && . /src/test/linux/lib.sh && inst ops '[ ! -e ~/top ] && [ ! -e ~/old ]'"
	check "the old one goes" wait_until 900 is_gone "$home"
	echo "      after $(($(date +%s) - start)) s"
	check "the admin page shows it" admin_shows "of 1 GB"
	refute "an instance without an enforced limit" grep "not enforced" /root/admin.txt
	sed 's/^/  /' /root/admin.txt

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

	leave_room 8
	start=$(date +%s)
	check "edge stops the one over its limit" wait_until 200 is_stopped it
	echo "      after $(($(date +%s) - start)) s"
	check "with its reason in the audit log" wait_until 120 audited "stop over its disk limit"
	check "the one under its limit goes on" is_running ar-i-alice
	page=$(refusal it)
	echo "      opening it says: $(echo "$page" | sed -n 's/.*<h1>\(.*\)<\/h1>.*/\1/p')"
	check "it is not started while the disk is low" sh -c "echo \"\$1\" | grep -q 'disk limit' && ! docker inspect -f '{{.State.Running}}' ar-i-it | grep -q true" sh "$page"
	check "the admin page says so" admin_shows "<small>not enforced</small>"
	sed 's/^/  /' /root/admin.txt
	rm /disk/filler # XFS frees the space in the background
	check "with room again it opens" wait_until 90 use it /root/alice.jar
	check "its data is all there" inst it '[ $(stat -c %s ~/big) = 1500000000 ]'

	echo "--- a member hides a folder by moving it around, another instance's folders come and go in honest work"
	inst it 'mkdir -p ~/a/x ~/b && mv ~/big ~/a/x'
	docker exec -d ar-i-it perl -e 'chdir "/home/pi"; while (1) { rename "a/x", "b/x"; rename "b/x", "a/x" }'
	# Eight folders at any time, each for a moment only and never with an old name: so every count breaks off, as the test needs
	# three. With folders that were gone for part of the time, about half of the counts came to their end.
	docker exec -d ar-i-alice sh -c 'mkdir /tmp/cache && cd /tmp/cache && seq 50000 | xargs touch; cd /tmp; n=8; mkdir w1 w2 w3 w4 w5 w6 w7 w8; while :; do n=$((n+1)); mkdir -p w$n/a/b; date >now; rm -r w$((n-8)); done'
	leave_room 8
	start=$(date +%s)
	check "edge stops the one that hides it" wait_until 900 is_stopped it
	echo "      after $(($(date +%s) - start)) s"
	docker logs agentruntime-edge 2>&1 | grep -e 'could not be measured' -e 'instance stopped' | tail -8 | sed 's/^/      /'
	check "the honest one is held for a look, too" wait_until 600 logged edge "programs held.*instance=alice"
	check "and goes on" is_running ar-i-alice
	check "with what runs in it" inst alice 'n=$(stat -c %Y /tmp/now); sleep 3; [ $(stat -c %Y /tmp/now) -gt $n ]'
	rm /disk/filler
	check "with room again it opens" wait_until 90 use it /root/alice.jar
	check "and can be cleaned up" inst it 'rm -r ~/a ~/b'

	echo "--- a restore over nested folders"
	check "backup" ar instance backup it
	check "open it" use it /root/alice.jar
	check "a member nests folders in the home" nest it /home/pi
	start=$(date +%s)
	check "restore" timeout 900 docker exec agentruntime-edge agentruntime instance restore it "$(backups it)"
	echo "      after $(($(date +%s) - start)) s"
	check "open it" use it /root/alice.jar
	check "the folders are gone" inst it '[ ! -e ~/top ]'
	check "the old volume goes" wait_until 900 one_home it
	finish
}

"$1"
