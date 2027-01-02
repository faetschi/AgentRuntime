# When something doesn't work

**Goal:** find the cause in two steps.

## 1. See which part has the problem

Run these on the server, in AgentRuntime's folder:

```bash
docker compose -f deploy/docker-compose.yml --env-file .env ps
docker logs --tail 50 agentruntime-edge      # logging in, opening, starting and stopping
docker logs --tail 50 agentruntime-manager   # containers, backups, disk
docker logs --tail 50 agentruntime-egress    # AI requests, refused connections
```

All services should be `healthy`. If a service restarts again and again, its log names the setting in `.env` that is wrong. The overview on the [admin page](operations.md#the-admin-page) also shows most problems.

## 2. Look up what you see

### Starting fails

| You see | Cause and what to do |
|---|---|
| `set AGENTRUNTIME_SECRET in .env` or `must have at least 32 characters` | The secret is missing or too short: [step 2](try-it.md#2-set-a-secret) |
| `port is already allocated`, or that a port is not available | Something else uses port 80 or 443. Set [other ports](reference.md#address-and-certificate). |
| A download fails while building | No internet, or a [company proxy](company-network.md#the-way-out) |
| `not a certificate in PEM format` or `holds a private key` | A wrong file in `deploy/ca`: [your company's own certificate authority](company-network.md#your-companys-own-certificate-authority) |
| Caddy restarts again and again | Mostly the certificate: [usual mistakes](https.md#usual-mistakes) |

### The browser warns or finds nothing

| You see | Cause and what to do |
|---|---|
| "Your connection is not private", `NET::ERR_CERT_AUTHORITY_INVALID` | The browser doesn't know who signed the certificate. On a test PC that is expected. See [HTTPS and certificates](https.md). |
| The portal opens, an instance does not | The DNS record or the certificate for `*.<domain>` is missing |
| The address is not found on your own PC | Add `127.0.0.1 agentruntime.localhost alice.agentruntime.localhost` to the PC's hosts file, with one name for each instance |

### Logging in fails

| You see | Cause and what to do |
|---|---|
| "Too many logins from your network" | Many logins at once from one address. With Docker Desktop, or a proxy in front that is not [named](company-network.md#the-way-in), all people seem to have one address. |
| "Too many attempts" | Wrong passwords for this name. Wait up to 30 seconds. |
| "The company login service can't be reached" | The server can't reach the identity provider, or doesn't trust its certificate. The `edge` log says which. |
| "Company login failed" | The `edge` log has the reason. For example, the client secret has expired. |
| The provider's own page complains about the redirect address | It must be exactly `https://<domain>/oidc/callback`, with the port if it is not 443 |
| "You have no instances yet" | Nobody has added this person to an instance: [add a member](people.md#add-a-team) |

### Opening an instance fails

| You see | Cause and what to do |
|---|---|
| "The instance is not available right now" | See the `manager` log. Often the image was not built: run the [start command](reference.md#start-command). If the instance runs but does not answer, an admin can press **Stop** on its page, and the next visit starts it again. If the message never goes away, `docker logs ar-i-<id>` shows why the instance doesn't start. |
| "Too many instances are running right now" | All places are taken. Stop one, or raise [`AGENTRUNTIME_MAX_RUNNING`](reference.md#limits). |
| "The server's disk is almost full", or that the instance holds more than its disk limit | [Make room](disk.md#make-room-on-the-server) |
| "The server has no free network" | Each instance, also a stopped one, needs a small network. Delete instances nobody needs, or set a larger [`AGENTRUNTIME_SUBNET_POOL`](reference.md#limits). |
| "This instance was being restored from a backup" | See [below](#an-instance-has-two-volumes) |
| "You can't start a session here", in Pi Roam | The person has [limited rights](people.md#limited-rights-for-users) and must pick their project |

### The AI does not answer

| You see | Cause and what to do |
|---|---|
| No models to choose from | The instance has no key: [AI keys and models](ai-keys.md) |
| Models, but no answers | The key is wrong or out of credit, or `AGENTRUNTIME_DEFAULT_MODEL` has a typo. The `egress` log shows the provider's status. |
| The wrong models after changing a key | Stop the instance and open it again |
| "Budget exceeded", "token limit exceeded", or that a model is not allowed | It comes from the [AI gateway](ai-gateway.md). Change the [budget, token limit](ai-gateway.md#limit-money-tokens-or-both) or virtual key there. |
| `the company proxy answered 407` in the `egress` log | Wrong or missing password in `AGENTRUNTIME_PROXY` |
| `the company proxy answered 403` | The proxy doesn't allow that site |
| `certificate signed by unknown authority`, `self-signed certificate in certificate chain`, `unable to get local issuer certificate` | [Your company's own certificate authority](company-network.md#your-companys-own-certificate-authority) is missing |

### File watching fails in an instance

`EMFILE`, "too many open files" or "inotify" in a development server or editor: the server allows too few file watchers for all instances together. [Raise the limit](server.md#1-let-many-instances-watch-files), then start the program again.

### A tool in an instance can't reach the internet

- Only ports 80 and 443 are open, through a proxy that is already set. Programs that ignore the proxy settings fail.
- Git works over HTTPS, not SSH.
- The server itself and your company network are blocked on purpose.

## An instance has two volumes

"This instance was being restored from a backup" means that a restore or a removal was cut off, and AgentRuntime can't tell which volume has all the files. It keeps the instance closed and **deletes nothing**. The `manager` log names the volumes.

1. Look into each one:

   ```bash
   docker run --rm -it -v <volume>:/data:ro alpine sh
   ```

2. If you are sure which one is whole, remove the other. **What you remove is gone for good.**

   ```bash
   docker exec agentruntime-manager agentruntime volume rm <volume>
   ```

3. If none is whole, copy out what you need, then restore a backup. It replaces them all, and everything since that backup is lost.

   ```bash
   docker exec agentruntime-edge agentruntime instance restore <id> <file>
   ```

If someone went back to an older version and then updated again, the volume `ar-v-<id>` has the work done in the older version, and the one with `--` in its name the work from before.

## Ask for help

Open an [issue](https://github.com/faetschi/AgentRuntime/issues) with what you did, what you saw, and the last lines of the log. **Remove names, addresses and secrets first.** Never post `.env`, a backup, or the log of an instance (`docker logs ar-i-…`): it contains a sign-in link.
