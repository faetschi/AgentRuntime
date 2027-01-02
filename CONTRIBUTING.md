# Contributing

**Goal:** you change something, the tests pass, and you open a pull request.

Read [How it works](docs/how-it-works.md) first.

## You need

- [Go](https://go.dev/doc/install) 1.27 or newer for the services and the commands.
- [Node](https://nodejs.org/) 26 for the tests of the bridge plugin.
- Docker for the large tests, and Bash for the scripts in `test/linux`.

## Where things are

| Folder | What is in it |
|---|---|
| `cmd/agentruntime` | The start of the program: `edge`, `manager`, `egress` and the commands |
| `internal/edge` | Portal, admin page, company login, routing to the instances, idle stop |
| `internal/manager` | Docker: containers, networks, volumes, limits, backups |
| `internal/egress` | The way out: address filter, AI requests |
| `internal/store`, `internal/aikeys` | The database, the file with the AI keys |
| `internal/cli`, `internal/actions` | The commands, and what they share with the admin page |
| `plugins/bridge` | Our Pi Roam plugin (TypeScript): signing in, roles, limited rights |
| `deploy` | Compose file, images, Caddy's settings, backup script, the gateway's settings |
| `deploy/instance` | The instance image: Pi Roam, tools, `pi.json` |
| `test/e2e` | The whole system, with a fake AI and a Keycloak |
| `test/linux`, `test/load` | A simulated server: reboots, crashes, full disks, restore, many people at once |
| `docs` | The guides, [contracts](docs/contracts.md) for developers, and proposals |

## Test it

Quick, without Docker:

```bash
go vet ./...
go test ./...
```

With Docker:

```bash
go test -tags integration ./internal/manager/
go test -tags e2e -count=1 -timeout 40m -v ./test/e2e
```

The second takes about 9 minutes. **Never run these two on a machine with AgentRuntime data you want to keep.** They refuse to run next to an AgentRuntime that is there already. Run them one after the other.

The bridge plugin has [its own tests](plugins/bridge/README.md).

GitHub runs all of these for every pull request (`.github/workflows/ci.yml`), and the simulated server every night (`nightly.yml`). To run the simulated server on a branch of yours:

```bash
gh workflow run nightly.yml --ref <branch>
```

## Change it

- **Rules we don't break** are in the [plan](PLAN.md#rules-we-dont-break). The most important: Pi Roam stays unmodified, and only `manager` touches Docker.
- A new command or setting goes into [Commands and settings](docs/reference.md) and, for settings, into `.env.example`.
- A change between the parts goes into [Contracts](docs/contracts.md), in the same pull request.
- Write guides in plain English, with the words of the [glossary](docs/glossary.md). One goal for each page, and what the reader should see after each important step.
- **Some tests run commands from the guides.** `test/linux/backup.sh` takes the script under "Restore everything on a new server" in `docs/backup.md`, and `test/linux/remove.sh` the commands under "Remove everything" in `docs/try-it.md`. If you rename these headings, change the tests too.

Then open a pull request. Say what changes for the people who use it.

## Update a pinned part

Everything we don't build ourselves is pinned to an exact version. After a change, update [third_party/README.md](third_party/README.md) too.

| Part | Where | Check |
|---|---|---|
| Pi Roam | `deploy/instance/pi-roam` | All tests. If `plugins/bridge/test/rights.mjs` fails, check what [limited rights](docs/people.md#limited-rights-for-users) still protect. |
| Caddy, Bifrost | `deploy/docker-compose.yml` | The end-to-end test, and the release notes |
| The gateway's price list | `deploy/gateway/prices.json` | [How to renew it](third_party/README.md#data) |
| Maui | `deploy/instance/Dockerfile` | Its code runs in everyone's browser with their rights. Read what changed, then look at a chat with it on. |

The checksum for Maui is what this prints:

```bash
curl -fsSL https://codeload.github.com/tanishqkancharla/pi-roam-maui/tar.gz/<commit> | gunzip | sha256sum
```

## Security problems

Don't write the details into a public issue. There is no private form yet: open an [issue](https://github.com/faetschi/AgentRuntime/issues) that only says you found a security problem, and ask for a private contact.
