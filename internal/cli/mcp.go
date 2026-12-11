package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/tayfunerbilen/servera/docs"
)

// The MCP server mirrors the tools of Railway's MCP server so agents that know one can drive
// the other. Every tool resolves its target the way the CLI does: explicit ids or names win,
// otherwise the link of the directory the server was started in is used.

func mcpCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "mcp",
		Short: "Run the Servera MCP server over stdio (for Claude Code, Cursor and other agents)",
		Long: "Starts a Model Context Protocol server on stdin/stdout. Add it to an agent with, for example:\n\n" +
			"  claude mcp add servera -- servera mcp\n\nIt uses the credentials of `servera login` (or SERVERA_URL / SERVERA_TOKEN).",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return NewMCPServer().Run(cmd.Context(), &mcp.StdioTransport{})
		},
	}
	c.AddCommand(mcpInstallCmd())
	return c
}

// ---- inputs ---------------------------------------------------------------------------------------

type projectIn struct {
	Project     string `json:"project,omitempty" jsonschema:"Project ID or name. Defaults to the project linked to the working directory."`
	Environment string `json:"environment,omitempty" jsonschema:"Environment ID or name. Defaults to the linked environment, then production."`
}

type serviceIn struct {
	projectIn
	Service string `json:"service,omitempty" jsonschema:"Service ID or name. Defaults to the linked service, or the only app service."`
}

func (s serviceIn) flags() targetFlags {
	return targetFlags{project: s.Project, environment: s.Environment, service: s.Service}
}

func (p projectIn) flags() targetFlags {
	return targetFlags{project: p.Project, environment: p.Environment}
}

type empty struct{}

// ---- registration helpers --------------------------------------------------------------------------

type handler[In any] func(ctx context.Context, in In) (any, error)

// tool registers a tool whose result is returned as indented JSON text (strings verbatim).
func tool[In any](s *mcp.Server, name, desc string, h handler[In], annotations ...func(*mcp.ToolAnnotations)) {
	t := &mcp.Tool{Name: name, Description: desc}
	if len(annotations) > 0 {
		t.Annotations = &mcp.ToolAnnotations{}
		for _, a := range annotations {
			a(t.Annotations)
		}
	}
	mcp.AddTool(s, t, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		out, err := h(ctx, in)
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
		}
		var text string
		switch v := out.(type) {
		case string:
			text = v
		case nil:
			text = "ok"
		default:
			raw, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				return nil, nil, err
			}
			text = string(raw)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	})
}

func readOnly(a *mcp.ToolAnnotations) { a.ReadOnlyHint = true }

func destructive(a *mcp.ToolAnnotations) {
	t := true
	a.DestructiveHint = &t
}

func apiClient() (*Client, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	return NewClient(cfg)
}

