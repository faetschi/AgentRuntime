# Backup, restore and update

**Goal:** you can lose the server and have everything back. And you can update without fear.

**You need** a Linux server, `sudo`, and room for the backups. Commands use the short form [`ar`](reference.md#short-forms).

> **The nightly script runs only on Linux.** With Docker Desktop on Windows or macOS you can [save single instances by hand](#save-one-instance-by-hand), but there is no script for people, members and AI keys.

## What there is to save

| What | Without it |
|---|---|
| **Each instance:** files, chats, stored passwords and keys | That instance's work is gone |
| **The server's data:** people, members, audit log, AI keys, `.env`, Caddy's certificates | Nobody can log in. People you add again count as new people in Pi Roam. |
| **The AI gateway's data,** if you use it | Provider keys, virtual keys and budgets are gone |

The nightly script saves all three. **Backups contain secrets:** store them as carefully as passwords.

## Back up every night

Run the script once by hand, in the folder with AgentRuntime:

```bash
sudo sh deploy/backup.sh
```

**You should see** a last line with `OK, everything is saved in /var/backups/agentruntime`. Only root can read that folder.

Then let cron run it. Save this as `/etc/cron.d/agentruntime`, with the path of your folder:

```text
30 2 * * * root sh /opt/AgentRuntime/deploy/backup.sh >>/var/log/agentruntime-backup.log 2>&1 || tail -n 1 /var/log/agentruntime-backup.log
```

**Look at the last line of the log.** It says `OK`, or `FAILED` and what is missing. With the line above, cron also mails you a `FAILED` line if the server can send mail. A failed backup of an instance is on the [admin page](operations.md#the-admin-page) too.

**Plan the time.** Instances are saved one after the other, in our test about 45 seconds for 0.9 GB. So 10 instances with 2 GB each take about 17 minutes (calculated).

What people notice: each running instance is stopped while it is saved, so **running agent tasks are cut off**. While the people's data is copied, everything waits for a moment, also open instances. The AI gateway waits while its own data is copied.

### Copy the backups to another machine

Until you do this, a broken disk takes the backups with it. For example as a second line in `/etc/cron.d/agentruntime`. Root needs an SSH key for the other server.

```text
30 6 * * * root rsync -a --exclude='*.tmp' /var/backups/agentruntime/ backup@other-server:agentruntime/
```

Don't add `--delete`, so that a broken server can't empty the copy. Delete old ones there yourself.

### What is in the folder

| File | Holds |
|---|---|
| `_server-<time>.tar.gz` | People, members, audit log, AI keys, `.env`, Caddy's certificates |
| `_gateway-<time>.tar.gz` | The AI gateway's data |
| `<id>-<time>.tar.gz` | One instance |

A name that ends in `.tmp` is not a finished backup.

**Not saved:** your own certificate files, the files in `deploy/ca`, files you added or changed in AgentRuntime's folder, instances' `/tmp`, and the files of deleted instances that have no backup yet. The volume `agentruntime_manager` needs no backup, and must not be restored.

### How long backups are kept

| Where | What stays |
|---|---|
| The backup folder | Everything of the last 14 days. An old one is deleted only if a newer one of the same thing can be read to its end. |
| The Docker volume `agentruntime-backups` | The 2 newest good backups of each instance, for a quick restore. The script deletes an older one only after it has read the same file in the folder and found no difference. |

**Backups that people make on the admin page count too.** They are in the same volume. The next nightly run copies them to the folder, where they are deleted after 14 days like all others. To keep one longer, [copy it out](#save-one-instance-by-hand).

The last backups of a deleted instance stay in both places, at most 2. Delete them by hand when nobody needs them.

Without the script, for example on a PC with Docker Desktop, nothing is ever deleted.

**Plan the disk space.** 10 people with 2 GB each, in files that hardly compress, need about 340 GB (calculated): 300 GB in the folder, where up to 15 nights are there after a run, and 40 GB in Docker. Add 40 GB, because each run saves first and deletes afterwards.

**A new instance with the ID of a deleted one counts as the same one.** Its backups replace the old ones after 14 days, or from the second night on if the old ones are older than that. Copy those away first if you need them.

### Change the folder or the number of days

Put them before `sh` in the cron line:

```bash
BACKUP_DIR=/mnt/other-disk/agentruntime BACKUP_DAYS=30 sh deploy/backup.sh
```

The folder must be for these backups only. Make it yourself, inside the mounted disk and not the mount point itself. The script fails if it is missing, so it notices when the disk is not mounted. A new folder gets only 3 backups of each instance, the 2 that Docker has and the one this run makes: copy the files of the old folder into it too. The same holds for a second cron line with a folder of its own: if it runs once a week, that folder gets 3 backups of each instance a week, and not 7.

## Save one instance by hand

```bash
ar instance backup it
```

It prints the name of the file, such as `it-20270102T023000.000Z.tar.gz`. The file is in a Docker volume on the same disk. Show all of them, and copy one out:

```bash
docker run --rm -v agentruntime-backups:/b alpine ls /b
docker run --rm -v agentruntime-backups:/b -v "${HOME}:/out" alpine cp /b/<file> /out/
```

On Windows, use PowerShell for this. On Linux the copy belongs to root: `sudo chown "$USER" <file>`.

To copy one back into the volume, run this in the folder with the file:

```bash
docker run --rm -v agentruntime-backups:/b -v "${PWD}:/in" alpine cp /in/<file> /b/
```

## Restore one instance

**This replaces what is in the instance now.**

```bash
ar instance restore it <file>
```

The file must be in the Docker volume `agentruntime-backups`. The nightly script leaves only the 2 newest there. **For an older one,** find its name in the backup folder and copy it back first. If your backups are in another folder, put it in place of `/var/backups/agentruntime`:

```bash
sudo ls /var/backups/agentruntime
docker run --rm -v agentruntime-backups:/b -v /var/backups/agentruntime:/in:ro alpine cp /in/<file> /b/
```

Restore it on the same day: the next nightly run deletes it from the volume again. The one in the folder stays.

The instance is stopped afterwards: open it and check.

A restore that fails or is cut off changes nothing. It needs free space for a second copy of the instance, and the files must fit its [disk limit](disk.md).

## Restore only the people and AI keys

**This replaces the people, members, audit log and AI keys that are there now.** People you removed since then are members again, so check that afterwards. If your backups are in another folder, put it in place of `/var/backups/agentruntime`.

```bash
docker stop agentruntime-edge agentruntime-egress
docker run --rm -v /var/backups/agentruntime:/from:ro -v agentruntime_data:/to/data -v agentruntime_keys:/to/keys alpine \
  sh -c 'gzip -t "/from/$1" && find /to -mindepth 2 -delete && tar -xzpf "/from/$1" -C /to' sh _server-<time>.tar.gz
docker start agentruntime-egress agentruntime-edge
```

## Restore everything on a new server

Try this once on a spare machine, before you need it.

1. Make sure that the old server is off or can't be reached. Both would use the same name and the same secrets.
2. Install Docker and get the code, as in [steps 1 and 2 for a server](server.md#1-let-many-instances-watch-files), but don't make an `.env`.
3. Copy the backups to `/var/backups/agentruntime`.
4. If you use them, put your own certificate files and the files for `deploy/ca` back.
5. Save this as `restore.sh` in AgentRuntime's folder and run `sudo sh restore.sh` there. **It is for an empty server only: it replaces what is there.**

```bash
set -eu
from=/var/backups/agentruntime

future=$(ls "$from" | sed -n 's/.*-\([0-9TZ.]*\)[.]tar[.]gz$/\1 &/p' | awk -v now="$(date -u +%Y%m%dT%H%M%SZ)" '$1 > now { print $2 }')
[ -z "$future" ] || { echo "NOT RESTORED, these have a time in the future:" $future; exit 1; }

# Settings, database, AI keys, Caddy's certificates
server=$(ls "$from"/_server-*.tar.gz | tail -n 1)
echo "server: ${server##*/}"
(umask 077 && tar -xzOf "$server" ./env >.env)
docker compose -f deploy/docker-compose.yml --env-file .env up --no-start --build
docker compose -f deploy/docker-compose.yml --env-file .env stop
docker run --rm -v "$from":/from:ro -v agentruntime_data:/to/data -v agentruntime_keys:/to/keys -v agentruntime_caddy-data:/to/caddy alpine \
  sh -c 'find /to -mindepth 2 -delete && tar -xzpf "/from/$1" -C /to' sh "${server##*/}"

# The AI gateway, if there is a backup of it
gateway=$(ls "$from" | grep '^_gateway-.*gz$' | tail -n 1)
echo "gateway: ${gateway:-there is no backup}"
[ -z "$gateway" ] || docker run --rm -v "$from":/from:ro -v agentruntime_gateway-data:/to/gateway alpine \
  sh -c 'find /to -mindepth 2 -delete && tar -xzpf "/from/$1" -C /to' sh "$gateway"

# The instances
volume=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' agentruntime-manager | sed -n 's/^AGENTRUNTIME_BACKUP_VOLUME=//p')
docker run --rm -v "$from":/from:ro -v "$volume":/b alpine sh -c 'cp -p /from/[!_]*.tar.gz /b/'
docker compose -f deploy/docker-compose.yml --env-file .env up -d --wait edge egress
list=$(docker exec agentruntime-edge agentruntime instance list)
failed=
for id in $(echo "$list" | awk 'NR > 1 { print $1 }'); do
  file=$(ls "$from" | grep "^$id-[0-9TZ.]*[.]tar[.]gz$" | tail -n 1)
  if [ -z "$file" ]; then echo "$id: there is no backup. Right only if nobody ever opened it"
  elif docker exec agentruntime-edge agentruntime instance restore "$id" "$file"; then echo "$id: restored from $file"
  else failed="$failed $id"; fi
done
[ -z "$failed" ] || { echo "NOT RESTORED:$failed. Nobody can get in yet"; exit 1; }

docker compose -f deploy/docker-compose.yml --env-file .env up -d --wait
```

Until the first nightly backup, the new server has all backups of instances twice: in the folder and in Docker.

It takes the newest backup of each thing and shows its name, which has the date. Nobody can log in before the end, and the end comes only if everything was restored. You can run it again.

- **It names a backup with a time in the future:** check the clock, then [rename that file](#the-servers-clock-was-wrong).
- **It says `NOT RESTORED` for an instance:** that backup is damaged. Move the file out of the folder and run `restore.sh` again. It then takes the one before. If there is none left, the instance opens empty.

Afterwards:

1. Read what it says about each instance. Log in, open one, look at a file and a chat, and ask the AI something.
2. Make `.env` yours again, as root wrote it: `sudo chown "$USER" .env`.
3. Point the [DNS records](server.md#4-set-the-dns-records) at this server, and set up the [firewall](server.md#8-limit-who-can-reach-it) and [cron](#back-up-every-night) again.

## Update

From a version until 2026-12? Read [this](#versions-until-2026-12) first.

1. Note the version you have, then get the new one. Nothing that runs changes yet.

   ```bash
   git rev-parse HEAD
   git pull
   ```

2. Back up. If your cron line sets `BACKUP_DIR` or `BACKUP_DAYS`, put the same after `sudo`, or the script fills the default folder on the system disk. Go on only if the last line says `OK`.

   ```bash
   sudo sh deploy/backup.sh
   ```

   From a version until 2027-01-02, this first run also deletes the older backups of instances inside Docker, [all but the 2 newest](#how-long-backups-are-kept). Those in the folder stay. It compares each one first, so it takes longer.

3. Start the new version. Caddy and the AI gateway don't notice changed settings files, so restart them. With [images from a registry](company-network.md#images-from-a-registry), set the new version in `.env` and use the commands there in place of the first one.

   ```bash
   docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
   docker restart agentruntime-caddy
   docker restart agentruntime-gateway      # only if you use the AI gateway
   ```

4. Stop each running instance, on the admin page or with `ar instance stop <id>`. It uses the new version when someone opens it next. Pages that are open then say that it was stopped.

**You should see** everything `healthy`, and one instance that opens. The first start after an update takes longer.

### Go back to the version before

Pi Roam can't read data of a newer version. So going back means restoring the backup from step 2, **and losing what people did since then**:

1. Is that version from 2026? Read [this](#versions-until-2026-12) first.
2. `git checkout <the version you noted>`, then the [start command](reference.md#start-command). Before the next update, run `git checkout main`.
3. [Restore the people and AI keys](#restore-only-the-people-and-ai-keys).
4. [Restore each instance](#restore-one-instance).

### Versions until 2026-12

<details>
<summary>Only if you update from, or go back to, a version from 2026</summary>

**Updating from one of them:** make sure no restore is running. One that the update cuts off is done again from the same backup, and the instance stays closed until then. If you used the backup script that the old setup guide showed, remove it from cron and use `deploy/backup.sh`. Its folders, one for each night, stay until you delete them.

**Going back to one of them:** these versions keep an instance's files in a volume named exactly `ar-v-<id>`, and don't know names with `--`. Do this too, or the next update finds two volumes and keeps the instance closed:

1. Right after the start command, run `docker volume rm agentruntime_manager`. It holds the newer version's list of volumes to delete. If you skip this, the next update can delete the work done in the older version.
2. Restore each instance, open it and check its files. Then remove the newer version's volume. The first command shows its name:

   ```bash
   docker volume ls -q -f label=agentruntime.instance=<id> -f name=ar-v- | grep -e --
   docker exec agentruntime-manager agentruntime volume rm <name>
   ```

</details>

## When the backup fails

| The last line says | Do |
|---|---|
| `another backup is running` | Wait for it |
| `there is no folder …, or its disk is not mounted` | Mount the disk, or make the folder |
| An instance's name | `docker logs agentruntime-manager` says why. If it has folders so deep in each other that a path is longer than 4,093 bytes, the message shows where: delete or move them in the instance. |
| `the copies of the instances`, or `the database …`, and the log says `too little room` | See [below](#too-little-room-for-the-backups) |
| `the copies of the instances`, and the log says `stays in Docker` | See [below](#a-backup-stays-in-docker) |
| `check the server's clock first` | See [below](#the-servers-clock-was-wrong) |

**If everything was killed during a backup** and the login page hangs: `docker unpause agentruntime-edge agentruntime-gateway`. A reboot does it too.

### Too little room for the backups

The script always leaves 10% of the backup folder's disk free, at most 10 GB. If a copy does not fit, the log says `too little room` and names it, and the last line says `FAILED`. What was copied before is good.

Don't delete the newest backups. Do one of these:

- **Keep fewer nights.** Run this twice, as the script copies first and deletes old backups afterwards. It deletes one only if a newer good one is there. If your cron line sets `BACKUP_DIR`, add the same after `sudo`. Then put the same number in the [cron line](#change-the-folder-or-the-number-of-days).

  ```bash
  sudo BACKUP_DAYS=7 sh deploy/backup.sh
  ```

- **Use a larger disk,** with [another folder](#change-the-folder-or-the-number-of-days).

If the script can't save an instance and the `manager` log says `nearly out of disk space`, less than 10% (at most 10 GB) of Docker's disk is free. [Make room there](disk.md#make-room-on-the-server).

### A backup stays in Docker

The log names an old backup that should leave Docker. The script found no good and identical copy in the backup folder, so it deleted nothing. If the log also says `too little room`, [solve that first](#too-little-room-for-the-backups). If it says `I/O error` or `No space left on device`, a disk fails or is full, most likely the one with the backup folder: use [another one](#change-the-folder-or-the-number-of-days). Otherwise check both files. If your backups are in another folder, put it in place of `/var/backups/agentruntime`:

```bash
docker run --rm -v agentruntime-backups:/b -v /var/backups/agentruntime:/in:ro alpine \
  sh -c 'for f in "/b/$1" "/in/$1"; do gzip -t "$f" && echo "good: $f" || echo "DAMAGED OR MISSING: $f"; done' sh <file>
```

`/b` is Docker, `/in` is the folder.

| It says | Do |
|---|---|
| Only the one in `/b` is good | Delete the one in the folder: `sudo rm /var/backups/agentruntime/<file>`. The next run copies the good one there again. If it is missing, the log says why it was not copied. |
| Only the one in `/in` is good | Delete the damaged one from Docker with the command below |
| Both are good | They differ. Move the one in the folder to another place. The next run copies the one from Docker. |
| Neither is good | It can't be restored, but 2 newer good ones are in Docker. Delete what is there, in both places. |

```bash
docker run --rm -v agentruntime-backups:/b alpine rm /b/<file>
```

### The server's clock was wrong

<details>
<summary>How to repair the times of the backups</summary>

The last line names backups with a time in the future. They never count as newer. First check the clock with `date`. If it is behind, all good backups seem to be from the future: correct it and rename nothing. Otherwise give each file its right time (UTC), in the folder and in the volume, in exactly this form, and the same date to the file itself:

```bash
docker run --rm -v agentruntime-backups:/b alpine sh -c 'mv /b/<file> /b/it-20261210T023000.000Z.tar.gz && touch -d "2026-12-10 02:30" /b/it-20261210T023000.000Z.tar.gz'
```

Delete one only if there is another good one. With the clock in the future, older ones may be gone.

</details>

## Where next

- [Everyday operations](operations.md)
- [Disk limits](disk.md)
