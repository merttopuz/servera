# The servera CLI

`servera` deploys and operates apps and databases on your Servera installation from a terminal.
Its commands and flags follow the Railway CLI, so `railway up` becomes `servera up`, `railway
logs -b` becomes `servera logs -b`, and so on. The full mapping is in the
[parity matrix](../research/railway-cli-mcp-parity.md); the design is in
[ADR 0012](../adr/0012-cli-and-mcp.md).

## Install

From your installation, which serves an installer for the CLI that matches its version (the release
is checked against its SHA-256 checksums):

```bash
curl -fsSL https://servera.example.com/cli/install.sh | sh
```

Or download it from the [GitHub releases](https://github.com/tayfunerbilen/servera/releases), or
build it from the repository (a single static binary, no runtime dependencies):

```bash
make build-cli            # → bin/servera
sudo install bin/servera /usr/local/bin/servera
```

Cross-compile for another machine with `GOOS=linux GOARCH=amd64 go build -o servera ./cmd/servera`.
Shell completion: `servera completion bash|zsh|fish|powershell --help`.

## Sign in

```bash
servera login https://servera.example.com
```

The CLI shows a code like `QX7K-M2PD` and opens the dashboard at `/cli-login`. Type the code from
your terminal (the link never carries it, so nobody can send you a link that approves their own
CLI), check the client name, address and time shown, and click **Authorize**; the CLI receives an API token named "CLI on <hostname>" and stores
it in `~/.config/servera/config.json` (mode 0600). `--browserless` prints the URL instead of
opening a browser (SSH sessions, containers).

For CI and scripts, create a scoped token (`servera token create ci --project shop --role member`,
see [API tokens](api-tokens.md)) and either run
`servera login https://… --token srv_…` or set environment variables, which override the config file:

```bash
export SERVERA_URL=https://servera.example.com
export SERVERA_TOKEN=srv_...
```

`servera whoami` shows who you are (and the token's scope); `servera logout` revokes and removes the
stored token.
`SERVERA_CONFIG` points the CLI at another config file.

## Link a directory

Most commands act on a project, environment and service. Link a directory once and they default to it:

```bash
servera init                 # create a project named after the directory and link it
servera link                 # or: pick an existing project, environment and service
servera link -p shop -e production -s api   # non-interactive
servera service link worker  # change only the service
servera environment link staging
servera status               # what is linked, and the state of every service
servera unlink
```

Links are stored per directory and apply to subdirectories. Every command also accepts
`-p/--project`, `-e/--environment` and `-s/--service` (IDs or names) to target something else.
Without a linked service, a project with exactly one app service uses that one.

## Deploy

| What | Command |
|---|---|
| Upload and deploy the current directory | `servera up` |
| …a subdirectory, without waiting | `servera up ./api -d` |
| …in CI (build logs, then exit; non-zero on failure) | `servera up --ci -m "build $GIT_SHA"` |
| …machine-readable (NDJSON logs + final JSON result) | `servera up --json` |
| …into a brand-new project and service | `servera up --new --name shop` |
| Deploy the configured repository/image | `servera redeploy --from-source` |
| Deploy one commit | `servera redeploy --commit 3f2a9c1` |
| Re-run the latest deployment with current settings | `servera redeploy -y` |
| Restart containers without rebuilding | `servera restart -y` |
| Stop the service (volumes are kept) | `servera down -y` |
| Scale | `servera scale 3` |
| Deployment history | `servera deployment list` |

`servera up` uploads exactly the files Git would track in a repository (tracked and untracked,
honouring `.gitignore`). Outside a Git repository it walks the directory and skips `.git`,
`node_modules` and patterns from `.serveraignore`, `.gitignore` and `.dockerignore`;
`--no-gitignore` uploads everything except `.git`. The build uses the Dockerfile at the root if
there is one, otherwise Railpack (see [ADR 0006](../adr/0006-builds.md)); set the builder
explicitly in the service settings to override that. In a terminal, `servera up` keeps streaming
the service's logs after the deployment is live; Ctrl-C stops watching, not the service.

## Services, databases, domains, volumes

```bash
servera add -d postgres                  # postgres | mysql | redis | mongo
servera add -r owner/repo --branch main  # from GitHub (private repos need the GitHub App)
servera add -i nginx:1.27 -s proxy       # from an image
servera add -t n8n                       # a template: the app with its databases (-t list lists them)
servera add -s web                       # empty; deploy it with `servera up`
servera service source connect --repo owner/repo   # (re)connect a source
servera deploy -t postgres               # provision a template
servera templates search redis

servera domain                           # generate <service>-<project>.<base domain> (see Domains)
servera domain shop.example.com -p 3000  # custom domain routed to port 3000
servera domain list
servera domain status shop.example.com   # attached? DNS? certificate?
servera domain delete shop.example.com -y

servera compose import docker-compose.yml # its services, see the Compose guide (--dry-run first)
servera tcp-proxy create -s Postgres      # public port, see the TCP proxy guide
servera bucket create Uploads            # S3-compatible bucket, see the buckets guide
servera bucket credentials Uploads       # BUCKET=… ACCESS_KEY_ID=… as a .env block (--reset for a new key)
servera bucket list
servera volume add --mount-path /data
servera volume list
servera volume delete -v /data -y        # the service must be stopped first
```

## Variables

```bash
servera variables                        # resolved values; inherited ones are dimmed
servera variables --kv                   # KEY=VALUE, raw values
servera variables --json
servera variable set API_URL=https://… LOG_LEVEL=info
servera variable set DATABASE_URL='${{Postgres.DATABASE_URL}}'   # a reference
cat key.pem | servera variable set TLS_KEY --stdin
servera variable delete LOG_LEVEL
```

Setting or deleting variables redeploys the service so the change takes effect; pass
`--skip-deploys` to batch several changes.

## Logs

```bash
servera logs                       # the service's recent runtime logs (across deploys), then new lines
servera logs -n 100                # the last 100 lines, then exit
servera logs -f error -S 30m       # lines containing "error" from the last 30 minutes
servera logs -b                    # build logs of the latest deployment
servera logs 01a2…                 # build and deploy logs of one deployment
servera logs --latest              # newest deployment, even while building or after a failure
servera logs --json                # one JSON object per line: ts, stream, line
```

`--since`/`--until` take RFC 3339 times or durations (`15m`, `2h`). `servera logs --http` shows
requests from the edge proxy with `--method`, `--status`, `--path` and `--request-id` filters (see
[HTTP logs](http-logs.md)); Railway's network and DNS log types are not available yet.

## Shells and commands

| Command | Where it runs | Variables |
|---|---|---|
| `servera run -- npm run migrate` | your machine | the service's, resolved |
| `servera shell` | your machine (a subshell) | the service's, resolved |
| `servera ssh` | inside the running container (interactive shell) | the container's |
| `servera ssh -- ls -la /app` | inside the container, one command | the container's |
| `servera connect [Postgres]` | `psql`/`mysql`/`valkey-cli`/`mongosh` inside the database container | n/a |

`ssh` and `connect` work without a terminal too, so they can be piped:

```bash
echo 'select count(*) from users;' | servera connect Postgres
servera ssh -- cat /app/config.json > config.json
```

Files can be listed and copied out of a running service and its volumes:

```bash
servera service files browse /app/storage
servera service files download /app/storage/report.pdf ./report.pdf
servera service files download /app/uploads ./uploads      # whole directory (needs tar in the image)
servera volume browse -s Postgres                          # paths are relative to the volume
servera volume files download 18/docker/PG_VERSION -s Postgres
```

The remote exit code becomes the CLI's exit code. Sessions go through the control plane, which
checks your project role and writes an audit log entry; nothing is opened on the nodes.

The dashboard has the same sessions in a service's **Terminal** tab: a shell in the running
container, and for a database a **Database client** tab that opens what `servera connect` opens.
The same rules apply: any member can open a shell in an app, while a database's shell and client
both need a project admin (the tab is not shown to others on a database), and each session is
written to the audit log. When a service runs more than one replica, the tab picks
which one. **Restart** opens a fresh session; the old one ends when you leave the tab.

## Backups and point-in-time recovery

```bash
servera backup list -s Postgres
servera backup create -s Postgres          # logical dump, waits for it
servera backup create -s Postgres --base   # base backup for PITR
servera backup restore 01a2… -y            # safety backup first, then restore
servera postgres pitr status -s Postgres   # is PITR on, earliest point
servera postgres pitr -s Postgres --to 15m # restore into a NEW service as of 15 minutes ago
```

See [Backups and point-in-time recovery](backups.md).

## Everything else

```bash
servera list                       # projects (also: servera project list)
servera project link shop
servera delete -p old-project -y   # final database backups first
servera environment new staging -d production
servera environment delete staging -y
servera config init && servera config plan && servera config apply   # servera.ts, see config as code
servera cron list
servera webhook add https://hooks.slack.com/services/…   # alerts, see the alerts guide
servera monitor add memory_percent --threshold 90 --for 10
servera cron run -s nightly-report
servera metrics --all              # CPU and memory of every service
servera node list                  # servers of this installation
servera open                       # the project in the dashboard
servera api GET /projects          # any API call with your token
servera api PATCH /services/<id> '{"name":"api"}'
servera mcp                        # MCP server for AI agents, see the MCP guide
servera mcp install                # register it with Claude Code (or --agent cursor|vscode)
```

Every listing command takes `--json`. Commands that destroy something ask for confirmation in a
terminal and refuse without `-y/--yes` in scripts. `NO_COLOR=1` disables colours.

## Exit codes

`0` success, `1` error (message on stderr) or failed deployment, or the remote command's exit code
for `ssh -- …`.

## Testing

`make cli-test` builds the CLI and runs [`scripts/cli-test.sh`](../../scripts/cli-test.sh) against
the local dev stack: device login, `up` with a Dockerfile, domains, variables, `run`, `ssh`, logs,
scale, restart, redeploy, `connect`, backups, the MCP server, and cleanup.