// NewMCPServer builds the server with every tool registered.
func NewMCPServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "servera", Title: "Servera", Version: Version}, &mcp.ServerOptions{
		Instructions: "Use these tools to deploy, inspect and operate apps and databases on a self-hosted Servera installation. " +
			"Targets default to the project/environment/service linked to the working directory (`servera link`). " +
			"Confirm with the user before destructive tools (delete-*, restore-*, stop-service).",
	})

	// ---- account & projects ----
	tool(s, "whoami", "Show the signed-in user and the Servera installation.", func(ctx context.Context, _ empty) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		me, err := whoami(ctx, cl)
		if err != nil {
			return nil, err
		}
		return map[string]any{"user": me, "url": cl.URL}, nil
	}, readOnly)

	tool(s, "list-projects", "List all projects.", func(ctx context.Context, _ empty) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		return cl.Projects(ctx)
	}, readOnly)

	type createProjectIn struct {
		Name        string `json:"name" jsonschema:"Project name"`
		Description string `json:"description,omitempty"`
	}
	tool(s, "create-project", "Create a project (with a production environment).", func(ctx context.Context, in createProjectIn) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		var out map[string]any
		return out, cl.Do(ctx, http.MethodPost, "/projects", map[string]string{"name": in.Name, "description": in.Description}, &out)
	})

	type deleteProjectIn struct {
		Project     string `json:"project" jsonschema:"Project ID or name"`
		ConfirmName string `json:"confirmName" jsonschema:"The project name, typed again to confirm. Databases get a final backup first."`
	}
	tool(s, "delete-project", "Delete a project and all its services (databases are backed up first).", func(ctx context.Context, in deleteProjectIn) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		p, err := cl.ResolveProject(ctx, in.Project)
		if err != nil {
			return nil, err
		}
		return nil, cl.Do(ctx, http.MethodDelete, "/projects/"+p.ID, map[string]string{"confirmName": in.ConfirmName}, nil)
	}, destructive)

	// ---- environments ----
	tool(s, "list-environments", "List the environments of a project.", func(ctx context.Context, in projectIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		return tg.client.Environments(ctx, tg.project.ID)
	}, readOnly)

	type createEnvIn struct {
		Project   string `json:"project,omitempty"`
		Name      string `json:"name" jsonschema:"New environment name"`
		Duplicate string `json:"duplicate,omitempty" jsonschema:"Environment to copy services, configuration and variables from"`
	}
	tool(s, "create-environment", "Create an environment, optionally duplicating another one.", func(ctx context.Context, in createEnvIn) (any, error) {
		tg, err := resolve(ctx, targetFlags{project: in.Project}, false)
		if err != nil {
			return nil, err
		}
		body := map[string]any{"name": in.Name}
		if in.Duplicate != "" {
			src, err := tg.client.ResolveEnvironment(ctx, tg.project.ID, in.Duplicate)
			if err != nil {
				return nil, err
			}
			body["from"] = src.ID
		}
		var env Environment
		return env, tg.client.Do(ctx, http.MethodPost, "/projects/"+tg.project.ID+"/environments", body, &env)
	})

	type deleteEnvIn struct {
		projectIn
		ConfirmName string `json:"confirmName" jsonschema:"The environment name, typed again to confirm"`
	}
	tool(s, "delete-environment", "Delete an environment (databases are backed up first).", func(ctx context.Context, in deleteEnvIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		return nil, tg.client.Do(ctx, http.MethodDelete, "/projects/"+tg.project.ID+"/environments/"+tg.env.ID, map[string]string{"confirmName": in.ConfirmName}, nil)
	}, destructive)

	tool(s, "describe-environment", "Everything in an environment: services, configuration, latest deployments, domains, volumes, replicas and usage.", func(ctx context.Context, in projectIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := tg.client.Do(ctx, http.MethodGet, "/projects/"+tg.project.ID+"/canvas"+tg.envQ(), nil, &out); err != nil {
			return nil, err
		}
		out["project"], out["environment"] = tg.project, tg.env
		return out, nil
	}, readOnly)

	tool(s, "environment-status", "Deployment status of every service in an environment.", func(ctx context.Context, in projectIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		svcs, err := tg.client.Canvas(ctx, tg.project.ID, tg.env.ID)
		if err != nil {
			return nil, err
		}
		type st struct {
			Service, Kind, Status, Detail, DeploymentID string
			Domains                                     []string
		}
		out := []st{}
		for _, sv := range svcs {
			x := st{Service: sv.Service.Name, Kind: sv.Service.Kind, Status: "not deployed"}
			if d := sv.Deployment; d != nil {
				x.Status, x.Detail, x.DeploymentID = d.Status, d.StatusDetail, d.ID
			}
			for _, d := range sv.Domains {
				x.Domains = append(x.Domains, d.Hostname)
			}
			out = append(out, x)
		}
		return map[string]any{"project": tg.project.Name, "environment": tg.env.Name, "services": out}, nil
	}, readOnly)

	// ---- services ----
	tool(s, "list-services", "List the services of a project environment with their status.", func(ctx context.Context, in projectIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		return tg.client.Canvas(ctx, tg.project.ID, tg.env.ID)
	}, readOnly)

	tool(s, "describe-service", "A service with its configuration, latest deployment, domains, volumes and replicas.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var canvas struct {
			Services []map[string]any `json:"services"`
		}
		if err := tg.client.Do(ctx, http.MethodGet, "/projects/"+tg.project.ID+"/canvas"+tg.envQ(), nil, &canvas); err != nil {
			return nil, err
		}
		for _, sv := range canvas.Services {
			if m, ok := sv["service"].(map[string]any); ok && m["id"] == tg.service.Service.ID {
				sv["project"], sv["environment"] = tg.project, tg.env
				return sv, nil
			}
		}
		return nil, errors.New("service not found")
	}, readOnly)

	tool(s, "get-service-config", "The configuration of a service in an environment (source, build, deploy, networking, backup).", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var cfg map[string]any
		return cfg, tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/config"+tg.envQ(), nil, &cfg)
	}, readOnly)

	type updateServiceIn struct {
		serviceIn
		Name   string         `json:"name,omitempty" jsonschema:"New service name"`
		Config map[string]any `json:"config,omitempty" jsonschema:"JSON merge patch (RFC 7386) applied to the service configuration, e.g. {\"deploy\":{\"replicas\":2,\"startCommand\":\"npm start\"}}. Use get-service-config to see the fields."`
		Deploy bool           `json:"deploy,omitempty" jsonschema:"Redeploy after the change so it takes effect"`
	}
	tool(s, "update-service", "Rename a service and/or change its configuration (build, start command, replicas, healthcheck, resources, cron schedule, backups…).", func(ctx context.Context, in updateServiceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		out := map[string]any{}
		if in.Name != "" {
			var sv Service
			if err := tg.client.Do(ctx, http.MethodPatch, "/services/"+tg.service.Service.ID, map[string]string{"name": in.Name}, &sv); err != nil {
				return nil, err
			}
			out["service"] = sv
		}
		if len(in.Config) > 0 {
			patch, _ := json.Marshal(in.Config)
			cfg, err := patchConfig(ctx, tg, patch)
			if err != nil {
				return nil, err
			}
			out["config"] = cfg
		}
		if in.Deploy {
			var d Deployment
			if err := tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/deployments"+tg.envQ(), nil, &d); err != nil {
				return nil, err
			}
			out["deployment"] = d
		}
		return out, nil
	})

	type renameIn struct {
		serviceIn
		Name string `json:"name" jsonschema:"New service name"`
	}
	tool(s, "rename-service", "Rename a service.", func(ctx context.Context, in renameIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var sv Service
		return sv, tg.client.Do(ctx, http.MethodPatch, "/services/"+tg.service.Service.ID, map[string]string{"name": in.Name}, &sv)
	})

	type createServiceIn struct {
		projectIn
		Name      string            `json:"name,omitempty" jsonschema:"Service name (defaults to the repository or image name)"`
		Repo      string            `json:"repo,omitempty" jsonschema:"GitHub owner/name, or the clone URL of any Git server (GitLab, Gitea, Forgejo)"`
		Branch    string            `json:"branch,omitempty"`
		RootDir   string            `json:"rootDir,omitempty" jsonschema:"Monorepo subdirectory"`
		Image     string            `json:"image,omitempty" jsonschema:"Docker image, e.g. nginx:1.27"`
		Template  string            `json:"template,omitempty" jsonschema:"Database template: postgres, mysql, mariadb, redis, mongo (see search-templates)"`
		Variables map[string]string `json:"variables,omitempty"`
		Deploy    *bool             `json:"deploy,omitempty" jsonschema:"Deploy right away (default true)"`
	}
	tool(s, "create-service", "Create a service from a GitHub repository, a Docker image, a template (database), or empty (deploy later with deploy-directory).", func(ctx context.Context, in createServiceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		body := map[string]any{"name": in.Name, "variables": in.Variables, "deploy": in.Deploy == nil || *in.Deploy}
		switch {
		case in.Template != "":
			body["template"] = templateKey(in.Template)
		case in.Repo != "":
			body["source"] = map[string]any{"type": "repo", "repo": in.Repo, "branch": in.Branch, "rootDir": in.RootDir, "autoDeploy": true}
		case in.Image != "":
			body["source"] = map[string]any{"type": "image", "image": in.Image}
		}
		var sv Service
		return sv, tg.client.Do(ctx, http.MethodPost, "/projects/"+tg.project.ID+"/services"+tg.envQ(), body, &sv)
	})

	type connectIn struct {
		serviceIn
		Repo    string `json:"repo,omitempty" jsonschema:"GitHub owner/name, or the clone URL of any Git server (GitLab, Gitea, Forgejo)"`
		Branch  string `json:"branch,omitempty"`
		RootDir string `json:"rootDir,omitempty"`
		Image   string `json:"image,omitempty" jsonschema:"Docker image instead of a repository"`
	}
	tool(s, "connect-service-source", "Connect a service to a GitHub repository or a Docker image, then deploy it.", func(ctx context.Context, in connectIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		src := map[string]any{"type": "image", "image": in.Image, "repo": nil, "branch": nil, "rootDir": nil}
		if in.Repo != "" {
			src = map[string]any{"type": "repo", "repo": in.Repo, "branch": in.Branch, "rootDir": in.RootDir, "autoDeploy": true, "image": nil}
		} else if in.Image == "" {
			return nil, errors.New("pass repo or image")
		}
		patch, _ := json.Marshal(map[string]any{"source": src})
		if _, err := patchConfig(ctx, tg, patch); err != nil {
			return nil, err
		}
		var d Deployment
		return d, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/deployments"+tg.envQ(), nil, &d)
	})

	type deleteServiceIn struct {
		serviceIn
		ConfirmName string `json:"confirmName" jsonschema:"The service name, typed again to confirm"`
	}
	tool(s, "delete-service", "Delete a service in every environment (databases get a final backup first).", func(ctx context.Context, in deleteServiceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		return nil, tg.client.Do(ctx, http.MethodDelete, "/services/"+tg.service.Service.ID, map[string]string{"confirmName": in.ConfirmName}, nil)
	}, destructive)

	// ---- deployments ----
	type deployIn struct {
		serviceIn
		Commit string `json:"commit,omitempty" jsonschema:"Deploy this commit SHA instead of the branch head (repository sources)"`
	}
	tool(s, "create-deployment", "Deploy the service from its source (latest commit of the branch, a specific commit, or its image).", func(ctx context.Context, in deployIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var body any
		if in.Commit != "" {
			body = map[string]string{"commit": in.Commit}
		}
		var d Deployment
		return d, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/deployments"+tg.envQ(), body, &d)
	})

	type deployDirIn struct {
		serviceIn
		Path    string `json:"path,omitempty" jsonschema:"Directory to upload (default: the working directory). Git-ignored files are skipped."`
		Message string `json:"message,omitempty"`
		Wait    bool   `json:"wait,omitempty" jsonschema:"Wait for the deployment to finish and return the build log tail"`
	}
	tool(s, "deploy-directory", "Upload a local directory and deploy it (like `servera up`).", func(ctx context.Context, in deployDirIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		dir := in.Path
		if dir == "" {
			dir = "."
		}
		archive, files, err := packDirectory(dir, true)
		if err != nil {
			return nil, err
		}
		d, err := uploadArchive(ctx, tg, archive, in.Message)
		if err != nil {
			return nil, err
		}
		if !in.Wait {
			return map[string]any{"deployment": d, "files": files, "bytes": len(archive)}, nil
		}
		return waitDeployment(ctx, tg.client, d.ID)
	})

	type listDepsIn struct {
		serviceIn
		Limit int `json:"limit,omitempty" jsonschema:"How many (default 20)"`
	}
	tool(s, "list-deployments", "Recent deployments of a service.", func(ctx context.Context, in listDepsIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		if in.Limit <= 0 {
			in.Limit = 20
		}
		return listDeployments(ctx, tg, in.Limit)
	}, readOnly)

	type redeployIn struct {
		serviceIn
		FromSource bool `json:"fromSource,omitempty" jsonschema:"Pull the latest source and rebuild instead of re-running the current image"`
	}
	tool(s, "redeploy", "Redeploy the latest deployment of a service (same image), or rebuild from source.", func(ctx context.Context, in redeployIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var d Deployment
		if in.FromSource {
			return d, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/deployments"+tg.envQ(), nil, &d)
		}
		deps, err := listDeployments(ctx, tg, 1)
		if err != nil {
			return nil, err
		}
		if len(deps) == 0 {
			return nil, errors.New("no deployments yet: use create-deployment")
		}
		return d, tg.client.Do(ctx, http.MethodPost, "/deployments/"+deps[0].ID+"/redeploy", nil, &d)
	})

	tool(s, "restart-service", "Restart the running containers of a service without rebuilding.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		d, err := activeDeployment(ctx, tg)
		if err != nil {
			return nil, err
		}
		return "restarted " + tg.service.Service.Name, tg.client.Do(ctx, http.MethodPost, "/deployments/"+d.ID+"/restart", nil, nil)
	})

	tool(s, "stop-service", "Stop the running deployment of a service (like `servera down`); data volumes are kept.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		d, err := activeDeployment(ctx, tg)
		if err != nil {
			return nil, err
		}
		return "stopped " + tg.service.Service.Name, tg.client.Do(ctx, http.MethodPost, "/deployments/"+d.ID+"/cancel", nil, nil)
	}, destructive)

	type getDepIn struct {
		DeploymentID string `json:"deploymentId"`
	}
	tool(s, "get-deployment-diagnosis", "Why a deployment failed or is unhealthy: its status, detail and the last build/deploy log lines.", func(ctx context.Context, in getDepIn) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		var res struct {
			Deployment map[string]any `json:"deployment"`
			Replicas   any            `json:"replicas,omitempty"`
		}
		if err := cl.Do(ctx, http.MethodGet, "/deployments/"+in.DeploymentID, nil, &res); err != nil {
			return nil, err
		}
		d := res.Deployment
		if res.Replicas != nil {
			d["replicas"] = res.Replicas
		}
		lines, err := deploymentLogLines(ctx, cl, in.DeploymentID)
		if err != nil {
			return nil, err
		}
		if len(lines) > 120 {
			lines = lines[len(lines)-120:]
		}
		return map[string]any{"deployment": d, "logTail": lines}, nil
	}, readOnly)

	type logsIn struct {
		serviceIn
		DeploymentID string `json:"deploymentId,omitempty" jsonschema:"Build/deploy logs of this deployment. Without it, runtime logs of the running service."`
		Type         string `json:"type,omitempty" jsonschema:"build, runtime or http (default: runtime, or build when deploymentId is set)"`
		Method       string `json:"method,omitempty" jsonschema:"http: only this method"`
		Status       string `json:"status,omitempty" jsonschema:"http: status filter such as 404, 5xx, >=400, 500..599"`
		Path         string `json:"path,omitempty" jsonschema:"http: path contains this text"`
		RequestID    string `json:"requestId,omitempty" jsonschema:"http: one request by its X-Request-Id"`
		Since        string `json:"since,omitempty" jsonschema:"http: duration ago (15m) or RFC 3339 time"`
		Lines        int    `json:"lines,omitempty" jsonschema:"Number of lines (default 200, max 5000)"`
		Filter       string `json:"filter,omitempty" jsonschema:"Only lines containing this text (case-insensitive)"`
	}
	tool(s, "get-logs", "Build or runtime logs of a service or deployment.", func(ctx context.Context, in logsIn) (any, error) {
		if in.Lines <= 0 {
			in.Lines = 200
		}
		in.Lines = min(in.Lines, 5000)
		if in.Type == "http" {
			tg, err := resolve(ctx, in.flags(), true)
			if err != nil {
				return nil, err
			}
			entries, err := fetchHTTPLogs(ctx, tg, httpLogQuery{method: in.Method, status: in.Status, path: in.Path, requestID: in.RequestID}, in.Since, in.Lines)
			if err != nil {
				return nil, err
			}
			var b strings.Builder
			for i := len(entries) - 1; i >= 0; i-- {
				e := entries[i]
				if in.Filter != "" && !strings.Contains(strings.ToLower(e.Path+" "+e.UserAgent), strings.ToLower(in.Filter)) {
					continue
				}
				fmt.Fprintf(&b, "%s %s %d %s %.0fms %dB ip=%s id=%s ua=%q\n", e.TS.Format(time.RFC3339Nano), e.Method, e.Status, e.Path, e.DurationMS, e.Bytes, e.ClientIP, e.RequestID, e.UserAgent)
			}
			if b.Len() == 0 {
				return "(no matching requests; HTTP logs cover requests since each node's agent started)", nil
			}
			return b.String(), nil
		}
		var lines []LogLine
		if in.DeploymentID != "" || in.Type == "build" {
			var cl *Client
			depID := in.DeploymentID
			if depID == "" {
				tg, err := resolve(ctx, in.flags(), true)
				if err != nil {
					return nil, err
				}
				deps, err := listDeployments(ctx, tg, 1)
				if err != nil || len(deps) == 0 {
					return nil, errors.New("no deployments yet")
				}
				cl, depID = tg.client, deps[0].ID
			} else if c, err := apiClient(); err != nil {
				return nil, err
			} else {
				cl = c
			}
			l, err := deploymentLogLines(ctx, cl, depID)
			if err != nil {
				return nil, err
			}
			lines = l
		} else {
			tg, err := resolve(ctx, in.flags(), true)
			if err != nil {
				return nil, err
			}
			var res struct {
				Lines []LogLine `json:"lines"`
			}
			if err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/logs"+q("environment", tg.env.ID, "follow", "false", "tail", strconv.Itoa(in.Lines)), nil, &res); err != nil {
				return nil, err
			}
			lines = res.Lines
			sort.SliceStable(lines, func(i, j int) bool { return lines[i].TS.Before(lines[j].TS) })
		}
		var b strings.Builder
		f := strings.ToLower(in.Filter)
		kept := []LogLine{}
		for _, l := range lines {
			if f == "" || strings.Contains(strings.ToLower(l.Line), f) {
				kept = append(kept, l)
			}
		}
		if len(kept) > in.Lines {
			kept = kept[len(kept)-in.Lines:]
		}
		for _, l := range kept {
			fmt.Fprintf(&b, "%s [%s] %s\n", l.TS.Format(time.RFC3339), l.Stream, l.Line)
		}
		if b.Len() == 0 {
			return "(no log lines)", nil
		}
		return b.String(), nil
	}, readOnly)

	// ---- variables ----
	tool(s, "list-variables", "Variables of a service with references resolved (secrets included: handle with care).", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var res variablesResponse
		return res, tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/variables"+tg.envQ(), nil, &res)
	}, readOnly)

	type setVarsIn struct {
		serviceIn
		Variables  map[string]string `json:"variables,omitempty" jsonschema:"Variables to set. Values may reference others: ${{Postgres.DATABASE_URL}}, ${{shared.KEY}}"`
		Remove     []string          `json:"remove,omitempty" jsonschema:"Variable names to delete"`
		SkipDeploy bool              `json:"skipDeploy,omitempty" jsonschema:"Do not redeploy (changes apply on the next deployment)"`
	}
	tool(s, "set-variables", "Set and/or delete variables of a service, then redeploy it.", func(ctx context.Context, in setVarsIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		if err := tg.client.Do(ctx, http.MethodPatch, "/services/"+tg.service.Service.ID+"/variables"+tg.envQ(), map[string]any{"set": in.Variables, "remove": in.Remove}, nil); err != nil {
			return nil, err
		}
		out := map[string]any{"set": len(in.Variables), "removed": len(in.Remove)}
		if !in.SkipDeploy {
			d, err := redeployLatest(ctx, tg)
			if err != nil {
				return nil, err
			}
			if d != nil {
				out["deployment"] = d.ID
			}
		}
		return out, nil
	})

	tool(s, "list-shared-variables", "Project-wide shared variables of an environment (referenced as ${{shared.KEY}}).", func(ctx context.Context, in projectIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		var out any
		return out, tg.client.Do(ctx, http.MethodGet, "/projects/"+tg.project.ID+"/shared-variables"+tg.envQ(), nil, &out)
	}, readOnly)

	type setSharedIn struct {
		projectIn
		Variables map[string]string `json:"variables,omitempty"`
		Remove    []string          `json:"remove,omitempty"`
	}
	tool(s, "set-shared-variables", "Set and/or delete shared variables of an environment.", func(ctx context.Context, in setSharedIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		return nil, tg.client.Do(ctx, http.MethodPatch, "/projects/"+tg.project.ID+"/shared-variables"+tg.envQ(), map[string]any{"set": in.Variables, "remove": in.Remove}, nil)
	})

	// ---- domains ----
	type domainIn struct {
		serviceIn
		Domain string `json:"domain,omitempty" jsonschema:"Custom domain. Omit to generate a domain under the installation's base domain."`
		Port   int    `json:"port,omitempty" jsonschema:"Target port inside the container (default: the service's PORT)"`
	}
	tool(s, "generate-domain", "Add a generated or custom domain to a service; HTTPS certificates are issued automatically. "+
		"A custom domain in a Cloudflare zone the installation can edit gets its DNS records at once when none exist yet; "+
		"if records would be replaced, the result says so and setup-domain-dns applies it once the person agrees.", func(ctx context.Context, in domainIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		body := map[string]any{"hostname": in.Domain}
		if in.Port > 0 {
			body["targetPort"] = in.Port
		}
		var d map[string]any
		if err := tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/domains"+tg.envQ(), body, &d); err != nil {
			return nil, err
		}
		if in.Domain != "" && d["kind"] == "custom" {
			d["dns"] = setUpDomainDNS(ctx, tg.client, fmt.Sprint(d["id"]), false)
		}
		return d, nil
	})

	type setupDNSIn struct {
		serviceIn
		Domain string `json:"domain" jsonschema:"The custom domain (hostname or domain ID)"`
	}
	tool(s, "setup-domain-dns", "Point a custom domain at its service through Cloudflare, replacing the DNS records it has there now. "+
		"Moves live traffic when the name is in use: only after the person agreed.", func(ctx context.Context, in setupDNSIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		id, err := findDomainID(ctx, tg, in.Domain)
		if err != nil {
			return nil, err
		}
		return setUpDomainDNS(ctx, tg.client, id, true), nil
	}, destructive)

	tool(s, "list-domains", "Domains of a service, with DNS instructions for custom ones.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var ds []map[string]any
		return ds, tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/domains"+tg.envQ(), nil, &ds)
	}, readOnly)

	type delDomainIn struct {
		serviceIn
		Domain string `json:"domain" jsonschema:"Hostname or domain ID"`
	}
	tool(s, "delete-domain", "Remove a domain from a service.", func(ctx context.Context, in delDomainIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var ds []map[string]any
		if err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/domains"+tg.envQ(), nil, &ds); err != nil {
			return nil, err
		}
		for _, d := range ds {
			if d["hostname"] == in.Domain || d["id"] == in.Domain {
				return "deleted " + fmt.Sprint(d["hostname"]), tg.client.Do(ctx, http.MethodDelete, "/domains/"+fmt.Sprint(d["id"]), nil, nil)
			}
		}
		return nil, fmt.Errorf("domain %q not found", in.Domain)
	}, destructive)

	// ---- HTTP (edge) metrics ----
	type httpMetricsIn struct {
		serviceIn
		Since string `json:"since,omitempty" jsonschema:"Window: a duration such as 15m, 1h, 24h (max 24h) or an RFC 3339 time. Default 1h."`
		Step  string `json:"step,omitempty" jsonschema:"Resolution, e.g. 1m or 5m (default chosen from the window)"`
	}
	httpMetrics := func(ctx context.Context, in httpMetricsIn, fields ...string) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var res struct {
			Since    time.Time        `json:"since"`
			Step     string           `json:"step"`
			Summary  map[string]any   `json:"summary"`
			Points   []map[string]any `json:"points"`
			Warnings []string         `json:"warnings"`
		}
		if err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/http-metrics"+q("environment", tg.env.ID, "since", in.Since, "step", in.Step), nil, &res); err != nil {
			return nil, err
		}
		pick := func(m map[string]any) map[string]any {
			out := map[string]any{"ts": m["ts"], "requests": m["requests"]}
			for _, f := range fields {
				out[f] = m[f]
			}
			return out
		}
		points := make([]map[string]any, 0, len(res.Points))
		for _, p := range res.Points {
			points = append(points, pick(p))
		}
		return map[string]any{"service": tg.service.Service.Name, "since": res.Since, "step": res.Step, "summary": pick(res.Summary), "points": points, "warnings": res.Warnings}, nil
	}
	tool(s, "http-requests", "Request counts of a service by status class over time, from the edge proxy (last 24 hours at most).", func(ctx context.Context, in httpMetricsIn) (any, error) {
		return httpMetrics(ctx, in, "status2xx", "status3xx", "status4xx", "status5xx")
	}, readOnly)
	tool(s, "http-error-rate", "Share of requests answered with 5xx over time (0..1), with 4xx/5xx counts.", func(ctx context.Context, in httpMetricsIn) (any, error) {
		return httpMetrics(ctx, in, "errorRate", "status4xx", "status5xx")
	}, readOnly)
	tool(s, "http-response-time", "Response time percentiles (p50, p95, p99) and average in milliseconds over time.", func(ctx context.Context, in httpMetricsIn) (any, error) {
		return httpMetrics(ctx, in, "avgMs", "p50Ms", "p95Ms", "p99Ms")
	}, readOnly)

	// ---- TCP proxies ----
	tool(s, "list-tcp-proxies", "Public TCP ports of a service (host:port → application port), and whether each requires TLS.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var ps []tcpProxy
		return ps, tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/tcp-proxies"+tg.envQ(), nil, &ps)
	}, readOnly)

	type tcpIn struct {
		serviceIn
		ApplicationPort int `json:"applicationPort,omitempty" jsonschema:"Port inside the service (default: the database's port)"`
	}
	tool(s, "create-tcp-proxy", "Expose a service port on a public TCP port of its node. Databases also get a *_PUBLIC_URL variable.", func(ctx context.Context, in tcpIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var p tcpProxy
		return p, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/tcp-proxies"+tg.envQ(), map[string]int{"applicationPort": in.ApplicationPort}, &p)
	})

	type delTCPIn struct {
		serviceIn
		Proxy string `json:"proxy" jsonschema:"Public port or ID of the TCP proxy"`
	}
	tool(s, "delete-tcp-proxy", "Remove a TCP proxy; clients connected through it lose access.", func(ctx context.Context, in delTCPIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var ps []tcpProxy
		if err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/tcp-proxies"+tg.envQ(), nil, &ps); err != nil {
			return nil, err
		}
		for _, p := range ps {
			if in.Proxy == p.ID || in.Proxy == strconv.Itoa(p.PublicPort) {
				return "deleted", tg.client.Do(ctx, http.MethodDelete, "/tcp-proxies/"+p.ID, nil, nil)
			}
		}
		return nil, fmt.Errorf("TCP proxy %q not found", in.Proxy)
	}, destructive)

	type tlsTCPIn struct {
		delTCPIn
		RequireTLS bool `json:"requireTls" jsonschema:"true refuses clients that do not negotiate TLS; false lets plaintext clients in"`
	}
	tool(s, "update-tcp-proxy", "Require TLS on a database's TCP proxy, or let plaintext clients in. Turning it on also moves an old default *_PUBLIC_URL to its TLS form.", func(ctx context.Context, in tlsTCPIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var ps []tcpProxy
		if err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/tcp-proxies"+tg.envQ(), nil, &ps); err != nil {
			return nil, err
		}
		for _, p := range ps {
			if in.Proxy == p.ID || in.Proxy == strconv.Itoa(p.PublicPort) {
				var out tcpProxy
				return out, tg.client.Do(ctx, http.MethodPatch, "/tcp-proxies/"+p.ID, map[string]bool{"requireTls": in.RequireTLS}, &out)
			}
		}
		return nil, fmt.Errorf("TCP proxy %q not found", in.Proxy)
	})

	// ---- volumes ----
	tool(s, "list-volumes", "Volumes of a service.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var vs []map[string]any
		return vs, tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/volumes"+tg.envQ(), nil, &vs)
	}, readOnly)

	type volIn struct {
		serviceIn
		MountPath string `json:"mountPath" jsonschema:"Absolute path inside the container, e.g. /data"`
	}
	tool(s, "create-volume", "Attach a persistent volume to a service (applies on the next deployment).", func(ctx context.Context, in volIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var v map[string]any
		return v, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/volumes"+tg.envQ(), map[string]string{"mountPath": in.MountPath}, &v)
	})

	type delVolIn struct {
		serviceIn
		Volume string `json:"volume" jsonschema:"Volume ID or mount path"`
	}
	tool(s, "delete-volume", "Delete a volume of a stopped service.", func(ctx context.Context, in delVolIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var vs []map[string]any
		if err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/volumes"+tg.envQ(), nil, &vs); err != nil {
			return nil, err
		}
		for _, v := range vs {
			if v["id"] == in.Volume || v["mountPath"] == in.Volume {
				return "deleted", tg.client.Do(ctx, http.MethodDelete, "/services/"+tg.service.Service.ID+"/volumes/"+fmt.Sprint(v["id"])+tg.envQ(), nil, nil)
			}
		}
		return nil, fmt.Errorf("volume %q not found", in.Volume)
	}, destructive)

	// ---- databases & backups ----
	tool(s, "describe-database", "A database service: engine, connection variables, volume, backup schedule, recent backups and point-in-time recovery window.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		if tg.service.Service.Kind != "database" {
			return nil, fmt.Errorf("%s is not a database", tg.service.Service.Name)
		}
		out := map[string]any{"service": tg.service.Service, "deployment": tg.service.Deployment}
		var vars variablesResponse
		var cfg, recovery map[string]any
		var backups []map[string]any
		var vols []map[string]any
		_ = tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/variables"+tg.envQ(), nil, &vars)
		_ = tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/config"+tg.envQ(), nil, &cfg)
		_ = tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/backups"+tg.envQ(), nil, &backups)
		_ = tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/volumes"+tg.envQ(), nil, &vols)
		_ = tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/recovery"+tg.envQ(), nil, &recovery)
		if len(backups) > 10 {
			backups = backups[:10]
		}
		out["variables"], out["backupConfig"], out["recentBackups"], out["volumes"], out["recovery"] = vars.Resolved, cfg["backup"], backups, vols, recovery
		return out, nil
	}, readOnly)

	tool(s, "list-service-backups", "Backups of a database service.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var bs []map[string]any
		return bs, tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/backups"+tg.envQ(), nil, &bs)
	}, readOnly)

	type createBackupIn struct {
		serviceIn
		Base bool `json:"base,omitempty" jsonschema:"Physical base backup for point-in-time recovery (Postgres) instead of a logical dump"`
	}
	tool(s, "create-service-backup", "Back up a database now and wait for it to finish.", func(ctx context.Context, in createBackupIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		p := "/services/" + tg.service.Service.ID + "/backups"
		if in.Base {
			p = "/services/" + tg.service.Service.ID + "/base-backups"
		}
		var b map[string]any
		return b, tg.client.Do(ctx, http.MethodPost, p+q("environment", tg.env.ID, "wait", "true"), nil, &b)
	})

	type restoreIn struct {
		BackupID string `json:"backupId"`
	}
	tool(s, "restore-service-backup", "Restore a backup into its database. A safety backup of the current data is taken first.", func(ctx context.Context, in restoreIn) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		return "restored " + in.BackupID, cl.Do(ctx, http.MethodPost, "/backups/"+in.BackupID+"/restore", nil, nil)
	}, destructive)

	tool(s, "run-restore-drill", "Restore a database's latest backup into a throwaway container (from the off-site copy when there is one), verify it and report tables/rows. Production data is not touched.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		return out, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/backups/drills"+q("environment", tg.env.ID, "wait", "true"), nil, &out)
	})
	tool(s, "list-restore-drills", "Results of past restore drills of a database.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var out []map[string]any
		return out, tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/backups/drills"+tg.envQ(), nil, &out)
	}, readOnly)

	type scheduleIn struct {
		serviceIn
		Schedule          *string `json:"schedule,omitempty" jsonschema:"Cron expression for logical backups, e.g. '0 3 * * *'. An empty string turns scheduled backups off."`
		RetentionDays     int     `json:"retentionDays,omitempty" jsonschema:"Days to keep backups (default 14)"`
		DrillIntervalDays int     `json:"drillIntervalDays,omitempty" jsonschema:"Days between automatic restore drills (default 7, -1 turns them off)"`
	}
	tool(s, "update-service-backup-schedule", "Change the backup schedule and retention of a database.", func(ctx context.Context, in scheduleIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		b := map[string]any{}
		if in.Schedule != nil {
			b["schedule"] = *in.Schedule
		}
		if in.RetentionDays > 0 {
			b["retentionDays"] = in.RetentionDays
		}
		if in.DrillIntervalDays != 0 {
			b["drillIntervalDays"] = in.DrillIntervalDays
		}
		patch, _ := json.Marshal(map[string]any{"backup": b})
		cfg, err := patchConfig(ctx, tg, patch)
		if err != nil {
			return nil, err
		}
		return cfg["backup"], nil
	})

	type pitrIn struct {
		serviceIn
		TargetTime string `json:"targetTime" jsonschema:"RFC 3339 time (2026-12-07T15:04:05Z) or a duration ago such as 15m"`
	}
	tool(s, "restore-database-to-time", "Point-in-time recovery of a Postgres service into a new service (the original is left untouched).", func(ctx context.Context, in pitrIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		ts, err := parseTime(in.TargetTime)
		if err != nil {
			return nil, err
		}
		var sv Service
		return sv, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/pitr"+tg.envQ(), map[string]string{"targetTime": ts.UTC().Format(time.RFC3339)}, &sv)
	})

	// ---- cron, metrics, exec ----
	tool(s, "run-cron", "Run a cron service once now, outside its schedule.", func(ctx context.Context, in serviceIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		return "started", tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/cron/run"+tg.envQ(), nil, nil)
	})

	type metricsIn struct {
		serviceIn
		Since string `json:"since,omitempty" jsonschema:"Also return stored history for this window, e.g. 1h, 24h, 168h (kept 7 days)"`
	}
	tool(s, "get-service-metrics", "Current CPU and memory usage of a service and its replicas, and optionally its stored per-minute history.", func(ctx context.Context, in metricsIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var canvas struct {
			Services []struct {
				Service  Service         `json:"service"`
				CPU      float64         `json:"cpuPercent"`
				MemoryMB float64         `json:"memoryMB"`
				Replicas json.RawMessage `json:"replicas"`
			} `json:"services"`
		}
		if err := tg.client.Do(ctx, http.MethodGet, "/projects/"+tg.project.ID+"/canvas"+tg.envQ(), nil, &canvas); err != nil {
			return nil, err
		}
		for _, sv := range canvas.Services {
			if sv.Service.ID == tg.service.Service.ID {
				out := map[string]any{"service": sv.Service.Name, "cpuPercent": sv.CPU, "memoryMB": sv.MemoryMB, "replicas": sv.Replicas, "sampledAt": time.Now().UTC()}
				if in.Since != "" {
					var hist map[string]any
					if err := tg.client.Do(ctx, http.MethodGet, "/services/"+tg.service.Service.ID+"/metrics"+q("environment", tg.env.ID, "since", in.Since), nil, &hist); err != nil {
						return nil, err
					}
					out["history"] = hist
				}
				return out, nil
			}
		}
		return nil, errors.New("service not found")
	}, readOnly)

	type execIn struct {
		serviceIn
		Command []string `json:"command" jsonschema:"Command and arguments, e.g. [\"sh\",\"-c\",\"ls -la /app\"]"`
		Timeout int      `json:"timeoutSeconds,omitempty" jsonschema:"Default 120"`
	}
	tool(s, "exec-command", "Run a command inside the running container of a service (like `servera ssh -- cmd`) and return its output and exit code.", func(ctx context.Context, in execIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		if len(in.Command) == 0 {
			return nil, errors.New("command is required")
		}
		if in.Timeout <= 0 {
			in.Timeout = 120
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(in.Timeout)*time.Second)
		defer cancel()
		stdout, stderr, code, err := execCapture(ctx, tg, in.Command)
		if err != nil {
			return nil, err
		}
		return map[string]any{"exitCode": code, "stdout": stdout, "stderr": stderr}, nil
	})

	// ---- nodes ----
	tool(s, "list-nodes", "Servers of this installation with their status and workloads.", func(ctx context.Context, _ empty) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		var ns []map[string]any
		return ns, cl.Do(ctx, http.MethodGet, "/nodes", nil, &ns)
	}, readOnly)

	type moveIn struct {
		serviceIn
		Node string `json:"node" jsonschema:"Target node ID or name"`
	}
	tool(s, "move-service", "Move a service (and its volumes) to another node. Brief downtime while data is copied.", func(ctx context.Context, in moveIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), true)
		if err != nil {
			return nil, err
		}
		var ns []map[string]any
		if err := tg.client.Do(ctx, http.MethodGet, "/nodes", nil, &ns); err != nil {
			return nil, err
		}
		for _, n := range ns {
			if n["id"] == in.Node || strings.EqualFold(fmt.Sprint(n["name"]), in.Node) {
				var out map[string]any
				return out, tg.client.Do(ctx, http.MethodPost, "/services/"+tg.service.Service.ID+"/move"+tg.envQ(), map[string]any{"nodeId": n["id"]}, &out)
			}
		}
		return nil, fmt.Errorf("node %q not found", in.Node)
	})

	tool(s, "get-status", "Health of the installation: control plane reachability and node status.", func(ctx context.Context, _ empty) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		out := map[string]any{"url": cl.URL}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, cl.URL+"/healthz", nil)
		if resp, err := cl.HTTP.Do(req); err != nil {
			out["controlPlane"] = "unreachable: " + err.Error()
		} else {
			resp.Body.Close()
			out["controlPlane"] = resp.Status
		}
		var ns []map[string]any
		if err := cl.Do(ctx, http.MethodGet, "/nodes", nil, &ns); err == nil {
			out["nodes"] = ns
		}
		return out, nil
	}, readOnly)

	// ---- templates ----
	type searchIn struct {
		Query string `json:"query,omitempty"`
	}
	// allTemplates are the database templates and the app templates (an app with its databases),
	// each marked with its kind.
	allTemplates := func(ctx context.Context, cl *Client) ([]map[string]any, error) {
		var ts, stacks []map[string]any
		if err := cl.Do(ctx, http.MethodGet, "/templates", nil, &ts); err != nil {
			return nil, err
		}
		if err := cl.Do(ctx, http.MethodGet, "/stacks", nil, &stacks); err != nil {
			return nil, err
		}
		for _, t := range ts {
			t["kind"] = "database"
		}
		for _, st := range stacks {
			delete(st, "mark")
			st["kind"] = "app"
		}
		return append(stacks, ts...), nil
	}
	tool(s, "search-templates", "Search one-click templates: apps with their databases (kind app: n8n, Uptime Kuma, Umami…) and databases (kind database).", func(ctx context.Context, in searchIn) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		ts, err := allTemplates(ctx, cl)
		if err != nil {
			return nil, err
		}
		qq := strings.ToLower(in.Query)
		out := []map[string]any{}
		for _, t := range ts {
			raw, _ := json.Marshal(t)
			if qq == "" || strings.Contains(strings.ToLower(string(raw)), qq) {
				out = append(out, t)
			}
		}
		return out, nil
	}, readOnly)

	type tmplIn struct {
		Template string `json:"template" jsonschema:"Template key"`
	}
	tool(s, "describe-template", "Details of a template: an app's services and license, or a database's image, variables and volumes.", func(ctx context.Context, in tmplIn) (any, error) {
		cl, err := apiClient()
		if err != nil {
			return nil, err
		}
		ts, err := allTemplates(ctx, cl)
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			if strings.EqualFold(fmt.Sprint(t["key"]), in.Template) || strings.EqualFold(fmt.Sprint(t["name"]), in.Template) {
				return t, nil
			}
		}
		return nil, fmt.Errorf("template %q not found", in.Template)
	}, readOnly)

	type deployTmplIn struct {
		projectIn
		Template string `json:"template" jsonschema:"Template key, e.g. n8n or postgres"`
		Name     string `json:"name,omitempty"`
	}
	type composeIn struct {
		projectIn
		Content string            `json:"content,omitempty" jsonschema:"The Compose file itself (YAML). Give this or url."`
		URL     string            `json:"url,omitempty" jsonschema:"An https:// URL of the Compose file; a GitHub page link is read as the raw file."`
		Values  map[string]string `json:"values,omitempty" jsonschema:"Values for the file's ${VARIABLES}"`
		// Choices per Compose service: managed=false keeps a database image a plain container;
		// public is domain, tcp or empty (private).
		Choices map[string]map[string]any `json:"choices,omitempty" jsonschema:"Per Compose service: {managed: false} keeps a database a plain container; {public: domain|tcp|\"\"} sets how it is reached"`
		DryRun  bool                      `json:"dryRun,omitempty" jsonschema:"Return the plan without creating anything"`
	}
	tool(s, "import-compose", "Import a Docker Compose file into a project: each service becomes a Servera service, official database images become managed databases (backups, recovery), and what cannot be carried over is listed. Run with dryRun first to see the plan and the variables it needs.", func(ctx context.Context, in composeIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		body := map[string]any{"content": in.Content, "url": in.URL, "values": in.Values, "choices": in.Choices, "projectId": tg.project.ID}
		var pv composePreviewOut
		if err := tg.client.Do(ctx, http.MethodPost, "/compose/preview", body, &pv); err != nil {
			return nil, err
		}
		if in.DryRun {
			return pv.Plan, nil
		}
		var created []Service
		body = map[string]any{"content": pv.Content, "values": in.Values, "choices": in.Choices}
		return created, tg.client.Do(ctx, http.MethodPost, "/projects/"+tg.project.ID+"/compose", body, &created)
	})

	tool(s, "deploy-template", "Provision a template into a project: an app template (kind app) creates the app with its databases, wired, with new secrets and a domain; a database template one database.", func(ctx context.Context, in deployTmplIn) (any, error) {
		tg, err := resolve(ctx, in.flags(), false)
		if err != nil {
			return nil, err
		}
		var stacks []struct{ Key string }
		if err := tg.client.Do(ctx, http.MethodGet, "/stacks", nil, &stacks); err != nil {
			return nil, err
		}
		for _, st := range stacks {
			if strings.EqualFold(st.Key, in.Template) {
				var created []Service
				return created, tg.client.Do(ctx, http.MethodPost, "/projects/"+tg.project.ID+"/stacks/"+st.Key, nil, &created)
			}
		}
		var sv Service
		return sv, tg.client.Do(ctx, http.MethodPost, "/projects/"+tg.project.ID+"/services"+tg.envQ(), map[string]any{"template": templateKey(in.Template), "name": in.Name, "deploy": true}, &sv)
	})

	registerDatabaseTools(s)
	registerAccountTools(s)
	registerAlertTools(s)
	registerBucketTools(s)

	// ---- docs ----
	tool(s, "search-docs", "Search the Servera documentation (guides, architecture, ADRs).", func(_ context.Context, in searchIn) (any, error) {
		return searchDocs(in.Query), nil
	}, readOnly)

	type fetchIn struct {
		Path string `json:"path" jsonschema:"Document path from search-docs, e.g. guides/backups.md"`
	}
	tool(s, "fetch-docs", "Read a Servera documentation page.", func(_ context.Context, in fetchIn) (any, error) {
		p := strings.TrimPrefix(path.Clean("/"+in.Path), "/")
		raw, err := fs.ReadFile(docs.FS, p)
		if err != nil {
			return nil, fmt.Errorf("no document %q (use search-docs)", in.Path)
		}
		return string(raw), nil
	}, readOnly)

	return s
}

