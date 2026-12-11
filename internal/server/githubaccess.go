package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// GitHub access per workspace (ADR 0042, amended). The GitHub App's installations and the static
// SERVERA_GITHUB_TOKEN belong to the installation; a workspace may use the accounts its
// administrator gave it, so a member of one workspace never reads another's private repositories.

const (
	githubAll   = "*"      // every account and the static token, now and later
	githubToken = "@token" // SERVERA_GITHUB_TOKEN
)

type githubGrant map[string]bool

func (g githubGrant) account(login string) bool { return g[githubAll] || g[strings.ToLower(login)] }
func (g githubGrant) token() bool               { return g[githubAll] || g[githubToken] }

// connection says whether a workspace was given a GitLab, Gitea or Forgejo connection (ADR 0044).
func (g githubGrant) connection(c GitConnection) bool { return g[githubAll] || g[c.grantName()] }

func (s *Store) GitHubAccess(ctx context.Context, workspaceID uuid.UUID) (githubGrant, error) {
	rows, err := s.db.Query(ctx, `SELECT account FROM github_access WHERE workspace_id=$1`, workspaceID)
	if err != nil {
		return nil, err
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	g := githubGrant{}
	for _, a := range accounts {
		g[a] = true
	}
	return g, err
}

// SetGitHubAccess replaces the accounts a workspace may use.
func (s *Store) SetGitHubAccess(ctx context.Context, workspaceID uuid.UUID, accounts []string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM github_access WHERE workspace_id=$1`, workspaceID); err != nil {
			return err
		}
		for _, a := range accounts {
			if _, err := tx.Exec(ctx, `INSERT INTO github_access (workspace_id,account) VALUES ($1,$2) ON CONFLICT DO NOTHING`, workspaceID, a); err != nil {
				return err
			}
		}
		return nil
	})
}

// AllGitHubAccess lists every workspace's accounts, for Settings → Git.
func (s *Store) AllGitHubAccess(ctx context.Context) (map[uuid.UUID][]string, error) {
	rows, err := s.db.Query(ctx, `SELECT a.workspace_id, a.account FROM github_access a JOIN workspaces w ON w.id=a.workspace_id
		WHERE w.deleted_at IS NULL ORDER BY a.account`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var id uuid.UUID
		var a string
		if err := rows.Scan(&id, &a); err != nil {
			return nil, err
		}
		out[id] = append(out[id], a)
	}
	return out, rows.Err()
}

// normalizeGitHubAccounts lowercases and validates accounts a request names.
func normalizeGitHubAccounts(in []string) ([]string, bool) {
	out := []string{}
	for _, a := range in {
		a = strings.ToLower(strings.TrimSpace(a))
		if kind, id, ok := strings.Cut(a, ":"); ok {
			// A connection (ADR 0044): gitlab:<id> or gitea:<id>.
			if _, err := uuid.Parse(id); err != nil || (kind != gitKindGitLab && kind != gitKindGitea) {
				return nil, false
			}
		} else if a != githubAll && a != githubToken && !githubLoginRe.MatchString(a) {
			return nil, false
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out, true
}

// workspaceOfService, workspaceOfProject and workspaceOfDeployment answer uuid.Nil when unknown,
// which no grant covers.
func (s *Server) workspaceOfService(ctx context.Context, serviceID uuid.UUID) uuid.UUID {
	var ws uuid.UUID
	_ = s.store.db.QueryRow(ctx, `SELECT p.workspace_id FROM services sv JOIN projects p ON p.id=sv.project_id WHERE sv.id=$1`, serviceID).Scan(&ws)
	return ws
}

func (s *Server) workspaceOfProject(ctx context.Context, projectID uuid.UUID) uuid.UUID {
	var ws uuid.UUID
	_ = s.store.db.QueryRow(ctx, `SELECT workspace_id FROM projects WHERE id=$1`, projectID).Scan(&ws)
	return ws
}

func (s *Server) workspaceOfDeployment(ctx context.Context, deploymentID uuid.UUID) uuid.UUID {
	var ws uuid.UUID
	_ = s.store.db.QueryRow(ctx, `SELECT p.workspace_id FROM deployments d JOIN services sv ON sv.id=d.service_id
		JOIN projects p ON p.id=sv.project_id WHERE d.id=$1`, deploymentID).Scan(&ws)
	return ws
}

var errWorkspaceParam = errors.New("workspace is required: the workspace whose GitHub accounts to use")

// githubWorkspace is the workspace a GitHub picker request is for (?workspace=), if the caller is
// at least a member of it.
func (s *Server) githubWorkspace(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.URL.Query().Get("workspace"))
	if err != nil {
		return uuid.Nil, validationError{errWorkspaceParam}
	}
	role, err := s.store.WorkspaceRole(r.Context(), principal(r.Context()).UserID, id)
	if err != nil || !can(role, "member") {
		return uuid.Nil, ErrNotFound
	}
	return id, nil
}

// setWorkspaceGitHub sets the accounts a workspace may use: the installation's administrator only.
func (s *Server) setWorkspaceGitHub(w http.ResponseWriter, r *http.Request) {
	if !s.isInstanceAdmin(r) {
		s.fail(w, errForbidden)
		return
	}
	id, err := uuidParam(r, "workspaceID")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Accounts []string `json:"accounts"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	accounts, ok := normalizeGitHubAccounts(in.Accounts)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, `accounts are GitHub logins, "@token" or "*"`)
		return
	}
	if err := s.store.SetGitHubAccess(r.Context(), id, accounts); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.github", "workspace", &id, map[string]any{"accounts": accounts})
	s.kickGitHooks() // a workspace given or no longer given a connection
	w.WriteHeader(http.StatusNoContent)
}

type workspaceGitHub struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Accounts []string  `json:"accounts"`
}

// githubAccessList is every workspace with the GitHub accounts it may use, for Settings → Git.
func (s *Server) githubAccessList(ctx context.Context) ([]workspaceGitHub, error) {
	access, err := s.store.AllGitHubAccess(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.db.Query(ctx, `SELECT id, name FROM workspaces WHERE deleted_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []workspaceGitHub{}
	for rows.Next() {
		var w workspaceGitHub
		if err := rows.Scan(&w.ID, &w.Name); err != nil {
			return nil, err
		}
		w.Accounts = access[w.ID]
		if w.Accounts == nil {
			w.Accounts = []string{}
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
