# Try it on your PC

**Goal:** AgentRuntime runs on your own computer, with one person, one instance and an AI agent that answers you.

## You need

- Windows, macOS or Linux, with [Git](https://git-scm.com/downloads).
- [Docker Desktop](https://docs.docker.com/desktop/), started. On Linux, [Docker Engine](https://docs.docker.com/engine/install/) 28 or newer with Compose is enough, with your user in the `docker` group.
- About 5 GB of disk and 3 GB of free memory.
- Chrome, Firefox 147 or Safari 26.2, or newer.
- For the last step: an API key for OpenCode or Anthropic, or another AI plan that Pi Roam knows. Everything before works without one.

On Windows, use PowerShell. Git Bash changes some of the paths in the commands.

## 1. Get the code

```bash
git clone https://github.com/faetschi/AgentRuntime.git
cd AgentRuntime
cp .env.example .env
```

`.env` holds all settings. Run every command below in this folder.

## 2. Set a secret

AgentRuntime makes its internal keys from one random secret. Create it:

```bash
docker run --rm alpine sh -c "head -c 32 /dev/urandom | base64"
```

You see one line of 44 characters. Open `.env` in an editor and paste it right after the `=`, without a space:

```text
AGENTRUNTIME_SECRET=<the line you copied>
```

On macOS and Linux, also run `chmod 600 .env`, so that only you can read the file.

## 3. Start it

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
```

This is the [start command](reference.md#start-command). The first time it builds two images, which takes several minutes.

**You should see** `Healthy` for four containers: `agentruntime-caddy`, `agentruntime-edge`, `agentruntime-manager` and `agentruntime-egress`.

If port 80 or 443 is taken, set other ones in `.env` and run the command again. The HTTPS port is then part of the address, as in `https://agentruntime.localhost:8443`.

```bash
AGENTRUNTIME_HTTPS_PORT=8443
AGENTRUNTIME_HTTP_PORT=8080
```

## 4. Create a person and an instance

```bash
docker exec -it agentruntime-edge agentruntime user add alice
docker exec agentruntime-edge agentruntime instance create alice
docker exec agentruntime-edge agentruntime member add alice alice --admin
```

The first command asks twice for a password of at least 12 characters. You don't see what you type. The third makes the person `alice` a member of the instance `alice`.

**You should see** no error. These commands say nothing when they worked.

## 5. Open it

1. Open <https://agentruntime.localhost>.
2. The browser says that the connection is not private. Your PC doesn't know the certificate that AgentRuntime made for itself. Click **Advanced**, then **Proceed** (Firefox: **Accept the Risk and Continue**).
3. Log in as `alice`. You see one instance.
4. Click **Open**. The browser warns once more, as each instance has its own address.

**You should see** "Starting the instance…" for 5 to 10 seconds, and then Pi Roam.

To get rid of the warnings, see [HTTPS and certificates](https.md#trust-it-on-your-own-test-pc).

## 6. Let an agent do something

1. In Pi Roam, open **Models → Add provider** and add your key or plan. It is stored in this instance only.
2. Start a chat and write: *Create a file hello.txt with a short poem and show it to me.*

**You should see** the agent write the file and answer with the poem. It did that inside the instance, not on your PC.

In a company you would not hand out the key like this. AgentRuntime can keep it outside the instances: see [AI keys and models](ai-keys.md).

## Where next

- See what the admins see: make yourself a platform admin and open <https://agentruntime.localhost/admin>.

  ```bash
  docker exec agentruntime-edge agentruntime user admin alice on
  ```

- Add a second person and a team: [People, teams and rights](people.md).
- Understand what you just started: [How it works](how-it-works.md).
- Set it up for others: [Run it on a server](server.md).
- Something went wrong: [When something doesn't work](troubleshooting.md).

## Remove everything

**This deletes AgentRuntime, all instances with their files, and the backups in Docker.** There is no undo.

```bash
docker compose -f deploy/docker-compose.yml --env-file .env --profile gateway down -v
docker rm -f $(docker ps -aq -f label=agentruntime.instance)
docker network rm $(docker network ls -q -f label=agentruntime.instance)
docker volume rm $(docker volume ls -q -f label=agentruntime.instance)
docker volume rm agentruntime-backups
```

If a command says that it needs an argument, or that there is no such volume, there was nothing to delete.

The images stay. To delete them too: `docker image rm agentruntime:dev agentruntime-instance:dev`. On a server, also delete `/etc/cron.d/agentruntime`, the nightly backups in `/var/backups/agentruntime` and the certificate's key in `/etc/ssl/agentruntime`.

If your browser or PC trusts AgentRuntime's certificate authority, [remove that too](https.md#trust-it-on-your-own-test-pc).
