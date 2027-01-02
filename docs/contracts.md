# Contracts between the parts

For developers: what `edge`, `manager`, `egress` and an instance agree on, in detail. Start with [How it works](how-it-works.md); the [plan](../PLAN.md) says why. Shared Go code: `internal/keys`, `internal/note`, `internal/managerapi`. Change the code and this file together.

In this file, "user" is a person with an account, and the roles `admin` and `member` are what the pages call Admin and User.

## Settings (environment)

What people set in `.env` is in [Commands and settings](reference.md#settings). Compose passes it on. The services check it when they start: a wrong value stops them, and their log names it. This is what is different inside:

| Variable | Used by | Meaning |
|---|---|---|
| `AGENTRUNTIME_SECRET` | edge, manager, egress | Every internal key is derived from it (`internal/keys`) |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` | edge, egress, gateway, image builds | Compose sets them from `AGENTRUNTIME_PROXY` and `AGENTRUNTIME_NO_PROXY`. egress accepts only `http://` and `https://` proxies. |
| `AGENTRUNTIME_TRUSTED_PROXIES` | caddy | Addresses whose `X-Forwarded-For` Caddy believes; it hands edge one client address |
| `AGENTRUNTIME_INSTANCE_IMAGE` | manager | Compose makes it from the registry and the version. Default `agentruntime-instance:dev` |
| `AGENTRUNTIME_COMPANY_AI` | manager | `1` when `OPENCODE_API_KEY` is set. The manager needs only to know that. |
| `AGENTRUNTIME_OPENCODE_PLAN` | manager, egress | Provider of `OPENCODE_API_KEY` |
| `AGENTRUNTIME_DEFAULT_MODEL` | manager | See `/etc/pi/pi.d/default-model.json` below |
| `AGENTRUNTIME_DB` | edge, commands | SQLite file, default `/data/agentruntime.db` |
| `AGENTRUNTIME_MANAGER_URL` | edge, commands | Default `http://manager:8081` |
| `AGENTRUNTIME_KEYS` | key commands | Folder of the AI key file, default `/keys` |
| `AGENTRUNTIME_OPENCODE_URL` | egress | For tests: another server in place of OpenCode |

## Containers, ports, networks

| Container | Listens on | Networks |
|---|---|---|
| `agentruntime-caddy` | 80, 443 (published) | `public` |
| `agentruntime-edge` | 8080; the portal only for Caddy | `public`, `control`, `keyadmin` (internal), every instance network |
| `agentruntime-manager` | 8081 | `control` (internal) |
| `agentruntime-egress` | 3128 (proxy), 3129 (AI and key management) | `outbound`, `gateway`, `keyadmin` as `egress-admin`, every instance network as `egress` |
| `agentruntime-gateway` (optional) | 8080, published on `127.0.0.1:8090` | `gateway` only |
| `ar-i-<id>` | 8799 | `ar-n-<id>` only |

- Instance network: `--internal`, `com.docker.network.bridge.gateway_mode_ipv4=isolated`, IPv6 off, explicit `/29`.
- The instance user's home, `/home/pi`, is a volume `ar-v-<id>--<random>` (`ar-v-<id>` if it is from before 2027), see [Volumes](#volumes). `/tmp` is a volume `ar-t-<id>-<made at>`. `/var/tmp` is a link to `/tmp`, `/run/lock` is root's: apart from `/dev/shm`, which is memory, the user writes only to these two volumes.
- Everything the manager makes carries the label `agentruntime.instance=<id>`.
- The manager attaches `edge` and `egress` to every running instance's network, repairs that when either was recreated, and detaches them when the instance stops.
- Instances can reach `edge:8080`. `edge` answers the portal host only to the address that the name `caddy` resolves to, and only from there believes `X-Forwarded-For`. Everyone else gets 404 there. Instance hosts need their session cookie from anywhere.
- One address may have 16 connections to `edge` open, except Caddy's, which has no limit. `edge` looks Caddy's address up once a second. Request headers may have 64 KB, at Caddy too, and the headers of an instance's answer 16 KB, else 502.
- With a company proxy, `egress` still refuses other ports, private addresses, names that resolve to one here, single-label names, internal endings such as `.local` and `.internal`, a dot at the end, characters outside plain ASCII and numeric spellings of addresses. A name that does not resolve here goes to the proxy, which then decides. Names in `NO_PROXY` are connected directly and must resolve to public addresses.
- **The manager is as powerful as root on the server,** because it has the Docker socket. It also mounts the key volume read-only, to learn each instance's provider, so it can read every named AI key. Treat it as trusted with everything.

## Manager API

`Authorization: Bearer <Secret.Manager()>`, JSON. Types and client in `internal/managerapi`. Calls for one instance run one after another. A call still waiting for its turn is dropped when its caller goes away; one that began is finished, or given up 10 minutes after its turn came, `backup` and `restore` after 6 hours. IDs must pass `keys.ValidInstanceID`. No call takes container settings.

| Call | Does |
|---|---|
| `POST /v1/instances/{id}/ensure` | Creates and starts as needed, answers once `GET /` on port 8799 answers. 503 `capacity` at the limit, 503 `disk` when the disk is nearly full, 503 `network` when the subnet pool is used up, 503 `restore` as explained under [Volumes](#volumes). If Pi Roam does not answer, that is an error, and the instance is stopped only if this call started it. |
| `POST /v1/instances/{id}/ensure?running=1` | The same for an instance that runs, and starts none: one that was stopped before this call's turn came stays stopped. `edge` uses it for everyone who may not start an instance that was stopped on purpose. |
| `POST /v1/instances/{id}/stop` | Clean stop, up to 90 s |
| `GET /v1/instances` | Every instance that has a container, by ID, with one look at Docker; a missing one is stopped. No start time, no workers. |
| `GET /v1/instances/{id}` | State and start time, without waiting for other calls. With `?workers=1` also the number of session workers and of programs besides Pi Roam. A shell in a terminal that waits for input is no program, nor is `pi-env`, which holds the terminals. |
| `DELETE /v1/instances/{id}` | Removes container and network, and in the background the `/tmp` volume. Keeps the home. |
| `GET /v1/usage?id=…&id=…` | By ID, for each that has volumes: `{"home", "tmp", "busy"}`, each volume `{"used", "files", "limit", "enforced"}`. Counts every file, at most 2 minutes for each instance, in the order of the ids, without waiting for calls that change an instance. After 3 minutes it begins no new count: the rest have `"skipped": true` and empty sizes, which says nothing about them. `used` (bytes) and `files` are -1 when the count did not come to its end, unless what it saw is over the limit already. Counting a volume ends with the first file over its limit, so then both are at least that. `busy`: a call is going on, a backup or restore among them. |
| `POST /v1/instances/{id}/usage` | The same for this one, `{"home", "tmp", "busy"}`, with its programs held (`docker pause`) while it is counted, at most 2 minutes. If the manager is cut off meanwhile, it lets them go on when it is back. |
| `POST /v1/instances/{id}/backup` | Stops, saves the whole home as `<id>-<UTC time>.tar.gz`, starts again if it was running. 503 `disk` when the disk is low or gets there meanwhile, 503 `restore` like `ensure`. 400 when a path in the home is longer than 4,093 bytes: `tar` would save it but could not unpack it. |
| `POST /v1/instances/{id}/restore` | Stops, fills a new volume and makes it the home. Removes the container. 503 `disk` when the disk is nearly full or gets there meanwhile. An error means that nothing was changed. |
| `DELETE /v1/instances/{id}/volumes/{name}` | Removes one of the instance's volumes for good, in the background. 400 if a container uses it. |
| `GET /v1/health` | By ID, the running instances as measured last, see [Health](#health). Answers at once, asks neither Docker nor an instance. |
| `POST /v1/instances/{id}/answer` `{"ok", "ms"}` | From `edge`: how the instance answered just now. Measures its memory. Waits for no other call. |
| `GET /v1/limits` | `{"maxRunning", "diskFree", "diskTotal", "filesFree", "filesTotal"}`: bytes, and how many files the disk has room for. Both values of a pair are 0 when not known; btrfs has no number of files. |

The disk is "low" with less than 10% free, at most 10 GB, or less than 10% of the files it has room for, at most 1,310,720 (one for each 8 KB of 10 GB). It is "nearly full" at half of each: 5%, at most 5 GB or 655,360 files. Running instances go on then. On XFS, which makes room for files out of free space, that total shrinks as the disk fills, but stays far above these levels until the free space is below its own level too, or files have used up the share of the disk they may take (25% up to 1 TB).

**Disk limit.** A volume is made with the driver option `size` where Docker can do that (XFS with `pquota`), and without it where Docker answers `no quota support`, and only then. An existing volume keeps what it was made with. Docker puts no limit on a volume that has the name of a limited one it had since it started, so every volume gets a name none had before, and `enforced` is read from the filesystem (`df` then shows the limit). Docker's `system df` leaves out volumes with options, so the manager counts the files itself, in a container `ar-du-…` for each instance, four at a time for all calls together (label `agentruntime.measure`, 1 GB of memory), that sees the volumes' folders read-only. `limit` is the volume's own when enforced, else the setting.

A volume may hold one file for each 8 KB of `limit` (`managerapi.BytesPerFile`). Docker can't set that, so only `edge` acts on it, as below. 8 KB is less than files take on average, measured on disk: 10 KB in `node_modules`, 14 to 17 KB for Go, Python and the whole instance image. So normal work reaches the size first.

XFS counts by project ID, and a new file gets its folder's. A file's owner may change both with `ioctl`, so instances may not (see Hardening), and `edge` goes by what was counted, also for an enforced volume.

### Volumes

**Which one is the home.** The manager has one file of its own, `/state/discards.json` in the volume `agentruntime_manager`: the names of the volumes to be removed. An instance's home is its one `ar-v-` volume (label `agentruntime.instance`) that is not in that list. If there is none, the next start makes one.

**Restore.** The manager puts a new name on the list, makes that volume, fills it from the backup, removes the instance's container, and then writes the list once more, with the old home on it instead of the new one. That write is the switch: before it the old data is the home, after it all of the new. So a new `AGENTRUNTIME_INSTANCE_DISK_GB` reaches an instance's data with a backup and a restore. What is on the list when the manager starts is removed, whatever cut it off, but not a volume that an instance's container uses: the manager never lists one, so an older version, which doesn't know the list, has worked in it since. It then counts as a second home. No container marks or locks anything, so `docker container prune` does no harm.

**The file.** It is replaced as a whole (written beside, synced, renamed). It needs no backup, and one from an older day must not be put back. Missing or damaged, it counts as empty, which matters only where a restore or removal was going on. Such an instance has two homes then; where it has only one, and a container that was filling or emptying it is still there, the manager adds an empty one. With two homes nobody can tell which one is whole, and `ensure` and `backup` answer 503 `restore` until a restore has replaced both or one was removed. Nothing is deleted meanwhile. If the file is there but can't be read, the manager does not start.

**From versions until 2026-12.** They restored inside the home, and a container `ar-h-<id>` told of a restore that was cut off. When the manager starts, it gives such an instance a second, empty home, which keeps it closed as above, and restores the same backup again. It also finishes a `volume rm` that was cut off.

**Removing.** People can nest millions of folders in each other. Docker removes such a volume only after minutes or not at all, and nobody can make or remove a volume meanwhile. `rm` and `find -delete` would take hours or days. So the manager empties a volume first, in a container `ar-rm-…` (same label and memory as for measuring) that moves the folders in each folder to the top before it deletes it, and calls Docker only for an empty one. That happens in the background: for volumes on the list, and for the `/tmp` of earlier containers. One that is left, because that failed or was cut off, is tried again when the manager starts and at the instance's next new container, restore or deletion; the manager's log names it.

**Scripts over a home.** Backup and restore run in a container `ar-h-…` with the same label, 4 GB of memory and 5 hours at most. A backup is stopped when the disk gets low, a restore when it gets nearly full. What a backup had written when it was cut off (`*.tmp`) is deleted at once or when the manager starts.

When a stopped instance starts and its image or settings changed, its container is recreated (volume kept). A running one is never replaced.

### Health

The manager is not on the instances' networks, so `edge` asks: `GET /` on port 8799 of every running instance, every 30 seconds, spread over that time, a new connection each, 10 seconds at most. An answer below 500 counts. It is no use of the instance: it starts nothing in it, is not in its log, and the idle stop does not see it. An exec would count as a program there. `edge` tells the manager, which then asks Docker for the start time and the memory. Nothing is restarted.

- An instance does not answer if `checkedAt` is later than `answeredAt`, both of this run. Empty `checkedAt`: not known yet, up to 30 seconds after a start, and longer while it can't be asked. If `checkedAt` is more than about a minute old, nobody could ask: `edge` or its way to the instance is the trouble.
- A stop, backup, restore, delete, removal of a volume or measurement with the programs held (`docker pause`) takes the instance out of the answer until it is asked again. During an `ensure` a missing answer counts only if this run has answered before.
- `memory` is what the kernel counts for the container without its file cache (`inactive_file` and `active_file`; `docker stats` leaves out only the first). The kernel's own memory for files stays in. `memoryLimit` 0: not measured.
- `outOfMemory` comes from Docker's `oom` events, so also when only a program in the instance was killed, not which one. With cgroup v2 it also counts when the whole server ran out of memory and Linux killed something in the instance. It stays after a restart; compare it with `startedAt`. If the instance itself ended within 10 seconds of that, by no call and with an exit code other than 0 and 143, the list also has it while it is stopped, with `ended`. A manager that starts sees only what is left of Docker's last 256 events of any kind, so it may not know of an earlier one.

## What the manager puts into an instance

Written into the container before it starts, owned by root, readable by all, not writable by the instance user:

| File | Content |
|---|---|
| `/run/agentruntime/bridge-key` | `Secret.Bridge(id)` |
| `/run/agentruntime/llm-token` | `Secret.LLMToken(id)` |
| `/etc/pi/models.json` | Only if the instance has a company AI key, see below |
| `/etc/pi/pi.d/default-model.json` | Only with `AGENTRUNTIME_DEFAULT_MODEL`: the model of new chats, or `null` (Pi Roam's choice) where the key doesn't offer the provider |

Environment: `AGENTRUNTIME_INSTANCE=<id>`, `HTTP_PROXY` and `HTTPS_PROXY` (and lower case) `=http://egress:3128`, `NO_PROXY=localhost,127.0.0.1,egress`, `NODE_USE_ENV_PROXY=1`.

Hardening: non-root user, all capabilities dropped, `no-new-privileges`, init process, memory limit with no extra swap, CPU and process limits. While an instance starts, it may use twice its CPU limit, one instance at a time and if the server has so many CPUs; `ensure` takes that back before it answers, so before anyone gets in. After a manager that was cut off meanwhile, its repair loop does.

AgentRuntime's own services have `oom_score_adj` -500, so when the whole server runs out of memory, Linux kills in the instances first. No process of an instance may have a score below 0: its programs could take it too, and with -1000 one of them can hang the whole server.

The seccomp profile is Docker's default (from `github.com/moby/profiles/seccomp`, so the version is AgentRuntime's and not the server's) without the `ioctl` commands `FS_IOC_FSSETXATTR`, `FS_IOC_SETFLAGS` and `FS_IOC32_SETFLAGS`. They fail with `EPERM`, so `chattr` does not work in an instance. The newer `file_setattr` is not in the default profile either.

The image brings `/etc/pi/pi.json` and the bridge plugin in `/opt/agentruntime/plugins/bridge`, both owned by root, and starts:

`/usr/local/bin/agentruntime-start`, which runs `pi-roam server --host 0.0.0.0 --port 8799 --public-host pi.agentruntime.internal`. Pi Roam can't start on a full disk, so the script first empties a nearly full `/tmp` and, where the home is limited, removes `~/.agentruntime-spare`; once Pi Roam answers, it takes up to 64 MB of the home for that file again.

Pi Roam builds its page with esbuild at every start, which is most of the time a start takes and can't be done beforehand. The image sets `GODEBUG=containermaxprocs=1`, so that esbuild, a Go program, starts as many threads as the instance has CPUs and not as many as the server has.

The policy's `allowSources` names one folder, `/opt/agentruntime/optional/maui`: a plugin that is off until someone in the instance installs it. Every other source is refused. That is no wall against a member with a shell: Pi Roam keeps a link to an installed folder in the home, and code the link is pointed at runs in Pi Roam's server until its next start. Such a member could already run code there with Node's debugger, as the server has the same OS user.

## Edge and Pi Roam

- Pi Roam refuses `localhost` names, so `edge` always sends `Host: pi.agentruntime.internal`. A request's `Origin` must be the instance's public origin and becomes `https://pi.agentruntime.internal`. Any other `Origin` is refused. In responses, `edge` turns the internal address back into the public one in `Location` and `Content-Security-Policy`.
- The page keeps a Pi Roam token in the browser and sends it itself: `Authorization: Bearer`, or the WebSocket subprotocols `pi-roam, pi.token.<token>` on `/chord`. `edge` passes these on unchanged.
- `edge` never forwards its own cookies.
- `edge` answers 404 for `/_pi-roam/sign-in/owner` and `/_p4/sign-in/owner` and everything below: Pi Roam writes a one-time owner link to its log at each start.

### Bridge plugin

Under `/_pi-roam/sign-in/agentruntime/`. Notes come from `internal/note`, live 60 seconds and work once.

| Route | Does |
|---|---|
| `GET /` | Page that takes a login note from the address fragment, signs in and opens `/` |
| `POST /` `{"note"}` | Signs the person in as `sub`, with role `admin` (Pi Roam Admin) or `member` (Editor). `project` in the note: see below. Answers `{"token"?, "open"?}`: `open` is the page to go to instead of `/`. If the browser was signed in as them already, their name in Pi Roam becomes the one in the note, unless they chose another there (table `names`). |
| `POST /sync` `{"note"}` | Ends sign-ins and access of everyone not in the note's `members`, closing their connections, and sets everyone else's role by its `admins` and `projects`. Answers `{"ok", "limited"}`, the number of people whose rights are limited now. |

`sub` is the AgentRuntime user ID, never the user name, so a reused name is a different person.

**Limited rights** (`instances.limited_users`, off by default). The sync note then has `projects`, for each member who is no admin the name of their own project, by user ID; the login note has `project`. Without these fields nothing is limited. A bridge from before them ignores them and answers without `limited`: `edge` then logs that the instance must be stopped once. A name is the display name, with the user name in brackets if several members have the same.

- Such a person is Participant at the top of Pi Roam and Admin of a project of their own, right below the top, working in a folder of its own in `~/people`. The bridge makes it at the next sync, or at their first sign-in, and opens it after signing in.
- Whose project is whose is in the bridge's table `projects` in Pi Roam's store, by user ID, so it goes with the home volume through restarts, updates, backups and restores, also into another instance.
- Pi Roam makes whoever makes something its Admin. The bridge takes that role from limited people on things at the top, except documents, boards and widgets, as these are settings that reach everyone's chats. It leaves chats and projects, and roles that somebody gave. The table `taken` remembers them: when the person is no longer limited, the bridge gives them back, unless somebody changed the person's role there meanwhile.
- An archived project is restored, a deleted one replaced. It is renamed with the person only while it has the name the bridge gave it.
- If the project can't be made or opened, the person is Editor at the top as without limits, and the instance's log says so. The next sync or sign-in tries again.
- It protects from accidents only: everyone in an instance is the same OS user.
- Who may do what then is tried in `plugins/bridge/test/rights.mjs`, by the plugin's tests and by `test/e2e`. If it fails after a Pi Roam update, check what is still protected.

`edge` calls `sync` after every start before letting anyone in, and whenever the members, their roles, `limited_users` or, with it, a name changed while running.

## Company login

OpenID Connect authorization code flow with PKCE, on the portal host only. `edge` needs to reach the provider.

| Route | Does |
|---|---|
| `GET /oidc/login` | Starts a login: `nonce`, PKCE verifier and expiry (10 minutes) in the cookie `__Host-agentruntime-login-<state>`, encrypted. `edge` keeps nothing. A link, not a form: Chrome applies `form-action` to redirects after a form post. |
| `GET /oidc/callback` | Opens the cookie of this `state` and deletes it, exchanges the code, checks the ID token, starts a portal session |

- Nothing is kept for a started login, so starting logins without end fills no memory and pushes nobody out. A browser holds the newest 5, one per tab. The cookie key is made at start: restarting `edge` ends started logins.
- Login CSRF: the callback works only in the browser that holds the cookie for its `state`. The state is bound into the encryption, and `__Host-` keeps instances from planting cookies.
- Replay, without memory: the answer deletes the cookie, and a kept copy is useless because the provider redeems a code once, bound to the PKCE verifier; the ID token is bound to the nonce.
- Mix-up: an `iss` in the answer must be the configured issuer.
- Until a person is known, failures go to the service log only, never to the audit log.

- A person is the pair of issuer and subject (table `identities`). Name and email never link them to an existing user. Their user has no password.
- The first login creates the user and, if set, the personal instance, in one transaction.
- A refresh token is stored per portal session (`refresh_tokens`), AES-GCM with `Secret.RefreshTokens()`, bound to the user ID. `edge` uses each at most every 15 minutes, counted from when the check is really made. `invalid_grant` ends all of that user's sessions. Any other failure leaves the session to run out (12 hours).
- At start, `edge` ends the sessions that the settings no longer allow: company users of another issuer, and local users when local login is off.
- The database's `PRAGMA user_version` counts the schema migrations in `internal/store`.

### Opening an instance

1. `POST https://<domain>/open/<id>` with a portal session: membership check, then in the background `ensure` and `sync` if needed, one attempt per instance at a time. If that takes more than a second, the answer is a "Starting" page that reloads `GET /open/<id>` after 2 seconds, without scripts. That request waits for the end of the start, 30 seconds at most, before it answers with the same page. A `GET` never starts anything; without a start from the last minute it goes to the portal. A failure (full, disk, other) is shown, and the reloading stops.
2. When ready, a small page posts a form with the ticket to `https://<id>.<domain>/_agentruntime/enter`, which only accepts a POST whose `Origin` is the portal. A ticket sent to someone else is therefore useless. A redirect would not do: Chrome then sends `Origin: null`. The ticket is random, stored hashed, works once, within 60 seconds.
3. That sets the instance cookie (host only, `Secure`, `HttpOnly`, `SameSite=Lax`) and redirects to the bridge page with a login note in the fragment.
4. Every later request needs that cookie, an enabled user and a current membership. Open connections are checked again at least once a second.
5. A page visit without a valid cookie goes to the portal. Anything else gets 401. A new role ends the person's sessions in that instance, and their portal page says so until they open it again (`role_changes`).
6. A page visit starts a stopped instance, with the same "Starting" page, which reloads itself. So does a page that was left open and wants its live connection back, see [below](#open-pages-after-a-stop). Anything else gets 503. Neither starts an instance that was stopped on purpose: that takes opening it in the portal.

`https://<domain>:443` is the same as without the port.

### Restarts and stops

- After a restart or stop, no request may reach the new run before `edge` synced the member list to it. The admin page and the commands may be another process, so they mark the instance in the database (`instances.run`, odd while it goes on) around every stop, restart, backup and restore. Then `edge` asks the manager again before it lets anything through. If the manager gave no answer (the action was cancelled or killed, or the connection broke), it may still be at it, so the mark stays odd. That costs one `GET /v1/instances/<id>` per request, until the next stop, backup, restore or restart of that instance that the manager answers. A restart that is tried again and finds its run ended also ends its own mark, unless something else was or is changing the instance, or `edge` restarted in between.
- A run is confirmed once the manager named it and `edge` synced the member list to it. Requests to a confirmed run never wait for the manager; access is read from the database each time. A page visit, and the check of `keep_running` instances every 15 seconds, asks the manager whether the run is still the same, for 3 seconds at most. Without any answer `edge` goes on with the confirmed run and does not ask again for 10 seconds. An error the manager answers with is shown to that page visit as 503. After a stop or restart, changed members or rights, or a request the instance did not answer, the run is no longer confirmed: requests get 503 until the manager has answered. If it then can't check a running instance (`ensure` fails with `internal` or without an answer), for example because the programs there use up all its processes, `edge` goes on if the sync works and the manager still names the same run. Every other refusal counts.
- An instance stops after the idle time when no connection is open, no session worker runs and no other program does. Programs, unlike workers, hold it for at most 12 hours after the last request or connection, counted anew when `edge` restarts. If the workers or the programs can't be read, it stops after three idle checks in a row without a connection. `keep_running` instances are never stopped.
- Programs are what `ps` shows besides Pi Roam, its `pi-env`, finished ones (`<defunct>`) and shells that wait for input in a terminal: started without a command or script, and nothing started from them. A loop typed into a shell that starts no program looks the same and does not count.
- At the running limit, `edge` stops the longest-unused instance that has no connection for at least a minute, no worker, no other program (counted as above) and no `keep_running`, then tries once more. An instance in backup keeps its place.
- `edge` reads states for lists and idle checks with one `GET /v1/instances`.
- While less than 10% (at most 10 GB) of the disk is free, or less than 10% (at most 1,310,720) of the files it has room for, `edge` looks for running instances over their disk limit, in bytes or files, a minute after the last look ended. Those known to be over it are measured first, then those whose last turn is longest ago. It stops them, the one furthest over its limit first, until there is room, also `keep_running` ones; the audit log says `stop over its disk limit`. One that is `busy` is left. One that could not be measured goes on, and the log and the admin overview name it, also if only its turn did not come. After three looks that tried and failed it is measured with its programs held (`POST …/usage`): it goes on if it is under its limit, and is stopped if it is over it or can't be counted even then (`stop with files that can't be counted`). Such a one is not started either while the disk is low. A stopped one over its limit is not started meanwhile; a start waits at most 20 seconds for the measurement, one instance after the other, and then goes ahead. Restarts after disabling or removing someone and after a backup are not checked; the next look stops them.

### Open pages after a stop

A page whose connection ended makes it again on `/chord`, after 5 seconds at most and at once when the computer wakes up, for as long as it is open. At the same time it asks `/_chord/web/base` for the version of Pi Roam's code, and loads itself again if that is another one. Text that was not sent is in the browser's storage and survives that.

- **It brings the instance back** after an idle stop, making room, a crash or a reboot of the server. That takes the WebSocket request itself, with a valid instance session and the instance's own `Origin`. It then goes the same way as a page visit: nobody gets to the new run before the member list was synced to it.
- **Not after a stop on purpose:** `instance stop`, a restore or a stop over the disk limit, unless the instance is set to keep running. The audit log's last start or stop of the instance tells, so a restart of `edge` changes nothing. While `instances.run` is odd, the page waits: a backup brings the instance back itself.
- **It makes no room:** it may come from a forgotten tab, and nobody can tell. At the running limit it stops no other instance.
- **The page shows why:** if the start was refused (on purpose, no place, disk, network, restore), `edge` answers the question for the version with `"stopped"`. The page then loads itself again, and gets the reason with a link to the portal. That visit makes no room either: for 2 minutes the refusal stands for page visits, not for the portal. Such a page no longer tries.
- **Not for ever:** an instance session lasts 12 hours at most, and after that a page wakes nothing. An instance that ends again is started again for an open page only a minute after its last start.
- **Not all at once:** open pages start two instances at a time, as a start takes much memory. The others try again within seconds. The manager's running limit holds as for every start.

A question that was sent, but had not reached Pi Roam's server when the instance stopped, is only in the page. It is lost if the page is loaded again.

### Password login

The portal checks four passwords at once, and at most three for one client address (the last `X-Forwarded-For` entry from Caddy, the /64 for IPv6). So one address can't keep everyone waiting. Where Caddy sees one address for all (Docker Desktop), or against many addresses, this does not help. A user name is slowed after 5 failures, up to 30 s.

## Egress

**Port 3128, proxy.** `CONNECT` and plain HTTP. Looks up the name itself, refuses the request if any address is not public, and connects to the address it checked. Ports 80 and 443 only.

**Port 3129, AI.** Token from `Authorization: Bearer`, `x-api-key` or `x-goog-api-key`. It must verify, and the caller's address must be that instance's container. The token is replaced in the same header, the rest passes unchanged, and answers stream.

Only `POST`, and only these exact paths below a provider: `/v1/messages`, `/v1/messages/count_tokens`, `/chat/completions`, `/responses`, `/responses/compact`, `/systemone` and `/models/<model>:generateContent`, `streamGenerateContent` or `countTokens`. Nothing lists, reads, cancels or deletes what is stored under a key.

Responses requests, and the gateway's Anthropic and OpenAI requests, are read whole (32 MB and 1000 names in the outer object at most), checked, and forwarded byte for byte. On Responses, `previous_response_id`, `conversation` and `background` are refused.

Per instance: 256 tunnels and plain HTTP requests, 64 AI requests, 1024 connections at once. The headers of an answer may have 32 KB, else 502. That does not concern HTTPS through a tunnel, which `egress` can't read.

`/etc/pi/models.json` in the instance:

```json
{ "providers": { "opencode": { "baseUrl": "http://egress:3129/opencode", "apiKey": "!cat /run/agentruntime/llm-token" } } }
```

Pi Roam takes one address per provider, but OpenCode has one per API style. `egress` picks it from the path.

| Path after `/opencode` | Goes to `https://opencode.ai/inference` + |
|---|---|
| `/v1/messages`, `…/count_tokens` | `/anthropic/v1/messages…` |
| `/chat/completions`, `/responses`, `/responses/compact` | `/openai/v1/…` |
| `/models/<model>:<method>` | `/google/v1beta/models/…` |
| `/systemone` | `/systemone/v1/systemone` |

### AI keys

An instance uses one key at most, and a key may serve many instances (`internal/aikeys`). Keys and assignments are in `/keys/ai-keys.json`, on a volume that `egress` can write and the manager can only read, to learn the provider. The file is read for every request, so a change works at once. An unassigned instance uses `OPENCODE_API_KEY`. If the file can't be read, requests are refused and never use another key.

The provider in `models.json` is also the first part of the path. `opencode-go` goes to `https://opencode.ai/inference/go` in the same way. `anthropic` goes to `https://api.anthropic.com`, for `/v1/messages` and `/v1/messages/count_tokens` only.

### AI key management

On port 3129, for `edge`'s admin page, at `http://egress-admin:3129`, a name only the `keyadmin` network has. `Authorization: Bearer <Secret.KeyAdmin()>`, JSON; anything else gets 401, as instances reach this port too. Types and client in `internal/aikeys`. No call returns a key.

| Call | Does |
|---|---|
| `GET /_agentruntime/keys` | `{"defaultProvider", "keys": [{"name", "provider", "instances", "use", "budget", "tokens", "noPrice", "priceUnknown", "budgetError"}]}`. `defaultProvider` is empty without `OPENCODE_API_KEY`; the entry `none` lists the instances with no key. For `budget` and what follows see [AI gateway](#ai-gateway). |
| `POST /_agentruntime/assign` `{"instance", "key"}` | Assigns a key, `default` or `none`. Answers `{"reopen"}`: whether a running instance must be stopped and opened again. |
| `POST /_agentruntime/save` `{"name", "key": {"provider", "secret", "use"}, "replace"}` | Creates a key; 400 if the name exists. With `replace`, replaces it; 400 if it does not. |
| `POST /_agentruntime/remove` `{"name", "inUse"}` | Deletes a key. `inUse` must name exactly the instances that use it, or it is 400 and nothing changes. They get `none`. |

A change that `egress` refuses is 4xx. After 5xx or no clear answer it may have been made.

## Admin page

On the portal host, under `/admin`, for platform admins (`users.admin`, set by command only). Anyone else who is logged in gets the same 404 as for an unknown page. Without a valid session every address there answers 401 with the login page, also an unknown one; a form sent then does nothing and says so. The flag and "not disabled" are read on every request. The portal's rules apply: changes are `POST` with the portal's `Origin`, `no-store`. Only these pages have a script, `/_agentruntime/admin.js`, and for it their policy has `script-src 'self'; connect-src 'self'`. Every form works without it.

| Page (`GET`) | Changes (`POST`) |
|---|---|
| `/admin` | |
| `/admin/people?q=`, `/admin/new-person` | `/admin/people` |
| `/admin/people/{name}`, `…/disable` (confirm) | `…/disable`, `…/enable`, `…/password`, `…/instances`, `…/rename`, `…/delete` (confirm) |
| `/admin/instances`, `/admin/new-instance` | `/admin/instances` |
| `/admin/instances/{id}`, `…/stop`, `…/backup` (ask first) | `…/rename`, `…/members`, `…/stop`, `…/backup`, `…/keep-running`, `…/limited-users`, `…/key` |
| `…/members/{name}/remove`, `…/delete` (confirm) | the same address |
| `/admin/keys`, `/admin/keys/{name}` | `/admin/keys`, `/admin/keys/{name}/instances` (assign) |
| `/admin/new-key`, `/admin/keys/{name}/replace`, `…/delete` (confirm) | the same address |
| `/admin/audit?person=&instance=&page=`, `/admin/help` | |
| | `/admin/check` (what is wrong with a field; changes nothing) |

With `Accept: application/json`, which only the script sends, a `POST` answers `{"done", "message"}` in place of the redirect, or `{"error"}`. Something is saved only with `done`. A page as the answer is a question, such as before taking away the last Admin. `/admin/check` takes `field` (`id`, `name`, `display`, `user` or `key`) and `value`, and answers `{"message", "suggest", "old"}`. With `X-Refresh` a page is asked for by its own script, every 15 seconds, or every 2 while an action runs, and not while the tab is hidden or in use: it is the same page, but starts no measurement of the disks. The forms use the same checks, so the browser has no rules of its own but the shortest and longest password, which the page names.

The instance pages show each instance's disk use, limit and whether the server enforces it. They never wait for a measurement: `edge` shows the last one with its age, and starts a new one in the background if it is older than a minute.

Creating or replacing a key needs the admin's own password, slowed down like a login, or for a company user a login at most 10 minutes old. `edge` hands the key to `egress` and keeps it nowhere. The audit log has `key create`, `key replace` and `key delete` with the name, and before each a `key try …`, so that a change whose answer got lost is not without an entry; the commands in `egress` are not in it.

The keys page can release the assignment of an instance that no longer exists, and nothing else for it. Deleting on the page releases it too; if that fails the deletion still happens and says so. The command can't reach the key file and prints the command to run.

Stop, backup, delete and the restarts after disabling, deleting or removing someone run in `edge` in the background, one at a time per instance, and are recorded in the table `jobs` as `waiting`, `running`, `retrying`, `done` or `failed`. While one runs, further stops, backups and deletes are refused; restarts wait. A restart after someone lost access is recorded in the same transaction. If it can't end the run it found, it is `retrying`: `edge` tries again after 2 seconds, then after twice as long each time, at most 5 minutes, until that run has ended or the instance is deleted. In between, other actions go ahead. It leaves a run that began after the one it found alone. If the first try could not read which run there was, the run a later try finds counts, which can be a newer one. At start, `edge` runs unfinished restarts and deletes again, waiting as long as the manager isn't there, and marks the others failed. `instance backup` on the command line records there how it ended, so the overview also names a failed nightly backup.

The commands and the page share `internal/store` and `internal/actions`. The audit log names the acting admin; commands are `command line`. User names are written in lower case, as stored.

### AI gateway

A key of provider `gateway` holds a virtual key of the gateway (Bifrost) and `use`: `anthropic`, `openai`, `google`, or `<gateway provider>/<model>`. `egress` sends it to the one fixed address `http://agentruntime-gateway:8080`, on the passthrough routes only, which forward the bytes unchanged. That address is private, so the proxy on port 3128 refuses it.

| Path after `/gateway` | Goes to the gateway |
|---|---|
| `/anthropic/v1/messages`, `…/count_tokens` | `/anthropic_passthrough/v1/messages…` |
| `/openai/chat/completions`, `/openai/responses`, `…/compact` | `/openai_passthrough/v1/…` |
| `/google/models/<model>:generateContent`, `streamGenerateContent`, `countTokens` | `/genai_passthrough/v1beta/models/…` |

The key's `use` is enforced, and a streamed Chat Completions request needs `stream_options.include_usage`, so that its use is counted. Everything else is 404, as are WebSockets. `x-bf-*` headers from an instance are removed. This allowlist matters: by default the gateway's passthrough would forward any provider path, admin ones too, with the real key.

`models.json` gets one entry for each of `anthropic`, `openai`, `google` (Pi Roam's own providers, so its whole model list), and one `gw-<name>` entry per other gateway provider, with the named models and the header `x-model-provider: <name>`.

For the key list, `egress` asks the gateway `GET /api/governance/virtual-keys/quota` for each gateway key, with that key in `x-bf-vk`. It asks for all at once, waits 2 seconds at most and keeps each answer, also a failure, for 30 seconds. Asking is no AI request: it costs nothing and is not in the request log. No instance can ask.

| In `budget` | Meaning |
|---|---|
| `limit`, `spent` | US dollars, as the gateway estimates them, at most about 40 seconds old. `limit` includes an amount added for a time. With `limit` 0 the key has no budget and **`spent` is unknown, not zero**. |
| `period` | As the gateway gives it: `1d`, `1w`, `1M`, `1Q`, `1Y`, `7d`, `never` and so on. |
| `resets` | When it starts again; missing if unknown or never. |
| `resetsExpected` | `resets` is what to expect, not certain, see below. |
| `partial` | The key has no budget for all its requests. This one is for a single provider or model, so the key may have spent more than `spent`. |

`tokens` is the key's token limit, missing without one. It has the same fields, with `limit` and `spent` in tokens. The gateway counts the sum of input, cached input and output with reasoning, on all the routes above, streamed or not, also for models without a price.

`noPrice` and `priceUnknown` are lists of `<gateway provider>/<model>` that money may not stop. They are only given with a `budget` that has a `limit`, and without a token limit for the whole key. Models with a token limit of their own or of their provider are left out. `noPrice`: models used since the budget's last start whose tokens cost $0; a price of 0 looks the same. `priceUnknown`: models in `use` of the company's own providers that were not used since. With a `partial` budget the gateway gives no use per model: `noPrice` is then missing, and `priceUnknown` has all of those models. The gateway gives no price itself without its admin password, which `egress` does not have.

`budgetError` is true, without a `budget`, when the gateway did not answer in time or refused the key (deleted, expired), or its answer was longer than 256 KB.

- **Several budgets or token limits:** the gateway gives those of the whole key, of its providers and of single models. `budget` is the one of the whole key that is nearest to its limit. Only if there is none, it is the nearest of the others, and `partial` is true. A provider's budget can therefore be used up while `budget` is not.
- **Not given:** budgets of the team or customer the key belongs to, although they can stop it too.
- **`resets`:** with "Align to calendar cycle" on, a budget starts again at midnight UTC on the first day of the month, week, quarter or year. Without it, which is the gateway's default, `1M` is **30 days counted from the budget's creation**. The gateway doesn't say which one applies, so `egress` tells by the budget's last start. If someone turns that setting **on or off** for an existing budget, `resets` can therefore be wrong until the budget's next start. For turned on, `resetsExpected` is true whenever that is possible, so also for each budget that never followed the calendar. For turned off, nothing marks it.
- **A new token limit** is different: the gateway puts it on the calendar only at its first start there. In its first period, until the calendar's next one begins, `resets` is that day and `resetsExpected` is true, as nothing says whether the limit follows the calendar.
- **The 31st:** with "Align to calendar cycle" on, Bifrost 2.10.0 does not enforce a token limit of `1M` once 30 days have passed since its last start, so not on the 31st. `spent` goes on counting, and the key's pages say "Used up". The overview says that it is not enforced that day. Seen in a test with the clock put forward; `1w`, limits off the calendar, and budgets in money held.

With `AGENTRUNTIME_EUR_PER_USD` set, `edge` multiplies the amounts with it when it shows them. This API stays in US dollars. `edge` does not start with a value that is not a number from 0.1 to 10.

## Commands

[Commands and settings](reference.md#commands) says what each is for. Run with `docker exec -it agentruntime-edge agentruntime …`. Passwords are read from the terminal or standard input, never from arguments.

```text
user add <name> [--display <text>] | passwd <name> | disable <name> [--no-restart] | enable <name> | rename <name> <display> | delete <name> [--no-restart] | admin <name> on|off | list
instance create <id> [--name <text>] [--reuse] | rename <id> <name> | list | stop <id> | delete <id> | keep-running <id> on|off | limited-users <id> on|off
instance backup <id> | restore <id> <file>
member add <instance> <user> [--admin] | remove <instance> <user> [--no-restart] | list <instance>
```

Removing a member and disabling a user restart the running instances concerned, so that programs the person left there end. With nobody left, an instance stays stopped, unless it is set to keep running. The restarts are recorded as waiting jobs in the same transaction. `edge` runs unfinished ones at its next start, also those of a command that was cut off. A restart that fails in a command is not tried again: the command says so, and how to end the programs.

Deleting a user does the same. In one transaction it removes the account with its sessions, tickets, refresh tokens, company identity and memberships, and records the restarts. Instances, files and the audit log stay. A platform admin is not deleted. A new user of the same name has a new ID. On the pages the role `member` is shown as "User" and instance admin as "Admin".

In the egress container, `docker exec -it agentruntime-egress agentruntime …`:

```text
key add <name> [--provider opencode|opencode-go|anthropic] | remove <name> | list
key add <name> --gateway --use anthropic|openai|google|<gateway provider>/<model> [--use …]
key assign <instance> <name>|default|none
```

In the manager container, `docker exec agentruntime-manager agentruntime …`:

```text
volume rm <volume>
```

It asks the running manager to remove a volume of an instance (`DELETE …/volumes/{name}`) and does not wait for the end. Without its home the instance is empty at the next start.