// templateKey maps the database names people use to template keys.
func templateKey(name string) string {
	// "redis" is Valkey, the default; Redis's official image is "redis-official".
	if k, ok := map[string]string{"postgresql": "postgres", "redis": "valkey", "redis-official": "redis", "mongodb": "mongo"}[strings.ToLower(name)]; ok {
		return k
	}
	return strings.ToLower(name)
}

// ---- helpers shared by MCP tools ----------------------------------------------------------------------

// patchConfig applies an RFC 7386 merge patch to the service configuration and saves it.
func patchConfig(ctx context.Context, tg *target, patch []byte) (map[string]any, error) {
	var cfg map[string]any
	p := "/services/" + tg.service.Service.ID + "/config" + tg.envQ()
	if err := tg.client.Do(ctx, http.MethodGet, p, nil, &cfg); err != nil {
		return nil, err
	}
	var pm any
	if err := json.Unmarshal(patch, &pm); err != nil {
		return nil, fmt.Errorf("config must be a JSON object: %w", err)
	}
	merged, ok := mergePatch(cfg, pm).(map[string]any)
	if !ok {
		return nil, errors.New("config must be a JSON object")
	}
	var out map[string]any
	return out, tg.client.Do(ctx, http.MethodPut, p, merged, &out)
}

func mergePatch(target, patch any) any {
	pm, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	tm, ok := target.(map[string]any)
	if !ok {
		tm = map[string]any{}
	}
	for k, v := range pm {
		if v == nil {
			delete(tm, k)
		} else {
			tm[k] = mergePatch(tm[k], v)
		}
	}
	return tm
}

