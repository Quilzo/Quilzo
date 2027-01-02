# Running the engine on a server

**This is not the normal way any more, and Quilzo's program does not offer it.**
[Quilzo](../README.md) is a program for Windows, for one person on their own
computer, and what they make goes online as
[finished pages and a small letterbox](../docs/cms.md#put-it-online), and not
with the engine. This directory is for whoever decides to run the engine under it on a
server of their own all the same, and for people who work on the engine. No
image is published; everything here is built from this checkout.

The public site needs two things the rest of the project does not: a real
certificate, and a process that comes back after a reboot. This directory has
both — a Caddyfile that gets and renews its own certificate, and a hardened
systemd unit.

Anything with 512 MB will do. This is one static binary and a directory.

There are two ways to run it here: with Docker Compose, which is the next
section, or as a systemd service, which is the one after.

## With Docker Compose

`compose.yaml` runs the admin, the published site and Caddy over one store.
Every Quilzo container is read-only, holds no capability and does not run as
root. The two Caddy containers are read-only too, and run as Caddy's image
does: as root, with the one capability to bind ports, because the caddy binary
carries it and will not start without it. You need Docker with the Compose
plugin, and for a real site a hostname whose DNS points at this machine
(`localhost` works for a trial).

Every command below is run in this directory, in this order:

```bash
cd deploy
cp compose.env.example .env    # then set QUILZO_DOMAIN in .env
set -a; . ./.env; set +a       # so the steps below name the addresses in .env
docker build -t "$QUILZO_IMAGE:$QUILZO_VERSION" ..   # the image .env names, from this checkout
docker compose run --rm admin init
docker compose run --rm admin auditlog dir /srv/audit
docker compose run --rm admin config set network.trusted_proxies "$QUILZO_PROXY_ADDRESS"
docker compose run --rm admin config set admin.behind_tls_proxy true
docker compose run --rm admin config set admin.base_url "https://localhost:$QUILZO_ADMIN_PORT"
docker compose run --rm admin config set site.base_url "https://$QUILZO_DOMAIN:$QUILZO_HTTPS_PORT"
docker compose run --rm admin demo --examples /srv/templates/examples
docker compose run --rm admin init --admin you
docker compose run --rm admin token issue first --principal you   # shown once: keep it
docker compose up -d
```

What each one is for:

- `docker build` makes the image every Quilzo container runs, from this
  checkout, under the name `.env` gives it (`quilzo:local`). `compose.yaml`
  names no default: it refuses to start until `.env` names one. Built from
  `main` it says it is `dev` (`quilzo version`), which is what it is. For an
  image you keep in a registry of your own this step is left out (below).
- `init` makes the store, on the `store` volume. Every Quilzo container
  names `/srv/store` in its entrypoint, so a command given to
  `docker compose run` cannot lose it; and every one is read-only, so a
  write anywhere but a volume fails out loud rather than going into a
  container's own layer, which `--rm` would delete.
- `auditlog dir` points the store at the audit log that `logd` writes. From
  then on the admin and the site hand it their records over a socket and
  cannot open the log to change one, and `logd` signs the log's heads with a
  key only it holds (below); `quilzo logd status` says whether the
  separation is in force. (`docker compose run` starts `logd` first, so it
  is running for every step after this one.)
- `network.trusted_proxies` is Caddy's fixed address on the network it
  shares with the site, the one address the site believes `X-Forwarded-For`
  from (see the note in `compose.yaml`). `.env` gives it, with the network's
  range, so it can be moved if this machine already uses that range.
- `admin.behind_tls_proxy` and `admin.base_url` say what the admin is: served
  over HTTPS by `admin-proxy`, at `https://localhost:` and the port in
  `.env`. The session cookie is Secure because of the first, and the second
  is the address every link to the admin names, the enrolment link below
  among them, so both come before it.
- `site.base_url` is the site's address, for what the admin sends out:
  newsletters, share links, booking confirmations. The site itself is given
  the same one by `compose.yaml`. On 443 the port is left out of both.
- `demo` installs Marginalia, the demonstration: a design, eleven pages and
  a small shop, published, so the site has something to serve the moment it
  starts. Its design goes to the `templates` volume, which the admin writes
  and the site reads; its example files go there too, because the rest of
  `/srv` is read-only. For a site of your own from the start, run
  `docker compose run --rm admin template use sections` instead: it writes a
  design and a sample page, and the site serves what you publish.
- `init --admin you` makes `you` the first administrator and prints the link
  that adds their passkey. Open it once the stack is up; it works once.
- `token issue first` is `you`'s token for the commands that come after
  these (below), and is shown once. As the store's first token, for its
  only administrator, it is recorded as `you`'s own, so it can do what a
  person does there, an access review among it. A store issues a token without being
  shown one only while it holds none at all, and signing in to the admin
  makes one, so the first is issued here, before the admin starts.
- `up -d` starts everything, and `restart: unless-stopped` brings it back
  after a reboot.

No image of Quilzo is published. To run one that you built and pushed to a
registry of your own, name it by its digest, so the stack runs that image and
no other: in `.env`, `QUILZO_IMAGE=ghcr.io/YOUR-NAME/quilzo` and
`QUILZO_VERSION=1.2.3@sha256:...`, and leave out the `docker build` step
above, which would build `main` under that name (and is refused
for a digest). A tag alone, `latest` above all, is whatever was pushed
under it last. Or build the image of a version here, from its tag and with
the version it is, so that `quilzo version` and the bill of materials
inside it say so (without `--build-arg VERSION` it is "dev"), under a name
of its own:

```bash
git checkout v1.2.3
docker build --build-arg VERSION=v1.2.3 -t quilzo:1.2.3 ..
# and in .env: QUILZO_IMAGE=quilzo and QUILZO_VERSION=1.2.3
```

### Reaching the admin

The admin is at `https://localhost:8443` (the port is `QUILZO_ADMIN_PORT`),
on this machine's loopback and nowhere else. It is served by `admin-proxy`, a
Caddy of its own on a network the internet-facing Caddy and the site are not
on. From another computer, forward the port over SSH and open the same
address there:

```bash
ssh -N -L 8443:127.0.0.1:8443 you@your-server
```

Its certificate comes from `admin-proxy`'s own authority. Trust it once on the
computer you sign in from, because a browser will not use a passkey on a page
whose certificate it does not trust: copy it out, and add it to that
computer's (or browser's) trusted certificates.

