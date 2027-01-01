# The guides docs/server.md and docs/people.md, command by command, on the server. Leaves the stack running with a fake AI.
. /src/test/linux/lib.sh

cp .env.example .env
secret=$(docker run --rm alpine sh -c "head -c 32 /dev/urandom | base64") # as in docs/try-it.md
check "guide: a secret of 44 characters" [ ${#secret} = 44 ]
sed -i "s|^AGENTRUNTIME_SECRET=.*|AGENTRUNTIME_SECRET=$secret|" .env
check "guide: up -d --build --wait" docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
# docs/ai-keys.md, "One key for everyone" (the key is fake, and so is the AI)
sed -i 's/^OPENCODE_API_KEY=.*/OPENCODE_API_KEY=real-company-key/' .env
check "guide: run the start command again, with a key" stack up -d --wait

for u in alice bob; do
	check "user add $u" sh -c "echo '$PASSWORD' | docker exec -i agentruntime-edge agentruntime user add $u --display $u"
done
check "instance create it" ar instance create it --name IT
check "member add alice (admin)" ar member add it alice --admin
check "member add bob" ar member add it bob
check "instance create alice" ar instance create alice --name Alice
check "member add alice to own" ar member add alice alice --admin

check "https from the server" web -f -o /dev/null "https://$DOMAIN/"
check "guide: healthz says ok" [ "$(web -f "https://$DOMAIN/healthz")" = ok ]
check "http redirects" sh -c "[ \$(curl -s -o /dev/null -w '%{http_code}' --resolve $DOMAIN:80:127.0.0.1 http://$DOMAIN/) = 308 ]"
check "login" login alice /root/alice.jar
start=$(date +%s)
check "open it" open_instance it /root/alice.jar
echo "      first open took $(($(date +%s) - start)) s"
check "instance page" page_ok it /root/alice.jar
check "keep-running on" ar instance keep-running it on
check "backup" ar instance backup it
check "bob logs in and opens" sh -c '. /src/test/linux/lib.sh; login bob /root/bob.jar && open_instance it /root/bob.jar'
check "disable bob" ar user disable bob
refute "disabled bob's page" page_ok it /root/bob.jar
check "enable bob" ar user enable bob
check "member remove bob" ar member remove it bob
check "stop" ar instance stop it
check "keep-running starts it again" wait_until 60 is_running ar-i-it
finish
