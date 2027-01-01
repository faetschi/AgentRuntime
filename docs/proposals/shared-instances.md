# Proposal: protecting people who share one instance

**Not built.** What exists today is in [People, teams and rights](../people.md). This paper says "department" for a team.

Status: **decided on 2026-12-29.** Personal instances (D) for now. Department instances come later, with the workbench split (A). Until then, share an instance only among people who fully trust each other. Tested on 2026-12-29 with Pi Roam 1.12.0, Docker Desktop and a fake AI. No product code was changed.

## The problem

In a shared instance, the Pi Roam server, every agent and every terminal run as one user in one container (a small sealed-off computer). Anyone who can run a command there can read everyone's files and Pi Roam's own data, make themselves owner, and leave programs running. Pi Roam's roles and Private areas are therefore no real protection.

This paper covers current members only. Removing someone already restarts the instance.

## The options

Memory is for five people with nothing running. Work that agents run adds to it.

| Option | Protects members from | Does not protect from | Memory and effort | What people notice |
|---|---|---|---|---|
| **Today** (trust each other) | Nothing inside the instance | Everything inside it | About 0.2 GB. No work. | Nothing |
| **A. Workbench split.** The server runs alone. Each person's agent, terminal and files run in their own container (a "workbench"). | Reading or changing each other's files, sessions and programs. Reaching server data and keys. | The instance admin. Anything a person shares on purpose. A flaw in Pi Roam itself. | About 0.3 GB. Medium to large work. | Each person works in their own private desk. No general work at the top level. |
| **B. Approval gate.** An admin approves each risky agent action. | An agent acting without a yes. | Members themselves: terminal, file browser and add-on tool servers never ask. A harmless-looking command can run a planted file. | About 0.2 GB. Medium work. | Agents wait for an admin, all day. |
| **C. One system user per person** in one container | Only file reading, if done right | Shared network and process list. Needs administrator rights at start. | Small. Medium work. | Like A |
| **D. Personal instances,** plus Git or a shared drive to swap work | Everything, using the walls we already have | Whatever is put in the swap place | About 0.9 GB (165 to 185 MiB each). Almost no work. | No shared sessions, live documents or team inbox |

## Recommendation

1. **Now:** share an instance only among people who trust each other fully. Give everyone else a personal instance (D). This works today.
2. **Next, if teams need to work together:** build the workbench split (A).
3. **Do not build the approval gate (B) to separate people.** It cannot. Consider it later only to control what agents send to the outside world.

```mermaid
flowchart TB
    A["Alice's browser"] --> E["edge: login and membership"]
    B["Bob's browser"] --> E
    E --> S["Pi Roam server<br/>no one can run anything here<br/>holds sessions, documents and keys"]
    S -->|SSH| WA["Alice's workbench<br/>her agent, terminal and files"]
    S -->|SSH| WB["Bob's workbench<br/>his agent, terminal and files"]
    WA --> G["egress: only way out"]
    WB --> G
    S --> G
```

SSH is the standard way to run commands on another computer. There is no network path between the workbenches.

### A only works with all four of these

1. **The server's own machine is switched off.** Pi Roam has no setting for this. Its policy file can never restrict it. We used a developer switch (`PI_ROAM_LOCAL_PI_ENV=1`) with a helper program that only works on a workbench. An upgrade could silently turn the machine back on, so we must check it at every start.
2. **Command-type tool servers are forbidden.** These are MCP servers (add-ons that give agents tools) started by a command. Pi Roam runs them on the server even with its machine switched off. An allow list of web addresses in the policy file stops them.
3. **Members are "Viewer" at the top level, not "Editor" as today.** An Editor there can write instructions that reach every colleague's agent.
4. **Each person gets a Private project with their own workbench.** Our plugin can create both.

## What was proven

We ran a server, two workbenches, and two members plus an admin.

| Claim | What happened |
|---|---|
| A plugin can give each person their own desk and workbench | It created both. The agent ran inside the right workbench. |
| Nobody can use the server's machine | Agent, terminal and new session: refused, for member and admin. Admin's file browser: "can't be reached". |
| Alice cannot reach Bob | His workbench, desk and session: not listed, or refused by ID. His workbench did not answer on the network. |
| Server data and keys are out of reach | Not present in the workbench. The AI token never left the server. |
| Without rule 2, A fails | A member ran a command on the server and read the AI token. |
| With rule 2 | Refused for member and admin. |
| Without rule 3, A leaks | A member's top-level instructions appeared in the other member's agent. |
| With rule 3 | The member could make nothing at the top level. Own desk still worked. |
| The instance admin is not walled off | The admin opened Bob's Private desk. |
| Cost | Server 166 MiB. Workbench 7 MiB unused, 20 MiB connected. Restart under 2 seconds. |

For B, a test gate did stop direct, scripted and sub-agent commands, and reads outside the work folder. It failed in these ways:

- A member's terminal on the server opened with no question.
- A member browsed Pi Roam's data folder in the file browser.
- A member's command-type tool server ran.
- The agent wrote a `Makefile` without asking. The admin then approved `make test`, which copied a server key.
- An agent cannot send its request to the top level, as our plan assumed. It needs a custom rule instead.

**Not proven**

- Real AI, a Linux server, memory under load, several people at once, backup and restore with workbenches.
- Shared team projects and shared sessions. Sharing a session lets the other person drive an agent on your workbench.
- Port forwarding, widgets (small web pages) opened by another person, and whether a member can make the server call web addresses on a colleague's workbench.
- From reading the source only: AI provider settings run commands for owners alone, and option C (Pi Roam runs its own machine as the server's user only). C was not built.
- We tested the routes we found, not every route.

## Smallest first version

A new instance setting, "guarded shared". Other instances stay as they are.

1. **Instance image:** add the SSH server and the helper program. The same image serves as workbench.
2. **Manager:** for each member, create a workbench container, volume, network and key. Start, stop, back up and remove them with the instance.
3. **Policy file:** add the allow list for tool servers.
4. **Bridge plugin:** create each person's Private desk and workbench entry. Make members Viewer at the top level.
5. **Egress and edge:** give workbenches the outbound proxy, but no AI port. Add the setting to the store and admin commands.
6. **Safety check at start:** server machine unreachable, command tool server refused. Otherwise do not open.
7. **Attack test:** turn the table above into an automated test. Run it on every Pi Roam upgrade.

Most of the work is in step 2. Also ask the Pi Roam authors for a proper setting to switch the server's machine off.

## Decisions for the owner

1. Do departments need to share one instance at all, or are personal instances enough?
2. Is it acceptable that instance admins can see everything? Tell members either way.
3. Is it acceptable to depend on a developer switch, with the start check, until Pi Roam offers a setting?
4. Workbench per person (tested) or per project (same method, not tested)? A project workbench is shared trust among its people.
5. Which web-address tool servers are allowed?
6. Are members allowed to add their own SSH machines? With our switch, added Linux (x64) machines do not work.
