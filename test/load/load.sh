# On the server: the driver as one container that reaches the portal as a browser would, the docker CLI for admin
# commands and samples, and the server's processes (for kill -9). RUNS=3 repeats A and C.
mkdir -p /root/results
docker rm -f ar-load >/dev/null 2>&1
docker run --rm --name ar-load --network host --pid host --cap-add SYS_PTRACE --user 0 -e RUNS="${RUNS:-1}" \
	-v /src/test/load:/load:ro -v /root/results:/out \
	-v /var/run/docker.sock:/var/run/docker.sock -v /usr/local/bin/docker:/usr/local/bin/docker:ro \
	agentruntime-instance:dev node /load/load.mjs "$@"