```bash
docker compose cp admin-proxy:/data/caddy/pki/authorities/local/root.crt quilzo-admin-ca.crt
```

### Commands once there is an administrator

From `init --admin` on, the store asks every command who is asking. Give a
command an administrator's token through the environment, never on its
command line, where anybody on the machine can read it:

```bash
export QUILZO_TOKEN=...    # the token `token issue first` printed
docker compose run --rm -e QUILZO_TOKEN admin logd status
```

Tokens are made on the command line, with an administrator's token: the
admin has no page for it. The first lasts a week (`token.ttl.default`), so
make the next before it ends, and one for each person or program that needs
one: `docker compose run --rm -e QUILZO_TOKEN admin token issue NAME --principal WHO`,
with `--person` for a person's own, to use themselves; without it a token is
recorded as a program's.

### Scheduled publishing

The admin publishes what is scheduled itself, at its time, on the authority of
whoever scheduled it, checked again when it goes out. To publish from a timer
of your own instead, turn the admin's off (`config set schedule.in_server
false`) and run this every minute with a publisher's token:

```bash
docker compose run --rm -e QUILZO_TOKEN admin schedule run
```

### Heads, receipts and the key that signs them

`logd` holds the key that signs the audit log's heads, in the `audit` volume:
`head.key`, which only `logd` can read, and `head.pub.json`, the public half,
both made when it first starts. The admin cannot write that volume and never
holds the key, so `auditlog head --save`, `agent receipt`, `apps receipt`,
`memory receipt`, the `proof` bundles, the heads offered to witnesses, the
audit stream, `engagement issue`, `feature export --sign` and research plans
are all signed by `logd`, over its socket; `logd status` says so. The admin
reaches the witnesses; `logd`, with no network, never does. It signs
for the admin only (`--sign-gid 65532`): the site runs in a group of its own
and hands `logd` its records, and nothing it asks for is signed. While
`logd` is stopped none of them can be made, and each says to start it; so
does `logd status`, and the admin's audit log screen. The heads
`auditlog head --save` keeps are in the store.

Hand `head.pub.json` to whoever checks a head or a receipt, and give them the
receipt:

```bash
docker compose cp logd:/srv/audit/head.pub.json .
docker compose run --rm -T -e QUILZO_TOKEN admin agent receipt RUN > receipt.json
```

They check it anywhere, against the keys you gave them rather than the ones
the receipt brought: `quilzo proof verify receipt.json --keys head.pub.json`,
or, without Quilzo, `python3 scripts/verify/verify.py receipt.json --keys
head.pub.json`.

### What the containers do not do

An agent that runs a program (`quilzo agent run --program`) runs it in the
native agent box, which makes a user namespace of its own, and Docker's
default system call filter refuses that inside a container: `quilzo agent
backends` says so and why. Run those agents where Quilzo runs on the machine
itself, or with a backend that runs the box elsewhere (`agent backends` lists
them). Every other agent, and the rest of Quilzo, works here as it does
anywhere.

The store is the `store` volume, and it is kept until you delete it:
`docker compose down` stops the stack and keeps every volume; only
`docker compose down -v` throws them away.

## As a systemd service

### 1. A user and a place

```bash
sudo useradd --system --home /srv/quilzo --shell /usr/sbin/nologin quilzo
sudo install -d -o quilzo -g quilzo /srv/quilzo
```

### 2. The binary

```bash
make build
sudo install -m 0755 bin/quilzo /usr/local/bin/quilzo
```

A release's binary for this machine does as well: it is static, so there is
nothing to install alongside it.

### 3. The store

Copy your `.quilzo` directory and your `templates` directory to
`/srv/quilzo`, owned by `quilzo`, so the store is `/srv/quilzo/.quilzo`. Then
check it from the server, and make what the site writes:

```bash
sudo -u quilzo quilzo theme check --dir /srv/quilzo/templates
sudo -u quilzo quilzo --root /srv/quilzo/.quilzo site --prepare
```

The unit makes the store read-only to the site except the paths `--prepare`
lists, and the site confines itself to the same paths with Landlock: a flaw
in the one process facing the internet cannot reach the store's policy,
tokens or configuration.

### 4. DNS

```
example.com         A   your.server.ip
```

### 5. The service

Edit the hostname in `--base-url`, then:

```bash
sudo cp deploy/quilzo-site.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now quilzo-site
sudo systemctl status quilzo-site
```

### 6. The certificate

Edit the hostname in the `Caddyfile`, then:

```bash
sudo caddy run --config deploy/Caddyfile
```

Caddy gets and renews the certificate itself, which is the whole reason it is
here rather than nginx: there is no cron job to have forgotten.

For a permanent install, `caddy add-package` / a `caddy.service` unit — the Caddy
documentation covers that better than this file would.

Caddy connects to the site from 127.0.0.1, so to the site every visitor is
Caddy until it is told Caddy is a proxy. Turn on `site.trusted_proxy` to
believe the address Caddy forwards; a proxy on this machine is believed
without being named, and only there. Leave `network.trusted_proxies` empty:
it is the admin's list as well as the site's, and naming 127.0.0.1 in it
would let any program on this machine choose its address on both.

### 7. Check it from outside

```bash
curl -sI https://example.com/
```

---

## The admin is deliberately not in any of this

It is loopback and it holds credentials. Putting it behind a public hostname is
the change that turns a compromise of the proxy into a compromise of the store.
Reach it over SSH instead:

```bash
ssh -N -L 8080:127.0.0.1:8080 you@your-server
# then open http://localhost:8080: a passkey needs a name, not an address
```

### Except what the identity provider calls

Provisioning (`quilzo scim`) and the identity provider's security events
(`quilzo signals`) are sent by the provider to the admin, so those two paths need
a public https address while everything else stays on loopback. The `Caddyfile`
has a block, commented out, that publishes `/scim/v2/` and `/sso/signals` and
answers 404 for every other path. Each endpoint authenticates the provider with a
bearer of its own, and the shield can turn either off (`scim`, `signals`).

Give the provider the same hostname the admin's single sign-on uses, since the
receiver's address is derived from it: the OIDC redirect URI, or the SAML
provider's `--url`.
