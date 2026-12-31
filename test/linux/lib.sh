# Shared by the scripts that run inside the server (busybox sh).
cd /src
FAILED=0
check() { # check <what> <command...>
	what=$1
	shift
	if out=$("$@" 2>&1); then echo "PASS  $what"; else
		echo "FAIL  $what: $(echo "$out" | tail -3)"
		FAILED=1
	fi
}
refute() { # refute <what> <command...>: the command must fail
	what=$1
	shift
	if out=$("$@" 2>&1); then
		echo "FAIL  $what was possible: $(echo "$out" | head -3)"
		FAILED=1
	else echo "PASS  $what is refused"; fi
}
finish() { exit $FAILED; }

stack() { docker compose -f deploy/docker-compose.yml -f test/linux/fakeai.yml --env-file .env "$@"; }
ar() { docker exec -i agentruntime-edge agentruntime "$@"; }
volumes_of() { docker volume ls -q -f "label=agentruntime.instance=$1" -f "name=ar-v-"; }
files_of() { docker volume inspect -f '{{.Mountpoint}}' "$(volumes_of "$1")"; } # fails while there are two
inst() { # inst <id> <script>
	docker exec "ar-i-$1" bash -c "$2"
}

PASSWORD='correct horse battery'
DOMAIN=agentruntime.localhost
web() { curl -sk --resolve "$DOMAIN:443:127.0.0.1" --resolve "it.$DOMAIN:443:127.0.0.1" --resolve "alice.$DOMAIN:443:127.0.0.1" --resolve "ops.$DOMAIN:443:127.0.0.1" "$@"; }

# login <name> <jar>
login() {
	rm -f "$2"
	[ "$(web -c "$2" -o /dev/null -w '%{http_code}' -H "Origin: https://$DOMAIN" \
		--data-urlencode "name=$1" --data-urlencode "password=$PASSWORD" "https://$DOMAIN/login")" = 303 ]
}

# open_instance <id> <jar>: portal -> ticket -> instance cookie, as the browser does
open_instance() {
	page=$(web -b "$2" -H "Origin: https://$DOMAIN" -X POST "https://$DOMAIN/open/$1")
	# A start that takes longer shows a page that reloads itself until the instance is ready.
	for _ in $(seq 90); do
		case $page in *'http-equiv="refresh"'*) sleep 2; page=$(web -b "$2" "https://$DOMAIN/open/$1") ;; *) break ;; esac
	done
	ticket=$(echo "$page" | sed -n 's/.*name="t" value="\([A-Z0-9]*\)".*/\1/p')
	[ -n "$ticket" ] || { echo "no ticket: $page" | tail -c 300; return 1; }
	entered=$(web -b "$2" -c "$2" -o /dev/null -w '%{http_code} %{redirect_url}' -H "Origin: https://$DOMAIN" \
		-d "t=$ticket" "https://$1.$DOMAIN/_agentruntime/enter")
	note=${entered#*#} # for the bridge page
	[ "${entered%% *}" = 303 ]
}

page_ok() {
	out=$(web -b "$2" -w '
%{http_code}' -H 'Accept: text/html' "https://$1.$DOMAIN/")
	case $out in *'http-equiv="refresh"'*) return 1 ;; esac # still starting
	[ "${out##*[!0-9]}" = 200 ]
}

wait_until() { # wait_until <seconds> <command...>
	end=$(($(date +%s) + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		[ "$(date +%s)" -lt "$end" ] || return 1
		sleep 0.5
	done
}
is_running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ]; }
healthy() {
	for s in caddy edge manager egress; do
		[ "$(docker inspect -f '{{.State.Health.Status}}' agentruntime-$s 2>/dev/null)" = healthy ] || return 1
	done
}
