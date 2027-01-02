# AgentRuntime

AgentRuntime gives each person or team in your company their own AI workspace, on one server of your own.

Each workspace is an **instance**: a container with [Pi Roam](https://github.com/earendil-works/pi/tree/main/apps/roam), an open source program in which people and AI agents work together in the browser. Agents can chat, write documents, and run code in there. AgentRuntime adds what a company needs around it: one login, separation between teams, AI keys that stay out of the containers, limits, backups and an admin page.

```mermaid
flowchart LR
    P["People<br/>browser"] --> L["AgentRuntime<br/>HTTPS, login, admin page"]
    L --> A["Alice's instance"]
    L --> T["IT team's instance"]
    A --> G["AgentRuntime<br/>the only way out,<br/>adds the AI key"]
    T --> G
    G --> AI["AI provider"]
    G --> W["Internet"]
```

Instances start when someone opens them and stop when nobody uses them.

## Is it for you?

| A good fit | Not a fit |
|---|---|
| An IT team wants to offer AI agents to colleagues | You want to let in customers or strangers. Containers share the server's kernel, which is not enough against hostile users. |
| One Linux server with Docker is enough | You need several servers, or no downtime |
| The company pays for the AI, and nobody should see the key | You must control which websites agents reach. Anyone with a terminal in an instance can send data out. |
| The people in a team trust each other | People who share an instance must be kept apart from each other. Give each their own instance instead. |

**How far it is:** an early version. Every change is tested on Ubuntu 24.04 machines at GitHub, and every night with reboots, crashes, full disks and a restore on an empty server. But nobody has used it for real work on a Linux server of their own yet, and no large group has used it at all. [What is not proven yet](PLAN.md#not-proven-yet)

## Try it

You need Git, Docker Desktop (or Docker Engine 28 or newer with Compose), 5 GB of disk and free ports 80 and 443. The commands are the same in PowerShell, on macOS and on Linux.

```bash
git clone https://github.com/faetschi/AgentRuntime.git
cd AgentRuntime
cp .env.example .env
docker run --rm alpine sh -c "head -c 32 /dev/urandom | base64"
```

The last command prints a random secret. Open the file `.env` and paste it right after `AGENTRUNTIME_SECRET=`. Then start AgentRuntime, which takes several minutes the first time, and create a person with an instance:

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
docker exec -it agentruntime-edge agentruntime user add alice
docker exec agentruntime-edge agentruntime instance create alice
docker exec agentruntime-edge agentruntime member add alice alice --admin
```

Open <https://agentruntime.localhost> and log in as `alice`. Your browser warns about the certificate. That is expected on a test PC.

[Try it on your PC](docs/try-it.md) has the same steps with what you should see after each one, connects the AI, and says how to remove everything.

## Guides

**Start**

- [Try it on your PC](docs/try-it.md)
- [Run it on a server](docs/server.md): size, domain, certificate, firewall

**Set up**

- [People, teams and rights](docs/people.md)
- [AI keys and models](docs/ai-keys.md)
- [Company login](docs/company-login.md): Microsoft Entra ID, Keycloak, Okta, Google Workspace

**Keep it running**

- [Everyday operations](docs/operations.md): admin page, health, what to watch
- [Backup, restore and update](docs/backup.md)
- [When something doesn't work](docs/troubleshooting.md)

**Only if you need it**

- [HTTPS and certificates](docs/https.md)
- [Company network](docs/company-network.md): proxies, your own certificate authority, a registry
- [AI gateway](docs/ai-gateway.md): budgets, costs, OpenAI, Gemini, Azure or your own AI server
- [Disk limits](docs/disk.md)

**Look up**

- [Commands and settings](docs/reference.md)
- [Glossary](docs/glossary.md)

**Understand and change**

- [How it works](docs/how-it-works.md): the parts, a task's way through them, security
- [Contributing](CONTRIBUTING.md): build, test, where things are
- [Contracts between the parts](docs/contracts.md): the exact APIs and rules, for developers
- [Plan](PLAN.md): the decisions, their reasons, and what comes next

## Licence

AgentRuntime's own code and configuration are [MIT](LICENSE). The programs it runs keep their own licences: see [third_party/](third_party/README.md).
