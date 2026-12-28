# M0: checks before we build on an assumption

**Rule:** if check 1, 2 or 3 fails, stop and change [the plan](../PLAN.md) first. Record results in this file.

Use test accounts only. The key test needs a real OpenCode key from the project owner. Until then, use a fake AI server and mark real-model results as untested.

## Versions used

| Item | Value |
|---|---|
| Pi Roam | 1.12.0 (exact pin) |
| Node | 26.15.1 or newer (required by Pi Roam) |
| Docker Engine | _to record_ |
| Host system and kernel | _to record_ |
| Caddy | _to record_ |

---

## 1. Shared login (stop/go)

Two people use one instance through our login.

- [ ] Pi Roam runs behind Caddy and `edge` over HTTPS, including its live connection (`/chord`).
- [ ] A local host name works that Pi Roam accepts. It refuses loopback names, so test whether `*.localhost` is allowed. If not, pick another name or have `edge` rewrite the host.
- [ ] The bridge plugin loads from a root-owned folder through `/etc/pi/pi.json`.
- [ ] Alice and Bob sign in with a signed note from `edge` and appear as two people with the right roles.
- [ ] An expired, reused or altered note is refused, and so is a note made for another instance.
- [ ] Someone who is not a member gets nothing, even with a valid Pi Roam sign-in token.
- [ ] Bob is removed: his open connection closes within a second, and he can't come back.
- [ ] Bob is removed while the instance is stopped: his Pi Roam sign-ins are ended at the next start, before anyone is let in.
- [ ] The first-start owner is a service account, and no owner link is shown to anyone or left in logs people can read.
- [ ] Decide: do instance admins become Pi Roam owners (can install allowed plugins) or only Admins?

## 2. OpenCode through egress (stop/go)

- [ ] `/etc/pi/models.json` points `opencode` (and `opencode-go` if used) at `egress`, with the token read from a file.
- [ ] Each API style we enable works: OpenAI completions, OpenAI responses, Anthropic, Google. Record which are needed.
- [ ] A task with at least five tool calls completes, and answers stream without being held back.
- [ ] A wrong or missing token is refused. One instance's token does not work from another instance's network.
- [ ] The real key is nowhere in the instance: environment, processes, files, logs.
- [ ] With a real key: confirm that prompt caching still works.

## 3. Locked-down container (stop/go)

- [ ] Runs as non-root with all capabilities dropped, `no-new-privileges`, and memory and process limits.
- [ ] The network is `--internal` with gateway mode `isolated`.
- [ ] From inside, these all fail: direct internet, host, another instance, `manager`, private addresses, `169.254.169.254`, and a public name that resolves to a private address.
- [ ] DNS lookups for outside names don't leave the instance except through `egress`.
- [ ] Through the proxy, these work: `git clone` over HTTPS, `npm install`, `pip install`, and Pi Roam's own outbound requests (`NODE_USE_ENV_PROXY=1`).
- [ ] The user inside can't change `/etc/pi` or the bridge plugin.
- [ ] A plugin dropped into the user's plugin folder does not load, and a source outside the allowed list is refused.

## 4. Start, stop, backup

- [ ] `pi-roam status` lists workers during a running task and none after it finishes (workers stop after about 5 minutes idle).
- [ ] A normal container stop is clean, and data is intact after 10 stop/start cycles.
- [ ] Cold start time over 10 runs: median and slowest.
- [ ] Backup of the stopped volume restores to a working instance, including stored secrets. The vault key sits next to the data folder.
- [ ] A session running during a stop recovers or fails visibly.

## 5. Memory

Median and highest of three runs:

| Situation | Memory |
|---|---|
| Caddy, `edge`, `manager`, `egress` idle | _to measure_ |
| Instance idle, one person connected | _to measure_ |
| Instance with one running task | _to measure_ |
| Shared instance, five people, three running tasks | _to measure_ |

Set the default limits in the plan from these numbers.

---

## 6. Approval gate (needed for Phase 2, does not block the MVP)

- [ ] A shell command from a member's agent pauses and shows up in the instance admin's inbox.
- [ ] The member can't approve it, although they are Admin of their own session.
- [ ] Approve runs exactly that command. A changed command asks again. Decline stops it.
- [ ] The request survives a restart of the instance.
- [ ] An unknown tool from a new plugin waits for approval by default.
- [ ] Can a second admin be required when the request comes from an admin's own session?

Try to get around it as a member:

- [ ] Commands called from inside the agent's scripts (code mode) and by subagents
- [ ] Reading or writing Pi Roam's data folder, the vault key or `server.sock` with the file tools
- [ ] Local MCP servers, project scripts and Git hooks
- [ ] Terminals, port forwarding, SSH hosts and the plugin tools
- [ ] Asking for a higher role for the agent (Pi Roam has a built-in request for that)

**Stronger option:** agent commands run in a second container or as another OS user, over Pi Roam's SSH machine support.

- [ ] Agents can be kept off the machine that runs the Pi Roam server.
- [ ] Commands there can't reach Pi Roam's data or `server.sock`.
- [ ] Extra memory and setup effort are acceptable.

---

## Results

| Check | Blocks | Status | Notes |
|---|---|---|---|
| 1. Shared login | MVP | Not started | |
| 2. OpenCode through egress | MVP | Not started | |
| 3. Locked-down container | MVP | Not started | |
| 4. Start, stop, backup | MVP release | Not started | |
| 5. Memory | Capacity claims | Not started | |
| 6. Approval gate | Phase 2 | Not started | |
