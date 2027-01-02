# Disk limits

**Goal:** one instance can't fill the server's disk for everyone else, and you know how to make room.

Commands use the short form [`ar`](reference.md#short-forms).

## How the limit works

Each instance may hold 20 GB of files (its home, `/home/pi`), and another 20 GB of temporary files (`/tmp`). It can't write anywhere else. The limit also allows 2.6 million files in each of the two, one for every 8 KB. Normal work reaches the size first.

`AGENTRUNTIME_INSTANCE_DISK_GB` in `.env` changes the 20. `0` means no limit.

How strict the limit is depends on the disk that Docker keeps its data on:

| | Enforced by the server | Only watched by AgentRuntime |
|---|---|---|
| When | Docker's data is on XFS, mounted with `pquota` | Everywhere else, also with Docker Desktop |
| Someone writes more than the limit | Fails with "No space left on device" | Works |
| Someone makes too many files | Works | Works |
| The server's disk runs low | Only instances with too many files are stopped | Instances over their limit are stopped, the worst first, until there is room |
| What can still go wrong | All instances together fill a disk that is too small for them | One instance fills the disk before AgentRuntime notices. It looks about once a minute. |

**AgentRuntime never deletes files to make room.** It protects the server in two steps:

| Free on the server's disk | What happens |
|---|---|
| Less than 10% (at most 10 GB) | The admin page warns. Backups are refused. Running instances over their limit are stopped and can't start, also those set to keep running. |
| Less than 5% (at most 5 GB) | No instance starts. Restores are refused too. Running instances go on. |

The same holds when the disk has room for few more files: less than 10% (at most 1.3 million), and less than 5% (at most 655,000). The limits don't count backups and images. So the disk must be big enough, and someone must watch it.

## Which kind do you have?

Open an instance once, then run:

```bash
docker logs agentruntime-manager 2>&1 | grep -e "enforces the disk limit" -e "can't limit volumes"
```

`the server enforces the disk limit` is the first kind, `can't limit volumes` the second. **Admin → Instances** also shows it, with what each instance uses.

## Make room on the server

```bash
df -h /var/lib/docker
df -i /var/lib/docker      # how many more files it has room for
docker system df -v        # what takes space; the admin page shows the instances
```

1. Delete backups you don't need, or [keep fewer nights](backup.md#change-the-folder-or-the-number-of-days).
2. Remove the files of deleted instances [for good](#delete-an-instances-files-for-good).
3. After an update, remove old images: `docker image prune`.
4. Let members delete files in large instances.

**Never run `docker volume prune -a`.** It deletes the files of every instance that has no container at the moment, for example after a restore.

Best is a disk of its own for `/var/lib/docker`, so that it can't fill the system disk. With Docker Desktop, the numbers are those of Docker's virtual disk. The PC's own disk can fill up first.

## An instance is over its limit

- **It still opens,** unless the server's disk is low. Its members can then delete files.
- **The server's disk is low:** make room on the server first, or raise the limit.
- **Its `/tmp` is full:** it is emptied at the next start.

If nobody can open it, you can look into its files on the server:

```bash
docker volume ls -q -f label=agentruntime.instance=<id>
docker run --rm -it -v <volume>:/data alpine sh
```

The name of its files' volume begins with `ar-v-<id>`, that of `/tmp` with `ar-t-<id>`.

To give a stopped instance an empty `/tmp`, run `docker rm ar-i-<id>`, and then the command below for the `ar-t-` volume.

## Delete an instance's files for good

**There is no undo.** Look up the name of the volume as above. Then:

```bash
docker rm ar-i-<id>      # only if the container is still there
docker exec agentruntime-manager agentruntime volume rm <volume>
```

Use this command and not `docker volume rm`. Members can nest folders so deeply that Docker would be busy for a long time, and no other instance could start meanwhile. This command empties the volume first. It goes on in the background, and the log of `agentruntime-manager` says if it fails.

If the instance itself still exists, it opens empty.

## Change the limit

Set `AGENTRUNTIME_INSTANCE_DISK_GB` in `.env` and run the [start command](reference.md#start-command).

Where the server enforces the limit, **an instance keeps the limit its files were made with**. To give it the new one, back it up and restore it:

1. Check its size on the admin page. It must fit the new limit. If not, the restore says so and changes nothing.
2. Keep people out until the end: **what someone does after the backup is lost.** Tell the members, or close AgentRuntime for everyone with `docker stop agentruntime-caddy`. Programs in other instances go on.
3. Run these one by one. Go on only if the backup worked:

   ```bash
   ar instance keep-running <id> off
   ar instance stop <id>
   ar instance backup <id>
   ar instance restore <id> <file>
   ```

4. `docker start agentruntime-caddy`. Turn keep running on again if it was on.

## Set up a server that enforces the limit

The easiest way is an empty disk of its own. **This erases `/dev/sdb`.** Check the name with `lsblk` first.

```bash
sudo apt-get install -y xfsprogs
sudo systemctl stop docker docker.socket
sudo mkfs.xfs /dev/sdb
sudo mv /var/lib/docker /var/lib/docker.old
sudo mkdir /var/lib/docker
echo "UUID=$(sudo blkid -s UUID -o value /dev/sdb) /var/lib/docker xfs defaults,pquota 0 0" | sudo tee -a /etc/fstab
sudo mount /var/lib/docker
sudo cp -a /var/lib/docker.old/. /var/lib/docker/
sudo systemctl start docker
```

Remove `/var/lib/docker.old` once everything runs. Keep [`pquota`](https://man7.org/linux/man-pages/man5/xfs.5.html) from then on: without it, Docker can't use the volumes that were made with a limit. Instances that existed before get an enforced limit [with a backup and a restore](#change-the-limit).

## When the numbers look wrong

- **An instance "could not be measured":** folders that come and go make a count fail, and so do very many folders in each other. AgentRuntime tries again. After three failed tries on a low disk, it holds the instance's programs for the next count, for at most 2 minutes. If it can't be counted even then, it is stopped.
- **The disk is low, but no instance is over its limit:** a deleted file takes space as long as a program has it open. `sudo lsof +L1` shows such files. Stopping the instance frees the space.

The exact rules are in [Contracts](contracts.md#restarts-and-stops).

## Where next

- [Backup, restore and update](backup.md)
- [Everyday operations](operations.md)