func uploadArchive(ctx context.Context, tg *target, archive []byte, message string) (*Deployment, error) {
	sum := sha256.Sum256(archive)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tg.client.URL+"/api/v1/services/"+tg.service.Service.ID+"/uploads"+tg.envQ(), bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tg.client.Token)
	req.Header.Set("Content-Type", "application/gzip")
	req.Header.Set("X-Content-SHA256", hex.EncodeToString(sum[:]))
	req.Header.Set("X-Servera-Message", message)
	resp, err := tg.client.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return nil, &APIError{Status: resp.StatusCode, Message: firstNonEmpty(e.Error, resp.Status)}
	}
	var d Deployment
	return &d, json.Unmarshal(raw, &d)
}

// deploymentLogLines returns the build and deploy log of a deployment so far.
func deploymentLogLines(ctx context.Context, cl *Client, depID string) ([]LogLine, error) {
	var res struct {
		Lines []LogLine `json:"lines"`
	}
	return res.Lines, cl.Do(ctx, http.MethodGet, "/deployments/"+depID+"/logs"+q("format", "json"), nil, &res)
}

// waitLimit bounds how long a tool waits for a deployment, so an agent always gets an answer.
var waitLimit = 20 * time.Minute

func waitDeployment(ctx context.Context, cl *Client, depID string) (any, error) {
	deadline := time.Now().Add(waitLimit)
	for {
		// GET /deployments/{id} wraps the deployment with its replicas.
		var res struct {
			Deployment Deployment `json:"deployment"`
		}
		if err := cl.Do(ctx, http.MethodGet, "/deployments/"+depID, nil, &res); err != nil {
			return nil, err
		}
		d := res.Deployment
		if time.Now().After(deadline) {
			return map[string]any{"deployment": d, "note": "still " + d.Status + " after " + waitLimit.String() + "; check it with list-deployments or get-deployment-diagnosis"}, nil
		}
		switch d.Status {
		case "active", "failed", "crashed", "cancelled", "removed":
			lines, _ := deploymentLogLines(ctx, cl, depID)
			if len(lines) > 60 {
				lines = lines[len(lines)-60:]
			}
			return map[string]any{"deployment": d, "logTail": lines}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// execCapture runs a non-interactive command in a service container and collects its output.
func execCapture(ctx context.Context, tg *target, command []string, stdin ...[]byte) (string, string, int, error) {
	raw, _ := json.Marshal(command)
	params := url.Values{"environment": {tg.env.ID}, "mode": {"cmd"}, "cmd": {string(raw)}, "tty": {"0"}}
	u := strings.Replace(tg.client.URL, "http", "ws", 1) + "/api/v1/services/" + tg.service.Service.ID + "/exec?" + params.Encode()
	ws, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + tg.client.Token}}})
	if err != nil {
		if resp != nil && resp.Body != nil {
			body, _ := io.ReadAll(resp.Body)
			var e struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(body, &e) == nil && e.Error != "" {
				return "", "", 0, errors.New(e.Error)
			}
		}
		return "", "", 0, err
	}
	ws.SetReadLimit(16 << 20)
	defer ws.CloseNow()
	for _, in := range stdin {
		if err := wsjson.Write(ctx, ws, execMsg{Type: "stdin", Data: base64.StdEncoding.EncodeToString(in)}); err != nil {
			return "", "", 0, err
		}
	}
	_ = wsjson.Write(ctx, ws, execMsg{Type: "eof"})
	var stdout, stderr bytes.Buffer
	const limit = 256 << 10
	for {
		var m execMsg
		if err := wsjson.Read(ctx, ws, &m); err != nil {
			return stdout.String(), stderr.String(), -1, fmt.Errorf("connection closed: %w", err)
		}
		switch m.Type {
		case "stdout", "stderr":
			data, _ := base64.StdEncoding.DecodeString(m.Data)
			buf := &stdout
			if m.Type == "stderr" {
				buf = &stderr
			}
			if buf.Len() < limit {
				buf.Write(data[:min(len(data), limit-buf.Len())])
			}
		case "exit":
			return stdout.String(), stderr.String(), m.Code, nil
		case "error":
			return stdout.String(), stderr.String(), -1, errors.New(m.Message)
		}
	}
}

