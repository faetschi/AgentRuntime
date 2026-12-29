# AgentRuntime architecture

One AI key per instance. A key can serve one team or several.

## Architecture

```mermaid
flowchart TB
    U["People<br/>Chrome, Firefox, Safari"] -->|HTTPS| C
    IDP["Company identity provider<br/>OpenID Connect, optional"]

    subgraph HOST["One Linux server with Docker, started with Docker Compose"]
        C["<b>Caddy 2</b><br/>HTTPS certificates"]

        subgraph CP["AgentRuntime: one Go program, three containers"]
            E["<b>edge</b><br/>local and company login, instance list,<br/>admin page, member check, routing,<br/>waking, idle stop"]
            M["<b>manager</b><br/>containers, networks, limits, backups<br/>only part with Docker access"]
            G["<b>egress</b><br/>address filter, adds the real AI key"]
            DB[("<b>SQLite</b><br/>users, instances,<br/>members, audit log")]
        end

        subgraph INST["One container, network and volume per instance"]
            A["<b>Alice, personal</b><br/>Pi Roam 1.12 on Node 26<br/>bridge plugin, policy file<br/>Git, Python, Go, build tools"]
            T["<b>IT, shared by 5 people</b><br/>same image, own data"]
        end

        GW["<b>AI gateway</b> Bifrost, optional<br/>provider keys, budgets, costs"]

        VA[("Volume Alice")]
        VT[("Volume IT")]
        B[("Backup volume")]
        K[("AI keys<br/>one per team or shared")]
    end

    C --> E
    E <-->|"company login"| IDP
    E -->|"list and assign keys"| G
    G -->|"virtual key"| GW
    GW --> P["AI providers"]
    E --- DB
    E -->|"start, stop, status"| M
    E -->|"members only"| A
    E -->|"members only"| T
    M -.->|Docker API| INST
    M -.-> B
    G --- K
    A --- VA
    T --- VT
    A -->|"instance token"| G
    T -->|"instance token"| G
    G -->|"real key"| O["OpenCode or Anthropic<br/>AI models"]
    G -->|"ports 80 and 443"| W["Internet<br/>Git, npm, PyPI"]
    G -. "blocked" .-x X["Server, company network,<br/>cloud metadata"]
```

Company login, the [admin page](docs/setup.md#admin-page) and the [gateway](docs/setup.md#ai-gateway-optional) are described in the setup guide. The `manager` controls Docker and can read the AI key file: it is as powerful as root on the server, and trusted as such.

## Tech stack

```mermaid
flowchart LR
    subgraph L1["What people use"]
        P1["Pi Roam 1.12<br/>unmodified"]
        P2["Portal and admin page<br/>plain HTML from Go"]
    end
    subgraph L2["What we wrote"]
        G1["Go 1.27<br/>edge, manager, egress, admin commands"]
        G2["TypeScript<br/>bridge plugin for sign-in and roles"]
    end
    subgraph L3["What it runs on"]
        D1["Docker Engine 28+<br/>and Compose"]
        D2["Caddy 2"]
        D3["SQLite<br/>built into the Go program"]
    end
    subgraph L4["Outside"]
        O1["OpenCode or Anthropic"]
    end
    L1 --> L2 --> L3
    G1 --> O1
```

## When Alice sends a task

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
    P->>G: AI request + instance token
    G->>G: token valid, and from this instance?
    G->>O: same request + this team's real key
    O-->>G: answer, streamed
    G-->>P: passed on unchanged
    P->>P: agent runs commands in the instance
    P-->>A: result, live
```
