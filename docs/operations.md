# Everyday operations

**Goal:** you see in a minute whether everything is fine, and know what to do if not.

**You need** to be a [platform admin](people.md#platform-admins). Commands use the short forms [`ar` and `ark`](reference.md#short-forms).

## What to watch

| How often | Look at |
|---|---|
| Daily, or with your monitoring | The overview on the admin page. The last line of the backup log: it must say `OK`. |
| Weekly | The audit log. Instances that have been running for days. |
| Before they expire | The certificate, and the client secret of company login |

For a monitoring tool:

```bash
curl -fsS https://ai.company.com/healthz
docker compose -f deploy/docker-compose.yml --env-file .env ps
df -h /var/lib/docker
echo | openssl s_client -connect ai.company.com:443 -servername ai.company.com 2>/dev/null | openssl x509 -noout -enddate
```

**You should see** `ok`, four services that are `healthy` (five with the AI gateway), enough free disk, and a date that is far enough away.

## The admin page

Open `https://<your domain>/admin`, or click **Admin** after logging in. It also works on a phone.

| Page | For |
|---|---|
| **Overview** | What needs your attention, how the running instances do, what happened last |
| **People** | Create, disable and delete people, set passwords, add them to instances |
| **Instances** | Create, stop, back up and delete instances, set members and roles, limited rights, keep running |
| **AI keys** | Create, replace, delete and assign keys, see budgets of the AI gateway |
| **Audit log** | Who did what, by person or instance |
| **Help** | What the words on these pages mean |

- To create or replace a key, the page asks for your own password. With company login, you must have logged in during the last 10 minutes instead.
- Stopping, backing up and deleting go on if you close the browser. The instance's page shows how they went. If AgentRuntime restarts meanwhile, a stop or backup is marked as failed: check it and try again.

**These work only on the server:**

| To | Run |
|---|---|
| Make or remove a platform admin | `ar user admin <name> on` or `off` |
| Set a platform admin's password, or enable a disabled one | `ar user passwd <name>`, `ar user enable <name>` |
| Restore a backup | `ar instance restore <id> <file>`, see [Backup](backup.md#restore-one-instance) |
| Change a budget | The [AI gateway's own page](ai-gateway.md#2-set-it-up-on-its-own-page) |

## Health of an instance

| You see | Meaning | Do |
|---|---|---|
| Healthy, Running | All is well | |
| Stopped | Nobody uses it. This is normal. | |
| Answers slowly | An answer took a second or more | Look again later. Is the server's CPU or memory busy? |
| Memory nearly full | 90% is taken | Members end programs they don't need, or you stop it |
| Disk nearly full | 90% of its [disk limit](disk.md) is taken | Members delete files |
| Over the disk limit | It holds more than it may | Members delete files. If the server's disk runs low, it is stopped. |
| Not answering | It runs, but did not answer at least twice in a row | Stop it, then open it again |
| Stopped: memory ran out | Its programs needed more than it may use, or the whole server had none left | Open it again. If it happens often, [give it more memory](reference.md#limits). |

Stopping ends the programs and agents in an instance. Files and chats stay.

## What keeps an instance running

An instance stops after 15 minutes without use. It goes on running while:

- someone has it open in a browser, also in a forgotten tab,
- an agent or a chat in it is still at work, or
- a program still runs in it, such as a build in a terminal or one started with `nohup`. This holds for 12 hours after the last use, so that a forgotten program doesn't take a place for good. A terminal that only waits for input doesn't count.

At most 20 instances run at once. If all places are taken and someone opens another one, AgentRuntime stops the one that was unused for longest, if nobody has it open and nothing runs in it. If there is none, the person is asked to try again later.

This shows the instances that nobody has open but that are still busy:

```bash
docker logs agentruntime-edge 2>&1 | grep "kept running: busy"
```

`workers` are agents and chats at work, `programs` is everything that runs, and `unused` is the time since the last use. `ar instance stop <id>` stops one, or **Stop** on its page.

### Pages that were left open

| The instance stopped because | An open page |
|---|---|
| nobody used it, another one needed the place, it crashed, or the server restarted | goes on by itself within seconds, for example when a laptop wakes up |
| someone stopped it, restored a backup, or it was over its disk limit | says that it was stopped. Open it from AgentRuntime. If the instance is set to keep running, the page goes on by itself. |
| and now all places are taken | says so. It pushes nobody out. Opening the instance from AgentRuntime stops an unused one, if there is one. |

- Text that was not sent yet is kept in the browser.
- A question sent at the moment an instance stops can get lost. Ask again if it isn't in the chat.

To change the numbers, set `AGENTRUNTIME_IDLE_TIMEOUT` and `AGENTRUNTIME_MAX_RUNNING` in [`.env`](reference.md#limits).

**Keep running** is the opposite: the instance also runs when nobody uses it, and starts again after a crash or a reboot. Use it only for work around the clock, such as scheduled tasks. It always takes a place.

```bash
ar instance keep-running it on
```

## Logs

```bash
docker logs agentruntime-edge      # logins, members, starting and stopping
docker logs agentruntime-manager   # containers, backups, disk
docker logs agentruntime-egress    # AI requests, refused connections
docker logs agentruntime-caddy     # HTTPS and certificates
docker logs agentruntime-gateway   # the AI gateway, if you use it
docker logs ar-i-it                # Pi Roam in the instance "it"
```

The last one shows a one-time owner link at each start. AgentRuntime blocks it, so nobody can use it from outside.

Logs can't fill the disk: each service keeps at most 100 MB and each instance 30 MB.

## Another look: Maui

[Maui](https://github.com/tanishqkancharla/pi-roam-maui) gives Pi Roam other colours, icons and a calmer layout. It comes with every instance and is off. It changes the look for everyone in the instance, so ask them first. Any member can switch it on, by pasting this into a chat:

```text
Run this command: pi-roam plugin install /opt/agentruntime/optional/maui --yes
```

And off again:

```text
Run this command: pi-roam plugin remove /opt/agentruntime/optional/maui
```

On the server, the same for the instance `it`, while it is running:

```bash
docker exec ar-i-it pi-roam plugin install /opt/agentruntime/optional/maui --yes
docker exec ar-i-it pi-roam plugin remove /opt/agentruntime/optional/maui
```

Open pages change at once, and the choice stays after a restart. What to expect:

- The **Archive** list in the sidebar and the button for the tour are hidden.
- The name of the selected chat is hard to read.
- **It may look broken after an update of Pi Roam.** Switch it off then.

## Where next

- [Backup, restore and update](backup.md)
- [When something doesn't work](troubleshooting.md)
- [All commands and settings](reference.md)
