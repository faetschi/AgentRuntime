#!/usr/bin/env bash
# Many people at once on the simulated Linux server. Leaves the server running; remove it with test/linux/run.sh down.
#   test/load/run.sh [-v <commit>] [A B C K]     RUNS=3 repeats A and C
set -euo pipefail
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../.."
server=${AR_SERVER:-ar-linux-server}
if [ "${1:-}" = -v ]; then
	export AR_VERSION=$2
	shift 2
fi
docker exec "$server" docker inspect agentruntime-edge >/dev/null 2>&1 || test/linux/run.sh up setup
test/linux/run.sh harness
[ $# -gt 0 ] || set -- A B C K
docker exec -e RUNS="${RUNS:-3}" "$server" sh /src/test/load/load.sh "$@"
