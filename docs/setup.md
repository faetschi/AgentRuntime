# Set up AgentRuntime

For trying the MVP on one machine and for a first real server. Commands run in the repository's root folder.

## You need

- Docker Engine 28 or newer with Compose, or Docker Desktop. Tested only on Docker Desktop with Engine 29.
- About 5 GB of disk for the images, and memory for the instances: each may use up to 4 GB.
- Chrome, Firefox 147 or Safari 26.2, or newer (Pi Roam's requirement).

## 1. Start

```bash
cp .env.example .env
```

Put a secret into `.env` as `AGENTRUNTIME_SECRET`: at least 32 random characters, for example from `openssl rand -hex 32`. Keep it: changing it later changes every internal key.

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
```

The first build takes several minutes. If port 443 or 80 is taken, set `AGENTRUNTIME_HTTPS_PORT` and `AGENTRUNTIME_HTTP_PORT` in `.env`.

## 2. Add people and instances

Short form for the admin commands (Bash; in PowerShell type the part in quotes each time):

```bash
alias ar="docker exec -it agentruntime-edge agentruntime"
```

```bash
ar user add alice --display "Alice"     # asks for a password, at least 12 characters
ar user add bob --display "Bob"

ar instance create it --name "IT"       # shared
ar member add it alice --admin
ar member add it bob

ar instance create alice --name "Alice" # personal: one member
ar member add alice alice --admin
```

Then open <https://agentruntime.localhost>. The browser warns about the certificate, once per instance address, because Caddy made it itself. That's expected for local testing.

Opening a stopped instance takes about 20 seconds.

## 3. Connect the AI

Each instance uses **one** AI key, for OpenCode or Anthropic. A key can serve one instance or many.

| You want | Do this |
|---|---|
| One key for everyone | Set `OPENCODE_API_KEY` in `.env` and run the start command again |
| A key for one team, or shared by some teams | Add a named key and assign it, see below |
| An instance with its own plan | `ark assign <instance> none`. An instance admin adds the plan in Pi Roam under **Models → Add provider**. |

```bash
alias ark="docker exec -it agentruntime-egress agentruntime key"

ark add research                # asks for the key; for others add --provider opencode-go or anthropic
ark assign it research
ark assign legal research       # the same key for a second team
ark assign legal default        # back to OPENCODE_API_KEY
ark list
```

- Running `ark add` again with the same name replaces the key for everyone who uses it, at once.
- After switching to another provider or to no key, stop the instance and open it again.
- Check the instance ID: a typo is accepted, and the real instance keeps its old key. `ark list` shows who uses what.
- The keys stay in `egress`, in the Docker volume `agentruntime_keys`. The one exception is an instance's own plan: that key is stored in the instance, where its members' agents could read it.
- If that volume is lost, every instance falls back to `OPENCODE_API_KEY`. Back it up.
- The egress log shows which key each request used, never the key itself.

For several people, OpenCode has team workspaces with monthly budgets per member. That's the clean way to share one plan.

## Everyday commands

| To | Run |
|---|---|
| Remove someone from an instance, at once | `ar member remove it bob`. The instance restarts, so nothing they left running goes on. The others are back after about 20 seconds, but running agent tasks are interrupted. Add `--no-restart` if someone just changes teams. |
| Lock someone out everywhere | `ar user disable bob`. Restarts their running instances too, unless you add `--no-restart`. |
| Set a new password | `ar user passwd bob` |
| Keep an instance running (it also starts again after a stop or crash) | `ar instance keep-running it on` |
| Stop an instance | `ar instance stop it` |
| Back up (stops it briefly) | `ar instance backup it` |
| Restore | `ar instance restore it <file>` |

Backups are in the Docker volume `agentruntime-backups`. They contain everything in the instance, including stored passwords and keys, and are on the same disk. Copy one out:

```bash
docker run --rm -v agentruntime-backups:/b -v "$PWD":/out alpine cp /b/<file> /out/
```

On Windows, run that in PowerShell; Git Bash changes the paths. On Linux the copy belongs to root: use `sudo chown $USER <file>`.

A restore needs free space for a second copy of the instance.

The user and instance list is in the volume `agentruntime_data`. Back that up too, together with `.env` and the volume `agentruntime_keys`: without it, people added again count as new people in Pi Roam. Stop `agentruntime-edge` while copying it.

## Update

1. Back up every instance.
2. `git pull`, then run the start command again.
3. Stop each running instance. It uses the new version when it's opened next.

Pi Roam can't go back to an older version of its data. To undo an update, go back to the old code and restore the backups.

## How big a server?

Only running instances use memory, and they stop when idle. So count the people who work **at the same time**, not all employees.

| Server memory | Instances running at once |
|---|---|
| 16 GB | about 12 |
| 32 GB | about 28 |
| 64 GB | about 60 |

This plans 1 GB per instance for real work. Measured on 2026-12-29: 20 running instances with 60 people used 5 GB when quiet and 9 GB with light test tasks. The 32 and 64 GB rows are calculated, not measured. Big builds need more, up to the limit of 4 GB per instance.

`AGENTRUNTIME_MAX_RUNNING` is 20 by default. Set it to fit your server: at the limit, further instances don't open until one stops.

## A real server

- Point `ai.company.com` and `*.ai.company.com` at the server and set `AGENTRUNTIME_DOMAIN=ai.company.com`.
- Use a domain where nothing else runs below `ai.company.com`. Pages inside an instance can set cookies for the names next to them.
- Use a certificate that covers both names: `AGENTRUNTIME_CERTS` and `AGENTRUNTIME_TLS` in `.env`.
- Set `AGENTRUNTIME_SUBNET_POOL` if your company network uses `10.200.0.0/16`.
- Anyone who can use Docker on the server controls everything. Limit who can log in there.
- Run the test below on the server first: the network separation has only been tested on Docker Desktop.

## When something doesn't work

```bash
docker compose -f deploy/docker-compose.yml --env-file .env ps
docker logs agentruntime-edge      # login, membership, starting and stopping
docker logs agentruntime-manager   # containers, backups
docker logs agentruntime-egress    # blocked or failed connections, AI requests
docker logs ar-i-it                # Pi Roam in the instance "it"
```

`docker logs ar-i-it` shows a one-time owner link at each start. `edge` blocks it, so it can't be used from outside.

| You see | Likely cause |
|---|---|
| "The instance is not available right now" | See the manager's log. Often the instance image wasn't built. |
| "Too many instances are running" | Raise `AGENTRUNTIME_MAX_RUNNING` or stop one |
| A tool inside can't reach the internet | It ignores the proxy settings, or isn't using port 80 or 443. Git works over HTTPS, not SSH. |
| Models are listed but answers fail | The OpenCode key is wrong, out of credit, or was changed to another provider: see the egress log |

## Tests

```bash
go test ./...                                               # quick
go test -tags integration ./internal/manager/               # needs Docker
go test -tags e2e -count=1 -timeout 40m -v ./test/e2e       # whole system, about 6 minutes
```

The last two refuse to run while AgentRuntime is running on the same machine, so run them one after the other.

## Remove everything

This deletes all data. `docker volume ls` and `docker network ls` show the names, which start with `ar-`.

```bash
docker compose -f deploy/docker-compose.yml --env-file .env down -v
docker rm -f ar-i-it ar-i-alice
docker network rm ar-n-it ar-n-alice
docker volume rm ar-v-it ar-v-alice agentruntime-backups
```
