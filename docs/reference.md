# Commands and settings

To look things up. The guides have the steps.

## Start command

Run it in AgentRuntime's folder, at first and after every change in `.env`:

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
```

It builds the images and starts what changed. With [images from a registry](company-network.md#images-from-a-registry), use the commands there instead.

## Short forms

The guides use `ar` for commands about people and instances, and `ark` for AI keys. Set them up once in each terminal, or put them into your shell's profile.

Linux and macOS:

```bash
alias ar="docker exec -it agentruntime-edge agentruntime"
alias ark="docker exec -it agentruntime-egress agentruntime key"
```

Windows PowerShell:

```powershell
function ar { docker exec -it agentruntime-edge agentruntime @args }
function ark { docker exec -it agentruntime-egress agentruntime key @args }
```

In scripts, leave out `-t`. Passwords and keys are asked for, never given as part of the command. Without a terminal, the first line of the input is taken.

## Commands

`<id>` is an instance's ID, `<name>` a user name.

### People

| To | Run |
|---|---|
| Create a person with a password | `ar user add <name> --display "Alice"` |
| Show everyone | `ar user list` |
| Set a new password, which logs them out | `ar user passwd <name>` |
| Change the name others see | `ar user rename <name> "Alice B"`. For a company account, the next login changes it back. |
| Lock out, let back in | `ar user disable <name>`, `ar user enable <name>` |
| Delete the account, keep the files | `ar user delete <name>` |
| Make or remove a platform admin | `ar user admin <name> on` or `off` |

### Instances

| To | Run |
|---|---|
| Create one | `ar instance create <id> --name "IT"`. With the ID of a deleted one: add `--reuse`. |
| Show all, and which run | `ar instance list` |
| Change the name, not the ID or address | `ar instance rename <id> "IT Department"` |
| Stop one. It starts again when opened. | `ar instance stop <id>` |
| Let it run without anyone using it | `ar instance keep-running <id> on` or `off` |
| Keep users from changing shared settings by accident | `ar instance limited-users <id> on` or `off` |
| Back up, restore | `ar instance backup <id>`, `ar instance restore <id> <file>` |
| Delete it, keep the files | `ar instance delete <id>`, then `ark assign <id> default` |

### Members

| To | Run |
|---|---|
| Add a User | `ar member add <id> <name>` |
| Add an Admin | `ar member add <id> <name> --admin` |
| Remove someone | `ar member remove <id> <name>` |
| Show the members | `ar member list <id>` |

`user disable`, `user delete` and `member remove` restart the running instances concerned. `--no-restart` leaves that out.

### AI keys

| To | Run |
|---|---|
| Add or replace a key | `ark add <key> --provider opencode`, `opencode-go` or `anthropic` |
| Add or replace a virtual key of the AI gateway | `ark add <key> --gateway --use anthropic --use <provider>/<model>` |
| Give an instance a key | `ark assign <id> <key>`, or `default` or `none` instead of a key |
| Show which instance uses which key | `ark list` |
| Delete a key that nobody uses | `ark remove <key>` |

### Files of an instance

| To | Run |
|---|---|
| Show its volumes | `docker volume ls -f label=agentruntime.instance=<id>` |
| Delete one for good | `docker exec agentruntime-manager agentruntime volume rm <volume>` |

### Names

| For | Rule |
|---|---|
| Instance ID | a-z, 0-9 and `-`, starts with a letter, doesn't end with `-`, no `--`, at most 30 characters |
| User name | Letters without accents, digits and `. _ @ + -`, at most 64 characters. Always lower case. |
| Names people see | At most 80 characters |
| Password | At least 12 characters, at most 72 bytes |
| Name of an AI key | a-z, 0-9 and `-`, at most 40 characters, not `default` or `none` |

## Settings

All settings are in `.env`. After a change, run the [start command](#start-command). Only the secret is required.

### Address and certificate

| Setting | Default | Meaning |
|---|---|---|
| `AGENTRUNTIME_SECRET` | | At least 32 random characters. All internal keys come from it: **don't change it later.** |
| `AGENTRUNTIME_DOMAIN` | `agentruntime.localhost` | The portal's address. Instances are at `<id>.<domain>`. |
| `AGENTRUNTIME_HTTPS_PORT` | `443` | The HTTPS port people use. Another one is part of every address. |
| `AGENTRUNTIME_HTTP_PORT` | `80` | The HTTP port. It only leads to HTTPS. |
| `AGENTRUNTIME_CERTS` | | Folder with [your own certificate](https.md#use-your-own-certificate) |
| `AGENTRUNTIME_TLS` | Caddy makes one | The two files in it: `"/certs/fullchain.pem /certs/key.pem"` |

### Login

| Setting | Default | Meaning |
|---|---|---|
| `AGENTRUNTIME_OIDC_ISSUER`, `AGENTRUNTIME_OIDC_CLIENT_ID`, `AGENTRUNTIME_OIDC_CLIENT_SECRET` | | [Company login](company-login.md). All three or none. |
| `AGENTRUNTIME_PERSONAL_INSTANCES` | `off` | `on`: someone's first company login makes them an instance |
| `AGENTRUNTIME_LOCAL_LOGIN` | `on` | `off`: no login with a password. Needs company login. |

### AI

| Setting | Default | Meaning |
|---|---|---|
| `OPENCODE_API_KEY` | | The [default key](ai-keys.md#one-key-for-everyone) |
| `AGENTRUNTIME_OPENCODE_PLAN` | `zen` | `go` if that key is for OpenCode Go |
| `AGENTRUNTIME_DEFAULT_MODEL` | Pi Roam's choice | [Model for new chats](ai-keys.md#choose-the-model-for-new-chats), `<provider>/<model>` |
| `COMPOSE_PROFILES` | | `gateway` starts the [AI gateway](ai-gateway.md) |
| `AGENTRUNTIME_GATEWAY_PASSWORD` | | Password of its page, at least 16 characters |
| `AGENTRUNTIME_GATEWAY_KEY` | | Encrypts the keys it stores, at least 32 characters. **Keep it.** |
| `AGENTRUNTIME_GATEWAY_PORT` | `8090` | Port of its page, on the server only |
| `AGENTRUNTIME_EUR_PER_USD` | | How many euros one US dollar is, such as `0.92`. The admin page then shows [amounts in euros](ai-gateway.md#show-euros). Empty: dollars. |

### Limits

| Setting | Default | Meaning |
|---|---|---|
| `AGENTRUNTIME_MAX_RUNNING` | `20` | How many instances run at once |
| `AGENTRUNTIME_IDLE_TIMEOUT` | `15m` | When an unused instance stops, such as `30m` or `2h` |
| `AGENTRUNTIME_INSTANCE_MEMORY_MB` | `4096` | Memory for each instance |
| `AGENTRUNTIME_INSTANCE_CPUS` | `2` | CPUs for each instance. Twice as many while it starts. |
| `AGENTRUNTIME_INSTANCE_PIDS` | `1024` | Programs and threads in each instance |
| `AGENTRUNTIME_INSTANCE_DISK_GB` | `20` | [Disk](disk.md) for its files, and again for its `/tmp`. `0`: no limit. |
| `AGENTRUNTIME_SUBNET_POOL` | `10.200.0.0/16` | Range for the instances' networks. Must not be in use in your company. |

An instance takes a new limit at its next stop and start. The disk limit [can need more](disk.md#change-the-limit).

### Company network

| Setting | Default | Meaning |
|---|---|---|
| `AGENTRUNTIME_TRUSTED_PROXIES` | | Addresses of a proxy [in front](company-network.md#the-way-in), with spaces between |
| `AGENTRUNTIME_HTTPS_LISTEN` | The HTTPS port | Port, or address and port, on this server if that proxy uses another one |
| `AGENTRUNTIME_PROXY` | | Proxy for [the way out](company-network.md#the-way-out) |
| `AGENTRUNTIME_NO_PROXY` | | Your own domains and networks, with commas between |
| `AGENTRUNTIME_REGISTRY` | | [Registry](company-network.md#images-from-a-registry) for the images, with a slash at the end |
| `AGENTRUNTIME_VERSION` | `dev` | Version of the images |
| `AGENTRUNTIME_CADDY_IMAGE`, `AGENTRUNTIME_GATEWAY_IMAGE` | The pinned public ones | The same images from your registry |
| `AGENTRUNTIME_BACKUP_VOLUME` | `agentruntime-backups` | Docker volume for backups of instances |

## What is where

| What | Name |
|---|---|
| Services (containers) | `agentruntime-caddy`, `-edge`, `-manager`, `-egress`, `-gateway` |
| An instance | Container `ar-i-<id>`, network `ar-n-<id>` |
| An instance's files | Volume that begins with `ar-v-<id>`. Its `/tmp`: `ar-t-<id>`. |
| People, instances, members, audit log | Volume `agentruntime_data` |
| AI keys | Volume `agentruntime_keys` |
| Caddy's certificates | Volume `agentruntime_caddy-data` |
| The AI gateway's data | Volume `agentruntime_gateway-data` |
| Backups of instances | Volume `agentruntime-backups` |
| The nightly backups | Folder `/var/backups/agentruntime` |
| Ports open to people | 443 and 80. The gateway's page is on `127.0.0.1:8090` only. |

## Measured

None of it on a server in real use.

| What | Memory |
|---|---|
| Load test on a simulated server, 20 instances with 60 people: quiet / light test tasks | 6.4 / 10.4 GB |
| Of that, with no instance running (Docker and the services) | 2.0 GB |
| One personal instance on Docker Desktop, open, nobody asks the agent anything | About 250 MB, about 0% CPU |
| The same during a small agent task | About 370 MB |
| A stopped instance | 0 |
| `caddy` / `edge` / `egress` / `manager` | 27 / 29 / 13 / 19 MB |
| The AI gateway | 236 MB, 330 right after the start |

On disk, the instance image takes 1.8 GB once. A fresh instance takes 11 to 17 MB of files, plus 2.5 MB in `/tmp`.
