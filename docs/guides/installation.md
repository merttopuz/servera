# Installing Servera on a server

Servera runs on one Ubuntu server to start with; more nodes can be added later.

## Requirements

- Ubuntu Server **24.04 LTS or 26.04 LTS**, amd64 or arm64, a fresh install is best
- 2 GB RAM minimum (production: as much as your apps need, plus ~1 GB for Servera)
- 20 GB free disk minimum. Runtime logs are kept in the control plane's database for 7 days
  (`SERVERA_LOG_RETENTION`, ADR 0020): budget roughly the apps' daily log volume times seven,
  more for chatty services
- Ports 80 and 443 reachable from the internet, root access over SSH
- DNS (at your DNS provider):
  - `A`/`AAAA` record for the dashboard, e.g. `servera.example.com` → server IP
  - wildcard record for apps, e.g. `*.apps.example.com` → server IP

## Install

Download `install.sh` from a [release](https://github.com/tayfunerbilen/servera/releases), read it,
then run it with the release to install:

```bash
sudo bash install.sh --version v0.4.0 \
  --panel-domain servera.example.com --apps-domain apps.example.com --email ops@example.com
```

The images are public on `ghcr.io`; `--registry-user` and `--registry-token` are only for a private
mirror (see [Upgrading](upgrading.md#private-images)).
`--build` builds the images from source instead (with `--repo`/`--ref`), Servera's PostgreSQL images
for 16, 17 and 18 included (a few minutes the first time, cached after).

New PostgreSQL databases run Servera's own image (`servera-postgres:<major>-<version>`,
[ADR 0027](../adr/0027-database-images.md)), pulled from the same registry as Servera; the installer
sets `SERVERA_POSTGRES_IMAGE` accordingly, and a mirror can be named there.

### Servers without internet access or a public address

- **Offline install:** on a machine with access, `docker save -o servera.tar
  ghcr.io/tayfunerbilen/servera-server:v0.4.0 ghcr.io/tayfunerbilen/servera-agent:v0.4.0`, copy the
  file over, and run the installer with `--version v0.4.0 --images servera.tar`. Upgrades work the
  same way: `docker load -i …` then `upgrade.sh --version … --no-pull`.
- **TLS:** `--tls acme` (default) gets Let's Encrypt certificates and needs the domains to point at
  the server from the internet. `--tls internal` issues certificates from Caddy's own CA, for a LAN or
  a lab where Let's Encrypt cannot reach the server (browsers ask to trust it once). `--tls none`
  serves plain HTTP, for setups where another proxy terminates TLS. `--email` is optional: Let's Encrypt
no longer sends expiry warnings, and Servera renews certificates on its own.

The installer is idempotent. It:

1. checks the OS version, architecture, memory, disk, ports and DNS;
2. installs Docker Engine from Docker's official repository and sets `live-restore` (containers keep
   running while Docker itself restarts or upgrades), log rotation and address pools for many
   private networks;
3. enables unattended security upgrades and a firewall that allows only SSH, HTTP and HTTPS
   (skip with `--no-firewall`); turns SSH password login off when root or the user running it
   already has a key, so nobody is locked out (keep it with `--keep-ssh-passwords`); and adds an
   hourly SMART check whose results the agent reports with RAID state ([Disks](disks.md));
4. writes `/opt/servera/.env` with freshly generated secrets (mode 600) and keeps it on upgrades;
5. pulls the signed release images (verifying the signature when `cosign` is installed), takes the
   stack definition and `upgrade.sh` from them, and starts the stack;
6. waits until the control plane is healthy. Run again on an installed server, it upgrades through
   `upgrade.sh` (database backup first, automatic rollback; nothing happens if the version is the same).

The installer ends with a link like `https://servera.example.com/setup#token=…`: open it to create
the owner account. Creating it needs the **setup token** (`SERVERA_SETUP_TOKEN` in
`/opt/servera/.env`), so nobody who finds the new server before you can claim it. The token is in
the link's fragment, which browsers never send to the server. Once the owner exists, the token has no
further use. (A server without `SERVERA_SETUP_TOKEN`, such as one installed by an older installer,
generates a token at start and keeps it in `/var/lib/servera-server/setup-token` inside the
`servera-server` container until the owner is created.)

Right after the owner is created, the **welcome steps** offer what to set up next: off-site backups
and the recovery key, a notification channel, Cloudflare, GitHub, and a first project (for example
an import from Railway). Every step is optional and can be done later in Settings; until they are
done, Projects shows them as a short checklist.

## After installing: five things to do

1. **Settings → Account:** turn on two-step sign-in, and save its recovery codes
   ([your account](account-security.md)).
2. **Back up `/opt/servera/.env` outside the server.** `SERVERA_SECRET_KEY` decrypts every variable.
3. **Settings → Backups:** add off-site storage (a Hetzner Storage Box over SFTP, or S3-compatible
   storage). See [backups](backups.md).
4. **Settings → Git:** create the GitHub App so private repositories build and pushes deploy
   instantly ([GitHub](github.md)).
5. **Save the recovery key** shown on the Backups section. Off-site backups are encrypted with it; it is
   the one thing you need to restore them on a brand-new server.

## Files and directories

| Path | Contents |
|---|---|
| `/opt/servera/.env` | configuration and secrets |
| `/opt/servera/compose.yaml`, `caddy.json` | stack definition (replaced on upgrade) |
| `/opt/servera/src` | source used to build the images |
| `/var/lib/servera/backups` | local backups (off-site copies are separate) |
| Docker volumes `servera-*` | control-plane database, certificates, build cache, CLI uploads (`servera-server-data`, kept 14 days) |
| Docker volumes `servera-vol-*` | your services' volumes |

## Testing the installer

`scripts/vm-install-test.sh` (macOS with Lima) installs a release-like build on a fresh Ubuntu 26.04
virtual machine exactly as on a server: firewall, Docker, secrets, the stack with `--tls internal`,
then deploys an app and fetches it over HTTPS, runs the installer again, upgrades with `upgrade.sh`
and reboots the machine to check that everything comes back on its own.

## Upgrading

`sudo /opt/servera/upgrade.sh` upgrades to the newest release (`--version <tag>` for another, or
run the installer again): the control-plane database is backed up first, apps keep serving, and the
upgrade rolls back automatically if the new version is not healthy. Settings → Updates says when a
new release exists. See [Upgrading Servera](upgrading.md).

## Uninstalling

`docker compose -f /opt/servera/compose.yaml down` stops Servera but keeps every volume and backup.
Deleting data is deliberately a manual step: remove the `servera-*` volumes, the containers labelled
`dev.servera.managed=true`, `/opt/servera` and `/var/lib/servera` yourself after taking final backups.
