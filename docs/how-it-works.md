# How it works

**Goal:** you can explain to a colleague what runs on the server, and what protects whom from what.

## The simple picture

```mermaid
flowchart LR
    U["People<br/>browser"] --> C["<b>Caddy</b><br/>HTTPS"] --> E["<b>edge</b><br/>login, members"]
    E --> A["Alice's instance"]
    E --> T["IT team's instance"]
    E -->|"start, stop"| M["<b>manager</b><br/>controls Docker"]
    M -.-> A
    M -.-> T
    A --> G["<b>egress</b><br/>the only way out"]
    T --> G
    G --> L["AI provider"]
    G --> I["Internet"]
```

An **instance** is one container with [Pi Roam](https://github.com/earendil-works/pi/tree/main/apps/roam), with its own files and its own network. Pi Roam is unmodified. Around the instances run four services:

| Service | Job |
|---|---|
| **Caddy** | HTTPS for the portal and for each instance's address |
| **edge** | Login, the list of instances, the admin page. Checks on **every** request that you are a member. Starts an instance when someone opens it and stops it when nobody uses it. |
| **manager** | Creates, starts, stops and backs up instances. The only part that controls Docker. |
| **egress** | The instances' only way out. Blocks the server, the company network and cloud metadata addresses. Adds the real AI key to AI requests. |

`edge`, `manager` and `egress` are one Go program in three containers, so that each has only the rights it needs. An optional fifth service is the [AI gateway](ai-gateway.md), behind `egress`.

## When Alice gives an agent a task

```mermaid
sequenceDiagram
    participant A as Alice's browser
    participant E as edge
    participant P as Pi Roam (instance)
    participant G as egress
    participant O as AI provider
    A->>E: message
    E->>E: still logged in and a member?
    Note over E,P: A stopped instance is started first. The browser shows a "Starting" page meanwhile.
    E->>P: pass on
    P->>G: AI request + the instance's token
    G->>G: token valid, and from this instance?
    G->>O: same request + the real key
    O-->>G: answer, streamed
    G-->>P: passed on unchanged
    P->>P: the agent runs commands in the instance
    P-->>A: result, live, through edge
```

The instance only has a random token. It is worth nothing outside `egress`.

## When Alice opens an instance

1. She logs in at the portal, with a password or her company account, and sees her instances.
2. She opens one. `edge` checks that she is a member and asks `manager` to start it if needed.
3. `edge` sets a cookie for that instance's address only. It also gives the browser a signed note that works once and for 60 seconds.
4. A small plugin of ours in Pi Roam, the **bridge**, checks the note and signs her in under her name and role.
5. From then on, `edge` checks the cookie and her membership on every request.

If she is removed, `edge` refuses her at once, closes her open connections, and the instance restarts. That ends programs she left running. Changes she made to files stay.

## All parts

Each instance has its own container, network and volumes.

```mermaid
flowchart TB
    U["People"] -->|HTTPS| C
    IDP["Identity provider<br/>optional"]

    subgraph HOST["Your server"]
        C["<b>Caddy</b>"]
        E["<b>edge</b>"]
        M["<b>manager</b>"]
        G["<b>egress</b>"]
        GW["<b>AI gateway</b>, optional<br/>provider keys, budgets, costs"]
        DB[("People, instances,<br/>members, audit log")]
        K[("AI keys")]
        B[("Backups")]
        subgraph INST["Instances"]
            A["<b>Alice</b><br/>Pi Roam, bridge plugin,<br/>Git, Python, Node, Go"]
            T["<b>IT team</b><br/>same image, own files"]
        end
    end

    C --> E
    E <-->|"company login"| IDP
    E --- DB
    E -->|"members only"| A
    E -->|"members only"| T
    E -->|"start, stop, status"| M
    E -->|"manage keys"| G
    M -.->|"Docker"| INST
    M -.-> B
    A -->|"token"| G
    T -->|"token"| G
    G --- K
    G -->|"real key"| O["OpenCode or Anthropic"]
    G -->|"virtual key"| GW --> P["AI providers"]
    G -->|"ports 80 and 443"| W["Internet"]
    G -. "blocked" .-x X["Server, company network,<br/>cloud metadata"]
```

## What protects whom

**Between instances there is a wall.** Each has its own container, files and network. Instances can't reach each other, the server or the company network. Membership is checked outside the container, so nothing done inside can let someone else in.

**Inside an instance there is none.** Agents, plugins, terminals and Pi Roam itself run as one user. Roles and [limited rights](people.md#limited-rights-for-users) protect from accidents, not from people.

| Threat | Protection |
|---|---|
| A bug in the part people reach gives someone the server | `edge` has no access to Docker. `manager` takes only instance IDs, never container settings, and is not reachable from outside. |
| A team reads another team's files | Separate containers, files and networks |
| An agent reaches company systems or cloud metadata | `egress` checks the address behind each name and refuses private ones |
| The AI key leaks | It never enters an instance. Only `egress` uses it. |
| An agent breaks out with root rights | Containers run without root and without extra Linux capabilities |
| Someone who left still has access | Refused at once, connections closed, instance restarted |
| A harmful plugin | Plugins from outside are refused. That is no wall against a member with a terminal, who can run code in the instance anyway. |

**What remains:**

- Containers share the server's kernel. That fits colleagues in one company, not hostile strangers.
- Anyone with a terminal or an agent can send files out to the internet. There is no list of allowed websites yet.
- `manager` is as powerful as root on the server, because it controls Docker. It can also read the AI keys.
- Someone in an instance can use up the budget of that instance's AI key.

## What we use of Pi Roam

Keeping this list short makes updates of Pi Roam easier to test. Login, routing, networks and keys don't depend on what runs in the container.

| For | Pi Roam's part |
|---|---|
| Signing people in and out, roles, limited rights | Our bridge plugin, on its public plugin API |
| Which plugins load | `/etc/pi/pi.json` |
| Sending AI requests to `egress` | `/etc/pi/models.json` |
| Knowing when nobody works in it | `pi-roam status` |

## Where next

- [Contracts between the parts](contracts.md): every API, network and rule in detail
- [Plan](../PLAN.md): why it is built this way
- [Contributing](../CONTRIBUTING.md)
