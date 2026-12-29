# On the server: one of the drivers here, run like load.sh runs load.mjs.
#   sh /src/test/load/node.sh <script.mjs> [args...]       NAME=... for a second one beside it
mkdir -p /root/results
name=${NAME:-ar-load}
docker rm -f "$name" >/dev/null 2>&1
script=$1
shift
docker run --rm --name "$name" --network host --pid host --cap-add SYS_PTRACE --user 0 -e A -e B \
	-v /src/test/load:/load:ro -v /root/results:/out \
	-v /var/run/docker.sock:/var/run/docker.sock -v /usr/local/bin/docker:/usr/local/bin/docker:ro \
	agentruntime-instance:dev node "/load/$script" "$@"
