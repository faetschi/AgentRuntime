# AgentRuntime Plan

**Status:** the MVP for IT is built, with company login, an admin page and an optional AI gateway, 2026-12-29. Results of the checks are in [docs/m0-verification-spike.md](docs/m0-verification-spike.md).
**License:** MIT for our code ([LICENSE](LICENSE)). Pi Roam is MIT. The optional look Maui is MIT, its font Commit Mono OFL 1.1; their licences are in the instance image, in `/opt/agentruntime/optional/maui`.
**See also:** [README.md](README.md) (short version), [agent-runtime.md](agent-runtime.md) (technical overview), [architecture-diagrams.html](architecture-diagrams.html), [docs/m0-verification-spike.md](docs/m0-verification-spike.md) (checks before and during the build).

Claims about Pi Roam come from its docs and source (1.12.0, repository commit `d5c6ac0`). Anything marked **(M0)** is an assumption we still have to test.

---

## 1. Goal

A self-hosted platform that gives each person or department in one company its own [Pi Roam](https://github.com/earendil-works/pi) instance. It runs on one Linux host and starts with one `docker compose up`.

- **Audience:** IT first, then departments such as Legal and Marketing.
- **Instances:** personal (one member) or shared (one department, for example five people).
- **Priorities:** few dependencies, low RAM when idle, easy to install, easy to extend.

### Why Pi Roam

| Reason | Detail |
|---|---|
| Made for shared work | People, groups, roles, private areas and invites are built in |
| Customisable | Plugins, apps, documents, canvases, skills and instructions, per instance |
| Controllable | A root-owned policy file (`/etc/pi/pi.json`) limits plugins and locks settings |
| Pluggable login | A plugin can add its own sign-in method, including groups |
| Useful beyond coding | Documents and files work without Git or a terminal |

### What we accept

| Risk | How we handle it |
|---|---|
| **No walls inside an instance.** Agents, plugins and the server run as one OS user. A shell command can create an owner login. | One container per instance is the real boundary. People in an instance must trust each other (section 5). |
| **Very new.** First npm release 2026-12-21; calls itself experimental. | Pin the exact version. Test every upgrade. Keep our coupling to one small plugin. |
| **No rollback** after a data migration. | Back up the whole volume before every upgrade. |
| **Its built-in backup can't be switched on yet.** | We ship our own backup command. |

---

## 2. Rules we don't break

1. **Unmodified Pi Roam, pinned.** We extend it only through its plugin API and policy files. No fork.
2. **One container, one volume and one network per instance.** Two departments never share an instance.
3. **Membership is enforced outside the instance.** `edge` checks it on every request, so nothing done inside a container can grant access to someone else.
4. **Only `manager` touches Docker.** The public-facing part never sees the Docker socket.
5. **The only way out is `egress`.** It blocks the host, the company network and cloud metadata addresses.
6. **The company's AI key never enters an instance.** Instances hold a random token that only works at `egress`.
7. **Containers run as non-root,** without extra Linux capabilities.
8. **When in doubt, refuse.** A failed check means no access, with a clear error.

---

## 3. Architecture

```mermaid
flowchart TB
    U["People<br/>browser"] --> C["Caddy<br/>HTTPS"]
    C --> E["edge<br/>login, instance list, routing"]
    E --> DB[("SQLite<br/>users, instances, members")]
    E -->|"start / stop"| M["manager<br/>only part that controls Docker"]
    E -->|"members only"| P
    E -->|"members only"| S

    subgraph I["One container per instance"]
        P["Personal instance<br/>Pi Roam + bridge plugin"]
        S["Shared IT instance<br/>Pi Roam + bridge plugin"]
    end

    M -.->|"creates and stops"| I
    P --> G["egress<br/>only way out, adds the real AI key"]
    S --> G
    G --> O["OpenCode or Anthropic"]
    G --> W["Git and package registries"]
```

| Part | Job |
|---|---|
| **Caddy** | HTTPS for the portal and `*.<domain>` |
| **edge** (Go, public, no Docker socket) | Local and company login, instance list, admin page, membership check, routing, waking and idle detection, audit log |
| **manager** (Go, internal, owns the Docker socket) | Creates, starts, stops and backs up known instances. Accepts instance IDs only, never container settings. |
| **egress** (Go) | Outbound proxy with address filter. Swaps the instance token for the real AI key, or sends it to the optional AI gateway. |
| **Instance** | Pinned Pi Roam, our bridge plugin, the policy file and dev tools, on one persistent volume |
| **Bridge plugin** (TypeScript, small) | Signs people in from `edge`, ends their sign-ins |

`edge`, `manager` and `egress` are one Go program in one image, started with different subcommands.

### Network

- Each instance has its own Docker network: `--internal`, gateway mode `isolated`, explicit small subnet.
- Only that instance, `edge` and `egress` are attached. Instances can't reach each other, the host or the internet directly.
- `manager` is on a separate control network that instances can't reach.
- `egress` resolves DNS itself and connects to the address it checked. Private, loopback, link-local and metadata addresses are refused. If the company forces a proxy, `egress` checks first and then passes the request on to it.
- Tools must use the HTTP proxy. Node needs `NODE_USE_ENV_PROXY=1`, because Pi Roam has no proxy setting of its own **(M0)**. Git works over HTTPS, not SSH.

### HTTPS from the start

Behind a proxy, Pi Roam treats every request as HTTPS and only accepts host names it was told about. Local testing therefore uses Caddy's own certificate instead of plain HTTP. Pi Roam also refuses `localhost` names, so `edge` always presents one fixed internal name to it.

---

## 4. Instances and people

| Term | Meaning |
|---|---|
| **User** | A person with an AgentRuntime login |
| **Instance** | One Pi Roam container, volume and network, for example `it.<domain>` |
| **Member** | A user who may open an instance. A personal instance simply has one member. |
| **Department template** (later) | Starting policy, instructions and allowed plugins, for example `it` or `legal` |

### Signing in

1. The user logs in at the portal, with a password or the company account (OpenID Connect), and sees the instances they belong to.
2. They open one. `edge` checks membership and asks `manager` to start it if needed.
3. `edge` blocks Pi Roam's own owner login page, sets a cookie for that instance's address only, and passes a signed, single-use login note valid for 60 seconds.
4. The bridge plugin checks the note and signs the person in to Pi Roam under their own name and role.
5. From then on `edge` checks the cookie and membership on every request and connection, and removes the cookie before forwarding.

### Removing someone

`edge` refuses them and closes their open connections at once. The bridge plugin also ends their Pi Roam sign-ins, immediately if the instance is running, otherwise at its next start before anyone is let in.

### Starting and stopping

- An instance starts when a member opens it.
- It stops after 15 minutes with no open connection and no running session worker (`pi-roam status` lists them). If they can't be read, it stops after three such checks.
- An open browser tab keeps it running.
- `keep_running` keeps an instance up, for example for scheduled automations.

---

## 5. Roles and shared instances

| Role | Can do |
|---|---|
| **Platform admin** | Create instances, assign members, assign AI keys, add plugins |
| **Instance admin** | Manage everything in their instance except plugins |
| **Member** | Work with agents, documents and files in their instances, and change their shared settings unless their rights are limited |

A member's role is stored in AgentRuntime and passed to Pi Roam at sign-in. Pi Roam's machine owner is a service account that no person uses. Instance admins get Pi Roam's Admin role, not ownership: Pi Roam lets only an owner create owners, and only owners install plugins. Plugins therefore come from the platform admin.

**Inside an instance, roles are a convenience and not a security boundary.** Anyone whose agent can run shell commands could make themselves its owner. They still can't reach another instance, the host or the AI keys. So people in a shared instance must trust each other.

**Limited rights for users** are a choice per instance, off by default. Members then only take part at the top of Pi Roam, and each works in a project of their own. That keeps shared settings and colleagues' chats safe from accidents. It is no boundary either. One shared project for all would only move the problem there, and Viewers at the top could no longer write in shared chats.

An earlier idea, a `guarded` profile where an admin approves commands, was rejected: a prototype showed that approvals control what agents do but do not protect members from each other, since terminals, the file browser and add-on tool servers never ask. The recommended way for departments is in [docs/proposals/shared-instances.md](docs/proposals/shared-instances.md). Decided: personal instances for now, department instances later. Nothing built until then may assume that an instance has only one member.

---

## 6. AI models and keys

- **Agent:** Pi's own agent. There is no separate coding program to install.
- **Providers:** OpenCode Zen (`opencode`), OpenCode Go (`opencode-go`) and Anthropic (`anthropic`), all built into Pi Roam.
- **Who pays:** each instance uses one key. That is the default key, a named key for one or several teams, or the instance's own OpenCode plan, signed in to inside Pi Roam.
- **How the company key is wired:** `/etc/pi/models.json` points the provider at `egress` and reads the instance token from a file. `egress` replaces the token with the real key and forwards the request unchanged, including streaming.
- **More providers, budgets and costs** come from an optional gateway behind `egress`, off by default: Bifrost, used only on its passthrough routes, which change nothing. `egress` stays small: security, one key per instance, the key swap. The comparison with LiteLLM is in [docs/proposals/ai-gateway.md](docs/proposals/ai-gateway.md). We build no pages for costs or logs: the gateway has them.
- **The gateway can reach more than instances can** (the internet, and also the company network). Only `egress` can reach it, and only its admin says where it connects.
- **Personal subscriptions** (ChatGPT and Codex, Claude Pro or Max, Google AI Ultra) are never shared. A person signs in inside their personal instance.
- **Usage per person** is personal data. In many countries the works council or data protection officer must be involved before it is evaluated.
- **Claude Code or Codex as programs** are not part of this plan. They would need their own Pi Roam plugin.

Three things to know:

- OpenCode serves its models through several API styles (OpenAI, Anthropic, Google), each with its own way of sending the key. `egress` must handle every style we enable **(M0)**.
- With its own plan, an instance's key is stored inside that instance, where its members' agents could read it. Only the company key stays out.
- Usage is counted per virtual key of the gateway, not per person. Splitting a shared instance's cost by person is not possible.

**Before company use:** check that the chosen OpenCode plan allows one key for several employees. We have not checked its terms.

---

## 7. Plugins and customisation

Each instance gets a root-owned `/etc/pi/pi.json`, built from its department template:

- `sources`: our bridge plugin, always on.
- `ownFolder: false`: nobody, including an agent, can load a plugin by dropping in a file.
- `allowSources`: only the folder of the optional look Maui, which is off until someone switches it on. Other approved plugins go into `sources`, where they are always on.
- `deny`: switched off entirely, for example terminals and SSH.
- `kinds`: locked settings, for example shell commands off.

A plugin's server part runs with full access to its instance's data. Approving a plugin therefore means trusting its author with that department's data. Pin exact versions.

Departments can freely customise workspaces, documents, instructions, skills and prompts without any plugin.

---

## 8. Operations

- **Install:** set the domain, a secret and the OpenCode key in `.env`, then start with Docker Compose ([setup guide](docs/setup.md)).
- **Users and instances:** managed on the admin page or by command (`agentruntime user …`, `agentruntime instance …`). No default passwords.
- **Backup:** stop the instance, copy its whole volume, start it again. The whole volume matters: Pi Roam keeps the key for its stored secrets next to its data folder, not in it. Store backups as carefully as passwords.
- **Upgrade:** back up, change the pinned version, run the M0 checks, start. To go back, restore the backup.
- **Limits per instance:** memory, CPU and process count, plus a maximum number of running instances. Defaults are set from M0 measurements.
- **Disk:** each instance has a limit for its data and its temporary files. On XFS with `pquota` the server enforces it; elsewhere instances over it are stopped when the disk runs low. The admin page warns then, and starts and backups are refused before the disk is full ([setup guide](docs/setup.md#disk)).
- **Logs:** structured logs from all three parts, and an audit log of logins, access changes, starts and stops.

### RAM

[The setup guide](docs/setup.md#how-big-a-server) has the measurements and plans 1 GB per running instance. Not yet measured on a real Linux server or with real work.

---

## 9. Security summary

| Threat | Protection |
|---|---|
| Bug in the public part leads to host takeover | `edge` has no Docker access; `manager` accepts only known instance IDs |
| One department reads another's data | Separate containers, volumes and networks; membership checked at `edge` |
| Someone makes themselves owner inside an instance | Accepted: members of one instance trust each other; never affects other instances |
| Agent reaches company systems or cloud metadata | No direct route; `egress` filters by resolved address |
| AI key leaks | The key never enters an instance. `egress` uses it; `manager` can read the key file, and is as powerful as root on the server anyway |
| Malicious plugin | Only the platform admin adds plugins; damage limited to one instance |
| Former member keeps access | Refused at `edge` at once, open connections closed. The instance restarts, which ends programs they left running. Changes they made to its files stay. |

Remaining risks:

- Containers share the host's kernel. This fits colleagues in one company, not hostile strangers. Docker can switch to gVisor or Kata later through one setting.
- With open internet access, someone with a shell can send data out or open a tunnel. An allowlist of permitted sites (not built yet) closes most of that.
- A stolen instance token can use the AI key's budget through that instance until the token is changed.

---

## 10. Build plan

### M0: prove the risky parts

Details in [docs/m0-verification-spike.md](docs/m0-verification-spike.md). **If one of the first three fails, stop and rethink:**

1. Two people sign in to one shared instance through our login, and one loses access.
2. Pi's agent completes tasks with OpenCode through `egress`, with no real key in the instance.
3. All of it works in a locked-down container without direct internet access.

Then: start, stop, backup and restore, and RAM measurements.

### Built

- `edge`, `manager`, `egress`, the bridge plugin and the instance image
- Local logins, company login through OIDC, and the instance list
- Personal and shared instances
- Start on demand, stop when idle, remove access immediately
- Blocked internal network, protected AI key
- OpenCode and Anthropic, one key per team or shared; optional gateway with budgets and costs
- Backup and restore commands
- Admin page for users, instances, members, keys and the audit log
- Automated end-to-end test with two users and two instances

### Next

- Prove it in use: a real Linux server, a paid OpenCode key, a few IT people doing real work
- Spending limits without the gateway, and an allowlist of permitted sites
- Department instances where members are protected from each other, and department templates

### Later, only when someone needs it

Claude Code or Codex, gVisor or Kata, several hosts, native Pi Roam desktop apps.

Ideas that are not decided: [TODO.md](TODO.md).

---

## 11. Repository layout

```text
cmd/agentruntime/       Go entrypoint: edge, manager, egress, user, instance
internal/               edge, manager, egress, store, admin commands, AI keys
plugins/bridge/         Pi Roam plugin: sign-in, sign-out
deploy/instance/        Instance image, policy and model templates
deploy/                 docker-compose.yml, Caddyfile, .env.example
test/e2e/               Two users, two instances
docs/                   M0 checks and notes
```

---

## 12. Main risks

| Risk | Response |
|---|---|
| Pi Roam changes quickly and breaks our plugin | Pin versions; the plugin uses only the public v1 API; M0 checks run on every upgrade |
| The project stalls (most commits come from one person) | MIT licence, data on our own volumes, small coupling |
| IT is unhappy without Claude Code or Codex | Have two IT people do real work on the MVP |
| Cold start feels slow (5 to 10 seconds) | Twice the CPUs during the start, and a "Starting" page that goes on by itself |

---

## 13. Sources

Paths are inside <https://github.com/earendil-works/pi/tree/main/apps/roam>.

- Overview, roles and apps: `docs/pi-roam.md`
- Proxy, host names, OS-user trust, policy files: `README.md`
- Policy format: `docs/target-api.md` section 28
- Roles: `docs/target-api.md` section 11
- Sign-in extension points: `plugins/sign-in/contract.server.ts`
- Owner links: `plugins/sign-in/owner.ts`
- Model providers and `models.json`: `plugins/providers/README.md`
- OpenCode providers: `packages/ai/src/providers/opencode.ts` and `opencode-go.ts` (repository root)
- No rollback: `docs/data.md`
- Backup status: `plugins/backup/README.md`
- SSH machines: `plugins/ssh/README.md`
- Docker isolated networks: <https://docs.docker.com/reference/cli/docker/network/create/>
