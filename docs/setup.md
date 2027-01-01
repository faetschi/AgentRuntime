# Set up AgentRuntime

For trying the MVP on one machine and for a first real server. Commands run in the repository's root folder.

## You need

- Git, and Docker Engine 28 or newer with Compose, installed as in [Docker's documentation](https://docs.docker.com/engine/install/), or Docker Desktop. On Linux, your user must be in the `docker` group.
- Tested with Engine 29 on Docker Desktop, and on Ubuntu 24.04, Debian 12 and AlmaLinux 9 as simulated servers (containers), not yet on a real one.
- On a server with Linux 7.0, one program that uses up an instance's memory can end the whole instance. We saw this on 7.0, not on 5.15 and 6.8.
- About 5 GB of disk for the images, and memory for the instances: each may use up to 4 GB.
- Chrome, Firefox 147 or Safari 26.2, or newer (Pi Roam's requirement).

## 1. Start

```bash
git clone https://github.com/faetschi/AgentRuntime.git
cd AgentRuntime
cp .env.example .env
chmod 600 .env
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
ar user add alice --display "Alice"     # asks for a password twice, at least 12 characters
ar user add bob --display "Bob"

ar instance create it --name "IT"       # shared
ar member add it alice --admin
ar member add it bob

ar instance create alice --name "Alice" # personal: one member
ar member add alice alice --admin
```

Then open <https://agentruntime.localhost>. The browser says the connection is not private. That's expected at first: [HTTPS without the browser warning](#https-without-the-browser-warning) gets rid of it.

Opening a stopped instance takes 5 to 10 seconds, and longer after an update or when several start at once. A page says that it is starting and goes on by itself.

## 3. Connect the AI

Each instance uses **one** AI key, for OpenCode or Anthropic. A key can serve one instance or many.

To start new chats with another model than Pi Roam's own choice, set `AGENTRUNTIME_DEFAULT_MODEL` in `.env` to `<provider>/<model>`, for example `anthropic/claude-haiku-5-5` (providers: `opencode`, `opencode-go`, `anthropic`, or what a gateway key names) and run the start command again. Each instance gets it at its next start.

- When you first set it, and whenever the model an instance gets from it changes (a new value, or a key with another provider), it replaces the default people chose, once. Later choices by people stay.
- Instances without that provider, also those with their own plan, go back to Pi Roam's own choice.
- If you empty it, the last model stays the default until someone changes it in Pi Roam.
- Check the model's name: a typo is not noticed, and new chats get no answer until another model is picked.
- It also sets the thinking level to medium.

| You want | Do this |
|---|---|
| One key for everyone | Set `OPENCODE_API_KEY` in `.env` and run the start command again |
| A key for one team, or shared by some teams | Add a named key and assign it: on the [admin page](#admin-page) under **AI keys**, or by command, see below |
| An instance with its own plan | `ark assign <instance> none`. An Admin of the instance adds the plan in Pi Roam under **Models → Add provider**. |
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
- `ark assign <instance> default` also clears the assignment of a deleted instance.
- Teams that share one key are not fully separate: someone who learns the hard-to-guess ID of a file or conversation another team stored at the provider may reach it. Give teams that must be strictly separate their own keys.
- The keys stay in `egress`, in the Docker volume `agentruntime_keys`. The `manager` can read that volume too; it controls Docker, which is as powerful as root on the server. The one exception is an instance's own plan: that key is stored in the instance, where its members' agents could read it.
- If that volume is lost, every instance falls back to `OPENCODE_API_KEY`. Back it up.
- The egress log shows which key each request used, never the key itself.

For several people, OpenCode has team workspaces with monthly budgets per member. That's the clean way to share one plan.

## Admin page

A web page for the everyday work, at `https://<your domain>/admin`. It works on a phone. A small script of ours saves changes at once and checks fields while you type. It also keeps the overview, the instances and the AI keys up to date while you look at them, and shows times in your time zone. Without JavaScript everything works too, with buttons to save and times in UTC.

### The first admin

Make a user, or take one who has logged in with the company account, and run:

```bash
ar user admin alice on      # off takes it away; ar user list shows who has it
```

They then see an **Admin** link after logging in. To everyone else the page does not exist. Only this command makes or removes platform admins, so someone who steals a browser session can't make a lasting one.

### What it does

- **Overview:** what needs your attention (a nearly full disk, a failed backup, instances over their disk limit, a missing AI key, people without an instance), how the running instances do, and what happened last. **Help** says what the words on these pages mean.
- **People:** who is in no instance yet comes first. Search, create a local user, change the name in the title, disable and enable, delete, set a new password, add to or remove from instances.
- **Instances:** those that need a look first, the stopped ones last. Create, rename in the title, members and their roles, [limited rights for users](#limited-rights-for-users), stop, keep running, back up, delete.
- **Health:** *Not answering* means that it was asked at least twice in a row without an answer: stop it and open it again. *Memory* or *Disk nearly full* is from 90%. *Answers slowly* is a second or more. *Stopped* is normal. *Stopped: memory ran out* means that this ended the instance: its programs needed more than it may use, or the whole server had none left. Opening it starts it again, and *Keep running* does so by itself. Usually only the program that was too big ends.
- **AI keys:** see which instance uses which key, and assign one, `default` or `none`. A key for one person is the key of their own instance, where nobody else is a member. Create, replace and delete keys. For the first two the page asks for your own password; if you use the company login, you must have logged in during the last 10 minutes. No page shows a key again. Instances whose key you delete get `none`, not the default key, as that could cost money. If creating, replacing or deleting fails halfway, the audit log says that it was tried.
- **Audit log:** each entry in words and as it was recorded. Filter by person or instance.

A key typed on the keys page passes through Caddy and `edge`, the public services, once. They don't store or log it. If you don't want that, or your browser offers to save it, use `ark add <name>` on the server instead.

Restarting, stopping, backing up and deleting go on if you close the browser. The instance's page shows how they went. If AgentRuntime is restarted meanwhile, restarts and deletions are done again, and a stop or backup is marked interrupted: check it.

### What it can't do

Run these on the server:

| To | Run |
|---|---|
| Make or remove a platform admin | `ar user admin <name> on` or `off` |
| Set a platform admin's password, or enable a disabled one | `ar user passwd <name>`, `ar user enable <name>` |
| Restore a backup (the instance's page shows the command) | `ar instance restore <id> <file>` |

Budgets are changed on the AI gateway's own page, see [AI gateway](#ai-gateway-optional). You can't disable yourself there. It never shows a secret, and never changes `.env` or provider settings.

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

2. **A virtual key per team** (<http://localhost:8090/workspace/governance/virtual-keys> → Add Virtual Key): choose its providers and models, and a monthly budget. It starts again on the first of the month (midnight UTC) only if you turn on **Align to calendar cycle**, otherwise every 30 days from its creation.
3. **Tell AgentRuntime:**

```bash
ark add legal --gateway --use anthropic --use openai   # asks for the virtual key
ark assign legal legal                                 # one key may serve several instances
```

4. Stop the instance and open it again, so Pi Roam shows the models.

Pi Roam shows **its whole list** for `anthropic`, `openai` and `google`. Choosing a model the team may not use gives a message from the gateway. For other providers it shows exactly the models you named. They appear as `gw-<name>`.

### Budgets and costs

- Costs are estimates from a price list. **The provider's bill is what counts.** AgentRuntime brings a list for Anthropic, OpenAI and Gemini, so budgets hold from the first request. The gateway then downloads the current one from `getbifrost.ai`, at its start and once a day. [Without access to that site](#prices-without-access-to-getbifrostai) it keeps the prices it has.
- A request is refused once the budget is used up. The one that crosses the line still runs, and so do others already running.
- A model **without a price is not counted**, so no budget applies to it. That is the case for custom providers until you set prices.
- A client that streams Chat Completions through the gateway must send `"stream_options": {"include_usage": true}`, or it is refused: its use could not be counted. Pi Roam always does.

### Prices without access to getbifrost.ai

The gateway starts and counts without it, but **prices then only change when you change them**. A model newer than the list has no price, so its use is not counted, and a changed price is counted wrongly. `docker logs agentruntime-gateway` says `failed to fetch pricing from URL` after a start that couldn't reach the site.

**With a [company proxy](#company-network)** that lets `getbifrost.ai` through, the download uses `AGENTRUNTIME_PROXY`. But Bifrost first looks the name up on this server, and gives up if that fails. If your server can't look up public names, give it any address; the proxy finds the real one. Save this as `deploy/gateway-names.yml` and add `-f deploy/gateway-names.yml` after the other `-f` in the start command, every time you run it:

```yaml
services:
  gateway:
    extra_hosts: ["getbifrost.ai:192.0.2.1"]
```

**Without any access,** renew the list by hand, about once a month and when a new model comes out. On a computer with internet access:

```bash
curl -fo prices.json https://getbifrost.ai/datasheet
```

Copy it over `deploy/gateway/prices.json` on the server, then:

```bash
chmod 644 deploy/gateway/prices.json
docker restart agentruntime-gateway      # loads a changed list
docker logs --since 2m agentruntime-gateway 2>&1 | grep unmarshal   # must show nothing, or the file is damaged
```

Before the next update of AgentRuntime, run `git checkout deploy/gateway/prices.json`, or `git pull` may refuse. Then copy your list there again if it is newer. For single models, **Pricing Overrides** on the gateway's page work too.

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
- It downloads prices from `getbifrost.ai`, and news when its web page is open. It needs neither to run.
- `deploy/backup.sh` saves its data too, see [Every night](#every-night).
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
- The issuer must be `https`, and the server must be able to reach it. A certificate from a public authority works as is.
- **Certificate from your company's own authority?** Set up [the authority](#company-certificate-authority) first. Otherwise the login page says the provider can't be reached.
- If the provider is down, AgentRuntime still starts. Company login works again when the provider does.

### First login

- AgentRuntime creates a user. Its name comes from the provider's user name or email, for example `joerg.mueller@company.com`. If the name is taken, a number is added (`-2`).
- A company account is never joined to an existing local user, even with the same name. Check `ar user list` before you add someone to an instance: it shows `local` or `company`.
- A new user sees no instances until you add them: `ar member add it joerg.mueller@company.com`.
- With `AGENTRUNTIME_PERSONAL_INSTANCES=on`, the first login also creates an instance for this person, with them as its admin, for example `joerg-mueller-k3f9xa`. This happens only at the very first login: not for people who logged in before you turned it on, and not again after you delete it.
- The display name follows changes at later logins. The user name stays.

`disable`, `delete` and `member add` work for company users too. They have no password here.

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
| Remove someone from an instance, at once | `ar member remove it bob`. The instance restarts, so nothing they left running goes on. The others are back after about 10 seconds, but running agent tasks are interrupted. Add `--no-restart` if someone just changes teams. |
| Lock someone out everywhere | `ar user disable bob`. Restarts their running instances too, unless you add `--no-restart`. |
| Set a new password | `ar user passwd bob` |
| Change a display name | `ar user rename bob "Bob B"`. For a company account, the next login replaces it with the provider's name. |
| Delete a person | `ar user delete bob`. Removes the account and memberships and restarts their instances like `disable`. Instances and files stay. Someone who may still log in at the provider comes back as a new account: disable them instead. |
| Rename an instance (the ID and address stay) | `ar instance rename it "IT Department"` |
| Keep an instance running (it also starts again after a stop or crash) | `ar instance keep-running it on` |
| Keep users from changing shared settings by accident | `ar instance limited-users it on`, see [below](#limited-rights-for-users) |
| See which instances run | `ar instance list` |
| Stop an instance | `ar instance stop it` |
| Delete an instance (its data stays) | `ar instance delete it`, then `ark assign it default`. The admin page does both. |
| Back up (stops it briefly) | `ar instance backup it` |
| Show the backup files | `docker run --rm -v agentruntime-backups:/b alpine ls /b` |
| Restore | `ar instance restore it <file>` |

## Limited rights for users

Normally every User of an instance can change its shared settings, and rename or delete a colleague's chat. With limited rights they can't. It is off until you switch it on for an instance, on its admin page or with:

```bash
ar instance limited-users it on      # off gives them their rights back
```

It applies within seconds, also to people who are working. An instance that has been running since before an AgentRuntime update must be stopped once first.

**What changes:** each User gets a project with their own name and lands there after opening the instance. There they can do everything. Outside it they can only read and take part. For an Admin of the instance nothing changes.

| | Admin | User | User with limited rights | …in their own project |
|---|---|---|---|---|
| Change session defaults and agent tools | yes | yes | no | yes |
| Add, change or delete instructions and MCP servers | yes | yes | no | yes |
| Add an AI provider | yes | yes | no | yes |
| Start chats, make projects and documents | yes | yes | no | yes |
| Read and write in a colleague's shared chat | yes | yes | yes | yes |
| Rename, archive or delete a colleague's chat | yes | yes | no | yes |
| Give roles, invite | yes | no | no | yes |

What someone changes in their own project counts only for the chats in it.

**It protects from accidents, not from people.** Everyone in an instance still shares one computer account. With the terminal, the files or an agent, a User can still:

- read, change and delete everyone's files, and the data of Pi Roam itself
- write `~/.config/pi/AGENTS.md`, which every colleague's agent reads
- give themselves more rights, if they try

The projects are not private either: colleagues see the shared chats in them. So use it for a team that trusts each other. Give people who must not see or change each other's work [instances of their own](#2-add-people-and-instances).

**Good to know:**

- Nobody loses chats, projects or files, neither when you switch it on nor off. People keep full rights on chats, projects and documents they made before. Shared settings they made, such as instructions or an AI provider, stay in use, but then only an Admin can change them. The same happens when an Admin becomes a User. When you switch it off, they get back their rights on these, unless an Admin changed those meanwhile.
- Only an Admin can archive or delete what a User made outside a project before the switch: chats, documents and old projects.
- Pi Roam's first page, behind its logo, still leads to an empty start page that says "You can't start a session here". Pick your project there or in the sidebar.
- The project follows the person's display name, until someone renames it in Pi Roam. If two people have the same name, their user names are added.
- If an Admin archives someone's project, it comes back when they next open the instance, or earlier, for example when the instance starts. If an Admin deletes it, its chats are gone, and a new, empty project comes in the same way. To get rid of one for good, remove the person from the instance first. The files stay in `~/people`.
- A removed person's project stays, and is theirs again if they come back. A new account with the same user name gets a project of its own.
- If a project can't be made, the person gets in with a normal User's rights. `docker logs ar-i-<id>` then says `rights are therefore not limited`.

## Another look: Maui

[Maui](https://github.com/tanishqkancharla/pi-roam-maui) gives Pi Roam other colours, icons and a calmer layout. It comes with every instance and is off. It is switched on for a whole instance, so agree on it with the others who use it.

**On:** paste this into a chat in the instance:

```text
Run this command: pi-roam plugin install /opt/agentruntime/optional/maui --yes
```

**Off:**

```text
Run this command: pi-roam plugin remove /opt/agentruntime/optional/maui
```

Without an agent: in any chat, click **+** beside the Chat tab, then **Terminals → New terminal**, and enter only the command, from `pi-roam` on.

Or on the server. Replace `it` with the instance's ID. The instance must be running.

```bash
docker exec ar-i-it pi-roam plugin install /opt/agentruntime/optional/maui --yes   # on
docker exec ar-i-it pi-roam plugin remove /opt/agentruntime/optional/maui          # off
```

Open pages change at once. It stays as chosen after a restart and an update. There is no switch to click: Pi Roam shows its Plugins page only to an owner, and nobody is one here. Any member can run the command, not only the instance's admins.

What to expect:

- The **Archive** list in the sidebar and the button for the tour are hidden. Switch Maui off to see them.
- The name of the selected chat is hard to read.
- It changes Pi Roam's own page, so **it may look broken after an update of Pi Roam**. Switch it off then, until its version here was checked or updated.

To update it, for whoever maintains the images: its code runs in everyone's browser with their rights, so read what changed since the pinned commit first. Then put the new commit and checksum into `deploy/instance/Dockerfile`, and look at a chat with it switched on. The checksum is what this prints:

```bash
curl -fsSL https://codeload.github.com/tanishqkancharla/pi-roam-maui/tar.gz/<commit> | gunzip | sha256sum
```

## What keeps an instance running

An instance stops after 15 minutes (`AGENTRUNTIME_IDLE_TIMEOUT`) without use, or after one minute if someone else needs its place. It stays running while:

- someone has it open in a browser, also in a forgotten tab, or
- a session or program in it is still running. Pi Roam reports these as session workers.

A program that never ends therefore holds one of the `AGENTRUNTIME_MAX_RUNNING` places for good. To find and stop such instances:

- **Admin → Instances** shows what runs. **Stop** is on the instance's page.
- `docker logs agentruntime-edge 2>&1 | grep "kept running: busy"` shows the instances that nobody is connected to but that are busy.
- `ar instance stop it` stops one. That ends every program in it.

If the workers of an instance can't be read at all, it is stopped after three idle periods in a row with nobody connected.

## Backups

There are two kinds, and you need both:

| What | Where it lives | Holds |
|---|---|---|
| Instance backups | Volume `agentruntime-backups` | One instance's files, sessions and stored passwords and keys |
| Database, AI keys, `.env`, and the gateway's data if you use it | Volumes `agentruntime_data`, `agentruntime_keys` and `agentruntime_gateway-data`, the file `.env` | Users, members, audit log, key assignments, secrets |

Without the database, people added again count as new people in Pi Roam. Both kinds contain secrets. Store them as carefully as passwords. All of them are on the server's own disk until you copy them away.

### Every night

`deploy/backup.sh` saves both kinds to `/var/backups/agentruntime`, where only root can read them. Run it with cron, in `/etc/cron.d/agentruntime`, with the path of your clone:

```text
30 2 * * * root sh /opt/AgentRuntime/deploy/backup.sh >>/var/log/agentruntime-backup.log 2>&1 || tail -n 1 /var/log/agentruntime-backup.log
```

- **The last line says `OK` or `FAILED` and what is missing.** The exit code is 0 only for `OK`. With the line above, cron mails you a `FAILED` line if the server can send mail. An instance whose backup failed is also on the [admin page](#admin-page)'s overview.
- Each instance is stopped while it is saved, so running tasks are interrupted. `edge`, and then the gateway, are paused while their data is copied; people wait that long. If everything was killed at that moment and `edge` hangs: `docker unpause agentruntime-edge` (and `agentruntime-gateway`). A reboot does it too.
- Backups older than 14 days are deleted, here and in the volume, but only when a newer one of the same thing can be read to its end. So the last good one always stays, also of a deleted instance. Delete that by hand when nobody needs it. **An instance made again with the same ID counts as the same one:** after 14 days its backups replace those of the old one. Copy them away first if you need them.
- **Disk space:** two weeks of backups are kept twice, in the folder and in the volume.
- A backup has its final name only when it is complete. What ends in `.tmp` is not one.
- To change the folder or the days, put `BACKUP_DIR=/mnt/other-disk/agentruntime` or `BACKUP_DAYS=30` before `sh`. The folder must be for these backups only. Make it yourself, inside the mounted disk and not the mount point itself: the script fails if it is missing, so it notices a disk that is not mounted.
- If the server's clock was wrong, the last line names backups with a time in the future. They never count as newer. First check the clock with `date`: if it is behind, all good backups seem to be from the future, so correct it and rename nothing. Otherwise give each file its right time (UTC), in exactly this form, and the same date to the file itself, in the folder and in the volume: `docker run --rm -v agentruntime-backups:/b alpine sh -c 'mv /b/<file> /b/it-20261210T023000.000Z.tar.gz && touch -d "2026-12-10 02:30" /b/it-20261210T023000.000Z.tar.gz'`. Delete one only if there is another good one: with the clock in the future, older ones may be gone.

In the folder, `_server-<time>.tar.gz` has the database, the AI keys, `.env` and Caddy's certificates, `_gateway-<time>.tar.gz` the gateway's data, and `<id>-<time>.tar.gz` one instance.

**Not saved:** your own certificate files (`AGENTRUNTIME_CERTS`), the files in `deploy/ca`, changes you made to the code, the data of deleted instances that have no backup yet, and the instances' `/tmp`. The volume `agentruntime_manager` needs no backup and must not be restored.

If you used the script that stood here before: remove it from cron. Its folders, one for each night, stay until you delete them.

Then copy the backups to **another machine**, for example as a second cron line. Add no `--delete`, so that a broken server can't empty the copy, and delete old ones there too.

```bash
rsync -a --exclude='*.tmp' /var/backups/agentruntime/ backup@other-server:agentruntime/
```

Try a restore on a spare machine once.

To copy one instance backup out by hand:

```bash
docker run --rm -v agentruntime-backups:/b -v "$HOME":/out alpine cp /b/<file> /out/
```

On Windows, run that in PowerShell; Git Bash changes the paths. On Linux the copy belongs to root: use `sudo chown $USER <file>`.

### Restore

One instance, from a backup that is in the volume:

```bash
ar instance restore it <file>
```

It leaves the instance stopped. The backup goes into a new volume, and only when that is complete does it take the place of the old data, which is then deleted. So a restore that fails or is interrupted changes nothing, and the server needs free space for a second copy of the instance. The data has to fit the instance's [disk limit](#disk).

A backup is refused if the instance has folders so deep in each other that a path is longer than 4,093 bytes, because it could not be restored. The message shows where; delete or move them in the instance.

The database and the AI keys. This replaces what is there now. People you removed since then are members again: check after it.

```bash
docker stop agentruntime-edge agentruntime-egress
docker run --rm -v /var/backups/agentruntime:/from:ro -v agentruntime_data:/to/data -v agentruntime_keys:/to/keys alpine \
  sh -c 'gzip -t "/from/$1" && find /to -mindepth 2 -delete && tar -xzpf "/from/$1" -C /to' sh _server-<time>.tar.gz
docker start agentruntime-egress agentruntime-edge
```

### Everything, on a new server

1. Make sure that the old server is off or can't be reached. Both would use the same name and the same secrets.
2. Clone the repository. Copy the backups to `/var/backups/agentruntime` on the new server.
3. If you use them, put your own certificate files and the files for `deploy/ca` back.
4. Save this as `restore.sh` in the repository's folder and run `sudo sh restore.sh` there. It takes the newest backup of everything and shows its name, which has the date. It refuses if a backup has a time in the future: check the clock, then rename that file. People can't get in until the last command, which runs only if every backup was restored. You can run it again. If one instance's backup is damaged, move that file out of the folder and run `restore.sh` again: it takes the one before. With none left, the instance opens empty. It is for an empty server only: it replaces what is there.

```bash
set -eu
from=/var/backups/agentruntime

future=$(ls "$from" | sed -n 's/.*-\([0-9TZ.]*\)[.]tar[.]gz$/\1 &/p' | awk -v now="$(date -u +%Y%m%dT%H%M%SZ)" '$1 > now { print $2 }')
[ -z "$future" ] || { echo "NOT RESTORED, these have a time in the future:" $future; exit 1; }

# Settings, database, AI keys, Caddy's certificates
server=$(ls "$from"/_server-*.tar.gz | tail -n 1)
echo "server: ${server##*/}"
(umask 077 && tar -xzOf "$server" ./env >.env)
docker compose -f deploy/docker-compose.yml --env-file .env up --no-start --build
docker compose -f deploy/docker-compose.yml --env-file .env stop
docker run --rm -v "$from":/from:ro -v agentruntime_data:/to/data -v agentruntime_keys:/to/keys -v agentruntime_caddy-data:/to/caddy alpine \
  sh -c 'find /to -mindepth 2 -delete && tar -xzpf "/from/$1" -C /to' sh "${server##*/}"

# The AI gateway, if there is a backup of it
gateway=$(ls "$from" | grep '^_gateway-.*gz$' | tail -n 1)
echo "gateway: ${gateway:-there is no backup}"
[ -z "$gateway" ] || docker run --rm -v "$from":/from:ro -v agentruntime_gateway-data:/to/gateway alpine \
  sh -c 'find /to -mindepth 2 -delete && tar -xzpf "/from/$1" -C /to' sh "$gateway"

# The instances
volume=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' agentruntime-manager | sed -n 's/^AGENTRUNTIME_BACKUP_VOLUME=//p')
docker run --rm -v "$from":/from:ro -v "$volume":/b alpine sh -c 'cp -p /from/[!_]*.tar.gz /b/'
docker compose -f deploy/docker-compose.yml --env-file .env up -d --wait edge egress
list=$(docker exec agentruntime-edge agentruntime instance list)
failed=
for id in $(echo "$list" | awk 'NR > 1 { print $1 }'); do
  file=$(ls "$from" | grep "^$id-[0-9TZ.]*[.]tar[.]gz$" | tail -n 1)
  if [ -z "$file" ]; then echo "$id: there is no backup. Right only if nobody ever opened it"
  elif docker exec agentruntime-edge agentruntime instance restore "$id" "$file"; then echo "$id: restored from $file"
  else failed="$failed $id"; fi
done
[ -z "$failed" ] || { echo "NOT RESTORED:$failed. Nobody can get in yet"; exit 1; }

docker compose -f deploy/docker-compose.yml --env-file .env up -d --wait
```

5. Read what it says about each instance. Log in, open one, look at a file and a chat, and ask the AI something.
6. Set up cron for the backup again.

## Update

Before updating from an older version, make sure no restore is running. One that is cut off by the update is done again from the same backup, and the instance stays closed until then.

1. Note the current version with `git rev-parse HEAD`. Then `git pull`. Nothing that runs changes yet.
2. Run `sudo sh deploy/backup.sh` and go on only if the last line says `OK`.
3. Run the start command again, and `docker restart agentruntime-caddy`: Caddy doesn't notice a changed settings file. With the AI gateway, also `docker restart agentruntime-gateway`: it loads a changed price list only when it starts.
4. Stop each running instance. It uses the new version when it's opened next.

Pi Roam can't go back to an older version of its data. To undo an update, go back to the old code (`git checkout <the version you noted>`, then the start command), restore the database and keys, and restore the instance backups.

Versions until 2026-12 keep an instance's data in a volume named exactly `ar-v-<id>` and don't know the ones with `--` in the name. If you go back to one of them, also do this, or the next update finds two volumes and keeps the instance closed:

1. Right after the start command: `docker volume rm agentruntime_manager`. It holds the newer version's list of volumes to delete, which must not be used again later. If you skip step 1, the next update can delete the work done in the older version.
2. For each instance, after you restored its backup, opened it and checked its data, remove the volume of the newer version. The first command shows its name:

```bash
docker volume ls -q -f label=agentruntime.instance=<id> -f name=ar-v- | grep -e --
docker exec agentruntime-manager agentruntime volume rm <name>
```

## How big a server?

The [README](../README.md#what-computer-do-you-need) has a table by number of people. Only running instances use memory, and they stop when idle. So count the people who work **at the same time**, not all employees.

| Server memory | Instances running at once |
|---|---|
| 16 GB | about 12 |
| 32 GB | about 28 |
| 64 GB | about 60 |

This plans 2 GB for the server itself and 1 GB per instance for real work. All three rows are calculated. Big builds need more, up to the limit of 4 GB per instance.

Measured, none of it on a real server:

| What | Memory |
|---|---|
| Load test on a simulated server, 20 instances with 60 people: quiet / light test tasks | 6.4 / 10.4 GB |
| Of that, with nothing running (Docker itself and the services) | 2.0 GB |
| One personal instance on Docker Desktop (2026-12-31): open, nobody asking the agent anything | 234 and 275 MB, about 0% CPU |
| The same during a small agent task | about 370 MB |
| A stopped instance | 0 |
| `caddy` / `edge` / `egress` / `manager` | 27 / 29 / 13 / 19 MB |
| Optional AI gateway | 236 MB, 330 right after the start |

On disk, the instance image takes 1.8 GB once, and a fresh instance 11 to 17 MB of files plus 2.5 MB in `/tmp`.

`AGENTRUNTIME_MAX_RUNNING` is 20 by default. Set it to fit your server: at the limit, opening another instance stops the one that has been unused for longest. That happens only if nobody has it open and nothing runs in it. If there is none, the person is asked to try again later.

So count everyone who has a tab open, also a forgotten one, plus running agent tasks, open terminals and programs left running.

## HTTPS without the browser warning

By default Caddy signs the certificate with a certificate authority of its own, and no browser knows it. Each instance has its own address, so the warning comes back for each one.

### In a company

| Way | Take it when | On the PCs |
|---|---|---|
| A [certificate](#certificate) from a public authority for `ai.company.com` and `*.ai.company.com` | You have a public domain and can set its DNS records | Nothing |
| A certificate for the same two names from your company's own authority. Set it up [the same way](#certificate), with the intermediate certificates in `fullchain.pem` | A public certificate is not possible or not wanted | Usually nothing: company PCs trust that authority already |
| Caddy's own authority, with its root certificate on every PC | You can get neither | The root has to be distributed |

Take one of the first two. With the third, the root's key lies on the server in the Docker volume `agentruntime_caddy-data`. Whoever gets it can make certificates for **any** website, and every PC that has the root trusts them. If the volume is deleted, Caddy makes a new root, and you have to distribute that one.

For the third way, [export the root](#on-your-own-test-pc) and send it out:

- **Windows, Group Policy:** Computer Configuration → Policies → Windows Settings → Security Settings → Public Key Policies → Trusted Root Certification Authorities → Import.
- **Windows, Intune:** a **Trusted certificate** profile with the destination **Computer certificate store - Root**. It wants a `.cer` file in DER format: `certutil -decode root.crt root.cer`.
- **macOS:** a Certificates payload from your MDM. A root installed that way is trusted.
- **Linux:** browsers keep their own list. Have your configuration tool run the Linux command below for each user.
- **Firefox:** on Windows and macOS it takes over what the system trusts, unless someone turned that off. The policy `Certificates` → `ImportEnterpriseRoots` makes sure of it. On Linux use the policy `Certificates` → `Install`.

### On your own test PC

To trust nothing, click **Advanced**, then **Proceed** (Firefox: **Accept the Risk and Continue**), once for each address. The browser may ask again later.

To get rid of the warning, trust Caddy's root. On the machine that runs AgentRuntime, export it, in PowerShell or a macOS or Linux shell (Git Bash changes the path):

```bash
docker exec agentruntime-caddy cat /data/caddy/pki/authorities/local/root.crt > root.crt
```

Show its fingerprint. If you copied the file from another machine, it must be the same on both. Windows writes it without colons.

```bash
certutil -dump root.crt                                     # Windows: the line "Cert Hash(sha256)"
openssl x509 -in root.crt -noout -fingerprint -sha256       # macOS and Linux
```

Then trust it for your user, and close the browser completely.

**Windows** (PowerShell). Windows asks you to confirm.

```powershell
certutil -user -addstore Root root.crt
```

**macOS.** It asks for your password.

```bash
security add-trusted-cert -r trustRoot -k ~/Library/Keychains/login.keychain-db root.crt
```

**Linux**, Chrome and Chromium. `certutil` is in `libnss3-tools` (Debian, Ubuntu) or `nss-tools` (Fedora).

```bash
db=~/.pki/nssdb; [ -d $db ] || db=~/.local/share/pki/nssdb
certutil -d sql:$db -A -t "C,," -n agentruntime -i root.crt
```

In Firefox on Linux, or a browser installed as a snap or Flatpak, import `root.crt` in the browser's certificate settings, under **Authorities**.

Remove it when you are done testing. Until then, whoever controls that server can make certificates your PC trusts.

| System | Remove it with |
|---|---|
| Windows | `certutil -user -delstore Root <hash>`, with the `Cert Hash(sha1)` that `certutil -dump root.crt` shows |
| macOS | `security remove-trusted-cert root.crt` |
| Linux | `certutil -d sql:$db -D -n agentruntime`, with `db` as above |

## A real server

- Point `ai.company.com` and `*.ai.company.com` at the server and set `AGENTRUNTIME_DOMAIN=ai.company.com`.
- Use a domain where nothing else runs below `ai.company.com`. Pages inside an instance can set cookies for the names next to them.
- Set `AGENTRUNTIME_SUBNET_POOL` if your company network uses `10.200.0.0/16`.
- Anyone who can use Docker on the server controls everything. Limit who can log in there.
- The portal answers only requests that come through Caddy. Another proxy goes in front of Caddy, not in its place.
- Before you put data on the server, run the commands under [Tests](#tests) there: the network separation has not been tested on a real Linux server.

### Firewall

**Docker's published ports bypass `ufw` and `firewalld`.** A rule there does not close port 80 or 443. AgentRuntime publishes those two, and the gateway's page on `127.0.0.1` only.

To limit who can reach them, use the firewall of your network, or Docker's own chain. This lets only `10.0.0.0/8` in through the interface `eth0`:

```bash
for port in 80 443; do
  sudo iptables -I DOCKER-USER -i eth0 -p tcp -m conntrack --ctdir ORIGINAL --ctorigdstport $port ! -s 10.0.0.0/8 -j DROP
done
```

Put your own network and interface there. The rules are gone after a reboot unless you save them, for example with `iptables-persistent`. IPv6 is a separate path: if the server has a public IPv6 address, test from outside.

### Certificate

This is the certificate browsers see. One certificate must cover both `ai.company.com` and `*.ai.company.com` (with your domain). The `*` stands for one instance's name, so `*.company.com` does not cover `it.ai.company.com`.

#### Files from your IT or a certificate provider

You need two files. Work on the server, in a folder only you can read.

| File | What it is |
|---|---|
| `fullchain.pem` | The server's certificate first, then the intermediate certificates that lead to the authority's root. Public: no secret. |
| `key.pem` | The certificate's private key, without a password. Secret. |

The company's **root** certificate is a different thing. It does not go here: if AgentRuntime itself has to trust it, it goes into `deploy/ca`, see [Company certificate authority](#company-certificate-authority).

**1. Make the two files.** PEM is text that starts with `-----BEGIN`. A `.crt` or `.cer` can be that text or binary: open it and see. Run `umask 077` first, then what fits:

| You have | Run |
|---|---|
| A binary certificate (`.cer`, `.crt`, `.der`) | `openssl x509 -inform der -in server.cer -out server.pem` |
| The chain in several PEM files, or one server `.crt` or `.cer` as text | `openssl crl2pkcs7 -nocrl -certfile server.pem -certfile intermediate.pem \| openssl pkcs7 -print_certs -out fullchain.pem`, with one `-certfile` for each file, the server's first |
| `.p7b`: certificates only | `openssl pkcs7 -print_certs -in chain.p7b -out fullchain.pem`. If it says `no start line`, add `-inform der`. Check that the server's comes first. |
| `.pfx` or `.p12`: certificates and key, with a password | For the key: `openssl pkcs12 -in company.pfx -nocerts -nodes -out key.pem` |
| | For the server's certificate: `openssl pkcs12 -in company.pfx -clcerts -nokeys -out fullchain.pem` |
| | Then add the rest of the chain: `openssl pkcs12 -in company.pfx -cacerts -nokeys >> fullchain.pem` |
| A key with a password (`BEGIN ENCRYPTED PRIVATE KEY`) | `openssl pkey -in encrypted.key -out key.pem` |

An old `.pfx` fails with `unsupported ... RC2-40-CBC`: add `-legacy`.

**2. Check them.** The first two lines must print the same value, or the key belongs to another certificate. The third shows the names, which must include both, and when it ends. The last must say `OK`: it checks the chain and that an instance's name is covered.

```bash
openssl x509 -in fullchain.pem -noout -pubkey | openssl sha256
openssl pkey -in key.pem -pubout | openssl sha256
openssl x509 -in fullchain.pem -noout -ext subjectAltName -enddate
openssl verify -CAfile company-root.pem -untrusted fullchain.pem -verify_hostname test.ai.company.com fullchain.pem
```

With a certificate from a public authority, leave out `-CAfile company-root.pem`.

**3. Put them in place.** The key must belong to root, or Caddy can't read it. Copy real files, not links: the container can't see where a link such as those in `/etc/letsencrypt/live` points.

```bash
sudo mkdir -p /etc/ssl/agentruntime
sudo cp fullchain.pem key.pem /etc/ssl/agentruntime/
sudo chown root:root /etc/ssl/agentruntime/*.pem
sudo chmod 644 /etc/ssl/agentruntime/fullchain.pem
sudo chmod 600 /etc/ssl/agentruntime/key.pem
```

Then delete your other copies of the key, also the `.pfx`, or store them as carefully as passwords.

**4. Name them in `.env`** and run the [start command](#1-start):

```bash
AGENTRUNTIME_CERTS=/etc/ssl/agentruntime
AGENTRUNTIME_TLS="/certs/fullchain.pem /certs/key.pem"
```

`/certs` is that folder as Caddy sees it: leave it as it is.

**5. After every replacement** of the files, reload Caddy, which does not notice changed files:

```bash
docker exec agentruntime-caddy caddy reload --config /etc/caddy/Caddyfile --force
```

#### Usual mistakes

If a file can't be loaded, `reload` fails and the old certificate stays in use. At the next start Caddy stops instead, and **the whole site is down**. `docker logs agentruntime-caddy` then shows why.

| Mistake | What you see |
|---|---|
| Key of another certificate, or the server's certificate not first | `private key does not match public key` |
| Key with a password | `encrypted private keys are not supported` |
| Binary file | `failed to find any PEM data` |
| Key not root's | `permission denied` |
| Wrong file name or folder, or a link | `no such file or directory` |
| Intermediate missing | Caddy runs. Browsers or tools say `unable to get local issuer certificate` or `NET::ERR_CERT_AUTHORITY_INVALID`. |
| `*.ai.company.com` missing | The portal works, instances show `NET::ERR_CERT_COMMON_NAME_INVALID`. Caddy also tries to get a certificate for them by itself. |
| Expired | Caddy runs. `NET::ERR_CERT_DATE_INVALID` |

#### Let's Encrypt

A wildcard certificate from Let's Encrypt needs the DNS challenge. Use the certbot plugin of your DNS provider, so it can renew by itself:

```bash
sudo certbot certonly --dns-<provider> -d ai.company.com -d '*.ai.company.com'
```

(`--manual --preferred-challenges dns` also works, but does not renew by itself.) Save this as `/etc/letsencrypt/renewal-hooks/deploy/agentruntime` and make it executable. certbot runs it after each renewal:

```sh
#!/bin/sh
set -eu
mkdir -p /etc/ssl/agentruntime
cp -L /etc/letsencrypt/live/ai.company.com/fullchain.pem /etc/ssl/agentruntime/fullchain.pem
cp -L /etc/letsencrypt/live/ai.company.com/privkey.pem /etc/ssl/agentruntime/key.pem
chmod 600 /etc/ssl/agentruntime/key.pem
docker exec agentruntime-caddy caddy reload --config /etc/caddy/Caddyfile --force || true
```

Run it once by hand for the first certificate, then start AgentRuntime.

### Company network

Two different things are often both called "the proxy". Set only what your network has.

**On the way in:** people reach this server through a company firewall, load balancer or reverse proxy. That one must

- send `ai.company.com` and `*.ai.company.com` to this server's HTTPS port, and keep the name people typed (the `Host` header),
- speak HTTPS to this server too, and trust its [certificate](#certificate),
- let WebSockets through, not hold answers back (buffering), and not cut quiet connections after less than a few minutes,
- pass on the caller's address in `X-Forwarded-For`. Name the proxy's own addresses, or everyone counts as one person when logins are limited:

```bash
AGENTRUNTIME_TRUSTED_PROXIES="10.1.2.3 10.1.2.4"
```

If people use port 443 but the proxy reaches this server on another one, leave `AGENTRUNTIME_HTTPS_PORT` alone and set `AGENTRUNTIME_HTTPS_LISTEN=8443`. A firewall that only passes connections on needs none of this. A login page of the proxy's own in front of AgentRuntime is not tested.

**On the way out:** this server has no direct internet access, only through a proxy.

```bash
AGENTRUNTIME_PROXY=http://proxy.company.com:8080       # or http://user:password@...; write special characters as %40
AGENTRUNTIME_NO_PROXY=.company.com,10.0.0.0/8          # your own domains and networks
```

- It is used for company login, AI providers, everything instances do on the internet, and the downloads while building images. Instances never see the proxy's password.
- **List your own domains in `AGENTRUNTIME_NO_PROXY`.** `egress` keeps instances away from the company network. If this server can't look a name up, it leaves that name to the proxy, and most proxies can reach internal systems. Names on the list stay blocked for instances. So do endings like `.local`, `.internal`, `.lan` and `.corp`, always. Better still, have the proxy refuse internal targets for this server.
- The proxy must allow `CONNECT` to port 443. If only certain sites are allowed, start with the AI provider and the company login. Building the images also downloads from Debian, npm, Go and `codeload.github.com`. Agents also want GitHub, npm, PyPI and the like.
- Passwords work as "Basic". For a proxy that wants a Windows login (NTLM, Kerberos), have this server let through by its address, or run a small relay such as `cntlm`.
- **AI gateway:** at each provider, set the proxy type to **Environment** (Edit Provider Config → Proxy). It accepts a provider address of your own only if this server can look the name up; if not, add it under `extra_hosts` in a Compose file of your own. Its price list comes through this proxy too, but has [the same condition](#prices-without-access-to-getbifrostai).
- **Docker itself** downloads base images and needs its own setting, in `/etc/docker/daemon.json`, then `sudo systemctl restart docker`:

```json
{ "proxies": { "http-proxy": "http://proxy.company.com:8080", "https-proxy": "http://proxy.company.com:8080", "no-proxy": "localhost,127.0.0.1,.company.com" } }
```

If the proxy re-signs HTTPS, also set up the [company certificate authority](#company-certificate-authority).

### Images from a registry

By default the images are built on the server and stay there. With a registry such as Harbor, one machine builds them and servers only download them. The server then needs no internet access for building.

In `.env` on both machines, after `docker login harbor.company.com`:

```bash
AGENTRUNTIME_REGISTRY=harbor.company.com/agentruntime/     # ends with a slash
AGENTRUNTIME_VERSION=2026-12-29                            # a new one for every build
```

On the machine that builds, with your certificate already in `deploy/ca`:

```bash
docker compose -f deploy/docker-compose.yml --env-file .env build
docker compose -f deploy/docker-compose.yml --env-file .env push edge instance
```

On the server, instead of the start command:

```bash
docker compose -f deploy/docker-compose.yml --env-file .env pull
docker compose -f deploy/docker-compose.yml --env-file .env up -d --no-build --wait
```

- The server still needs this repository, at the same version, for the Compose file and settings.
- **Run `pull` first, every time.** The manager starts instances only from images that are already on the server.
- **With the AI gateway, copy the files of `deploy/ca` to the server too.** The gateway's image is not ours, so it reads them from there. Then `docker restart agentruntime-gateway`.
- Caddy and the AI gateway still come from Docker Hub. To take them from your registry too, copy them there and set `AGENTRUNTIME_CADDY_IMAGE` and `AGENTRUNTIME_GATEWAY_IMAGE`. The pinned versions are in `deploy/docker-compose.yml`.
- The images hold your company's certificates but no secrets. Keep the project in the registry private anyway.

### Company certificate authority

Many companies sign internal certificates themselves, or open and re-sign all HTTPS traffic in their firewall. Whatever doesn't know that authority then fails with `certificate signed by unknown authority`. Trusting it on the server is not enough: containers have their own lists.

This is not about the certificate browsers see, which is under [Certificate](#certificate). No key and no server certificate belongs here.

Put the root certificate, and intermediate ones if you have them, into `deploy/ca` in PEM format, then run the start command again:

```bash
cp company-root.pem deploy/ca/
chmod 644 deploy/ca/company-root.pem
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
docker restart agentruntime-gateway      # only if you use the AI gateway
```

| Part | What it is for |
|---|---|
| `edge` | Company login |
| `egress` | The connection to the AI provider |
| AI gateway | The AI providers and your own AI server |
| Instances | curl, Git, Node, npm, Python, pip, Go. Each instance has it after its next stop and start. |
| Building the images | The npm, Go and GitHub downloads. Debian's own packages come over plain HTTP and are checked by signature. |

- It is added to the public authorities, not instead of them. Git ignores the files in the folder.
- A Windows export is often binary, not PEM. The build then stops with `not a certificate in PEM format` and the command to convert it. It also stops with `holds a private key` if a key is in the folder.
- To replace or remove one, change the folder and run the same commands.
- **Two places are outside AgentRuntime.** Docker itself downloads the base images, so if the firewall re-signs that traffic, the server must trust the authority too. On Ubuntu and Debian: copy the file to `/usr/local/share/ca-certificates/` with the ending `.crt`, run `sudo update-ca-certificates`, then `sudo systemctl restart docker`, which stops everyone's instances. And people's browsers must trust the authority of your certificate: see [HTTPS without the browser warning](#https-without-the-browser-warning).
- Programs with a fixed list of their own, such as Java or a browser inside an instance, need their own setting.

### Disk

Each instance may hold 20 GB of data (its home, `/home/pi`) and 20 GB of temporary files (`/tmp`), set with `AGENTRUNTIME_INSTANCE_DISK_GB`; `0` means no limit. The limit is also one for the number of files, one for every 8 KB: 2.6 million for 20 GB. Folders full of `node_modules` take about 10 KB per file, so normal work reaches the size first. A member can write nowhere else on the disk. What the limit guarantees depends on the filesystem Docker's data is on:

| | XFS mounted with `pquota`: the server enforces it | Anything else, Docker Desktop too: AgentRuntime watches it |
|---|---|---|
| Writing past the limit | Fails with "No space left on device" | Works |
| Making too many files | Works: Docker sets no limit for that | Works |
| The disk runs low: less than 10% (at most 10 GB) is free, or less than 10% (at most 1.3 million) of the files it has room for | As on the right. But an instance can only be over its limit by its number of files. | Running instances over their limit are stopped, the one furthest over it first, one at a time, until there is room. They don't start while it stays low. Nothing is deleted. |
| What can still happen | All instances together fill a disk that is too small for them. One instance uses up the files the disk has room for before it is noticed. | One instance fills the disk before it is noticed: AgentRuntime looks a minute after its last look, and counting the files takes time. |

**What the count misses.** Folders that are moved or deleted during a count make it fail, and so do very many folders in each other. The admin overview and `docker logs agentruntime-edge` name such an instance while the disk is low, and also one whose turn did not come because the others took long; that one comes earlier the next time, and nothing else happens to it. After three failed counts, AgentRuntime holds the instance's programs while it counts, usually for seconds, at most for 2 minutes. An instance under its limit then goes on. One that is over it, or can't be counted even then, is stopped. The count can still miss a folder that is moved at just the right moment; the next one a minute later probably sees it. A deleted file that a program still has open takes up space, but only XFS's own limit counts it. The space is free again when the program ends, at the latest when the instance is stopped. If the disk is low and no instance is over its limit, `sudo lsof +L1` shows such files.

**Leaving the count.** XFS counts by a mark on each file, which the file's owner could change. Instances therefore run with Docker's default seccomp profile without the commands for that. An instance that ran during the update to this version gets it at its next start.

In both cases, below 5% (at most 5 GB, or 655,000 files) free no instance starts, and backups and restores are refused. Running ones go on. So the disk must still be big enough, and watched. The limits don't cover backups and images.

**Which one you have:** once an instance was opened, `docker logs agentruntime-manager` says either `the server enforces the disk limit` or `can't limit volumes`. **Admin → Instances** shows it for each instance, with what it uses.

**A server that enforces it.** Docker's data has to be on XFS mounted with `pquota`; an empty disk of its own is the easiest way. This **erases** `/dev/sdb`:

```bash
sudo apt-get install -y xfsprogs
sudo systemctl stop docker docker.socket
sudo mkfs.xfs /dev/sdb
sudo mv /var/lib/docker /var/lib/docker.old
sudo mkdir /var/lib/docker
echo "UUID=$(sudo blkid -s UUID -o value /dev/sdb) /var/lib/docker xfs defaults,pquota 0 0" | sudo tee -a /etc/fstab
sudo mount /var/lib/docker
sudo cp -a /var/lib/docker.old/. /var/lib/docker/
sudo systemctl start docker
```

Remove `/var/lib/docker.old` once everything runs. Keep `pquota` from then on: without it, Docker can't use the volumes that were made with a limit.

**A full instance** still opens, so that its members can delete files. For that it holds back up to 64 MB of its home in `.agentruntime-spare`: Pi Roam can't start without room. A full `/tmp` is emptied at the next start, and `/tmp` is new whenever the container is (after an update or a changed setting).

**The limit is fixed when a volume is made.** A new value reaches `/tmp` with the next new container, and an instance's data with a backup and a restore. So an instance from before there were limits has no enforced one until then. To give it one, or a larger or smaller one:

1. Check its size on the admin page. It has to fit the new limit; if it doesn't, the restore says so and changes nothing.
2. Keep people out until the end. **What someone does in the instance after the backup is lost**, and AgentRuntime can't close a single instance: opening it starts it. Tell its members, or close AgentRuntime to everyone with `docker stop agentruntime-caddy`. Programs in the other instances go on.
3. `ar instance keep-running <id> off`, `ar instance stop <id>`, and only then `ar instance backup <id>`: one that is running starts again after its backup. Go on only if the backup worked.
4. `ar instance restore <id> <file>`. Then `docker start agentruntime-caddy`, and turn keep running on again if it was.

**The volumes of an instance.** Its data is in one whose name begins with `ar-v-<id>`, and each restore makes a new one. This shows the names, `ar-t-` is `/tmp`:

```bash
docker volume ls -f label=agentruntime.instance=<id>
```

While AgentRuntime removes an old one, it is still shown. Don't use `docker volume prune -a`: it deletes the data of every instance that has no container at the moment, for example after a restore.

**An instance that is not started because it is over its limit:** make room on the server (below), or raise the limit. If it is its `/tmp`, remove the container, `docker rm ar-i-<id>`, and then that volume, as below. The next start gives it an empty one. To delete some of its data yourself: `docker run --rm -it -v <volume>:/data alpine sh`.

**Removing a volume.** Use `docker exec agentruntime-manager agentruntime volume rm <volume>`, not `docker volume rm`. **It deletes the data for good.** It refuses a volume that a container still uses; `docker rm ar-i-<id>` removes a stopped instance's container. The volume is emptied before Docker removes it: a member can nest so many folders that Docker would be busy with them for minutes or longer, and no instance could start meanwhile. That goes on in the background, also after the manager was restarted, and its log says if it fails. The instance can be opened at once and is empty then, or restored from a backup.

**Room on the server:**

- Put `/var/lib/docker` on a disk of its own, not on the system disk. Backups there grow too.
- On Docker Desktop, the free space is that of Docker's virtual disk, so the Windows disk can fill first.

```bash
df -h /var/lib/docker
df -i /var/lib/docker      # how many files it has room for
docker system df -v        # size of each volume; limited ones are left out, see the admin page
```

To free space: delete old backups, remove the volumes of deleted instances for good ([how](#disk)), and remove old images after updates (`docker image prune`).

Logs can't fill the disk: each service keeps at most 100 MB and each instance 30 MB, then the oldest lines go.

### What to watch

| How often | Look at |
|---|---|
| Daily, or with your monitoring | `docker compose ... ps`: all services healthy. `df -h /var/lib/docker`. The last line of the backup log. |
| Weekly | Admin overview and audit log. Instances that are busy for days. |
| Before they expire | The certificate, and the client secret of company login |

```bash
curl -fsS https://ai.company.com/healthz                     # through Caddy to edge
echo | openssl s_client -connect ai.company.com:443 -servername ai.company.com 2>/dev/null | openssl x509 -noout -enddate
```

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
| "Your connection is not private", `NET::ERR_CERT_AUTHORITY_INVALID` | The browser doesn't know who signed the certificate. With Caddy's own authority that is expected. With yours, the PC doesn't trust it, or `fullchain.pem` lacks the intermediate certificates. See [HTTPS without the browser warning](#https-without-the-browser-warning). |
| `the company proxy answered 407` or `403` in the egress log | 407: wrong or missing password in `AGENTRUNTIME_PROXY`. 403: the proxy doesn't allow that site. |
| `certificate signed by unknown authority`, `self-signed certificate in certificate chain` or `unable to get local issuer certificate` | Your company's authority is missing, see [Company certificate authority](#company-certificate-authority) |
| "The instance is not available right now" | See the manager's log. Often the instance image wasn't built. |
| "Too many instances are running" | Raise `AGENTRUNTIME_MAX_RUNNING` or stop one |
| "The server's disk is almost full" | See [Disk](#disk) |
| "The server has no free network" | Every instance, also a stopped one, keeps a network from `AGENTRUNTIME_SUBNET_POOL`. Delete instances nobody needs, or set a larger pool. |
| "This instance was being restored from a backup" | A restore or a removal was interrupted, and AgentRuntime can't tell which volume has the whole data. Either someone went back to an older version and then updated again ([Update](#update)): the volume `ar-v-<id>` has the work done in the older version, the one with `--` in its name the work from before. Or the list of volumes to remove was lost with the volume `agentruntime_manager`, or an update cut off a restore and it could not be done again. Nothing was deleted. The manager's log names the volumes. **Look into each one first:** `docker run --rm -it -v <volume>:/data:ro alpine sh`. If you are sure which one is whole, remove the other ([how](#disk)); what you remove is gone for good. If none is, copy what you need and run `ar instance restore <id> <file>`. It replaces them all, and everything since that backup is lost. |
| "Too many logins from your network" | Many logins at once from one address. Where Caddy sees one address for everyone (Docker Desktop), this counts all of them. |
| A tool inside can't reach the internet | It ignores the proxy settings, or isn't using port 80 or 443. Git works over HTTPS, not SSH. |
| Models are listed but answers fail | The OpenCode key is wrong, out of credit, or was changed to another provider: see the egress log |

## Tests

```bash
go test ./...                                               # quick
go test -tags integration ./internal/manager/               # needs Docker
go test -tags e2e -count=1 -timeout 40m -v ./test/e2e       # whole system, about 9 minutes
```

They need Go (Ubuntu 24.04's `golang-go` fetches the right version itself). The last two refuse to run while AgentRuntime is running on the same machine, so run them one after the other. **Never run them on a server that already holds data.** GitHub Actions runs them on every pull request, and `test/linux/run.sh` every night (`.github/workflows`).

## Remove everything

This deletes all data. `docker volume ls` and `docker network ls` show the names, which start with `ar-`. With the AI gateway, keep `COMPOSE_PROFILES=gateway` in `.env`, so it is removed too.

```bash
docker compose -f deploy/docker-compose.yml --env-file .env down -v
docker rm -f ar-i-it ar-i-alice
docker network rm ar-n-it ar-n-alice
docker volume rm agentruntime-backups
docker volume ls -q -f label=agentruntime.instance | xargs -r docker volume rm    # the instances' data and temporary files
```

Remove the container and network of every other instance the same way. With your own certificate, an empty `agentruntime_caddy-certs` is left over; remove it the same way.
