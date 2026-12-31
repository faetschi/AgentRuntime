# AgentRuntime

**AgentRuntime lets a company run Pi Roam for its people and departments on one Linux server.** Pi Roam is a workspace where people and AI agents work together. We leave it unmodified and add company login, a separate container per person or department, and protection for the company's AI keys.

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
flowchart TB
    U["People<br/>browser"] --> C["Caddy<br/>HTTPS"]
    C --> E["edge<br/>login, instance list, routing"]
    E -->|"start / stop"| M["manager<br/>only part that controls Docker"]
    E -->|"members only"| A
    E -->|"members only"| B

    subgraph S["One container per instance"]
        A["Alice's personal instance<br/>Pi Roam<br/>own saved volume"]
        B["Shared IT instance, 5 people<br/>Pi Roam<br/>own saved volume"]
    end

    M -.->|"creates and stops"| S
    A --> G["egress<br/>only way out, adds the real AI key"]
    B --> G
    G --> L["AI models<br/>directly or through the optional gateway"]
    G --> I["Git and package registries"]
```

**When Alice opens the IT instance**
1. She logs in through `edge`, which checks that she is a member and asks `manager` to start the container if it is stopped.
2. She works in Pi Roam under her own name, together with her colleagues and their agents.
3. Outbound traffic goes through `egress`. It blocks internal addresses and swaps the instance's placeholder token for the real company key, so the key never enters the container.
4. After 15 minutes with no open connections and no running work, the container stops to free RAM. Everything stays on its volume.

`edge` faces the internet, so it never gets Docker access, which is effectively root on the server. That is why `manager` is separate.

**Who can do what**

People in one instance share its files, plugins and agents, so they need to trust each other. Departments never share an instance.

| Profile | For | Shell commands by agents |
|---|---|---|
| Trusted | IT | Allowed |
| Department, protected (later) | Other departments | In a separate container per person |

**Tech stack**

| Part | Choice |
|---|---|
| Workspace and agent | Pi Roam with Pi's own agent |
| AI models | OpenCode or Anthropic directly, one key per team or shared. Many more through the optional gateway Bifrost, with budgets, costs and a request log |
| Control plane | One Go program, run as three containers |
| Pi Roam connection | One small TypeScript plugin |
| Data | SQLite |
| HTTPS | Caddy |
| Isolation | Docker, with optional gVisor and Kata later |
| Login | Your company's login (Entra ID, Okta, Google, Keycloak) or local accounts |

**Goals:** install with one `docker compose` command, use little RAM when idle, and stay easy to extend.

**Where it's at:** the first working version for IT. Company login or local login, personal and shared instances, start on demand, stop when idle, blocked internal networks, protected AI key, backup and restore, and an admin page. Tested on Docker Desktop and a simulated Linux server, with real tasks on an Anthropic model. Not yet tested with a paid OpenCode key.

**Try it:** [setup guide](docs/setup.md)

**What's left**
- **Prove it in use:** a paid OpenCode key, a real Linux server, and a few IT people doing real work.
- **Later:** department instances where members are protected from each other.

**More:** [full plan](PLAN.md) · [technical overview](agent-runtime.md) · [architecture](architecture.md) · [diagrams](architecture-diagrams.html) · [M0 checks](docs/m0-verification-spike.md) · [contracts between the parts](docs/contracts.md)

## Philosophy

Don't build another agent harness.

Build the infrastructure that makes agents usable by entire organizations: reliable, safe and fast.

## Licence

AgentRuntime's own code and configuration are [MIT](LICENSE). The programs it runs keep their own licences: see [third_party/](third_party/README.md).