type docHit struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Score   int    `json:"score"`
	Excerpt string `json:"excerpt"`
}

// searchDocs ranks embedded documents by how often the query terms occur, titles weighted.
func searchDocs(query string) []docHit {
	terms := strings.Fields(strings.ToLower(query))
	hits := []docHit{}
	_ = fs.WalkDir(docs.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		raw, _ := fs.ReadFile(docs.FS, p)
		text := string(raw)
		lower := strings.ToLower(text)
		title := p
		if i := strings.Index(text, "# "); i >= 0 {
			title = strings.TrimSpace(strings.SplitN(text[i+2:], "\n", 2)[0])
		}
		score := 0
		first := -1
		for _, t := range terms {
			n := strings.Count(lower, t)
			score += n
			if strings.Contains(strings.ToLower(title+" "+p), t) {
				score += 20
			}
			if i := strings.Index(lower, t); i >= 0 && (first < 0 || i < first) {
				first = i
			}
		}
		if len(terms) > 0 && score == 0 {
			return nil
		}
		excerpt := ""
		if first >= 0 {
			start := max(0, first-160)
			excerpt = strings.Join(strings.Fields(text[start:min(len(text), first+240)]), " ")
		}
		hits = append(hits, docHit{Path: p, Title: title, Score: score, Excerpt: excerpt})
		return nil
	})
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > 10 {
		hits = hits[:10]
	}
	return hits
}
