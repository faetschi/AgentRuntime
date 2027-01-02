# Run it on a server

**Goal:** your colleagues open `https://ai.company.com`, log in without a browser warning, and work in their instances. Backups run every night.

If you don't know AgentRuntime yet, [try it on your PC](try-it.md) first.

> **Before you plan with it:** AgentRuntime is tested automatically on Ubuntu 24.04 machines at GitHub, and on Debian 12 and AlmaLinux 9 in simulated servers. Nobody has used it for real work on a Linux server of their own yet. Start with a few people and keep your backups.

## You need

- A Linux server with an x64 processor, and [Docker Engine](https://docs.docker.com/engine/install/) 28 or newer with Compose.
- `sudo` on that server, and your user in the `docker` group: run `sudo usermod -aG docker "$USER"`, then log out and in again. That group [can do everything root can](https://docs.docker.com/engine/install/linux-postinstall/), so limit who is in it.
- A domain of its own, such as `ai.company.com`, and someone who can set its DNS records.
- A certificate for `ai.company.com` **and** `*.ai.company.com`.
- Access to the internet, or a [company proxy](company-network.md#the-way-out).

### How big a server?

Only running instances use memory, and they stop when nobody uses them. So count the instances in use **at the same time**, not all employees.

| Instances in use at once | Memory | Disk, without backups |
|---|---|---|
| 5 | 8 GB | 50 GB |
| 12 | 16 GB | 80 GB |
| 28 | 32 GB | 160 GB |
| 60 | 64 GB | 320 GB |

These numbers are calculated, not measured: 2 GB of memory for the server, 1 GB for each instance at work, and a reserve. Big builds need up to 4 GB in one instance. For the disk: 20 GB for the system and images, and 5 GB for each instance, also for stopped ones. CPUs are not sized. [What was measured](reference.md#measured)

Several instances that start at once need extra memory for a few seconds, up to 1.2 GB each. When three people opened theirs at once in our test, some starts failed on a server with 4 or 6 GB. With 8 GB all worked.

**Backups can need far more disk than the instances.** The nightly script keeps 14 nights in a folder, and the 2 newest backups of each instance also in Docker. [Plan for that](backup.md#how-long-backups-are-kept).

On Linux 7.0, one program that uses up an instance's memory can end the whole instance. We saw that on 7.0, not on 5.15 and 6.8.

## 1. Let many instances watch files

Linux normally allows only 128 file watchers for each user ID, and all instances run as the same one. With many instances or development servers, file watching then fails in all of them (`EMFILE`). Raise the limit for good:

```bash
echo "fs.inotify.max_user_instances=8192" | sudo tee /etc/sysctl.d/60-agentruntime.conf
sudo sysctl --system
```

**You should see** `8192` at the end of this line:

```bash
sysctl fs.inotify.max_user_instances
```

## 2. Get the code

```bash
sudo git clone https://github.com/faetschi/AgentRuntime.git /opt/AgentRuntime
sudo chown -R "$USER" /opt/AgentRuntime
cd /opt/AgentRuntime
cp .env.example .env
chmod 600 .env
```

Run every command below in this folder.

## 3. Set the secret and the domain

```bash
sed -i "s/^AGENTRUNTIME_SECRET=$/AGENTRUNTIME_SECRET=$(openssl rand -hex 32)/" .env
sed -i "s/^AGENTRUNTIME_DOMAIN=.*/AGENTRUNTIME_DOMAIN=ai.company.com/" .env
```

**Keep the secret.** If it changes, every internal key changes with it.

Now open `.env` and look at two more settings:

- `AGENTRUNTIME_MAX_RUNNING`: how many instances may run at once, 20 by default. Set it to fit your memory.
- `AGENTRUNTIME_SUBNET_POOL`: set another network if your company already uses `10.200.0.0/16`.

[All settings](reference.md#settings)

## 4. Set the DNS records

Point `ai.company.com` and `*.ai.company.com` at the server. Each instance gets an address such as `it.ai.company.com`.

Nothing else should run below `ai.company.com`. Pages inside an instance can set cookies for the names next to them.

**You should see** the server's address for both:

```bash
getent hosts ai.company.com test.ai.company.com
```

## 5. Put the certificate in place

Follow [Use your own certificate](https.md#use-your-own-certificate) up to the two lines in `.env`. Step 6 here starts AgentRuntime.

Without them, AgentRuntime makes its own certificate and every browser warns.

## 6. Start it

```bash
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
```

This is the [start command](reference.md#start-command). Run it again after each change in `.env`.

**You should see** `Healthy` for `agentruntime-caddy`, `agentruntime-edge`, `agentruntime-manager` and `agentruntime-egress`. This must print `ok`:

```bash
curl -fsS https://ai.company.com/healthz
```

With a certificate from your company's own authority, add `--cacert company-root.pem`.

## 7. Make yourself a platform admin

```bash
docker exec -it agentruntime-edge agentruntime user add alice --display "Alice"
docker exec agentruntime-edge agentruntime user admin alice on
```

Log in at `https://ai.company.com` and click **Admin**. The overview shows what to do first: create people, create an instance, add members, check the AI key.

## 8. Limit who can reach it

**A rule in `ufw` or `firewalld` does not close ports 80 and 443.** [Docker's published ports go past them](https://docs.docker.com/engine/network/packet-filtering-firewalls/).

Use the firewall of your network, or [Docker's own chain](https://docs.docker.com/engine/network/firewall-iptables/). This lets in only `10.0.0.0/8` through the interface `eth0`. Put in your own network and interface:

```bash
for port in 80 443; do
  sudo iptables -I DOCKER-USER -i eth0 -p tcp -m conntrack --ctdir ORIGINAL --ctorigdstport $port ! -s 10.0.0.0/8 -j DROP
done
```

The rules are gone after a reboot unless you save them, for example with `iptables-persistent`. IPv6 needs rules of its own: if the server has a public IPv6 address, test from outside.

Another web server or proxy goes in front of Caddy, not in its place: see [Company network](company-network.md#the-way-in).

## 9. Turn on the nightly backup

Follow [Back up every night](backup.md#back-up-every-night), run the script once by hand, and copy the backups to another machine.

## Before you let people in

- [ ] The address opens without a warning on a colleague's PC, and so does one instance.
- [ ] The last line of the backup log says `OK`, and you tried a [restore on a spare machine](backup.md#restore-everything-on-a-new-server) once.
- [ ] An agent answers in an instance: [AI keys and models](ai-keys.md).
- [ ] You know [how the disk limit works on this server](disk.md#which-kind-do-you-have).
- [ ] You know who gets [which rights](people.md#roles), and that members of one instance can see everything in it.

To prove the separation between instances on your own server, run the [tests](../CONTRIBUTING.md#test-it) there **before** you store any data on it.

## Where next

- [People, teams and rights](people.md)
- [AI keys and models](ai-keys.md)
- [Company login](company-login.md)
- [Everyday operations](operations.md)
