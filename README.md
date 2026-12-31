# AgentRuntime

AgentRuntime runs unmodified [Pi Roam](https://github.com/earendil-works/pi/tree/main/apps/roam), a workspace where people and AI agents work together, for a company on one Linux server. Each person or team gets their own container behind a common login. It is for IT teams that want to offer AI agents without handing out the company's AI key.

## What you can do

- Give each person or team its own workspace.
- Log people in with company or local accounts.
- Share an AI key that never enters a container, with budgets per team through an optional gateway.
- Manage people and instances on an admin page.
- Back up and restore instances.

## How it works

An **instance** is one Pi Roam container with its own saved files and its own network.

## What computer do you need?

One personal instance each, everyone at work at the same time, normal use; big builds need more, up to 4 GB per instance.

| People | Memory: open, nobody asks anything | Memory: all working | Server we suggest | Disk |
|---|---|---|---|---|
| 1 | 2.3 GB | 3 GB | 4 GB | 40 GB |
| 5 | 3.5 GB | 7 GB | 8 GB | 80 GB |
| 15 | 6.5 GB | 17 GB | 32 GB | 160 GB |
| 50 | 17 GB | 52 GB | 64 GB | 320 GB |

**The table is calculated, not measured.** Memory is 2 GB for the server itself, plus 0.3 GB per open instance or 1 GB per working one; the optional AI gateway adds about 0.3 GB. Disk is 20 GB plus 5 GB of files per person, an allowance of ours; backups come on top. Nothing above 20 instances was ever measured, nothing on a real server, and CPU needs are not sized. [What was measured](docs/setup.md#how-big-a-server)

For 50 people at once, raise `AGENTRUNTIME_MAX_RUNNING` from 20 to 50. If not all work at once, fewer places and a smaller server are enough.

**When nobody works:** an instance stops after 15 minutes without an open browser tab and without a running task, unless it is set to keep running. Its files are kept, but `/tmp` is emptied after an update. A stopped instance costs no memory.

## How it works

```mermaid
flowchart LR
    U["People<br/>browser"] --> C["Caddy<br/>HTTPS"] --> E["edge<br/>login"]
    E --> A["Alice's instance"]
    E --> T["IT team's instance"]
```

`edge` checks on every request that you are a member. The check is outside the container, so nothing inside can let someone else in.

```mermaid
flowchart LR
    U["People<br/>browser"] --> C["Caddy<br/>HTTPS"] --> E["edge<br/>login"]
    E --> A["Alice's instance"]
    E --> T["IT team's instance"]
    E -->|"start, stop"| M["manager<br/>controls Docker"]
    M -.-> A
    M -.-> T
```

Instances start when opened and stop when idle. Control of Docker is as powerful as root, so only `manager` has it, out of reach of the internet.

```mermaid
flowchart LR
    U["People<br/>browser"] --> C["Caddy<br/>HTTPS"] --> E["edge<br/>login"]
    E --> A["Alice's instance"]
    E --> T["IT team's instance"]
    E -->|"start, stop"| M["manager<br/>controls Docker"]
    M -.-> A
    M -.-> T
    A --> G["egress<br/>adds the AI key"]
    T --> G
    G --> L["AI models"]
    G --> I["Internet"]
```

`egress` is an instance's only way out. It blocks the server, the company network and cloud metadata addresses, and it puts the real AI key on AI requests.

People in a shared instance share its files, plugins and agents, so they must trust each other.

## Quick start

To try it on your own computer you need Git, Docker Engine 28+ with Compose (or Docker Desktop), 5 GB of disk, free ports 80 and 443, and either a Linux or macOS shell with `openssl`, or Windows PowerShell.

```bash
git clone https://github.com/faetschi/AgentRuntime.git
cd AgentRuntime
cp .env.example .env
```

Put a random secret into `.env`. On Linux and macOS:

```bash
chmod 600 .env
sed -i.bak "s/^AGENTRUNTIME_SECRET=$/AGENTRUNTIME_SECRET=$(openssl rand -hex 32)/" .env && rm .env.bak
```

On Windows, in PowerShell:

```powershell
$bytes = [byte[]]::new(32); [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
$secret = [BitConverter]::ToString($bytes) -replace '-'
[IO.File]::WriteAllText("$PWD\.env", ([IO.File]::ReadAllText("$PWD\.env") -replace '(?m)^AGENTRUNTIME_SECRET=$', "AGENTRUNTIME_SECRET=$secret"))
```

Set `OPENCODE_API_KEY` in `.env` to share one OpenCode key. Without it, each person adds a key in Pi Roam under **Models → Add provider**, stored in their instance. [Other ways to connect the AI](docs/setup.md#3-connect-the-ai).

If port 443 or 80 is taken, as happens on Windows, [set `AGENTRUNTIME_HTTPS_PORT` or `AGENTRUNTIME_HTTP_PORT`](docs/setup.md#1-start) in `.env`. Another HTTPS port is part of the address, as in `https://agentruntime.localhost:8443`.

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
```

The first build takes several minutes. Create a user (password: 12 characters or more):

```bash
docker exec -it agentruntime-edge agentruntime user add alice
```

Create the user's instance:

```bash
docker exec agentruntime-edge agentruntime instance create alice
docker exec agentruntime-edge agentruntime member add alice alice --admin
```

Open <https://agentruntime.localhost>, log in as `alice` and open the instance. The browser warns that the connection is not private. That is expected: [how to remove the warning](docs/setup.md#https-without-the-browser-warning).

## What computer do you need?

One instance per person, with everyone at work at the same time:

| People | Memory: open, nobody asks anything | Memory: all working | Server we suggest | Disk |
|---|---|---|---|---|
| 1 | 2.3 GB | 3 GB | 4 GB | 40 GB |
| 5 | 3.5 GB | 7 GB | 8 GB | 80 GB |
| 15 | 6.5 GB | 17 GB | 32 GB | 160 GB |
| 50 | 17 GB | 52 GB | 64 GB | 320 GB |

Calculated, not measured: 2 GB for the server, 0.3 GB per open or 1 GB per working instance, and 20 GB of disk plus 5 GB per person. Add 0.3 GB for the AI gateway and disk for backups. Big builds need up to 4 GB per instance. CPU is not sized. For 50 at once, set `AGENTRUNTIME_MAX_RUNNING=50`. [What was measured](docs/setup.md#how-big-a-server).

## Where it stands

An early version, tested on Docker Desktop and simulated Linux servers, with real Anthropic tasks.

Not proven yet:

- No real server, no large group of real users (load test: 20 instances, 60 simulated people).
- Company login is tested with Keycloak only, OpenCode never with a paid key.
- Pi Roam is very new and calls itself experimental.

Not there yet:

- Walls between people who share an instance.
- A list of allowed websites: anyone with a shell can send data out.
- Isolation against hostile users: containers share the server's kernel.
- More than one server.

## Guides

- [Setup](docs/setup.md): install, real server, company login, backups, troubleshooting
- [Architecture](architecture.md): the parts and how a task flows
- [Contracts](docs/contracts.md): settings and APIs, for developers
- [Plan](PLAN.md): the reasons and what comes next

## Licence

AgentRuntime's own code and configuration are [MIT](LICENSE). The programs it runs keep their own licences: see [third_party/](third_party/README.md).
