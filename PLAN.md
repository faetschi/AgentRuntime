# Plan

Why AgentRuntime is built as it is, what is not proven yet, and what comes next. To use it, read the [guides](README.md#guides). To see how it works, read [How it works](docs/how-it-works.md).

## Goal

Each person or team in one company gets their own [Pi Roam](https://github.com/earendil-works/pi/tree/main/apps/roam), on one Linux server, started with one command.

- **For whom:** IT first, then teams such as Legal and Marketing.
- **What counts:** few dependencies, little memory when nobody works, easy to install, easy to extend.

## Rules we don't break

1. **Pi Roam stays unmodified, at an exact version.** We extend it only through its plugin API and its policy files. No fork.
2. **One container, one network and volumes of its own for each instance.** Two teams never share an instance.
3. **Membership is enforced outside the instance.** `edge` checks it on every request, so nothing done inside a container can let someone else in.
4. **Only `manager` touches Docker.** The part that people reach never sees the Docker socket.
5. **The only way out is `egress`.** It blocks the server, the company network and cloud metadata addresses.
6. **The company's AI key never enters an instance.** Instances hold a random token that works only at `egress`.
7. **Containers run as non-root,** without extra Linux capabilities.
8. **When in doubt, refuse.** A failed check means no access, with a clear error.

## Decisions and their reasons

### Why Pi Roam

| Reason | Detail |
|---|---|
| Made for shared work | People, groups, roles, private areas and invites are built in |
| Useful beyond coding | Documents and files work without Git or a terminal |
| Can be extended | Plugins, apps, skills and instructions, for each instance. A plugin can add its own way to sign in. |
| Can be controlled | A policy file that belongs to root (`/etc/pi/pi.json`) says which plugins load and locks settings |

What we accept for it:

| Risk | How we handle it |
|---|---|
| **No walls inside an instance.** Agents, plugins and the server run as one user. A shell command can create an owner login. | The container is the wall. People in an instance must trust each other. |
| **Very new.** First npm release on 2026-12-21. It calls itself experimental, and most commits come from one person. | An exact version, tests at every update, one small plugin of ours. Its licence is MIT, and the data is on our own volumes. |
| **No way back** after an update has changed its data | A backup before every update |
| **Its own backup can't be switched on yet** | We have our own |

### Roles

Nobody is the owner of a Pi Roam. Its owner is a service account that no person uses. An instance's Admin gets Pi Roam's role Admin, because in Pi Roam only owners make owners and install plugins. So plugins come only with the instance image.

### People who share an instance

- **Decided on 2026-12-29:** a personal instance is the recommended way for now. Instances where a team's members are protected from each other may come later: [the proposal](docs/proposals/shared-instances.md). Nothing we build until then may assume that an instance has only one member.
- **Rejected: an admin approves risky commands.** A prototype showed that this controls what agents do, but doesn't protect members from each other. Terminals, the file browser and add-on tool servers never ask.
- **Limited rights for users** are a switch for each instance, off at first. Each User works in a project of their own. One shared project for all would only move the problem there.

### AI keys and budgets

- `egress` stays small: it filters addresses, and swaps the token for the real key. It changes nothing else in a request.
- More providers, budgets and costs come from an optional gateway behind `egress`: Bifrost, used only on the routes that change nothing. [The comparison with LiteLLM](docs/proposals/ai-gateway.md)
- We build no pages for costs or logs. The gateway has them.
- Use is counted for each virtual key, not for each person. Splitting a team instance's cost by person is not possible.
- Personal subscriptions (ChatGPT, Claude Pro or Max, Google AI Ultra) are never shared. A person signs in to them in their personal instance.
- Claude Code or Codex as programs are not part of this plan. They would need their own Pi Roam plugin.

### HTTPS from the start

Behind a proxy, Pi Roam takes every request as HTTPS and accepts only host names it was told about. So a test on your own PC uses a certificate that Caddy makes, and not plain HTTP. Pi Roam also refuses `localhost` names, so `edge` always shows it one fixed internal name.

## Not proven yet

- **No real use on a Linux server.** The automatic tests run on Ubuntu 24.04 machines at GitHub and in simulated servers.
- **No large group.** The largest test had 20 instances and 60 simulated people.
- **Agents' real work:** small real tasks worked with Anthropic. OpenCode was only played by a fake server. We have not checked whether its terms allow one key for several employees.
- **Company login** was tested with Keycloak only.
- **The AI gateway** was tested with fake providers only.
- **Memory** with several people and agents at work in one instance was not measured.
- **An agent's task that is running when its instance stops:** we have not checked whether it goes on later or fails visibly.
- **Stored passwords and keys** of Pi Roam after a restore were not checked on their own.

## Next

- Prove it in use: a real Linux server, a paid OpenCode key, a few IT people who do real work in it
- A list of allowed websites, and spending limits without the gateway
- Team instances where members are protected from each other, and templates for teams

**Later, only when someone needs it:** Claude Code or Codex, stronger isolation with gVisor or Kata, several servers, Pi Roam's desktop apps.

Ideas that are not decided: [TODO.md](TODO.md).

## Sources

What we say about Pi Roam comes from its documentation and source at version 1.12.0, in [`apps/roam`](https://github.com/earendil-works/pi/tree/v1.12.0/apps/roam):

| About | File |
|---|---|
| Overview, roles, apps | `docs/pi-roam.md` |
| Proxy, host names, trust, policy files | `README.md` |
| Policy format, roles | `docs/target-api.md`, sections 28 and 11 |
| Signing in | `plugins/sign-in/contract.server.ts`, `plugins/sign-in/owner.ts` |
| Model providers and `models.json` | `plugins/providers/README.md` |
| No way back, backup | `docs/data.md`, `plugins/backup/README.md` |
