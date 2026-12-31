# AgentRuntime

AgentRuntime runs [Pi Roam](https://github.com/earendil-works/pi/tree/main/apps/roam), a workspace where people and AI agents work together, for a company on one Linux server. Each person or team gets their own container behind a common login. It is for IT teams that want to give colleagues AI agents without giving them the company's AI key.

## What you can do

- Give each person a workspace of their own, and a team a shared one.
- Let people log in with their company account or a local one.
- Let agents use a company AI key that never enters their container.
- Set monthly budgets and see costs per team, with the optional AI gateway.
- Manage people and instances on an admin page.
- Back up and restore each instance.

## How it works

An **instance** is one Pi Roam container with its own saved files and its own network.

```mermaid
flowchart LR
    U["People<br/>browser"] --> C["Caddy<br/>HTTPS"] --> E["edge<br/>login"]
    E --> A["Alice's instance"]
    E --> T["IT team's instance"]
```

`edge` checks on every request that you are a member of the instance. The check is outside the container, so nothing done inside can let someone else in.

```mermaid
flowchart LR
    U["People<br/>browser"] --> C["Caddy<br/>HTTPS"] --> E["edge<br/>login"]
    E --> A["Alice's instance"]
    E --> T["IT team's instance"]
    E -->|"start, stop"| M["manager<br/>controls Docker"]
    M -.-> A
    M -.-> T
```

An instance starts when a member opens it and stops when idle. Controlling Docker is as powerful as root on the server, so only `manager` does it, and the internet can't reach `manager`.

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

People who share an instance share its files, plugins and agents, so they have to trust each other.

## Quick start

This tries AgentRuntime on your own computer. You need Git, `openssl`, Docker (Engine 28 or newer with Compose, or Docker Desktop), about 5 GB of disk and free ports 80 and 443. The commands are for a Linux or macOS shell.

```bash
git clone https://github.com/faetschi/AgentRuntime.git
cd AgentRuntime
cp .env.example .env
chmod 600 .env
echo "AGENTRUNTIME_SECRET=$(openssl rand -hex 32)" >> .env
```

If you have an OpenCode key for everyone, set `OPENCODE_API_KEY` in `.env`. Otherwise each person adds a provider in Pi Roam under **Models → Add provider**. For an Anthropic key, see [Connect the AI](docs/setup.md#3-connect-the-ai).

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
```

The first build takes several minutes. Then create a user. It asks twice for a password of at least 12 characters.

```bash
docker exec -it agentruntime-edge agentruntime user add alice
```

Create an instance for that user:

```bash
docker exec agentruntime-edge agentruntime instance create alice
docker exec agentruntime-edge agentruntime member add alice alice --admin
```

Open <https://agentruntime.localhost>, log in as `alice` and open the instance. The browser warns that the connection is not private, which is expected on a test computer: [how to get rid of the warning](docs/setup.md#https-without-the-browser-warning).

## What computer do you need?

One instance per person, with everyone at work at the same time:

| People | Memory: open, nobody asks anything | Memory: all working | Server we suggest | Disk |
|---|---|---|---|---|
| 1 | 2.3 GB | 3 GB | 4 GB | 40 GB |
| 5 | 3.5 GB | 7 GB | 8 GB | 80 GB |
| 15 | 6.5 GB | 17 GB | 32 GB | 160 GB |
| 50 | 17 GB | 52 GB | 64 GB | 320 GB |

The table is calculated, not measured: 2 GB for the server itself, plus 0.3 GB per open instance or 1 GB per working one, and 20 GB of disk plus 5 GB per person. Add about 0.3 GB for the AI gateway, and disk for backups. Big builds need up to 4 GB per instance. CPU needs are not sized. For 50 instances at once, raise `AGENTRUNTIME_MAX_RUNNING` from 20 to 50. See [what was measured](docs/setup.md#how-big-a-server).

## Where it stands

This is an early version, tested on Docker Desktop and on simulated Linux servers, with real tasks on an Anthropic model.

Not proven yet:

- It has never run on a real server or with many real users. The largest load test had 20 instances and 60 simulated people.
- Company login is tested with Keycloak only.
- It is not tested with a paid OpenCode key.
- Pi Roam is very new and calls itself experimental.

Not there yet:

- Protection between people who share an instance. Don't share one between people who don't trust each other.
- A list of allowed websites. Someone with a shell in an instance can send data to the internet.
- Strong isolation against hostile users. Containers share the server's kernel.
- More than one server.

## Guides

- [Setup guide](docs/setup.md): install, a real server, company login, backups, troubleshooting
- [Architecture](architecture.md): the parts and what happens when you send a task
- [Contracts](docs/contracts.md): settings and APIs between the parts, for developers
- [Plan](PLAN.md): why it is built this way and what comes next

## Licence

AgentRuntime's own code and configuration are [MIT](LICENSE). The programs it runs keep their own licences: see [third_party/](third_party/README.md).
