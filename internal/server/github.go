package server

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tayfunerbilen/servera/internal/model"
)

// GitHub App integration.
//
// Every Servera installation creates its own private GitHub App with GitHub's manifest
// flow: the owner clicks one button, confirms on GitHub, and GitHub hands the app's
// credentials back to Servera, which stores them encrypted. The app is then installed on
// the accounts/repositories Servera may read. Servera uses short-lived installation tokens
// to clone repositories and poll branches, verifies webhook signatures for instant deploys
// on push, and reports deployment results as commit statuses.

const settingGitHubApp = "github_app"

// githubAPI is GitHub's REST API; SERVERA_GITHUB_API_URL points it elsewhere for tests.
var githubAPI = "https://api.github.com"

type githubApp struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Owner         string `json:"owner"`
	HTMLURL       string `json:"htmlUrl"`
	ClientID      string `json:"clientId"`
	ClientSecret  string `json:"clientSecret"`
	WebhookSecret string `json:"webhookSecret"`
	PEM           string `json:"pem"`
}

type githubInstallation struct {
	ID                  int64  `json:"id"`
	Account             string `json:"account"`
	AccountType         string `json:"accountType"`
	RepositorySelection string `json:"repositorySelection"`
	HTMLURL             string `json:"htmlUrl"`
}

type ghClient struct {
	srv  *Server
	http *http.Client

	mu        sync.Mutex
	states    map[string]githubFlow // manifest and installation flow states
	tokens    map[int64]cachedToken
	installs  []githubInstallation
	installAt time.Time
}

type cachedToken struct {
	token   string
	expires time.Time
}

func newGHClient(s *Server) *ghClient {
	return &ghClient{srv: s, http: &http.Client{Timeout: 30 * time.Second}, states: map[string]githubFlow{}, tokens: map[int64]cachedToken{}}
}

func (g *ghClient) app(ctx context.Context) (*githubApp, error) {
	var a githubApp
	ok, err := g.srv.loadSealed(ctx, settingGitHubApp, &a)
	if err != nil || !ok {
		return nil, err
	}
	return &a, nil
}

// appJWT signs a 9-minute RS256 JWT that authenticates as the app.
func appJWT(a *githubApp) (string, error) {
	block, _ := pem.Decode([]byte(a.PEM))
	if block == nil {
		return "", errors.New("github app private key is not PEM")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	} else if k8, err8 := x509.ParsePKCS8PrivateKey(block.Bytes); err8 == nil {
		var ok bool
		if key, ok = k8.(*rsa.PrivateKey); !ok {
			return "", errors.New("github app private key is not RSA")
		}
	} else {
		return "", fmt.Errorf("parse github app private key: %w", err)
	}
	now := time.Now()
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-60 * time.Second).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": a.ID})
	unsigned := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + enc.EncodeToString(sig), nil
}

