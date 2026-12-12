package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tayfunerbilen/servera/internal/ids"
	"github.com/tayfunerbilen/servera/internal/model"
	"github.com/tayfunerbilen/servera/internal/netguard"
)

// Git connections beyond GitHub (ADR 0044): a GitLab (gitlab.com or self-managed) or a Gitea or
// Forgejo, reached with an access token. A connection lends its token to the projects of the
// workspaces given it: private builds, pickers, push webhooks and commit statuses.

const (
	gitKindGitLab = "gitlab"
	gitKindGitea  = "gitea" // Gitea and Forgejo share the API
)

type GitConnection struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	Flavor    string    `json:"flavor,omitempty"` // "forgejo" for a Forgejo (kind gitea)
	Name      string    `json:"name"`
	BaseURL   string    `json:"baseUrl"`
	Account   string    `json:"account"`
	CreatedAt time.Time `json:"createdAt"`
	// Insecure is a connection over plain HTTP, allowed on a private network only.
	Insecure bool `json:"insecure"`
	// HookError is why the last webhook could not be made; its repositories are polled instead.
	HookError string `json:"hookError,omitempty"`
	token     string // unsealed when loaded
}

// grantName is how github_access names the connection.
func (c GitConnection) grantName() string { return c.Kind + ":" + c.ID.String() }

// cloneUser is the username a provider expects beside a token over Git's HTTP.
func (c GitConnection) cloneUser() string {
	if c.Kind == gitKindGitLab {
		return "oauth2"
	}
	return c.Account
}

func gitTokenAAD(id uuid.UUID) []byte { return append([]byte("git-token:"), id[:]...) }
func gitHookAAD(id uuid.UUID, repo string) []byte {
	return append(append([]byte("git-hook:"), id[:]...), repo...)
}

// ---- store -------------------------------------------------------------------------------------

