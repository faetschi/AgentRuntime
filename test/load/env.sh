# On the server: set NAME=value lines in .env and apply them. An empty value removes the line.
#   sh /src/test/load/env.sh AGENTRUNTIME_MAX_RUNNING=15 AGENTRUNTIME_IDLE_TIMEOUT=60s
. /src/test/linux/lib.sh
for pair in "$@"; do
	sed -i "/^${pair%%=*}=/d" .env
	[ -z "${pair#*=}" ] || echo "$pair" >>.env
done
stack up -d --wait >/dev/null 2>&1 && echo "applied: $*"
