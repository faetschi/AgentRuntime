# HTTPS and certificates

**Goal:** the browser opens AgentRuntime without a warning.

At first, Caddy, the HTTPS part of AgentRuntime, signs its certificate with an authority that it made itself. No browser knows that authority. Each instance has its own address, so the warning comes back for each one.

## Which way fits?

| Way | When | Work on the PCs |
|---|---|---|
| [A certificate from a public authority](#use-your-own-certificate) | You have a public domain and can set its DNS records | None |
| [A certificate from your company's own authority](#use-your-own-certificate) | A public one is not possible or not wanted | Usually none: company PCs already trust that authority |
| [Caddy's own authority, trusted on your PC](#trust-it-on-your-own-test-pc) | You are testing | Once on your PC |
| [Caddy's own authority, trusted on all PCs](#trust-it-on-all-company-pcs) | You can get neither of the first two | The root certificate must go to every PC |

For a company, take one of the first two.

## Use your own certificate

One certificate must cover both `ai.company.com` and `*.ai.company.com`, with your domain. The `*` stands for one instance's name. So `*.company.com` does not cover `it.ai.company.com`.

You need two files. If you use Let's Encrypt, go to [its own section](#lets-encrypt).

| File | What it is |
|---|---|
| `fullchain.pem` | The server's certificate first, then the intermediate certificates. Not secret. |
| `key.pem` | The certificate's private key, without a password. **Secret.** |

The company's **root** certificate is something else. It doesn't go here. If AgentRuntime itself has to trust it, it goes into [`deploy/ca`](company-network.md#your-companys-own-certificate-authority).

### 1. Make the two files

Work on the server, in a folder only you can read, and run `umask 077` first. PEM is text that starts with `-----BEGIN`. A `.crt` or `.cer` can be that text or binary: open it and see.

| You have | Run |
|---|---|
| A binary certificate (`.cer`, `.crt`, `.der`) | `openssl x509 -inform der -in server.cer -out server.pem` |
| The chain in several PEM files | `openssl crl2pkcs7 -nocrl -certfile server.pem -certfile intermediate.pem \| openssl pkcs7 -print_certs -out fullchain.pem`, with one `-certfile` for each file, the server's first |
| `.p7b`: certificates only | `openssl pkcs7 -print_certs -in chain.p7b -out fullchain.pem`. If it says `no start line`, add `-inform der`. Check that the server's comes first. |
| `.pfx` or `.p12`: certificates and key, with a password | The three commands below |
| A key with a password (`BEGIN ENCRYPTED PRIVATE KEY`) | `openssl pkey -in encrypted.key -out key.pem` |

For a `.pfx`. An old one fails with `unsupported ... RC2-40-CBC`: then add `-legacy` to each command.

```bash
openssl pkcs12 -in company.pfx -nocerts -nodes -out key.pem
openssl pkcs12 -in company.pfx -clcerts -nokeys -out fullchain.pem
openssl pkcs12 -in company.pfx -cacerts -nokeys >> fullchain.pem
```

### 2. Check them

```bash
openssl x509 -in fullchain.pem -noout -pubkey | openssl sha256
openssl pkey -in key.pem -pubout | openssl sha256
openssl x509 -in fullchain.pem -noout -ext subjectAltName -enddate
openssl verify -CAfile company-root.pem -untrusted fullchain.pem -verify_hostname test.ai.company.com fullchain.pem
```

**You should see:**

- the same value from the first two commands. Otherwise the key belongs to another certificate.
- both names in the third, and when the certificate ends.
- `OK` at the end of the last. With a public authority, leave out `-CAfile company-root.pem`.

### 3. Put them in place

```bash
sudo mkdir -p /etc/ssl/agentruntime
sudo cp fullchain.pem key.pem /etc/ssl/agentruntime/
sudo chown root:root /etc/ssl/agentruntime/*.pem
sudo chmod 644 /etc/ssl/agentruntime/fullchain.pem
sudo chmod 600 /etc/ssl/agentruntime/key.pem
```

The key must belong to root, or Caddy can't read it. Copy real files, not links: the container can't see where a link points.

**Then delete your other copies of the key,** also the `.pfx`, or store them as carefully as passwords.

### 4. Name them in `.env`

```bash
AGENTRUNTIME_CERTS=/etc/ssl/agentruntime
AGENTRUNTIME_TLS="/certs/fullchain.pem /certs/key.pem"
```

`/certs` is that folder as Caddy sees it: leave it as it is. Run the [start command](reference.md#start-command).

**You should see** the portal and an instance without a warning.

### 5. When you replace the files

Caddy doesn't notice changed files. Tell it, every time:

```bash
docker exec agentruntime-caddy caddy reload --config /etc/caddy/Caddyfile --force
```

If a new file is wrong, this fails and the old certificate stays in use. But at the next start Caddy stops, and **the whole site is down**. So read the answer. Put the day the certificate ends into your calendar.

### Usual mistakes

`docker logs agentruntime-caddy` shows the messages.

| You see | Mistake |
|---|---|
| `private key does not match public key` | The key of another certificate, or the server's certificate is not the first in the file |
| `encrypted private keys are not supported` | The key has a password |
| `failed to find any PEM data` | The file is binary |
| `permission denied` | The key doesn't belong to root |
| `no such file or directory` | Wrong name or folder, or a link |
| `unable to get local issuer certificate` or `NET::ERR_CERT_AUTHORITY_INVALID` in browsers and tools | The intermediate certificate is missing, or the PC doesn't trust the authority |
| The portal works, instances show `NET::ERR_CERT_COMMON_NAME_INVALID` | `*.ai.company.com` is missing in the certificate |
| `NET::ERR_CERT_DATE_INVALID` | It has expired |

## Let's Encrypt

A certificate with `*` needs the [DNS challenge](https://letsencrypt.org/docs/challenge-types/). Use the [certbot plugin](https://eff-certbot.readthedocs.io/en/stable/using.html) of your DNS provider, so that it can renew by itself:

```bash
sudo certbot certonly --dns-<provider> -d ai.company.com -d '*.ai.company.com'
```

Save this as `/etc/letsencrypt/renewal-hooks/deploy/agentruntime` and make it executable. certbot runs it after each renewal:

```sh
#!/bin/sh
set -eu
mkdir -p /etc/ssl/agentruntime
cp -L /etc/letsencrypt/live/ai.company.com/fullchain.pem /etc/ssl/agentruntime/fullchain.pem
cp -L /etc/letsencrypt/live/ai.company.com/privkey.pem /etc/ssl/agentruntime/key.pem
chmod 600 /etc/ssl/agentruntime/key.pem
docker exec agentruntime-caddy caddy reload --config /etc/caddy/Caddyfile --force || true
```

Run it once by hand for the first certificate. Then go on with [step 4](#4-name-them-in-env).

## Trust it on your own test PC

To trust nothing, click **Advanced**, then **Proceed** (Firefox: **Accept the Risk and Continue**), once for each address. The browser may ask again later.

To get rid of the warning, trust Caddy's root certificate. **Until you remove it again, whoever controls that AgentRuntime can make certificates your PC trusts.**

Export it on the machine that runs AgentRuntime, in PowerShell or a macOS or Linux shell:

```bash
docker exec agentruntime-caddy cat /data/caddy/pki/authorities/local/root.crt > root.crt
```

If you copied the file from another machine, compare its fingerprint on both. Windows writes it without colons.

```bash
certutil -dump root.crt                                  # Windows: the line "Cert Hash(sha256)"
openssl x509 -in root.crt -noout -fingerprint -sha256    # macOS and Linux
```

Then trust it for your user, and close the browser completely:

| System | Trust it | Remove it |
|---|---|---|
| Windows, PowerShell | `certutil -user -addstore Root root.crt`. Windows asks you to confirm. | `certutil -user -delstore Root <hash>`, with the `Cert Hash(sha1)` from `certutil -dump root.crt` |
| macOS | `security add-trusted-cert -r trustRoot -k ~/Library/Keychains/login.keychain-db root.crt`. It asks for your password. | `security remove-trusted-cert root.crt` |
| Linux, Chrome and Chromium | The commands below | `certutil -d sql:$db -D -n agentruntime`, with `db` as below |

On Linux, `certutil` is in the package `libnss3-tools` (Debian, Ubuntu) or `nss-tools` (Fedora):

```bash
db=~/.pki/nssdb; [ -d $db ] || db=~/.local/share/pki/nssdb
certutil -d sql:$db -A -t "C,," -n agentruntime -i root.crt
```

In Firefox on Linux, or a browser installed as a snap or Flatpak, import `root.crt` in the browser's certificate settings, under **Authorities**.

## Trust it on all company PCs

**Avoid this way if you can.** The root's key lies on the server, in the Docker volume `agentruntime_caddy-data`. Whoever gets it can make certificates for **any** website, and every PC with the root trusts them. If the volume is lost, Caddy makes a new root, and you have to send out that one.

<details>
<summary>How to send the root certificate to all PCs</summary>

[Export the root](#trust-it-on-your-own-test-pc) as above and send it out:

- **Windows, Group Policy:** Computer Configuration → Policies → Windows Settings → Security Settings → Public Key Policies → Trusted Root Certification Authorities → Import.
- **Windows, Intune:** a **Trusted certificate** profile with the destination **Computer certificate store - Root**. It wants a binary `.cer` file: `certutil -decode root.crt root.cer`.
- **macOS:** a Certificates payload from your MDM.
- **Linux:** browsers keep their own list. Have your configuration tool run the Linux commands above for each user.
- **Firefox:** on Windows and macOS it takes over what the system trusts. The policy `Certificates` → `ImportEnterpriseRoots` makes sure of it. On Linux use the policy `Certificates` → `Install`.

</details>

## Where next

- [Run it on a server](server.md)
- [Company network](company-network.md)
