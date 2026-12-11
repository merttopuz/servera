# Upgrading Servera

Servera releases are versioned container images (`ghcr.io/tayfunerbilen/servera-server` and
`servera-agent`, `linux/amd64` and `linux/arm64`, signed with cosign) built by the release workflow
for every `v*` tag ([ADR 0015](../adr/0015-releases-and-upgrades.md)). Any earlier release upgrades
directly to the newest one ([ADR 0021](../adr/0021-upgrade-compatibility.md)).

## Is there a new version?

**Settings → Updates** shows the installed version, the newest release with its notes, the
**Upgrade** button and the command that does the same; the Settings tab shows a dot when a newer
release exists. An installation on a final release is offered final releases; one on a release
candidate is offered the next candidate too. The control plane asks GitHub every 6 hours (a plain request that reveals only that an installation of your version
exists). Turn it off with `SERVERA_UPDATE_CHECK=off` in `/opt/servera/.env`.

On the server:

```bash
sudo /opt/servera/upgrade.sh --check
```

## Upgrade from the dashboard

**Settings → Updates → Upgrade** ([ADR 0022](../adr/0022-one-click-upgrades.md)): confirm with your
password, and Servera upgrades itself the way the command below does, backup and automatic
rollback included.

- The button starts the **upgrader** on the control plane's server: a one-off container of the new
  release's agent image (`servera-upgrader`) that runs that release's `upgrade.sh`. It is neither
  the control plane nor the agent, so it keeps going while both restart.
- The images are the release's own, by digest: its `images.txt`, published with the release by the
  workflow that verified their signatures. The API takes only the newest release's version, never
  an image name, and only from an owner's dashboard session with the password.
- The page shows each step, loses the connection while Servera restarts (about a minute), and
  reconnects on its own to show how it ended: **Now on vX**, or **Went back to vY** with the reason
  and the log. You can close the page meanwhile; the result is kept in
  `/var/lib/servera/upgrade/status.json`, the log beside it.
- A deploy running at the time is restarted: the page says so first.
- Then, with several servers, **Upgrade Servers** upgrades each other server's agent the same way,
  one at a time, stopping at the first that does not come back.

The button needs a release that publishes `images.txt` (from v0.1.0-rc.5 on) and an agent that can
start the upgrader: an installation older than that upgrades with the command once.

## Upgrade the control-plane server from the terminal

```bash
sudo /opt/servera/upgrade.sh
```

upgrades to the newest release (`--version v0.4.0` for a specific one). What happens:

1. the images of the new version are pulled (the script stops if they are not available);
2. the new version's stack definition and upgrade script are taken from its image; when that
   script differs from the installed one, it takes over, so each release upgrades itself;
3. Servera's own database is backed up to
   `/var/lib/servera/upgrade-backups/<time>-before-upgrade.dump` and the backup is checked, and
   the current stack files are kept beside it; the last 10 upgrades are kept;
4. the new stack files are installed, the exact version is pinned in `/opt/servera/.env` and the
   stack restarts. **Apps keep serving**: only the control plane and the agent restart. When a
   release changes the edge (Caddy) itself, the script says so first: the edge restarts and public
   requests are refused for about a second;
5. the script waits up to 3 minutes for the control plane to report the new version and for the
   agent to reconnect;
6. if that fails, it restores the database from the backup, puts the previous stack files and
   images back, starts them, and exits with an error explaining what happened.

Dashboard changes made while a failed upgrade was in progress are lost in the rollback; app data is
never touched by upgrades. The dashboard and API are unavailable for the few seconds the control
plane restarts, so upgrade when no deploy is running.

Running the installer again (`install.sh --version …`) does the same.

**From the 0.1.0 release candidates**, run the installer again instead of `upgrade.sh`: their
upgrade script cannot take over the new stack definition.

## Upgrade worker nodes

On each additional node, after the control plane:

```bash
sudo /opt/servera/upgrade.sh --agent-only
```

The agent and the node's stack definition are switched; the agent must reconnect within 3 minutes,
otherwise the previous ones come back. Agents of the previous version keep working with the new
control plane, so nodes can be upgraded one at a time.

**An installation built from source** (`--build`) has no images in a registry: each server builds
its own, Servera's PostgreSQL images included, tagged with the version it was built from. Upgrade
every server, the control plane's first, by running the installer again on each with `--build` and
the same `--ref` (a worker node with its `--join` and `--node-token`). Give a full commit hash rather
than a branch: a branch that moves while the servers build gives them different versions. Until a server is rebuilt, new
databases cannot be placed on it: it does not have the new version's PostgreSQL images, and
Servera's own images are never pulled from a public registry.

## Private images

The release images are public. For a private mirror, create a token that can read it and log in
once on every server:

```bash
echo <token> | sudo docker login <registry> -u <user> --password-stdin
```

(or pass `--registry-user` and `--registry-token` to the installer), and point
`SERVERA_RELEASES_URL` in `/opt/servera/.env` at the mirror's release feed.

## Verifying images

```bash
cosign verify ghcr.io/tayfunerbilen/servera-agent:v0.4.0 \
  --certificate-identity-regexp 'https://github.com/tayfunerbilen/servera/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The installer does this automatically when `cosign` is installed.

## Making a release

1. **Migrations**: CI runs `scripts/check-migrations.sh`, which refuses a migration that would break
   the previous release (dropping or renaming a column, changing its type, making it `NOT NULL`)
   unless it is marked `-- servera:contract <reason>`. Split such a change over two releases:
   add and write both (expand), drop the old one a release later (contract).
2. **Upgrade paths**: run `scripts/upgrade-path-test.sh --from <tag>` for every earlier final
   release. It installs that release on a fresh VM with its own installer, deploys an app, upgrades
   while requesting the app every 200 ms, checks the data, starts the earlier release on the new
   schema, tests the hand-over to a newer upgrade script, an edge restart, and a rollback.
3. **Regression**: `scripts/regression.sh` on the dev stack with node 2 and node 3 runs every
   end-to-end test the release needs, each in the conditions it was written for (two-server tests
   with node 3 out of placement, takeover with all three, a pause for the sign-in limit), and prints
   one summary. The templates run in CI (`templates.yml`, every night and by hand).
4. **Release notes**: rename `## Unreleased` in `CHANGELOG.md` to the version and date, with
   **Upgrade notes** when anyone has to do something. A final release without its section is
   refused; the section becomes the GitHub release notes and the text in Settings → Updates.
5. Tag and push:

```bash
git tag -a v0.4.0 -m "Servera v0.4.0" && git push origin v0.4.0
```

Tags with a suffix (`v0.4.0-rc.1`) become pre-releases and do not move `latest`.

## Testing

- `scripts/upgrade-test.sh` runs against the dev stack: a good upgrade keeps data and writes the
  backup; an upgrade to a version that deletes data and crashes is rolled back and the data is
  restored.
- `scripts/upgrade-path-test.sh` is the full path test above, on a VM (Lima).
- `scripts/vm-install-test.sh` installs on a fresh VM, upgrades and reboots.