func (g *ghClient) do(ctx context.Context, method, path, auth string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, githubAPI+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "servera")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return fmt.Errorf("github %s %s: %s %s", method, path, resp.Status, e.Message)
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// installations lists the app's installations (cached for a minute).
func (g *ghClient) installations(ctx context.Context, refresh bool) ([]githubInstallation, error) {
	g.mu.Lock()
	if !refresh && time.Since(g.installAt) < time.Minute && g.installs != nil {
		out := g.installs
		g.mu.Unlock()
		return out, nil
	}
	g.mu.Unlock()
	a, err := g.app(ctx)
	if err != nil || a == nil {
		return nil, err
	}
	jwt, err := appJWT(a)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		ID      int64 `json:"id"`
		Account struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"account"`
		RepositorySelection string `json:"repository_selection"`
		HTMLURL             string `json:"html_url"`
	}
	if err := g.do(ctx, http.MethodGet, "/app/installations?per_page=100", "Bearer "+jwt, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]githubInstallation, 0, len(raw))
	for _, r := range raw {
		out = append(out, githubInstallation{ID: r.ID, Account: r.Account.Login, AccountType: r.Account.Type, RepositorySelection: r.RepositorySelection, HTMLURL: r.HTMLURL})
	}
	g.mu.Lock()
	g.installs, g.installAt = out, time.Now()
	g.mu.Unlock()
	return out, nil
}

// installationToken returns a cached or fresh token (valid one hour, renewed 5 minutes early).
func (g *ghClient) installationToken(ctx context.Context, id int64) (string, error) {
	g.mu.Lock()
	if t, ok := g.tokens[id]; ok && time.Until(t.expires) > 5*time.Minute {
		g.mu.Unlock()
		return t.token, nil
	}
	g.mu.Unlock()
	a, err := g.app(ctx)
	if err != nil || a == nil {
		return "", errors.New("github app is not configured")
	}
	jwt, err := appJWT(a)
	if err != nil {
		return "", err
	}
	var res struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := g.do(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", id), "Bearer "+jwt, nil, &res); err != nil {
		return "", err
	}
	g.mu.Lock()
	g.tokens[id] = cachedToken{token: res.Token, expires: res.ExpiresAt}
	g.mu.Unlock()
	return res.Token, nil
}

// repoOwner extracts owner and name from a GitHub repository reference.
func repoOwner(repo string) (owner, name string, ok bool) {
	u, err := model.NormalizeRepoURL(repo)
	if err != nil || !strings.HasPrefix(u, "https://github.com/") {
		return "", "", false
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(u, "https://github.com/"), ".git"), "/")
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// tokenForRepo returns a token that can read repo for a project in workspace: an installation token
// of the app on the repository's owner, else the static SERVERA_GITHUB_TOKEN, each only if the
// workspace was given it (ADR 0042), else "" (public repositories). Repositories that are not on
// github.com get no token: a GitHub credential must never be sent to another host.
func (s *Server) tokenForRepo(ctx context.Context, workspace uuid.UUID, repo string) string {
	owner, _, ok := repoOwner(repo)
	if !ok || workspace == uuid.Nil {
		return ""
	}
	grant, err := s.store.GitHubAccess(ctx, workspace)
	if err != nil {
		return ""
	}
	if grant.account(owner) {
		if insts, err := s.github.installations(ctx, false); err == nil {
			for _, in := range insts {
				if strings.EqualFold(in.Account, owner) {
					if tok, err := s.github.installationToken(ctx, in.ID); err == nil {
						return tok
					}
				}
			}
		}
	}
	if grant.token() {
		return s.cfg.GitHubToken
	}
	return ""
}

// publicURL is how browsers and GitHub reach this installation.
func (s *Server) publicURL() string {
	if s.cfg.PublicURL != "" {
		return strings.TrimSuffix(s.cfg.PublicURL, "/")
	}
	if s.cfg.PanelDomain == "" {
		return "http://localhost:8080"
	}
	if s.tlsMode(s.cfg.PanelDomain) == "none" {
		return "http://" + s.cfg.PanelDomain
	}
	return "https://" + s.cfg.PanelDomain
}

// reachableFromInternet reports whether GitHub can deliver webhooks to publicURL.
func (s *Server) reachableFromInternet() bool {
	u, err := url.Parse(s.publicURL())
	if err != nil {
		return false
	}
	h := u.Hostname()
	return u.Scheme == "https" && h != "localhost" && !strings.HasSuffix(h, ".localhost") && !strings.HasSuffix(h, ".local")
}

// ---- commit statuses ------------------------------------------------------------------------

// reportStatus posts a deployment's state on its commit (best effort, asynchronous).
func (s *Server) reportStatus(dep Deployment, state, description string) {
	if dep.Source.Commit == "" || dep.Config.Source.Type != model.SourceRepo {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cred := s.gitCredential(ctx, s.workspaceOfService(ctx, dep.ServiceID), dep.Config.Source.Repo)
		if cred.token == "" {
			return
		}
		// Local installs (http://servera.localhost) would publish links nobody else can open; a Git
		// server on a private network shares the installation's network, so its links open there.
		if !s.reachableFromInternet() && (cred.conn == nil || !privateConn(*cred.conn)) {
			return
		}
		sv, err := s.store.GetService(ctx, dep.ServiceID)
		if err != nil {
			return
		}
		env, _ := s.store.GetEnvironment(ctx, dep.EnvironmentID)
		target := fmt.Sprintf("%s/projects/%s?service=%s", s.publicURL(), sv.ProjectID, sv.ID)
		// A preview's status opens the preview itself (ADR 0041).
		var preview bool
		_ = s.store.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM previews WHERE environment_id=$1)`, dep.EnvironmentID).Scan(&preview)
		if ds, _ := s.store.ListDomains(ctx, sv.ID, dep.EnvironmentID); preview && len(ds) > 0 {
			scheme := "https"
			if s.tlsMode(ds[0].Hostname) == "none" {
				scheme = "http"
			}
			target = scheme + "://" + ds[0].Hostname
		}
		statusContext := fmt.Sprintf("servera/%s (%s)", sv.Slug, env.Name)
		if cred.conn != nil { // GitLab, Gitea or Forgejo (ADR 0044)
			if err := cred.conn.setStatus(ctx, cred.repo, dep.Source.Commit, state, truncate(description, 140), target, statusContext); err != nil {
				s.log.Debug("commit status", "connection", cred.conn.Name, "err", err)
			}
			return
		}
		owner, name, ok := repoOwner(dep.Config.Source.Repo)
		if !ok {
			return
		}
		body := map[string]string{
			"state":       state, // pending | success | failure | error
			"description": truncate(description, 140),
			"context":     statusContext,
			"target_url":  target,
		}
		if err := s.github.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/%s/statuses/%s", owner, name, dep.Source.Commit), "Bearer "+cred.token, body, nil); err != nil {
			s.log.Debug("commit status", "err", err)
		}
	}()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// ---- manifest flow ----------------------------------------------------------------------------

