#!/bin/sh
# Starts Pi Roam. It can't start on a full disk, and then nobody could open the instance to clean it up.
bytes() { df -B1 --output="$1" "$2" | tail -1 | tr -d ' '; }
room=67108864 # 64 MB

# Temporary files can go, also from folders nobody may write to, as Go's module cache has.
[ "$(bytes avail /tmp)" -ge $room ] || { chmod -R u+rwX /tmp 2>/dev/null; find /tmp -mindepth 1 -delete; }

# Where the home has a limit of its own, some of it is held back. The start gets it, and it is taken back as soon as Pi
# Roam answers, before anything else in the instance can use it up. /etc/hosts is on Docker's own disk, so the sizes
# differ only with a limit.
if [ "$(bytes size "$HOME")" != "$(bytes size /etc/hosts)" ]; then
	spare=$HOME/.agentruntime-spare
	rm -f "$spare"
	# In a subshell of its own, so that it is left to the init process and leaves no zombie behind.
	(
		(
			curl -s -o /dev/null --retry 300 --retry-delay 1 --retry-connrefused -H 'Host: pi.agentruntime.internal' http://127.0.0.1:8799/ || exit
			take=$(($(bytes avail "$HOME") - 1048576))
			[ "$take" -le $room ] || take=$room
			[ "$take" -le 0 ] || fallocate -l "$take" "$spare"
		) &
	)
fi

(agentruntime-decoys &) # left to the init process too
exec pi-roam server --host 0.0.0.0 --port 8799 --public-host pi.agentruntime.internal
