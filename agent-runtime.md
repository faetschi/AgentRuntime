# AgentRuntime: technical overview

**Status:** first working version
**License:** MIT for AgentRuntime's own code ([LICENSE](LICENSE)). Pi Roam is MIT. The optional look Maui is MIT, its font Commit Mono OFL 1.1; their licences are in the instance image, in `/opt/agentruntime/optional/maui`.

AgentRuntime runs **unmodified Pi Roam** for several people and departments on one Linux host, started with one `docker compose up`.

## Parts

One Go program (`agentruntime`) runs in three containers with different privileges, behind Caddy for HTTPS:

- **`edge`** (public, no Docker socket): local and company login, instance list, admin page, membership check on every request, routing to `<instance>.<domain>`, waking and idle detection, audit log.
- **`manager`** (internal, owns `/var/run/docker.sock`): creates, starts, stops and backs up known instances, and sets their limits, network and policy files.
- **`egress`** (attached to every instance network): the only way out. Blocks host, private and cloud metadata addresses, and swaps the instance token for the real AI key, or sends the request to the optional AI gateway.
- **Instance** (one container per person or department): pinned Pi Roam, our bridge plugin, a root-owned policy and one persistent volume.

## Where we depend on Pi Roam

Login, routing, networking, address filtering, key protection and container lifecycle don't depend on what runs in the container. Pi Roam is used through these points only:

| Need | Pi Roam feature |
|---|---|
| Sign people in and out | Bridge plugin using `SignInProviders` and `SignInFlow` |
| Lock settings and plugins | `/etc/pi/pi.json` |
| Point models at `egress` | `/etc/pi/models.json` |
| Know when it is idle | `pi-roam status` (running session workers) |

Keeping the list this short makes Pi Roam upgrades easier to test.

## Trust boundaries

- **Between instances:** separate container, volume and network. This is the real boundary.
- **Inside an instance:** none by default. Agents, plugins and the Pi Roam server share one OS user. Roles inside an instance are a convenience, so its members must trust each other.

## Documents

- [PLAN.md](PLAN.md): full plan, roles, security and what comes next
- [architecture-diagrams.html](architecture-diagrams.html): topology, login and AI access diagrams
- [docs/setup.md](docs/setup.md): install, everyday commands, troubleshooting
- [docs/contracts.md](docs/contracts.md): settings, APIs and rules between the parts
- [docs/m0-verification-spike.md](docs/m0-verification-spike.md): checks to pass before building on an assumption