func (s *Store) ListGitConnections(ctx context.Context) ([]GitConnection, error) {
	rows, err := s.db.Query(ctx, `SELECT id,kind,flavor,name,base_url,account,created_at,token_enc FROM git_connections ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (GitConnection, error) {
		var c GitConnection
		var enc []byte
		if err := r.Scan(&c.ID, &c.Kind, &c.Flavor, &c.Name, &c.BaseURL, &c.Account, &c.CreatedAt, &enc); err != nil {
			return c, err
		}
		tok, err := s.box.Open(enc, gitTokenAAD(c.ID))
		if err != nil {
			return c, err
		}
		c.token, c.Insecure = string(tok), strings.HasPrefix(c.BaseURL, "http://")
		return c, nil
	})
}

func (s *Store) GetGitConnection(ctx context.Context, id uuid.UUID) (GitConnection, error) {
	all, err := s.ListGitConnections(ctx)
	if err != nil {
		return GitConnection{}, err
	}
	for _, c := range all {
		if c.ID == id {
			return c, nil
		}
	}
	return GitConnection{}, ErrNotFound
}

func (s *Store) CreateGitConnection(ctx context.Context, c GitConnection) (GitConnection, error) {
	c.ID = ids.New()
	err := s.db.QueryRow(ctx, `INSERT INTO git_connections (id,kind,flavor,name,base_url,account,token_enc) VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING created_at`, c.ID, c.Kind, c.Flavor, c.Name, c.BaseURL, c.Account, s.box.Seal([]byte(c.token), gitTokenAAD(c.ID))).Scan(&c.CreatedAt)
	c.Insecure = strings.HasPrefix(c.BaseURL, "http://")
	return c, mapErr(err)
}

// DeleteGitConnection removes a connection, its hooks' records and every workspace's grant of it.
func (s *Store) DeleteGitConnection(ctx context.Context, c GitConnection) error {
	return mapErr(s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM github_access WHERE account=$1`, c.grantName()); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM git_connections WHERE id=$1`, c.ID)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	}))
}

// ---- addresses ---------------------------------------------------------------------------------

// normalizeGitBase checks a connection's address: HTTPS, or plain HTTP to a host on a private
// network (ADR 0044); no credentials, query or fragment. It answers the address without a
// trailing slash.
func normalizeGitBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", validationError{errors.New("enter the server's address, such as https://gitlab.com or https://git.example.com")}
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !model.PrivateGitHost(u.Hostname()) {
			return "", validationError{errors.New("plain http:// is only for a Git server on a private network (a 10.x, 192.168.x or .lan address); use https://")}
		}
	default:
		return "", validationError{errors.New("the address must start with https://")}
	}
	return strings.TrimSuffix(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

// repoPath is a repository's path on a connection (owner/name, or group/sub/project on GitLab)
// when repoURL is a repository there.
func (c GitConnection) repoPath(repoURL string) (string, bool) {
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(repoURL))
	if err != nil || !strings.EqualFold(u.Host, base.Host) || u.Scheme != base.Scheme {
		return "", false
	}
	// Under the connection's own path only: https://example.com/gitlab is not https://example.com.
	p, ok := strings.CutPrefix(u.Path, strings.TrimSuffix(base.Path, "/")+"/")
	if !ok {
		return "", false
	}
	p = strings.Trim(strings.TrimSuffix(strings.Trim(p, "/"), ".git"), "/")
	if strings.Count(p, "/") < 1 || strings.Contains(p, "..") || strings.Contains(p, "/-/") {
		return "", false
	}
	return p, true
}

func (c GitConnection) cloneURL(repo string) string { return c.BaseURL + "/" + repo + ".git" }

// ---- API client ----------------------------------------------------------------------------------

type gitRepo struct {
	FullName      string    `json:"fullName"`
	Private       bool      `json:"private"`
	DefaultBranch string    `json:"defaultBranch"`
	HTMLURL       string    `json:"htmlUrl"`
	CloneURL      string    `json:"cloneUrl"`
	PushedAt      time.Time `json:"pushedAt"`
	Provider      string    `json:"provider"`               // github, gitlab or gitea
	Connection    string    `json:"connection,omitempty"`   // the connection's name, for the picker
	ConnectionID  uuid.UUID `json:"connectionId,omitempty"` // and its id
}

// A connection on a private network (ADR 0044) is reached through a client that may dial private
// addresses; every other one through the guarded client, which refuses them, so an address that
// resolves inside the installation's network cannot be reached through a public-looking name.
// Neither follows redirects: a token goes to the address the administrator entered only.
var (
	gitPrivateHTTP = netguard.Client(20*time.Second, true, false)
	gitGuardedHTTP = netguard.Client(20*time.Second, false, false)
)

// httpClient is the client for this connection's address.
func (c GitConnection) httpClient() *http.Client {
	if u, err := url.Parse(c.BaseURL); err == nil && model.PrivateGitHost(u.Hostname()) {
		return gitPrivateHTTP
	}
	return gitGuardedHTTP
}

// api calls the provider's REST API with the connection's token. path is relative to the API root
// (/api/v4 on GitLab, /api/v1 on Gitea). The answer is decoded into out when given.
func (c GitConnection) api(ctx context.Context, method, path string, body, out any) (http.Header, error) {
	root := "/api/v1"
	if c.Kind == gitKindGitLab {
		root = "/api/v4"
	}
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+root+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "servera")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Kind == gitKindGitLab {
		req.Header.Set("PRIVATE-TOKEN", c.token)
	} else {
		req.Header.Set("Authorization", "token "+c.token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, errors.New(strings.ReplaceAll(netguard.Redact(err), c.token, "<token>"))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return resp.Header, &gitAPIError{status: resp.StatusCode, body: strings.TrimSpace(string(raw))}
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
			return resp.Header, fmt.Errorf("%s answered something Servera cannot read: %w", c.BaseURL, err)
		}
	}
	return resp.Header, nil
}

type gitAPIError struct {
	status int
	body   string
}

func (e *gitAPIError) Error() string { return fmt.Sprintf("%d: %s", e.status, e.body) }

func gitStatusIs(err error, code int) bool {
	var e *gitAPIError
	return errors.As(err, &e) && e.status == code
}

// gitlabID is a GitLab project's path, escaped to stand for its id in a URL.
func gitlabID(repo string) string { return url.PathEscape(repo) }

// whoami checks the token and answers whose it is.
func (c GitConnection) whoami(ctx context.Context) (string, error) {
	var u struct {
		Username string `json:"username"` // GitLab
		Login    string `json:"login"`    // Gitea
	}
	if _, err := c.api(ctx, http.MethodGet, "/user", nil, &u); err != nil {
		if gitStatusIs(err, http.StatusUnauthorized) || gitStatusIs(err, http.StatusForbidden) {
			return "", validationError{errors.New("the server refused the token: check it has not expired and has the scopes the guide names")}
		}
		return "", validationError{c.unreachable(err)}
	}
	if u.Username != "" {
		return u.Username, nil
	}
	if u.Login != "" {
		return u.Login, nil
	}
	return "", validationError{errors.New("the server did not say whose token this is")}
}

// unreachable says, in words someone adding a server can act on, why its API did not answer.
func (c GitConnection) unreachable(err error) error {
	kind := "GitLab"
	if c.Kind == gitKindGitea {
		kind = "Gitea or Forgejo"
	}
	msg := err.Error()
	switch {
	case gitStatusIs(err, http.StatusNotFound):
		return fmt.Errorf("%s has no %s API: check the address and the kind of server", c.BaseURL, kind)
	case strings.Contains(msg, "no such host"):
		return fmt.Errorf("%s: the installation cannot find this host name", c.BaseURL)
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return fmt.Errorf("%s did not answer in 20 seconds: check the address, and that the installation can reach it", c.BaseURL)
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("%s refused the connection: check the address and its port", c.BaseURL)
	case strings.Contains(msg, "certificate"):
		return fmt.Errorf("%s: its HTTPS certificate is not one Servera trusts", c.BaseURL)
	}
	return fmt.Errorf("could not reach %s: %v", c.BaseURL, err)
}

// flavorOf says whether a Gitea-speaking server is a Forgejo, which answers on its own version path.
func (c GitConnection) flavorOf(ctx context.Context) string {
	if c.Kind != gitKindGitea {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/forgejo/v1/version", nil)
	if err != nil {
		return ""
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return "forgejo"
	}
	return ""
}

// repos lists the repositories the token reaches, newest activity first.
func (c GitConnection) repos(ctx context.Context) ([]gitRepo, error) {
	out := []gitRepo{}
	for page := 1; page <= 10; page++ {
		if c.Kind == gitKindGitLab {
			var res []struct {
				Path          string    `json:"path_with_namespace"`
				Visibility    string    `json:"visibility"`
				DefaultBranch string    `json:"default_branch"`
				WebURL        string    `json:"web_url"`
				HTTPURL       string    `json:"http_url_to_repo"`
				LastActivity  time.Time `json:"last_activity_at"`
			}
			if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/projects?membership=true&archived=false&simple=true&order_by=last_activity_at&per_page=100&page=%d", page), nil, &res); err != nil {
				return out, err
			}
			for _, p := range res {
				out = append(out, gitRepo{FullName: p.Path, Private: p.Visibility != "public", DefaultBranch: p.DefaultBranch, HTMLURL: p.WebURL,
					CloneURL: c.cloneURL(p.Path), PushedAt: p.LastActivity})
			}
			if len(res) < 100 {
				break
			}
			continue
		}
		var res []struct {
			FullName      string    `json:"full_name"`
			Private       bool      `json:"private"`
			DefaultBranch string    `json:"default_branch"`
			HTMLURL       string    `json:"html_url"`
			Updated       time.Time `json:"updated_at"`
		}
		if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/user/repos?limit=50&page=%d", page), nil, &res); err != nil {
			return out, err
		}
		for _, r := range res {
			out = append(out, gitRepo{FullName: r.FullName, Private: r.Private, DefaultBranch: r.DefaultBranch, HTMLURL: r.HTMLURL,
				CloneURL: c.cloneURL(r.FullName), PushedAt: r.Updated})
		}
		if len(res) < 50 {
			break
		}
	}
	provider := c.Kind
	if c.Flavor != "" {
		provider = c.Flavor
	}
	for i := range out {
		out[i].Provider, out[i].Connection, out[i].ConnectionID = provider, c.Name, c.ID
	}
	return out, nil
}

// branches answers a repository's default branch, whether it is private, and its branches.
func (c GitConnection) branches(ctx context.Context, repo string) (string, bool, []string, error) {
	var def string
	var private bool
	var names []string
	if c.Kind == gitKindGitLab {
		var p struct {
			DefaultBranch string `json:"default_branch"`
			Visibility    string `json:"visibility"`
		}
		if _, err := c.api(ctx, http.MethodGet, "/projects/"+gitlabID(repo), nil, &p); err != nil {
			return "", false, nil, err
		}
		def, private = p.DefaultBranch, p.Visibility != "public"
		for page := 1; page <= 5; page++ {
			var bs []struct {
				Name string `json:"name"`
			}
			if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/repository/branches?per_page=100&page=%d", gitlabID(repo), page), nil, &bs); err != nil {
				return def, private, names, err
			}
			for _, b := range bs {
				names = append(names, b.Name)
			}
			if len(bs) < 100 {
				break
			}
		}
	} else {
		var r struct {
			DefaultBranch string `json:"default_branch"`
			Private       bool   `json:"private"`
		}
		if _, err := c.api(ctx, http.MethodGet, "/repos/"+repo, nil, &r); err != nil {
			return "", false, nil, err
		}
		def, private = r.DefaultBranch, r.Private
		for page := 1; page <= 5; page++ {
			var bs []struct {
				Name string `json:"name"`
			}
			if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/branches?limit=50&page=%d", repo, page), nil, &bs); err != nil {
				return def, private, names, err
			}
			for _, b := range bs {
				names = append(names, b.Name)
			}
			if len(bs) < 50 {
				break
			}
		}
	}
	sort.Strings(names)
	return def, private, names, nil
}

// setStatus posts a commit status. state is GitHub's word (pending, success, failure, error).
func (c GitConnection) setStatus(ctx context.Context, repo, commit, state, description, target, context string) error {
	if c.Kind == gitKindGitLab {
		gl := map[string]string{"pending": "running", "success": "success", "failure": "failed", "error": "failed"}[state]
		_, err := c.api(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/statuses/%s", gitlabID(repo), commit), map[string]string{
			"state": gl, "name": context, "target_url": target, "description": description,
		}, nil)
		return err
	}
	_, err := c.api(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/statuses/%s", repo, commit), map[string]string{
		"state": state, "context": context, "target_url": target, "description": description,
	}, nil)
	return err
}

// compare lists the files changed between two commits; ok is false when the server cannot say.
func (c GitConnection) compare(ctx context.Context, repo, base, head string) ([]string, bool) {
	if c.Kind != gitKindGitLab {
		return nil, false // Gitea's compare does not list files on every version: the push event does
	}
	var res struct {
		Diffs []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
		} `json:"diffs"`
	}
	if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/repository/compare?from=%s&to=%s", gitlabID(repo), url.QueryEscape(base), url.QueryEscape(head)), nil, &res); err != nil {
		return nil, false
	}
	var files []string
	for _, d := range res.Diffs {
		files = append(files, d.NewPath)
		if d.OldPath != d.NewPath {
			files = append(files, d.OldPath)
		}
	}
	return files, true
}

// createHook makes a push webhook on a repository and answers its id.
func (c GitConnection) createHook(ctx context.Context, repo, target, secret string) (string, error) {
	var res struct {
		ID json.Number `json:"id"`
	}
	if c.Kind == gitKindGitLab {
		if _, err := c.api(ctx, http.MethodPost, "/projects/"+gitlabID(repo)+"/hooks", map[string]any{
			"url": target, "token": secret, "push_events": true, "enable_ssl_verification": strings.HasPrefix(target, "https://"),
			// Change requests and CI only wake the preview reconciler and the CI waiter (ADR 0045).
			"merge_requests_events": true, "pipeline_events": true,
		}, &res); err != nil {
			return "", err
		}
		return res.ID.String(), nil
	}
	if _, err := c.api(ctx, http.MethodPost, "/repos/"+repo+"/hooks", map[string]any{
		// Change requests and CI only wake the preview reconciler and the CI waiter (ADR 0045).
		// Forgejo has no status event and drops it: its CI is polled.
		"type": "gitea", "active": true, "events": []string{"push", "pull_request", "pull_request_sync", "status"}, "branch_filter": "*",
		"config": map[string]string{"url": target, "content_type": "json", "secret": secret},
	}, &res); err != nil {
		return "", err
	}
	return res.ID.String(), nil
}

func (c GitConnection) deleteHook(ctx context.Context, repo, id string) error {
	path := "/repos/" + repo + "/hooks/" + id
	if c.Kind == gitKindGitLab {
		path = "/projects/" + gitlabID(repo) + "/hooks/" + id
	}
	_, err := c.api(ctx, http.MethodDelete, path, nil, nil)
	if gitStatusIs(err, http.StatusNotFound) {
		return nil // gone already
	}
	return err
}

// ---- credentials -------------------------------------------------------------------------------

// gitCred is what a project's workspace may use to read a repository: a token and the username
// that goes with it, and the connection it came from (nil for GitHub).
type gitCred struct {
	token, user string
	conn        *GitConnection
	repo        string // the repository's path on conn
}

// gitCredential finds the credential for repoURL in a workspace: GitHub's App or token for
// github.com (ADR 0042), else the first connection on the repository's host that the workspace was
// given (ADR 0044). The zero value means none: the repository is read as public.
func (s *Server) gitCredential(ctx context.Context, workspace uuid.UUID, repo string) gitCred {
	repoURL, err := model.NormalizeRepoURL(repo)
	if err != nil || workspace == uuid.Nil {
		return gitCred{}
	}
	if strings.HasPrefix(repoURL, "https://github.com/") {
		if tok := s.tokenForRepo(ctx, workspace, repoURL); tok != "" {
			return gitCred{token: tok, user: "x-access-token"}
		}
		return gitCred{}
	}
	conns, err := s.store.ListGitConnections(ctx)
	if err != nil || len(conns) == 0 {
		return gitCred{}
	}
	grant, err := s.store.GitHubAccess(ctx, workspace)
	if err != nil {
		return gitCred{}
	}
	for i := range conns {
		c := conns[i]
		path, ok := c.repoPath(repoURL)
		if ok && grant.connection(c) {
			return gitCred{token: c.token, user: c.cloneUser(), conn: &c, repo: path}
		}
	}
	return gitCred{}
}

// privateConn is a connection whose server is on a private network, with the installation.
func privateConn(c GitConnection) bool {
	u, err := url.Parse(c.BaseURL)
	return err == nil && model.PrivateGitHost(u.Hostname())
}
