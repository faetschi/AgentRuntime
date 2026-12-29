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
| OpenAI, Gemini, Azure or your own AI server, budgets and costs per team | Start the AI gateway, see [AI gateway](#ai-gateway-optional) |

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

## Admin page

A web page for the everyday work, at `https://<your domain>/admin`. It works on a phone and needs no JavaScript.

### The first admin

Make a user, or take one who has logged in with the company account, and run:

```bash
ar user admin alice on      # off takes it away; ar user list shows who has it
```

They then see an **Admin** link after logging in. To everyone else the page does not exist. Only this command makes or removes platform admins, so someone who steals a browser session can't make a lasting one.

### What it does

- **Overview:** people, instances running and allowed at most, the latest audit entries.
- **People:** search, create a local user, disable and enable, set a new password, add to or remove from instances.
- **Instances:** create, rename, members and their roles, stop, keep running, back up, delete.
- **AI keys:** see which instance uses which key, and assign one, `default` or `none`.
- **Audit log:** filter by person or instance.

Restarting, stopping, backing up and deleting go on if you close the browser. The instance's page shows how they went. If AgentRuntime is restarted meanwhile, restarts and deletions are done again, and a stop or backup is marked interrupted: check it.

### What it can't do

Run these on the server:

| To | Run |
|---|---|
| Make or remove a platform admin | `ar user admin <name> on` or `off` |
| Set a platform admin's password, or enable a disabled one | `ar user passwd <name>`, `ar user enable <name>` |
| Restore a backup (the instance's page shows the command) | `ar instance restore <id> <file>` |
| Add or remove AI keys, so a real key never passes through the public service | `ark add <name>`, `ark remove <name>` |

You can't disable yourself there. It never shows or changes `.env`, provider settings or secrets.

A platform admin can make themselves a member of any instance and then read it. The audit log records that.

## AI gateway (optional)

A second service, [Bifrost](https://github.com/maximhq/bifrost), behind `egress`. It holds the provider keys, gives each team a **virtual key** with allowed models and a monthly budget in US dollars, and keeps a request log with tokens and cost. Why this one: [proposals/ai-gateway.md](proposals/ai-gateway.md). Without it, everything above works as before.

### Start it

In `.env`, with two secrets from `openssl rand -hex 32`:

```bash
COMPOSE_PROFILES=gateway
AGENTRUNTIME_GATEWAY_PASSWORD=...
AGENTRUNTIME_GATEWAY_KEY=...     # encrypts the stored provider keys; keep it
```

Then run the start command again.

### Open its web page

It listens on the server's own address only. From your computer:

```bash
ssh -L 8090:127.0.0.1:8090 you@your-server
```

Open <http://localhost:8090> and log in as `admin` with the password. Never publish this port.

### Set it up

1. **Providers** (Models → Model Providers → Add New Provider): add each provider, then **Add Key** with its real key. These keys live only in the gateway.

| You want | In the gateway | `--use` |
|---|---|---|
| Claude | Provider Anthropic | `anthropic` |
| GPT and Codex models | Provider OpenAI | `openai` |
| Gemini | Provider Gemini | `google` |
| Azure AI Foundry | Custom provider named `azure`, OpenAI-compatible, address `https://<resource>.openai.azure.com/openai` | `azure/<deployment>` |
| OpenCode Zen | Custom provider named `zen`, OpenAI-compatible, address `https://opencode.ai/inference/openai` | `zen/<model>` |
| Your own AI server or an existing LiteLLM | Custom provider, OpenAI-compatible, its address without `/v1`. On the company network, allow private network access for it | `<name>/<model>` |

For a **custom provider** (last entry in the list, "Custom provider...", base format OpenAI), do this too, or every request to it is refused:

- Open it and choose **Edit Provider Config**.
- Open the **Passthrough** tab. On a normal screen it's hidden: click the number at the right end of the tabs to see the rest.
- Set **Allowed routes** to **Custom** and add `POST` with `/v1/chat/completions`. Save.
- Set its prices under Models → **Pricing Overrides**, or no budget applies to it.

2. **A virtual key per team** (<http://localhost:8090/workspace/governance/virtual-keys> → Add Virtual Key): choose its providers and models, and a monthly budget.
3. **Tell AgentRuntime:**

```bash
ark add legal --gateway --use anthropic --use openai   # asks for the virtual key
ark assign legal legal                                 # one key may serve several instances
```

4. Stop the instance and open it again, so Pi Roam shows the models.

Pi Roam shows **its whole list** for `anthropic`, `openai` and `google`. Choosing a model the team may not use gives a message from the gateway. For other providers it shows exactly the models you named. They appear as `gw-<name>`.

### Budgets and costs

- Costs are estimates from a price list the gateway downloads. **The provider's bill is what counts.**
- A request is refused once the budget is used up. The one that crosses the line still runs, and so do others already running.
- A model **without a price is not counted**, so no budget applies to it. That is the case for custom providers until you set prices.
- A script that streams Chat Completions without asking for usage is not counted. Pi Roam always asks.

### What is stored about people

- Per request: time, virtual key, provider, model, status, duration, tokens and cost. **Not** prompts, answers or tool results. Don't turn content logging on without agreeing it first.
- Single requests are deleted after 90 days (`log_retention_days` in `deploy/gateway/config.json`). Totals per virtual key stay.
- The gateway sees the virtual key, not the instance or the person. A virtual key for a personal instance is therefore **one person's usage**.
- In many countries the works council or data protection officer must be involved before usage per person is evaluated. Ask before you look.

### Personal subscriptions

ChatGPT, Codex, Claude Pro or Max and Google AI Ultra are personal sign-ins, not API keys. Don't share them through the gateway. Teams use Codex and Gemini models with OpenAI and Google **API keys**. A person can sign in to their own subscription inside their personal instance (`ark assign <instance> none`): Pi Roam offers Claude Pro/Max, Sign in with ChatGPT, OpenAI Codex (ChatGPT Plus/Pro), Google AI Ultra and GitHub Copilot. We have not tested these sign-ins here. Check the provider's terms.

### Network, backup and updates

- Instances, `edge` and the internet can't reach the gateway. Only `egress` is on its network.
- The gateway has open internet access. **It can also reach your company network.** Only its admin can point it somewhere, so guard that password. According to its settings page, cloud metadata addresses are always blocked. We have not tested that.
- It downloads prices and news from `getbifrost.ai`.
- Back up its database together with `.env`:

```bash
docker stop agentruntime-gateway
docker run --rm -v agentruntime_gateway-data:/d -v "$PWD":/out alpine tar czf /out/gateway.tar.gz -C /d .
docker start agentruntime-gateway
```

- The version is pinned in `deploy/docker-compose.yml`. Read its release notes and back up before changing it.

## Company login

People log in with their company account (OpenID Connect). You register AgentRuntime once as an "app" at your identity provider.

**Who may log in is decided at the provider.** You assign people or groups to the app there. AgentRuntime lets in everyone the provider lets through. So restrict the app, or everyone in your company can log in.

### Register the app

You need these at every provider:

| Ask | Answer |
|---|---|
| Type | Web application with a client secret |
| Redirect address | `https://<your domain>/oidc/callback`, for example `https://ai.company.com/oidc/callback`. Add the port if it is not 443. |
| Flow | Authorization code. PKCE may be required. |
| Who may use it | Only the people or groups who should have access |

You get three values: issuer address, client ID and client secret.

**Microsoft Entra ID**

1. In the Entra admin center, open **App registrations → New registration**. Pick "Accounts in this organizational directory only". Add the redirect address with platform **Web**.
2. Copy the **Application (client) ID** and the **Directory (tenant) ID**.
3. Under **Certificates & secrets**, add a client secret. Copy its **Value**. Note when it expires: after that nobody can log in. Then add a new secret to the **same** registration. With a new registration, everyone would count as a new person.
4. Open **Enterprise applications**, then your app. Under **Properties**, set **Assignment required** to **Yes**. Under **Users and groups**, add who may log in. Under **Permissions**, choose **Grant admin consent**, or their logins fail.
5. The issuer is `https://login.microsoftonline.com/<tenant ID>/v2.0`. Don't use `common` or `organizations`.

**Keycloak**

1. In your realm, open **Clients → Create client**. Type OpenID Connect. Turn **Client authentication** on and keep **Standard flow**.
2. Set **Valid redirect URIs** to the redirect address, exactly.
3. Copy the secret from the **Credentials** tab.
4. **Keycloak lets every user of the realm use a client.** The safe way to restrict it is a realm that holds only the people who may log in, with **User registration** turned off. A role condition in the login flow is easy to get wrong: placed inside the forms step, it's skipped for people who are already logged in to Keycloak.
5. The issuer is `https://<keycloak>/realms/<realm>`.

**Okta:** create an app integration "OIDC, Web Application", turn on the Refresh Token grant, assign people or groups. The issuer is `https://<your org>.okta.com`.

**Google Workspace:** create an OAuth client "Web application" in Google Cloud, with the consent screen set to **Internal**. The issuer is `https://accounts.google.com`. Internal means everyone in your Workspace; you can restrict it in the Admin console under API controls. Google has no `offline_access`, so AgentRuntime asks for `access_type=offline` with consent, and Google shows its consent screen at each login.

### Settings

Put these in `.env` and run the start command again:

```bash
AGENTRUNTIME_OIDC_ISSUER=https://login.microsoftonline.com/<tenant ID>/v2.0
AGENTRUNTIME_OIDC_CLIENT_ID=...
AGENTRUNTIME_OIDC_CLIENT_SECRET=...
#AGENTRUNTIME_PERSONAL_INSTANCES=on
#AGENTRUNTIME_LOCAL_LOGIN=off
```

- The login page now shows the company button first. Password login stays for administrators and as a fallback.
- **Did people have local accounts before?** Those keep working next to the company account, also after someone leaves. Disable them: `ar user disable <name>`. Or turn off password login.
- `AGENTRUNTIME_LOCAL_LOGIN=off` hides and refuses password login. If the provider is then down, nobody can log in. Admin commands still work on the server.
- The issuer must be `https`, with a certificate the server trusts. The server must be able to reach it.
- If the provider is down, AgentRuntime still starts. Company login works again when the provider does.

### First login

- AgentRuntime creates a user. Its name comes from the provider's user name or email, for example `joerg.mueller@company.com`. If the name is taken, a number is added (`-2`).
- A company account is never joined to an existing local user, even with the same name. Check `ar user list` before you add someone to an instance: it shows `local` or `company`.
- A new user sees no instances until you add them: `ar member add it joerg.mueller@company.com`.
- With `AGENTRUNTIME_PERSONAL_INSTANCES=on`, the first login also creates an instance for this person, with them as its admin, for example `joerg-mueller-k3f9xa`. This happens only at the very first login: not for people who logged in before you turned it on, and not again after you delete it.
- The display name follows changes at later logins. The user name stays.

`disable` and `member add` work for company users too. They have no password here.

### When someone leaves

Disable or delete the account at the provider, as you would anyway. AgentRuntime asks the provider about each session every 15 minutes. When the provider says no, the person is logged out and open connections close. So access ends **within about 15 minutes**.

- This needs a refresh token. AgentRuntime asks for one where the provider offers `offline_access`. **Without one, a session lasts until its 12 hours are over.**
- If the provider can't be reached, sessions go on, also up to 12 hours. The edge log says so.
- Removing someone only from the app's assigned group may not reach a running session. Then it takes effect at their next login, at most 12 hours later.
- **In a hurry:** `ar user disable <name>` ends access at once. With Keycloak, use this too: signing someone out there does not end the session here, only disabling the account does.
- This covers company accounts only. If the person also has a local account, disable that one yourself.
- Programs the person left running in a shared instance go on until it restarts. `ar user disable` restarts it. So does `ar member remove`. An automatic logout does not.
- **Log out** ends the AgentRuntime session only. It does not log out at the provider, so the next login may not ask for a password. On a shared computer, also log out there.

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
docker logs agentruntime-edge      # login (also company login), membership, starting and stopping
docker logs agentruntime-manager   # containers, backups
docker logs agentruntime-egress    # blocked or failed connections, AI requests
docker logs agentruntime-gateway   # the AI gateway, if you use it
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

This deletes all data. `docker volume ls` and `docker network ls` show the names, which start with `ar-`. With the AI gateway, keep `COMPOSE_PROFILES=gateway` in `.env`, so it is removed too.

```bash
docker compose -f deploy/docker-compose.yml --env-file .env down -v
docker rm -f ar-i-it ar-i-alice
docker network rm ar-n-it ar-n-alice
docker volume rm ar-v-it ar-v-alice agentruntime-backups
```
