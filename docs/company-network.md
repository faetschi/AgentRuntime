# Company network

**Goal:** AgentRuntime works behind your company's proxies, with your own certificate authority or your own registry.

**Set only what your network has.** If the server has direct internet access and people reach it directly, you need nothing here. All settings go into `.env`. After a change, run the [start command](reference.md#start-command) again.

| Your network | Go to |
|---|---|
| People reach the server through a firewall, load balancer or reverse proxy | [The way in](#the-way-in) |
| The server reaches the internet only through a proxy | [The way out](#the-way-out) |
| Tools say `certificate signed by unknown authority` | [Your company's own certificate authority](#your-companys-own-certificate-authority) |
| Servers may not build images, or must take them from Harbor or the like | [Images from a registry](#images-from-a-registry) |

"The proxy" can mean the first or the second. They are different things.

## The way in

The proxy in front of AgentRuntime must:

- send `ai.company.com` and `*.ai.company.com` to this server's HTTPS port, and keep the name people typed (the `Host` header)
- speak HTTPS to this server too, and trust its [certificate](https.md)
- let WebSockets through, not hold answers back (buffering), and not cut quiet connections after less than a few minutes
- pass on the caller's address in `X-Forwarded-For`

Name the proxy's own addresses. Otherwise everyone counts as one person when logins are limited:

```bash
AGENTRUNTIME_TRUSTED_PROXIES="10.1.2.3 10.1.2.4"
```

If people use port 443, but the proxy reaches this server on another one, leave `AGENTRUNTIME_HTTPS_PORT` alone and set:

```bash
AGENTRUNTIME_HTTPS_LISTEN=8443
```

A firewall that only passes connections on needs none of this. We have not tested a login page of the proxy's own in front of AgentRuntime.

## The way out

```bash
AGENTRUNTIME_PROXY=http://proxy.company.com:8080
AGENTRUNTIME_NO_PROXY=.company.com,10.0.0.0/8
```

With a password: `http://user:password@proxy.company.com:8080`. Write special characters as codes, such as `%40` for `@`.

AgentRuntime uses the proxy for company login, AI providers, everything instances do on the internet, and the downloads while it builds images. Instances never see the proxy's password.

**List your own domains and networks in `AGENTRUNTIME_NO_PROXY`.** Instances must not reach your company network. If this server can't look a name up, AgentRuntime leaves it to the proxy, and most proxies can reach internal systems. Names on the list stay blocked for instances. So do endings like `.local`, `.internal`, `.lan` and `.corp`, always. Better still, let the proxy refuse internal targets for this server.

What the proxy must allow:

- `CONNECT` to port 443.
- The AI provider and the company login.
- For building the images: Debian, npm, Go and `codeload.github.com`.
- For the agents' work: GitHub, npm, PyPI and the like.

Passwords work as "Basic". For a proxy that wants a Windows login (NTLM, Kerberos), have it let this server through by its address, or run a small relay such as `cntlm`.

**Docker itself** downloads the base images and [needs its own setting](https://docs.docker.com/engine/daemon/proxy/), in `/etc/docker/daemon.json`. Then run `sudo systemctl restart docker`.

```json
{ "proxies": { "http-proxy": "http://proxy.company.com:8080", "https-proxy": "http://proxy.company.com:8080", "no-proxy": "localhost,127.0.0.1,.company.com" } }
```

**The [AI gateway](ai-gateway.md):** at each provider, set the proxy type to **Environment** (Edit Provider Config → Proxy). It accepts an address of your own only if this server can look the name up. If not, add the name under `extra_hosts`, [as for the prices](ai-gateway.md#where-the-prices-come-from).

If the proxy opens and re-signs HTTPS, the next section is for you too.

## Your company's own certificate authority

Many companies sign internal certificates themselves, or open and re-sign HTTPS traffic in their firewall. A program that doesn't know that authority then fails with `certificate signed by unknown authority`. Trusting it on the server is not enough, as containers have their own lists.

This is not about the certificate that browsers see: that one is under [HTTPS and certificates](https.md).

Put the root certificate, and intermediate ones if you have them, into `deploy/ca`, in PEM format. **No key belongs there.**

```bash
cp company-root.pem deploy/ca/
chmod 644 deploy/ca/company-root.pem
docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
docker restart agentruntime-gateway      # only if you use the AI gateway
```

Now company login, the connection to the AI provider, the gateway and the builds trust it, in addition to the public authorities. Each instance does after its next stop and start, for curl, Git, Node, npm, Python, pip and Go. Programs with a fixed list of their own, such as Java, need their own setting.

- A Windows export is often binary. The build then stops with `not a certificate in PEM format` and shows the command to convert it.
- To replace or remove a certificate, change the folder and run the same commands.

**Two places are outside AgentRuntime:**

- **Docker itself,** if the firewall re-signs its downloads. On Ubuntu and Debian: copy the file to `/usr/local/share/ca-certificates/` with the ending `.crt` and run `sudo update-ca-certificates`. Then run `sudo systemctl restart docker`, which stops everyone's instances.
- **People's browsers,** if your certificate comes from that authority.

## Images from a registry

Normally the images are built on the server and stay there. With a registry such as Harbor, one machine builds them, and servers only download them.

In `.env` on both machines, after `docker login harbor.company.com`:

```bash
AGENTRUNTIME_REGISTRY=harbor.company.com/agentruntime/
AGENTRUNTIME_VERSION=2026-12-29
```

The first ends with a slash. Choose a new version for every build.

On the machine that builds, with your certificate authority already in `deploy/ca`:

```bash
docker compose -f deploy/docker-compose.yml --env-file .env build
docker compose -f deploy/docker-compose.yml --env-file .env push edge instance
```

On the server, **instead of the start command, every time**:

```bash
docker compose -f deploy/docker-compose.yml --env-file .env pull
docker compose -f deploy/docker-compose.yml --env-file .env up -d --no-build --wait
```

- Don't leave out `pull`: instances start only from images that are already on the server.
- The server still needs this repository, at the same version, for the Compose file and the settings.
- Caddy and the AI gateway still come from Docker Hub. To take them from your registry too, copy them there and set `AGENTRUNTIME_CADDY_IMAGE` and `AGENTRUNTIME_GATEWAY_IMAGE`. The pinned versions are in `deploy/docker-compose.yml`.
- With the AI gateway, copy the files of `deploy/ca` to the server too, then `docker restart agentruntime-gateway`.
- The images hold your company's certificates but no secrets. Keep the project in the registry private anyway.

## Where next

- [Run it on a server](server.md)
- [When something doesn't work](troubleshooting.md)
