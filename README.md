# AgentRuntime

AgentRuntime runs unmodified [Pi Roam](https://github.com/earendil-works/pi/tree/main/apps/roam), a workspace where people and AI agents work together, for a company on one Linux server. Each person or team gets their own container behind a common login. It is for IT teams that want to give colleagues AI agents without giving them the company's AI key.

## What you can do

- Give each person a workspace of their own, and a team a shared one.
- Log people in with their company account or a local one.
- Share a company AI key that never enters a container, with budgets per team through an optional gateway.
- Manage people and instances on an admin page, and back instances up.

## How it works

An **instance** is one Pi Roam container with its own saved files and its own network.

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

People who share an instance share its files, plugins and agents, so they have to trust each other.

## Quick start

This tries AgentRuntime on your own computer. You need Git, `openssl`, Docker (Engine 28 or newer with Compose, or Docker Desktop), about 5 GB of disk and free ports 80 and 443. The commands are for a Linux or macOS shell.

```bash
git clone https://github.com/faetschi/AgentRuntime.git
cd AgentRuntime
cp .env.example .env
chmod 600 .env
sed -i.bak "s/^AGENTRUNTIME_SECRET=$/AGENTRUNTIME_SECRET=$(openssl rand -hex 32)/" .env && rm .env.bak
```

For one OpenCode key for everyone, set `OPENCODE_API_KEY` in `.env`. Without it, each person adds their own provider in Pi Roam under **Models → Add provider**, and that key is stored in their instance. For an Anthropic key, see [Connect the AI](docs/setup.md#3-connect-the-ai).

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
```

The first build takes several minutes. Then create a user with a password of at least 12 characters:

```bash
docker exec -it agentruntime-edge agentruntime user add alice
```

Create an instance for that user:

```bash
docker exec agentruntime-edge agentruntime instance create alice
docker exec agentruntime-edge agentruntime member add alice alice --admin
```

Open <https://agentruntime.localhost>, log in as `alice` and open the instance. The browser warns that the connection is not private, which is expected at first: [how to get rid of the warning](docs/setup.md#https-without-the-browser-warning).

## What computer do you need?

One instance per person, with everyone at work at the same time:

| People | Memory: open, nobody asks anything | Memory: all working | Server we suggest | Disk |
|---|---|---|---|---|
| 1 | 2.3 GB | 3 GB | 4 GB | 40 GB |
| 5 | 3.5 GB | 7 GB | 8 GB | 80 GB |
| 15 | 6.5 GB | 17 GB | 32 GB | 160 GB |
| 50 | 17 GB | 52 GB | 64 GB | 320 GB |

Calculated, not measured: 2 GB for the server, 0.3 GB per open instance or 1 GB per working one, and 20 GB of disk plus 5 GB per person. The AI gateway adds about 0.3 GB, backups add disk, and big builds need up to 4 GB per instance. CPU needs are not sized. For 50 at once, set `AGENTRUNTIME_MAX_RUNNING=50` (default 20). [What was measured](docs/setup.md#how-big-a-server).

## Where it stands

An early version, tested on Docker Desktop and simulated Linux servers, with real tasks on an Anthropic model.

Not proven yet:

- No real server and no large group of real users. The largest load test had 20 instances and 60 simulated people.
- Company login is tested with Keycloak only, and OpenCode not with a paid key.
- Pi Roam is very new and calls itself experimental.

Not there yet:

- Walls between people who share an instance.
- A list of allowed websites: someone with a shell can send data to the internet.
- Isolation fit for hostile users: containers share the server's kernel.
- More than one server.

## Guides

- [Setup guide](docs/setup.md): install, a real server, company login, backups, troubleshooting
- [Architecture](architecture.md): the parts and what happens when you send a task
- [Contracts](docs/contracts.md): settings and APIs between the parts, for developers
- [Plan](PLAN.md): why it is built this way and what comes next

## Licence

AgentRuntime's own code and configuration are [MIT](LICENSE). The programs it runs keep their own licences: see [third_party/](third_party/README.md).
