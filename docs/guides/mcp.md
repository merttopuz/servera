# The Servera MCP server

`servera mcp` is a [Model Context Protocol](https://modelcontextprotocol.io) server that lets AI
agents (Claude Code, Claude Desktop, Cursor, VS Code, …) deploy, inspect and operate your Servera
projects. Its tools have the same names and purpose as the tools of Railway's MCP server, so prompts
and habits carry over. It runs locally over stdio, inside the `servera` binary, and uses the
credentials of `servera login`. Design: [ADR 0012](../adr/0012-cli-and-mcp.md).

## Set up

1. Install the CLI and sign in ([CLI guide](cli.md)):
   `curl -fsSL https://servera.example.com/cli/install.sh | sh`, then
   `servera login https://servera.example.com`. The dashboard's **Agents** page has these with your
   address, and a prompt that has an agent do all of it ([AI agents](agents.md)).
2. Register the server with your agent:

   ```bash
   servera mcp install                      # Claude Code, for your user
   servera mcp install --project            # Claude Code, this repository only (.mcp.json)
   servera mcp install --agent cursor       # ~/.cursor/mcp.json (--project: ./.cursor/mcp.json)
   servera mcp install --agent vscode --project   # ./.vscode/mcp.json
   servera mcp install --agent codex        # ~/.codex/config.toml
   servera mcp install --agent gemini       # ~/.gemini/settings.json
   servera mcp install --agent windsurf     # ~/.codeium/windsurf/mcp_config.json
   ```

   Or by hand, for any client that launches stdio servers:

   ```json
   { "mcpServers": { "servera": { "command": "servera", "args": ["mcp"] } } }
   ```

3. Optional: `servera link` the repository's directory. Tools then default to that project,
   environment and service, so an agent can say "show me the logs" without naming anything.

For agents running in CI or on another machine, set `SERVERA_URL` and `SERVERA_TOKEN` in the
server's environment instead of logging in.

## How tools pick their target

Every tool that acts on a project, environment or service accepts optional `project`,
`environment` and `service` arguments (IDs or names). Missing ones come from the directory link
of the working directory the server was started in; the environment falls back to `production`,
and the service to the project's only app service. Errors say which services exist when the choice
is ambiguous.

## Tools

Read-only tools are annotated `readOnlyHint`, destructive ones `destructiveHint`, so clients can
ask before running them. Deleting a project, environment or service also needs `confirmName`
(the name typed again).

| Area | Tools |
|---|---|
| Account | `whoami`, `list-workspaces`, `get-status` |
| Projects & environments | `list-projects`, `create-project`, `delete-project`, `list-environments`, `create-environment`, `delete-environment`, `describe-environment`, `environment-status` |
| Services | `list-services`, `describe-service`, `get-service-config`, `update-service`, `rename-service`, `create-service`, `connect-service-source`, `delete-service`, `move-service`, `list-nodes` |
| Deployments | `create-deployment`, `deploy-directory`, `list-deployments`, `redeploy`, `restart-service`, `stop-service`, `get-deployment-diagnosis`, `get-logs` |
| Variables | `list-variables`, `set-variables`, `list-shared-variables`, `set-shared-variables` |
| Domains | `generate-domain`, `list-domains`, `delete-domain`, `domain-status`, `setup-domain-dns` (Cloudflare, [domains](domains.md#setting-up-with-cloudflare)) |
| Alerts | `list-webhooks`, `create-webhook`, `update-webhook`, `delete-webhook`, `test-webhook`, `list-monitors`, `create-monitor`, `update-monitor`, `delete-monitor` |
| TCP proxies | `list-tcp-proxies`, `create-tcp-proxy`, `update-tcp-proxy` (Require TLS), `delete-tcp-proxy` |
| Buckets | `list-buckets`, `create-bucket`, `get-bucket-credentials`, `reset-bucket-credentials`, `delete-bucket` |
| Volumes | `list-volumes`, `create-volume`, `delete-volume` |
| Databases | `describe-database`, `list-service-backups`, `create-service-backup`, `restore-service-backup`, `update-service-backup-schedule`, `restore-database-to-time` |
| Database passwords | `reset-database-password`, `get-database-password-rotation-progress` |
| Postgres tuning | `get-database-stats`, `audit-database`, `list-database-indexes`, `create-database-index`, `drop-database-index`, `list-database-extensions`, `install-database-extension`, `update-database-extension`, `uninstall-database-extension` |
| Operations | `exec-command`, `run-cron`, `get-service-metrics`, `http-requests`, `http-error-rate`, `http-response-time` |
| Templates & docs | `search-templates`, `describe-template`, `deploy-template`, `search-docs`, `fetch-docs` |

Notes on a few of them:

- **`update-service`** takes a JSON merge patch of the service configuration
  (`{"deploy": {"replicas": 2, "startCommand": "npm start"}}`), an optional new `name`, and
  `deploy: true` to apply it right away. `get-service-config` shows the fields.
- **`deploy-directory`** is `servera up` for agents: it uploads a local directory (Git-ignored
  files skipped) and, with `wait: true`, returns the final status and the build log tail.
- **`get-logs`** returns runtime logs, or build logs with `type: "build"` / `deploymentId`;
  `filter` keeps matching lines and `lines` limits the count.
- **`get-deployment-diagnosis`** returns a deployment's status, the reason it failed and the last
  120 log lines: the first thing to call when a deploy goes wrong.
- **`exec-command`** runs a command in the running container (`["sh","-c","ls /app"]`) and returns
  stdout, stderr and the exit code; output is capped at 256 KiB per stream.
- **Postgres tools** run SQL with `psql` inside the database container. Index tools use
  `CONCURRENTLY` so writes are not blocked, and accept only plain identifiers.
- **`restore-database-to-time`** never touches the original database: it restores into a new
  service, which you then point your app at (see [backups](backups.md)).
- **`search-docs` / `fetch-docs`** serve this documentation, embedded in the binary, so answers
  match the installed version.

## Security

The server can do whatever its API token can. Give agents a scoped token
(`servera token create agent --project shop --role member`, see [API tokens](api-tokens.md)) through
`SERVERA_TOKEN` instead of your own login, keep destructive tool confirmations on in your client,
and remember that `list-variables` and `describe-database` return secrets. Every action is
recorded in the audit log under the token's user, as from the dashboard.

## Testing

[`scripts/cli-test.sh`](../../scripts/cli-test.sh) (`make cli-test`) drives the server over stdio
against the local dev stack and calls the main tools, including the Postgres tools and an
identifier-injection check.
