#!/bin/sh
# Saves everything AgentRuntime needs on a new server, for cron as root. docs/backup.md, "Back up every night".
# The last line and the exit code say whether everything is saved. The files hold secrets: only root can read them.
set -u
to=${BACKUP_DIR:-/var/backups/agentruntime}
days=${BACKUP_DAYS:-14} # older ones go, but only once a newer good one of the same thing is there

umask 077
missing=
lost() {
	echo "NOT SAVED: $1" >&2
	missing="$missing${missing:+, }$1"
}
end() {
	echo "$(date -u +%FT%TZ) FAILED, not everything is saved: $1"
	exit 1
}
trap 'end "the run was cut off"' HUP INT TERM

cd "$(dirname "$0")/.." && [ -f .env ] || end "no .env in the folder above this script"
case $days in *[!0-9]*) end "BACKUP_DAYS is not a number" ;; esac
exec 9<.env && flock -n 9 || end "another backup is running"
# A chosen folder must exist: on a disk that is not mounted it does not, and making it would fill the system disk.
[ -n "${BACKUP_DIR:-}" ] || mkdir -p "$to"
chmod 700 "$to" && to=$(cd "$to" && pwd) || end "there is no folder $to, or its disk is not mounted"
echo "$(date -u +%FT%TZ) backup to $to"

# Our own image: it is here already, also without internet.
image=$(docker inspect -f '{{.Image}}' agentruntime-edge) || end "there is no agentruntime-edge"
volume=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' agentruntime-manager | sed -n 's/^AGENTRUNTIME_BACKUP_VOLUME=//p')
[ -n "$volume" ] || end "there is no agentruntime-manager"
now=$(date -u +%Y%m%dT%H%M%S.000Z) # as in the names of the instance backups

inside() { # inside <docker run options> -- <script> <arguments>: as root, with the backups in /to
	docker run --rm --name agentruntime-backup --network none --user 0:0 -v "$to:/to" "$@"
}
# What a killed run left: its container, its unfinished files.
docker rm -f agentruntime-backup >/dev/null 2>&1
rm -f "$to"/*.tmp

# Read by the shell in the container. A file gets its name only when it is whole, was read to its end and is on the disk.
lib='umask 077
set -o pipefail
# gzip finds what is cut off or damaged, the zeros every tar ends with say that tar was done. Not "tar -t": the one here
# stops at files with holes, which GNU tar in the manager packs in its own way.
head -c 1024 /dev/zero >/tmp/end
good() { gzip -dc "$1" 2>/dev/null | tail -c 1024 | cmp -s - /tmp/end; }
# Only "sync <file>" says that the disk failed to write it. Reading it again can still find it good, in memory.
finish() { good "$1.tmp" && sync "$1.tmp" && mv "$1.tmp" "$1" && sync; }
# How many bytes may still be written to the folder. A tenth of its disk, at most 10 GB, stays free, as in the manager
# (BackupLevel in internal/managerapi), because at half of that no instance starts. A disk that does not tell its size
# has room. The columns are counted from the right: the name of a network share can have spaces.
room() { df -Pk /to | tail -n 1 | awk "{ all = \$(NF - 4); keep = all / 10; if (keep > 10485760) keep = 10485760
	printf \"%.0f\", all ? int(\$(NF - 2) - keep) * 1024 : 2 ^ 50 }"; }
noroom() { echo "too little room for $1: a tenth of the disk with the backup folder, or 10 GB of a large one, must stay free" >&2; }
'

# save <name> <container that writes there> <docker run options>: what is in /from, while that container is paused.
# Paused and not stopped: people only wait, a reboot starts it again, and SQLite's files are as after a power cut,
# which it is made for. In a shell of its own that goes on to the unpause when this script is killed.
# The copy gets its name only if that container was held until it was done.
save() (
	trap '' HUP INT TERM
	name=$1 writer=$2
	shift 2
	state() { docker inspect -f "{{.State.$1}}" "$writer" 2>/dev/null; }
	held() { [ "$(state Running)" != true ] || [ "$(state Paused)" = true ]; }
	docker pause "$writer" >/dev/null 2>&1
	# How large it gets shows only at the end, so it may not get larger than there is room. Ignoring the signal makes that
	# an error of gzip, and not a core dump with secrets.
	held && inside "$@" --entrypoint sh "$image" -c "$lib"'
room=$(room)
[ "$room" -gt 0 ] || { noroom "$1"; exit 1; }
trap "" XFSZ
(ulimit -f $((room / 512)) && tar -C /from -czf "/to/$1.tmp" .) && exit
[ "$(stat -c %s "/to/$1.tmp")" -ge "$room" ] && noroom "$1"
exit 1' sh "$name-$now.tar.gz" && held
	saved=$?
	[ $saved = 0 ] || docker rm -f agentruntime-backup >/dev/null 2>&1 # it goes on copying if only its client died
	docker unpause "$writer" >/dev/null 2>&1
	[ "$(state Paused)" != true ] || { echo "$writer is still paused: docker unpause $writer" >&2; saved=1; }
	[ $saved = 0 ] && inside --entrypoint sh "$image" -c "$lib"'finish "/to/$1"' sh "$name-$now.tar.gz" && exit
	rm -f "${to:?}/${name:?}-${now:?}.tar.gz.tmp"
	exit 1
)

# No instance's ID begins with "_".
save _server agentruntime-edge -v agentruntime_data:/from/data:ro -v agentruntime_keys:/from/keys:ro \
	-v agentruntime_caddy-data:/from/caddy:ro -v "$PWD/.env:/from/env:ro" ||
	lost "the database, AI keys, .env and Caddy's certificates"
gateway=$(docker volume ls -q -f 'name=^agentruntime_gateway-data$') || lost "the AI gateway"
if [ -n "$gateway" ]; then
	save _gateway agentruntime-gateway -v agentruntime_gateway-data:/from/gateway:ro || lost "the AI gateway"
fi

# Each instance into the backup volume, then what the folder does not have yet from there, also what people saved by hand.
list=$(docker exec agentruntime-edge agentruntime instance list) || lost "the list of instances"
files=
for id in $(echo "$list" | awk 'NR > 1 { print $1 }'); do
	if ! home=$(docker volume ls -q -f "label=agentruntime.instance=$id" -f name=ar-v-); then
		lost "instance $id"
	elif [ -z "$home" ]; then
		echo "$id: never opened, nothing to save"
	elif file=$(docker exec agentruntime-edge agentruntime instance backup "$id"); then
		files="$files $file"
	else
		lost "instance $id"
	fi
done
# Then the folder keeps its nights, and the volume the 2 newest good ones of each instance. One leaves the volume only when
# the same file was just read to its end in the folder. Without that proof it stays, and the run fails.
# A file from the future, made while the clock was wrong, would be the newest for ever: it is named, and never counts as newer.
future=$(inside -v "$volume:/from" --entrypoint sh "$image" -c "$lib"'
full=
for f in /from/*.tar.gz; do
	t=/to/${f##*/}
	[ ! -e "$t" ] && [ -e "$f" ] || continue
	[ "$(stat -c %s "$f")" -lt "$(room)" ] || { noroom "${f##*/}"; full=1; continue; }
	{ cp -p "$f" "$t.tmp" && finish "$t"; } || { rm -f "$t.tmp"; echo "damaged or not copied: ${f##*/}" >&2; }