func (s *Server) githubStatus(w http.ResponseWriter, r *http.Request) {
	if s.denyRestricted(w, r) {
		return
	}
	a, err := s.github.app(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]any{"configured": a != nil, "webhooks": s.reachableFromInternet(), "publicUrl": s.publicURL()}
	// Which accounts and workspaces exist is the installation administrator's to see (ADR 0042).
	if !s.isInstanceAdmin(r) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	out["staticToken"] = s.cfg.GitHubToken != ""
	if access, err := s.githubAccessList(r.Context()); err == nil {
		out["workspaces"] = access
	}
	if a != nil {
		out["app"] = map[string]any{"slug": a.Slug, "name": a.Name, "owner": a.Owner, "htmlUrl": a.HTMLURL}
		out["installUrl"] = "https://github.com/apps/" + a.Slug + "/installations/new"
		insts, err := s.github.installations(r.Context(), true)
		if err != nil {
			out["error"] = err.Error()
		}
		if insts == nil {
			insts = []githubInstallation{}
		}
		out["installations"] = insts
	}
	writeJSON(w, http.StatusOK, out)
}

// githubManifest returns the manifest and the GitHub URL the browser must POST it to.
func (s *Server) githubManifest(w http.ResponseWriter, r *http.Request) {
	if !s.isInstanceAdmin(r) {
		s.fail(w, errForbidden)
		return
	}
	var in struct {
		Organization string `json:"organization"`
		// ReturnTo is where the flow started, "welcome" or "settings": the browser comes back there.
		ReturnTo string `json:"returnTo"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	state := s.github.newFlow(in.ReturnTo)

	base := s.publicURL()
	host := strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://")
	name := "Servera " + host
	if len(name) > 28 {
		name = name[:28]
	}
	name += " " + hex.EncodeToString(randomBytes(2)) // app names are global on GitHub
	webhooks := s.reachableFromInternet()
	manifest := map[string]any{
		"name":            name,
		"url":             base,
		"redirect_url":    base + "/api/v1/github/manifest/callback",
		"setup_url":       base + "/api/v1/github/setup",
		"setup_on_update": true,
		"public":          false,
		"default_permissions": map[string]string{
			// Pull requests: write lets previews keep one comment with their links (ADR 0041).
			"contents": "read", "metadata": "read", "statuses": "write", "pull_requests": "write", "checks": "read",
		},
	}
	// GitHub rejects webhook URLs it cannot reach, even inactive ones, so local installs
	// create the app without webhooks and rely on polling.
	if webhooks {
		manifest["hook_attributes"] = map[string]any{"url": base + "/api/github/webhook", "active": true}
		manifest["default_events"] = []string{"push", "pull_request", "check_suite", "status"}
	}
	target := "https://github.com/settings/apps/new?state=" + state
	if in.Organization != "" {
		target = "https://github.com/organizations/" + url.PathEscape(in.Organization) + "/settings/apps/new?state=" + state
	}
	s.audit(r, nil, "github.app.manifest", "settings", nil, map[string]any{"organization": in.Organization, "webhooks": webhooks})
	writeJSON(w, http.StatusOK, map[string]any{"url": target, "manifest": manifest, "webhooks": webhooks})
}

// githubManifestCallback exchanges the one-time code for the app's credentials.
func (s *Server) githubManifestCallback(w http.ResponseWriter, r *http.Request) {
	if !s.isInstanceAdmin(r) {
		s.fail(w, errForbidden)
		return
	}
	code := r.URL.Query().Get("code")
	flow, ok := s.github.takeFlow(r.URL.Query().Get("state"))
	if !ok || code == "" {
		http.Redirect(w, r, githubReturn("", "invalid-state"), http.StatusFound)
		return
	}
	var res struct {
		ID    int64  `json:"id"`
		Slug  string `json:"slug"`
		Name  string `json:"name"`
		Owner struct {
			Login string `json:"login"`
		} `json:"owner"`
		HTMLURL       string `json:"html_url"`
		ClientID      string `json:"client_id"`
		ClientSecret  string `json:"client_secret"`
		WebhookSecret string `json:"webhook_secret"`
		PEM           string `json:"pem"`
	}
	if err := s.github.do(r.Context(), http.MethodPost, "/app-manifests/"+url.PathEscape(code)+"/conversions", "", nil, &res); err != nil {
		s.log.Error("github manifest conversion", "err", err)
		http.Redirect(w, r, githubReturn(flow.returnTo, "error"), http.StatusFound)
		return
	}
	app := githubApp{ID: res.ID, Slug: res.Slug, Name: res.Name, Owner: res.Owner.Login, HTMLURL: res.HTMLURL,
		ClientID: res.ClientID, ClientSecret: res.ClientSecret, WebhookSecret: res.WebhookSecret, PEM: res.PEM}
	if err := s.saveSealed(r.Context(), settingGitHubApp, app); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "github.app.create", "settings", nil, map[string]string{"slug": app.Slug, "owner": app.Owner})
	// Continue straight to installing the app on the owner's account. GitHub hands the state back
	// to the setup URL, so the browser returns to where the flow started.
	next := s.github.newFlow(flow.returnTo)
	http.Redirect(w, r, "https://github.com/apps/"+url.PathEscape(app.Slug)+"/installations/new?state="+next, http.StatusFound)
}

// githubSetup is where GitHub sends the browser after the app was installed or changed. A change
// made later on GitHub (repository access) carries no state and lands on Settings → Git.
func (s *Server) githubSetup(w http.ResponseWriter, r *http.Request) {
	_, _ = s.github.installations(r.Context(), true)
	flow, _ := s.github.takeFlow(r.URL.Query().Get("state"))
	http.Redirect(w, r, githubReturn(flow.returnTo, "installed"), http.StatusFound)
}

// githubFlow is one browser trip through GitHub: when it started and where it comes back to.
type githubFlow struct {
	at       time.Time
	returnTo string
}

// newFlow starts a trip through GitHub and returns its state, which GitHub hands back.
func (c *ghClient) newFlow(returnTo string) string {
	state := hex.EncodeToString(randomBytes(16))
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, f := range c.states {
		if time.Since(f.at) > time.Hour {
			delete(c.states, k)
		}
	}
	c.states[state] = githubFlow{at: time.Now(), returnTo: returnTo}
	return state
}

// takeFlow ends a trip: a state is good once, within the hour.
func (c *ghClient) takeFlow(state string) (githubFlow, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.states[state]
	delete(c.states, state)
	return f, ok && state != "" && time.Since(f.at) <= time.Hour
}

// githubReturn is the page a trip through GitHub comes back to, with its result for the page to
// show: the welcome step it started from, or Settings → Git.
func githubReturn(returnTo, result string) string {
	if returnTo == "welcome" {
		return "/welcome?step=github&github=" + url.QueryEscape(result)
	}
	return "/settings?github=" + url.QueryEscape(result) + "#github"
}

func (s *Server) githubDisconnect(w http.ResponseWriter, r *http.Request) {
	if !s.isInstanceAdmin(r) {
		s.fail(w, errForbidden)
		return
	}
	if _, err := s.store.db.Exec(r.Context(), `DELETE FROM settings WHERE key=$1`, settingGitHubApp); err != nil {
		s.fail(w, err)
		return
	}
	s.github.mu.Lock()
	s.github.installs, s.github.tokens = nil, map[int64]cachedToken{}
	s.github.mu.Unlock()
	s.audit(r, nil, "github.app.disconnect", "settings", nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// githubRepos lists repositories Servera can access, for the repository picker.
func (s *Server) githubRepos(w http.ResponseWriter, r *http.Request) {
	if s.denyRestricted(w, r) {
		return
	}
	ws, err := s.githubWorkspace(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	grant, err := s.store.GitHubAccess(r.Context(), ws)
	if err != nil {
		s.fail(w, err)
		return
	}
	// GitHub's repositories, then those of the GitLab, Gitea and Forgejo connections the workspace
	// was given (ADR 0044): one list for the pickers, newest activity first.
	out, ghErr := s.githubRepoList(r.Context(), grant)
	conns, err := s.store.ListGitConnections(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	given := 0
	for _, c := range conns {
		if !grant.connection(c) {
			continue
		}
		given++
		repos, err := c.repos(r.Context())
		if err != nil {
			s.log.Warn("git connection: list repositories", "connection", c.Name, "err", err)
		}
		out = append(out, repos...)
	}
	if ghErr != nil && given == 0 {
		writeError(w, http.StatusBadGateway, ghErr.Error())
		return
	}
	if out == nil {
		out = []gitRepo{}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PushedAt.After(out[j].PushedAt) })
	writeJSON(w, http.StatusOK, out)
}

// githubRepoList lists the repositories of the GitHub App's installations a workspace was given.
func (s *Server) githubRepoList(ctx context.Context, grant githubGrant) ([]gitRepo, error) {
	insts, err := s.github.installations(ctx, false)
	if err != nil {
		return nil, err
	}
	out := []gitRepo{}
	for _, in := range insts {
		if !grant.account(in.Account) {
			continue // not given to this workspace
		}
		tok, err := s.github.installationToken(ctx, in.ID)
		if err != nil {
			continue
		}
		for page := 1; page <= 10; page++ {
			var res struct {
				Repositories []struct {
					FullName      string    `json:"full_name"`
					Private       bool      `json:"private"`
					DefaultBranch string    `json:"default_branch"`
					HTMLURL       string    `json:"html_url"`
					PushedAt      time.Time `json:"pushed_at"`
				} `json:"repositories"`
			}
			if err := s.github.do(ctx, http.MethodGet, fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), "Bearer "+tok, nil, &res); err != nil {
				break
			}
			for _, rp := range res.Repositories {
				out = append(out, gitRepo{FullName: rp.FullName, Private: rp.Private, DefaultBranch: rp.DefaultBranch, HTMLURL: rp.HTMLURL,
					CloneURL: "https://github.com/" + rp.FullName + ".git", PushedAt: rp.PushedAt, Provider: "github", Connection: in.Account})
			}
			if len(res.Repositories) < 100 {
				break
			}
		}
	}
	return out, nil
}

// ---- webhooks ---------------------------------------------------------------------------------

// githubWebhook handles push events: services whose repository and branch match get a
// deployment of the pushed commit. Signatures are verified with the app's webhook secret.
// githubRepoRe is an owner/name on GitHub: what a path to its API may hold.
var githubRepoRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)

// githubBranches lists a repository's branches for the Branch setting: through the app's
// installation on its owner, the static token, or, for a public repository, no token at all.
func (s *Server) githubBranches(w http.ResponseWriter, r *http.Request) {
	if s.denyRestricted(w, r) {
		return
	}
	ws, err := s.githubWorkspace(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	def, private, branches, err := s.repoBranches(r.Context(), ws, strings.TrimSpace(r.URL.Query().Get("repo")))
	if errors.Is(err, errRepoUnreadable) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"defaultBranch": def, "private": private, "branches": branches})
}

var errRepoUnreadable = errors.New("Servera cannot read this repository: it does not exist, or it is private and no connection given to this workspace reaches it")

// repoBranches answers a repository's default branch, whether it is private and its branches: a
// GitHub repository (owner/name or its URL) through the App, the token or anonymously; any other
// through the workspace's connection on its host (ADR 0044).
func (s *Server) repoBranches(ctx context.Context, ws uuid.UUID, repo string) (string, bool, []string, error) {
	gh := strings.TrimSuffix(strings.TrimPrefix(repo, "https://github.com/"), ".git")
	if !strings.Contains(repo, "://") || strings.HasPrefix(repo, "https://github.com/") {
		if !githubRepoRe.MatchString(gh) || strings.Contains(gh, "..") {
			return "", false, nil, validationError{errors.New("repo must be owner/name on GitHub, or a repository's https URL")}
		}
		auth := ""
		if tok := s.tokenForRepo(ctx, ws, gh); tok != "" {
			auth = "Bearer " + tok
		}
		var meta struct {
			DefaultBranch string `json:"default_branch"`
			Private       bool   `json:"private"`
		}
		if err := s.github.do(ctx, http.MethodGet, "/repos/"+gh, auth, nil, &meta); err != nil {
			return "", false, nil, errRepoUnreadable
		}
		branches := []string{}
		for page := 1; page <= 5; page++ {
			var res []struct {
				Name string `json:"name"`
			}
			if err := s.github.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/branches?per_page=100&page=%d", gh, page), auth, nil, &res); err != nil {
				break
			}
			for _, b := range res {
				branches = append(branches, b.Name)
			}
			if len(res) < 100 {
				break
			}
		}
		return meta.DefaultBranch, meta.Private, branches, nil
	}
	cred := s.gitCredential(ctx, ws, repo)
	if cred.conn == nil {
		return "", false, nil, errRepoUnreadable
	}
	def, private, branches, err := cred.conn.branches(ctx, cred.repo)
	if err != nil {
		return "", false, nil, errRepoUnreadable
	}
	if branches == nil {
		branches = []string{}
	}
	return def, private, branches, nil
}

func (s *Server) githubWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	a, err := s.github.app(r.Context())
	if err != nil || a == nil || a.WebhookSecret == "" {
		// Without a secret every payload would verify: never accept unsigned events.
		http.Error(w, "github app not configured", http.StatusNotFound)
		return
	}
	mac := hmac.New(sha256.New, []byte(a.WebhookSecret))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	switch r.Header.Get("X-GitHub-Event") {
	case "ping":
		w.WriteHeader(http.StatusNoContent)
		return
	case "installation", "installation_repositories":
		_, _ = s.github.installations(r.Context(), true)
		w.WriteHeader(http.StatusNoContent)
		return
	case "pull_request":
		// Opened, closed, reopened or moved: previews follow at once (ADR 0041).
		s.kickPreviews()
		w.WriteHeader(http.StatusNoContent)
		return
	case "check_suite", "check_run", "status":
		// A check finished: a deployment waiting for CI may go now.
		s.kickCI()
		w.WriteHeader(http.StatusNoContent)
		return
	case "push":
	default:
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var ev struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		Deleted    bool   `json:"deleted"`
		Repository struct {
			FullName      string `json:"full_name"`
			DefaultBranch string `json:"default_branch"`
		} `json:"repository"`
		HeadCommit *struct {
			Message string `json:"message"`
			Author  struct {
				Username string `json:"username"`
			} `json:"author"`
		} `json:"head_commit"`
		Commits []struct {
			Added    []string `json:"added"`
			Removed  []string `json:"removed"`
			Modified []string `json:"modified"`
		} `json:"commits"`
	}
	if err := json.Unmarshal(body, &ev); err != nil || ev.Deleted || !strings.HasPrefix(ev.Ref, "refs/heads/") || !commitSHARe.MatchString(ev.After) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	branch := strings.TrimPrefix(ev.Ref, "refs/heads/")
	var changed []string
	for _, c := range ev.Commits {
		changed = append(append(append(changed, c.Added...), c.Removed...), c.Modified...)
	}
	login := ""
	if ev.HeadCommit != nil && githubLoginRe.MatchString(ev.HeadCommit.Author.Username) {
		login = ev.HeadCommit.Author.Username
	}
	n, err := s.deployOnPush(r.Context(), ev.Repository.FullName, branch, ev.Repository.DefaultBranch, ev.After, login, changed)
	if err != nil {
		s.log.Error("webhook deploy", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"deployments": n})
}

// githubLoginRe is what GitHub allows in a login: the avatar's URL is made from it.
var githubLoginRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// githubNoreplyRe is GitHub's private commit address: [id+]login@users.noreply.github.com.
var githubNoreplyRe = regexp.MustCompile(`^(?:\d+\+)?([A-Za-z0-9-]{1,39})@users\.noreply\.github\.com$`)

// githubLogin is the GitHub login a commit address names, when it is GitHub's private address.
func githubLogin(email string) string {
	if m := githubNoreplyRe.FindStringSubmatch(email); m != nil && githubLoginRe.MatchString(m[1]) {
		return m[1]
	}
	return ""
}

// commitAuthorLogin asks GitHub whose account a commit's author is (GitHub matches the commit's
// address to an account, verified or not): "" when it cannot say, quickly, so a deploy never waits
// on it.
func (s *Server) commitAuthorLogin(ctx context.Context, workspace uuid.UUID, repo, commit string) string {
	owner, name, ok := repoOwner(repo)
	if !ok || !commitSHARe.MatchString(commit) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	auth := ""
	if tok := s.tokenForRepo(ctx, workspace, repo); tok != "" {
		auth = "Bearer " + tok
	}
	var res struct {
		Author *struct {
			Login string `json:"login"`
		} `json:"author"`
	}
	if err := s.github.do(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/commits/"+commit, auth, nil, &res); err != nil {
		s.log.Debug("commit author", "repo", repo, "err", err)
		return ""
	}
	if res.Author == nil || !githubLoginRe.MatchString(res.Author.Login) {
		return ""
	}
	return res.Author.Login
}

// fillCommitAuthors names the GitHub account of the running deployments' commits that were made
// before Servera asked GitHub (deploys by hand), so their avatars show; a few at start-up only.
func (s *Server) fillCommitAuthors(ctx context.Context) {
	rows, err := s.store.db.Query(ctx, `SELECT id, service_id, source->>'repo', source->>'commit' FROM deployments
		WHERE status IN ('active','crashed') AND source->>'repo' <> '' AND source->>'commit' <> ''
		AND coalesce(source->>'authorLogin','') = '' ORDER BY created_at DESC LIMIT 30`)
	if err != nil {
		return
	}
	type pending struct {
		id, service  uuid.UUID
		repo, commit string
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if rows.Scan(&p.id, &p.service, &p.repo, &p.commit) == nil {
			todo = append(todo, p)
		}
	}
	rows.Close()
	for _, p := range todo {
		if login := s.commitAuthorLogin(ctx, s.workspaceOfService(ctx, p.service), p.repo, p.commit); login != "" {
			_, _ = s.store.db.Exec(ctx, `UPDATE deployments SET source = source || jsonb_build_object('authorLogin', $2::text) WHERE id=$1`, p.id, login)
		}
	}
}

// commitSHARe matches a full Git object id (SHA-1 or SHA-256).
var commitSHARe = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// deployOnPush queues deployments for auto-deploy services tracking repo@branch.
func (s *Server) deployOnPush(ctx context.Context, fullName, branch, defaultBranch, commit, authorLogin string, changed []string) (int, error) {
	return s.deployOnPushWhere(ctx, func(repo string) bool {
		owner, name, ok := repoOwner(repo)
		return ok && strings.EqualFold(owner+"/"+name, fullName)
	}, branch, defaultBranch, commit, authorLogin, changed)
}

// deployOnPushWhere deploys a pushed commit to the services following its branch of a repository
// that match says is the pushed one: GitHub's by owner/name, a connection's by its path (ADR 0044).
func (s *Server) deployOnPushWhere(ctx context.Context, match func(repo string) bool, branch, defaultBranch, commit, authorLogin string, changed []string) (int, error) {
	rows, err := s.store.db.Query(ctx, `SELECT si.service_id, si.environment_id, si.config FROM service_instances si
		JOIN services s ON s.id=si.service_id AND s.deleted_at IS NULL
		JOIN environments e ON e.id=si.environment_id AND e.deleted_at IS NULL
		WHERE si.config->'source'->>'type'='repo' AND (si.config->'source'->>'autoDeploy')::boolean`)
	if err != nil {
		return 0, err
	}
	insts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (watchedInstance, error) {
		var w watchedInstance
		var raw []byte
		if err := r.Scan(&w.ServiceID, &w.EnvironmentID, &raw); err != nil {
			return w, err
		}
		return w, json.Unmarshal(raw, &w.Config)
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, in := range insts {
		if !match(in.Config.Source.Repo) {
			continue
		}
		want := in.Config.Source.Branch
		if want == "" {
			want = defaultBranch
		}
		if want != branch || !watchPathsMatch(in.Config.Source.WatchPaths, in.Config.Source.RootDir, changed) {
			continue
		}
		if done, _ := s.commitAlreadyAttempted(ctx, in.ServiceID, in.EnvironmentID, commit); done {
			continue
		}
		d := Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, Trigger: "push", Config: in.Config,
			Source: DeploymentSource{Repo: in.Config.Source.Repo, Branch: branch, Commit: commit, AuthorLogin: authorLogin}}
		if err := s.createPushDeployment(ctx, &d); errors.Is(err, errStalePush) {
			continue
		} else if err != nil {
			return n, err
		}
		s.store.Audit(ctx, nil, nil, "system", "deployment.push", "deployment", &d.ID, map[string]string{"commit": commit, "via": "webhook"})
		n++
	}
	if n > 0 {
		s.deployer.kick()
	}
	return n, nil
}

// watchPathsMatch: without watch paths every change deploys; with them, at least one changed
// file must match a pattern (Railway-style globs, "/" = repository root, "**" any depth).
func watchPathsMatch(patterns []string, rootDir string, changed []string) bool {
	if len(patterns) == 0 || len(changed) == 0 {
		return true
	}
	for _, f := range changed {
		for _, p := range patterns {
			if globMatch(strings.TrimPrefix(p, "/"), f) {
				return true
			}
		}
	}
	return false
}

func globMatch(pattern, name string) bool {
	if pattern == "" {
		return false
	}
	if strings.HasSuffix(pattern, "/**") {
		return strings.HasPrefix(name, strings.TrimSuffix(pattern, "**"))
	}
	if strings.Contains(pattern, "**") {
		pre, post, _ := strings.Cut(pattern, "**")
		return strings.HasPrefix(name, pre) && strings.HasSuffix(name, strings.TrimPrefix(post, "/"))
	}
	ok, _ := path.Match(pattern, name)
	return ok
}
