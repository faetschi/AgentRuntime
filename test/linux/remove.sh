# The guide's commands to remove everything (docs/try-it.md) leave nothing of AgentRuntime behind.
. /src/test/linux/lib.sh
awk '/^## Remove everything/ { on = 1; next } /^##/ { on = 0 } on && /^```/ { code = !code; next } on && code' docs/try-it.md >/root/remove.sh
check "the guide has the commands" grep -q 'down -v' /root/remove.sh
docker rm -f agentruntime-fakeai-1 >/dev/null # the tests' own, not in the guide's stack
check "guide: remove everything" sh -e /root/remove.sh
refute "finding anything of it" sh -c '{ docker ps -a --format "{{.Names}}"; docker network ls --format "{{.Name}}"; docker volume ls -q; } | grep -v ar-gomod | grep -E "^(agentruntime|ar-)"'
finish