done
future() { t=${1##*-}; [ "${t%.tar.gz}" \> "$now" ]; }
for d in /to /from; do
	now=$(date -u +%Y%m%dT%H%M%S.999Z) # again for each: people save by hand meanwhile
	for f in "$d"/*-????????T??????.???Z.tar.gz; do
		if [ -e "$f" ] && future "$f"; then echo "${f##*/}"; fi
	done
done
# Is the folder the volume itself? Then each file is there only once.
two=
touch /to/same.tmp && [ ! -e /from/same.tmp ] && two=1
rm -f /to/same.tmp
# The disk says only once that it failed to write a file. So that copy goes, or the next run would take it for a good one.
# It has no name meanwhile, so a run killed in between leaves only a .tmp, which the next one deletes.
written() { mv "$1" "$1.tmp" && { sync "$1.tmp" && mv "$1.tmp" "$1" || { rm -f "$1.tmp"; false; }; }; }
unproven=
[ -z "$two" ] || for id in $(ls /from | sed -n "s/-[0-9]*T[0-9.]*Z[.]tar[.]gz\$//p" | sort | uniq -c | awk "\$1 > 2 { print \$2 }"); do
	newer=0
	for f in $(ls -r "/from/$id"-????????T??????.???Z.tar.gz); do
		if [ $newer -lt 2 ]; then
			if ! future "$f" && good "$f"; then newer=$((newer + 1)); fi
		elif good "/to/${f##*/}" && cmp -s "$f" "/to/${f##*/}" && written "/to/${f##*/}" && sync; then
			rm -f "$f"
		else
			echo "stays in Docker, as there is no good and identical copy in the folder: ${f##*/}" >&2
			unproven=1
		fi
	done
done
for f in $(find /to -maxdepth 1 -name "*-????????T??????.???Z.tar.gz" -mtime "+$1"); do
	[ -z "$two" ] || [ ! -e "/from/${f##*/}" ] || continue # the next run would copy it again
	for newer in $(ls -r "${f%-*}"-????????T??????.???Z.tar.gz); do
		[ "$newer" != "$f" ] || break
		if ! future "$newer" && good "$newer"; then rm -f "$f"; break; fi
	done
done
[ -z "$full$unproven" ]' sh "$days") || lost "the copies of the instances"
[ -z "$future" ] || lost "check the server's clock first (date). If it is right, these have a time in the future, give them the right one in $to and in the volume $volume: $(echo "$future" | sort -u | tr '\n' ' ')"
for file in $files; do
	[ -f "$to/$file" ] || lost "the copy of $file"
done

[ -z "$missing" ] || end "$missing"
echo "$(date -u +%FT%TZ) OK, everything is saved in $to"
