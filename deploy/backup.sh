#!/bin/sh
# Saves everything AgentRuntime needs on a new server, for cron as root. docs/setup.md, "Every night".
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
mkdir -p "$to" && chmod 700 "$to" && to=$(cd "$to" && pwd) || end "can't use the folder for the backups"
exec 9<"$to" && flock -n 9 || end "another backup is running"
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
good() { tar -tzf "$1" >/dev/null 2>&1; }
finish() { good "$1.tmp" && sync && mv "$1.tmp" "$1" && sync; }
'

# save <name> <container that writes there> <docker run options>: what is in /from, while that container is paused.
# Paused and not stopped: people only wait, a reboot starts it again, and SQLite's files are as after a power cut,
# which it is made for. In a shell of its own that goes on to the unpause when this script is killed.
save() (
	trap '' HUP INT TERM
	name=$1 writer=$2
	shift 2
	state() { docker inspect -f "{{.State.$1}}" "$writer" 2>/dev/null; }
	docker pause "$writer" >/dev/null 2>&1
	[ "$(state Running)" != true ] || [ "$(state Paused)" = true ] &&
		inside "$@" --entrypoint sh "$image" -c "$lib"'tar -C /from -czf "/to/$1.tmp" . && finish "/to/$1" || { rm -f "/to/$1.tmp"; exit 1; }' sh "$name-$now.tar.gz"
	saved=$?
	docker unpause "$writer" >/dev/null 2>&1
	[ "$(state Paused)" != true ] || { echo "$writer is still paused: docker unpause $writer" >&2; exit 1; }
	exit $saved
)

# No instance's ID begins with "_".
save _server agentruntime-edge -v agentruntime_data:/from/data:ro -v agentruntime_keys:/from/keys:ro \
	-v agentruntime_caddy-data:/from/caddy:ro -v "$PWD/.env:/from/env:ro" ||
	lost "the database, AI keys, .env and Caddy's certificates"
if docker volume inspect agentruntime_gateway-data >/dev/null 2>&1; then
	save _gateway agentruntime-gateway -v agentruntime_gateway-data:/from/gateway:ro || lost "the AI gateway"
fi

# Each instance into the backup volume, then what the folder does not have yet from there, also what people saved by hand.
list=$(docker exec agentruntime-edge agentruntime instance list) || lost "the list of instances"
files=
for id in $(echo "$list" | awk 'NR > 1 { print $1 }'); do
	if [ -z "$(docker volume ls -q -f "label=agentruntime.instance=$id" -f name=ar-v-)" ]; then
		echo "$id: never opened, nothing to save"
	elif file=$(docker exec agentruntime-edge agentruntime instance backup "$id"); then
		files="$files $file"
	else
		lost "instance $id"
	fi
done
inside -v "$volume:/from" --entrypoint sh "$image" -c "$lib"'
for f in /from/*.tar.gz; do
	t=/to/${f##*/}
	[ -e "$t" ] || [ ! -e "$f" ] || { cp -p "$f" "$t.tmp" && finish "$t"; } || { rm -f "$t.tmp"; echo "damaged or not copied: ${f##*/}" >&2; }
done
for d in /to /from; do
	for f in $(find "$d" -maxdepth 1 -name "*-????????T??????.???Z.tar.gz" -mtime "+$1"); do
		for newer in $(ls -r "${f%-*}"-????????T??????.???Z.tar.gz); do
			[ "$newer" != "$f" ] || break
			if good "$newer"; then rm -f "$f"; break; fi
		done
	done
done' sh "$days" || lost "the copies of the instances"
for file in $files; do
	[ -f "$to/$file" ] || lost "the copy of $file"
done

[ -z "$missing" ] || end "$missing"
echo "$(date -u +%FT%TZ) OK, everything is saved in $to"
