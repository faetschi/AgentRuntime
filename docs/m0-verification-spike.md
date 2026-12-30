# M0: checks before we build on an assumption

**Rule:** if check 1, 2 or 3 fails, stop and change [the plan](../PLAN.md) first. Record results in this file.

Use test accounts only. The key test needs a real OpenCode key from the project owner. Until then, use a fake AI server and mark real-model results as untested.

## Versions used

| Item | Value |
|---|---|
| Pi Roam | 1.12.0 (exact pin) |
| Node | 26.15.1 |
| Docker Engine | 29.9.2, Docker Desktop 4.96.3 |
| Host system | Windows 10 with WSL 2. **Not yet run on a Linux server.** |
| Caddy | 2, pinned by digest in `deploy/docker-compose.yml` |

---

## 1. Shared login (stop/go)

Two people use one instance through our login.

- [x] Pi Roam runs behind Caddy and `edge` over HTTPS, including its live connection (`/chord`).
- [x] Local host names: Pi Roam refuses `*.localhost`, so `edge` rewrites the host to a fixed internal name.
- [x] The bridge plugin loads from a root-owned folder through `/etc/pi/pi.json`.
- [x] Alice and Bob sign in with a signed note and get their roles (end-to-end test, and in Chrome).
- [x] An expired, reused or altered note is refused, and so is a note made for another instance.
- [x] Someone who is not a member gets nothing, even with a valid Pi Roam sign-in token.
- [x] Bob is removed: his open connection closes within a second, and he can't come back.
- [x] Bob is removed while the instance is stopped: his Pi Roam sign-ins are ended at the next start, before anyone is let in.
- [x] The first-start owner is a service account. Pi Roam does write a one-time owner link to its container log at each start. Only someone with Docker access on the server can read it, and `edge` blocks it from outside.
- [x] Decided: instance admins become Pi Roam Admins, not owners. Pi Roam lets only an owner create owners.

## 2. OpenCode through egress (stop/go)

- [x] `/etc/pi/models.json` points `opencode` (and `opencode-go` if used) at `egress`, with the token read from a file.
- [x] Each API style sends the expected path and key header: OpenAI completions, OpenAI responses, Anthropic, Google.
- [x] A task with a tool call completes, and answers stream without being held back. Also with Claude Haiku 5.5: write code, see the test fail, fix it, commit.
- [x] A wrong or missing token is refused. One instance's token does not work from another instance's network.
- [x] The real key is nowhere in the instance: environment, processes, files, logs.
- [x] Prompt caching works with a real Anthropic key: from the second request on, most of the input came from the cache.

## 3. Locked-down container (stop/go)

- [x] Runs as non-root with all capabilities dropped, `no-new-privileges`, and memory and process limits.
- [x] The network is `--internal` with gateway mode `isolated`.
- [x] From inside, these all fail: direct internet, host, another instance, `manager`, private addresses, `169.254.169.254`, and a public name that resolves to a private address.
- [x] DNS lookups for outside names don't leave the instance except through `egress`.
- [x] Through the proxy, these work: `git clone` over HTTPS, `npm install`, `pip install`, and Pi Roam's own outbound requests (`NODE_USE_ENV_PROXY=1`).
- [x] The user inside can't change `/etc/pi` or the bridge plugin.
- [x] A plugin dropped into the user's plugin folder does not load, and a source outside the allowed list is refused.

## 4. Start, stop, backup

- [ ] `pi-roam status` lists workers during a running task and none after it finishes (workers stop after about 5 minutes idle).
- [ ] A normal container stop is clean, and data is intact after 10 stop/start cycles.
- [x] Cold start: 17-22 s from click to page with 2 CPUs, in about ten starts. Pi Roam builds its page at the first request after each start.
- [x] Backup of the stopped volume restores to a working instance. A full disk or damaged backup leaves the current data untouched. Stored secrets were not checked separately.
- [ ] A session running during a stop recovers or fails visibly.

## 5. Memory

Median and highest of three runs:

| Situation | Memory |
|---|---|
| Caddy, `edge`, `egress` idle | 21 + 8 + 7 MiB (one reading, `manager` not measured) |
| Instance idle, nobody connected | 165-185 MiB |
| Instance while building its page after a start | about 1.1 GiB peak |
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

## Results, 2026-12-28

| Check | Blocks | Status | Notes |
|---|---|---|---|
| 1. Shared login | MVP | **Passed** | Automated, and in Chrome |
| 2. AI through egress | MVP | **Passed** | Real tasks with Anthropic. OpenCode only with a fake server: it refused its free model with a usage limit |
| 3. Locked-down container | MVP | **Passed on Docker Desktop** | Repeat on the Linux server |
| 4. Start, stop, backup | MVP release | **Mostly passed** | Open: 10 stop/start cycles with a data check, a task running during a stop |
| 5. Memory | Capacity claims | Partly measured | Open: people connected, running tasks |
| 6. Approval gate | Nothing | **Rejected, 2026-12-29** | It does not protect members from each other: [shared-instances.md](proposals/shared-instances.md) |

The automated checks are in `test/e2e`. [setup.md](setup.md) says how to run them.
