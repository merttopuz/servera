package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fakeGit is a GitLab or Gitea API that answers what the connection asks and records it.
type fakeGit struct {
	t       *testing.T
	kind    string
	mu      sync.Mutex
	calls   []string         // "METHOD path?query"
	bodies  []map[string]any // request bodies, in order
	auth    []string         // the auth header seen
	forgejo bool             // answers Forgejo's own version endpoint
}

func (f *fakeGit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
	if f.kind == gitKindGitLab {
		f.auth = append(f.auth, r.Header.Get("PRIVATE-TOKEN"))
	} else {
		f.auth = append(f.auth, r.Header.Get("Authorization"))
	}
	var body map[string]any
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()
	p := r.URL.EscapedPath()
	j := func(v string) { w.Header().Set("Content-Type", "application/json"); _, _ = io.WriteString(w, v) }
	switch {
	case strings.HasPrefix(p, "/nothing-here/"):
		http.NotFound(w, r) // an address with no API under it
	case p == "/api/forgejo/v1/version":
		if !f.forgejo {
			http.NotFound(w, r) // what Gitea answers
			return
		}
		j(`{"version":"11.0.1+gitea-1.22.0"}`)
	// GitLab
	case p == "/api/v4/user":
		if r.Header.Get("PRIVATE-TOKEN") != "glpat" {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		j(`{"username":"tayfun"}`)
	case p == "/api/v4/projects" && r.URL.Query().Get("page") == "1":
		j(`[{"path_with_namespace":"acme/sub/app","visibility":"private","default_branch":"main","web_url":"x","last_activity_at":"2026-12-10T10:00:00Z"},
		    {"path_with_namespace":"acme/site","visibility":"public","default_branch":"trunk","web_url":"y","last_activity_at":"2026-12-11T10:00:00Z"}]`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp":
		j(`{"default_branch":"main","visibility":"private"}`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/repository/branches":
		j(`[{"name":"main"},{"name":"dev"}]`)
	case strings.HasPrefix(p, "/api/v4/projects/acme%2Fsub%2Fapp/statuses/"):
		j(`{}`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/hooks" && r.Method == http.MethodPost:
		j(`{"id":41}`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/hooks/41" && r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/repository/compare":
		j(`{"diffs":[{"old_path":"a.go","new_path":"a.go"},{"old_path":"old.txt","new_path":"new.txt"}]}`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/merge_requests" && r.URL.Query().Get("state") == "opened":
		j(`[{"iid":3,"title":"Faster","web_url":"https://gl/mr/3","source_branch":"fast","target_branch":"main","sha":"aaa","source_project_id":10,"target_project_id":10,"author":{"username":"tayfun"}},
		    {"iid":4,"title":"From a fork","web_url":"https://gl/mr/4","source_branch":"x","target_branch":"main","sha":"bbb","source_project_id":99,"target_project_id":10,"author":{"username":"someone"}}]`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/merge_requests/3/notes" && r.Method == http.MethodPost:
		j(`{"id":91}`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/merge_requests/3/notes/91" && r.Method == http.MethodPut:
		j(`{"id":91}`)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/merge_requests/5/notes":
		http.Error(w, `{"message":"403 Forbidden"}`, http.StatusForbidden)
	case p == "/api/v4/projects/acme%2Fsub%2Fapp/repository/commits/abc/statuses":
		j(`[{"name":"test","status":"success"},{"name":"lint","status":"failed","allow_failure":true},{"name":"deploy-docs","status":"manual"},
		    {"name":"servera/web (production)","status":"running"},{"name":"build","status":"running"}]`)
	// Gitea / Forgejo
	case p == "/api/v1/repos/ayse/app/pulls" && r.URL.Query().Get("state") == "open":
		j(`[{"number":4,"title":"Dark mode","html_url":"https://g/pr/4","user":{"login":"ayse"},"head":{"ref":"dark","sha":"ccc","repo":{"full_name":"ayse/app"}},"base":{"ref":"main","repo":{"full_name":"ayse/app","default_branch":"main"}}},
		    {"number":5,"title":"Gone fork","html_url":"https://g/pr/5","user":{"login":"x"},"head":{"ref":"y","sha":"ddd","repo":null},"base":{"ref":"main","repo":{"full_name":"ayse/app","default_branch":"main"}}}]`)
	case p == "/api/v1/repos/ayse/app/issues/4/comments" && r.Method == http.MethodPost:
		j(`{"id":55}`)
	case p == "/api/v1/repos/ayse/app/issues/comments/55" && r.Method == http.MethodPatch:
		j(`{"id":55}`)
	case p == "/api/v1/repos/ayse/app/commits/abc/status":
		j(`{"state":"pending","statuses":[{"context":"ci/build","status":"success"},{"context":"ci/lint","status":"warning"},{"context":"servera/web (production)","status":"pending"},{"context":"ci/test","status":"pending"}]}`)
	case p == "/api/v1/user":
		if r.Header.Get("Authorization") != "token gtok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		j(`{"login":"ayse"}`)
	case p == "/api/v1/user/repos":
		j(`[{"full_name":"ayse/app","private":true,"default_branch":"main","html_url":"z","updated_at":"2026-12-09T10:00:00Z"}]`)
	case p == "/api/v1/repos/ayse/app":
		j(`{"default_branch":"main","private":true}`)
	case p == "/api/v1/repos/ayse/app/branches":
		j(`[{"name":"main"}]`)
	case strings.HasPrefix(p, "/api/v1/repos/ayse/app/statuses/"):
		j(`{}`)
	case p == "/api/v1/repos/ayse/app/hooks" && r.Method == http.MethodPost:
		j(`{"id":7}`)
	case p == "/api/v1/repos/ayse/app/hooks/7":
		w.WriteHeader(http.StatusNotFound) // gone already: not an error
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		http.NotFound(w, r)
	}
}

func newFakeGit(t *testing.T, kind, token string) (*fakeGit, GitConnection) {
	f := &fakeGit{t: t, kind: kind}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	// httptest listens on 127.0.0.1: a private network, so plain HTTP is allowed (ADR 0044).
	base, err := normalizeGitBase(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return f, GitConnection{ID: uuid.New(), Kind: kind, BaseURL: base, token: token, Insecure: true}
}

func TestGitLabConnection(t *testing.T) {
	ctx := context.Background()
	f, c := newFakeGit(t, gitKindGitLab, "glpat")
	if who, err := c.whoami(ctx); err != nil || who != "tayfun" {
		t.Fatalf("whoami = %q, %v", who, err)
	}
	c.Account = "tayfun"
	if c.cloneUser() != "oauth2" {
		t.Errorf("GitLab's clone user is %q", c.cloneUser())
	}
	repos, err := c.repos(ctx)
	if err != nil || len(repos) != 2 {
		t.Fatalf("repos = %v, %v", repos, err)
	}
	if r := repos[0]; r.FullName != "acme/sub/app" || !r.Private || r.CloneURL != c.BaseURL+"/acme/sub/app.git" || r.Provider != "gitlab" {
		t.Errorf("first repo: %+v", r)
	}
	if repos[1].Private {
		t.Error("a public project read as private")
	}
	def, private, branches, err := c.branches(ctx, "acme/sub/app")
	if err != nil || def != "main" || !private || strings.Join(branches, ",") != "dev,main" {
		t.Errorf("branches = %q %v %v %v", def, private, branches, err)
	}
	for state, want := range map[string]string{"pending": "running", "success": "success", "failure": "failed", "error": "failed"} {
		if err := c.setStatus(ctx, "acme/sub/app", "abc", state, "d", "https://servera/x", "servera/web (production)"); err != nil {
			t.Fatal(err)
		}
		if got := f.bodies[len(f.bodies)-1]["state"]; got != want {
			t.Errorf("status %s sent as %v, want %s", state, got, want)
		}
	}
	id, err := c.createHook(ctx, "acme/sub/app", "https://servera.example.com/api/v1/git/x/push", "s3cret")
	if err != nil || id != "41" {
		t.Fatalf("createHook = %q, %v", id, err)
	}
	if b := f.bodies[len(f.bodies)-1]; b["token"] != "s3cret" || b["push_events"] != true || b["enable_ssl_verification"] != true {
		t.Errorf("hook body: %v", b)
	}
	if err := c.deleteHook(ctx, "acme/sub/app", "41"); err != nil {
		t.Error(err)
	}
	files, ok := c.compare(ctx, "acme/sub/app", "a", "b")
	if !ok || strings.Join(files, ",") != "a.go,new.txt,old.txt" {
		t.Errorf("compare = %v %v", files, ok)
	}
	for _, a := range f.auth {
		if a != "glpat" {
			t.Errorf("a request carried %q, not the token", a)
		}
	}
	bad := c
	bad.token = "wrong"
	if _, err := bad.whoami(ctx); err == nil || !strings.Contains(err.Error(), "refused the token") {
		t.Errorf("a wrong token: %v", err)
	}
}

func TestGiteaConnection(t *testing.T) {
	ctx := context.Background()
	f, c := newFakeGit(t, gitKindGitea, "gtok")
	who, err := c.whoami(ctx)
	if err != nil || who != "ayse" {
		t.Fatalf("whoami = %q, %v", who, err)
	}
	c.Account = who
	if c.cloneUser() != "ayse" {
		t.Errorf("Gitea's clone user is %q, want the token's owner", c.cloneUser())
	}
	repos, err := c.repos(ctx)
	if err != nil || len(repos) != 1 || repos[0].CloneURL != c.BaseURL+"/ayse/app.git" || repos[0].Provider != "gitea" {
		t.Fatalf("repos = %+v, %v", repos, err)
	}
	if def, private, branches, err := c.branches(ctx, "ayse/app"); err != nil || def != "main" || !private || len(branches) != 1 {
		t.Errorf("branches = %q %v %v %v", def, private, branches, err)
	}
	if err := c.setStatus(ctx, "ayse/app", "abc", "failure", "d", "u", "ctx"); err != nil || f.bodies[len(f.bodies)-1]["state"] != "failure" {
		t.Errorf("status: %v %v", err, f.bodies[len(f.bodies)-1])
	}
	id, err := c.createHook(ctx, "ayse/app", "http://192.168.1.2/api/v1/git/x/push", "s3cret")
	if err != nil || id != "7" {
		t.Fatalf("createHook = %q, %v", id, err)
	}
	cfg, _ := f.bodies[len(f.bodies)-1]["config"].(map[string]any)
	if cfg["secret"] != "s3cret" || cfg["content_type"] != "json" {
		t.Errorf("hook config: %v", cfg)
	}
	if err := c.deleteHook(ctx, "ayse/app", "7"); err != nil {
		t.Errorf("a hook gone already is not an error: %v", err)
	}
	if _, ok := c.compare(ctx, "ayse/app", "a", "b"); ok {
		t.Error("Gitea's compare should leave the files to the push event")
	}
}

func TestNormalizeGitBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://gitlab.com/":          "https://gitlab.com",
		"gitlab.com":                   "https://gitlab.com",
		"https://example.com/gitlab":   "https://example.com/gitlab",
		"http://192.168.1.5:3000":      "http://192.168.1.5:3000",
		"http://gitea.lan":             "http://gitea.lan",
		"http://git.example.com":       "",
		"https://user:pass@gitlab.com": "",
		"ftp://gitea.lan":              "",
		"https://gitlab.com/?x=1":      "",
	} {
		got, err := normalizeGitBase(in)
		if (want == "") != (err != nil) || got != want {
			t.Errorf("normalizeGitBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestGitRepoPath(t *testing.T) {
	c := GitConnection{BaseURL: "https://example.com/gitlab"}
	for in, want := range map[string]string{
		"https://example.com/gitlab/acme/sub/app.git": "acme/sub/app",
		"https://example.com/gitlab/acme/app":         "acme/app",
		"https://example.com/acme/app.git":            "",
		"http://example.com/gitlab/acme/app.git":      "", // another scheme is another server
		"https://other.com/gitlab/acme/app.git":       "",
		"https://example.com/gitlab/acme":             "",
		"https://example.com/gitlab/acme/app/-/tree":  "",
		"https://example.com/gitlab/acme/../x/y":      "",
	} {
		got, ok := c.repoPath(in)
		if got != want || ok != (want != "") {
			t.Errorf("repoPath(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestGitHookAuthentic(t *testing.T) {
	body := []byte(`{"ref":"refs/heads/main"}`)
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	for name, c := range map[string]struct {
		kind   string
		h      http.Header
		secret string
		want   bool
	}{
		"gitlab token":          {gitKindGitLab, h("X-Gitlab-Token", "s3cret"), "s3cret", true},
		"gitlab wrong token":    {gitKindGitLab, h("X-Gitlab-Token", "nope"), "s3cret", false},
		"gitlab no token":       {gitKindGitLab, h(), "s3cret", false},
		"gitea signature":       {gitKindGitea, h("X-Gitea-Signature", sig), "s3cret", true},
		"forgejo signature":     {gitKindGitea, h("X-Forgejo-Signature", "sha256="+sig), "s3cret", true},
		"gitea wrong signature": {gitKindGitea, h("X-Gitea-Signature", strings.Repeat("0", 64)), "s3cret", false},
		"gitea other secret":    {gitKindGitea, h("X-Gitea-Signature", sig), "other", false},
		"no secret":             {gitKindGitLab, h("X-Gitlab-Token", ""), "", false},
	} {
		if got := gitHookAuthentic(c.kind, c.h, body, c.secret); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestParseGitPush(t *testing.T) {
	gl := http.Header{"X-Gitlab-Event": {"Push Hook"}}
	ev, ok := parseGitPush(gitKindGitLab, gl, []byte(`{"ref":"refs/heads/main","after":"abc","user_username":"t","total_commits_count":1,
		"commits":[{"added":["a"],"modified":["b"],"removed":["c"]}],"project":{"path_with_namespace":"acme/sub/app","default_branch":"main"}}`))
	if !ok || ev.repo != "acme/sub/app" || ev.branch != "main" || ev.commit != "abc" || strings.Join(ev.changed, ",") != "a,b,c" {
		t.Errorf("gitlab push: %+v %v", ev, ok)
	}
	ev, _ = parseGitPush(gitKindGitLab, gl, []byte(`{"ref":"refs/heads/main","after":"abc","total_commits_count":25,
		"commits":[{"added":["a"]}],"project":{"path_with_namespace":"acme/app"}}`))
	if ev.changed != nil {
		t.Errorf("more commits than listed must leave the changes unknown: %v", ev.changed)
	}
	ev, _ = parseGitPush(gitKindGitLab, gl, []byte(`{"ref":"refs/heads/gone","after":"0000000000000000000000000000000000000000","project":{"path_with_namespace":"acme/app"}}`))
	if !ev.deleted {
		t.Error("a deleted branch was not seen as deleted")
	}
	if _, ok := parseGitPush(gitKindGitLab, http.Header{"X-Gitlab-Event": {"Tag Push Hook"}}, []byte(`{}`)); ok {
		t.Error("a tag push read as a branch push")
	}
	if _, ok := parseGitPush(gitKindGitLab, gl, []byte(`{"ref":"refs/tags/v1","after":"abc","project":{"path_with_namespace":"acme/app"}}`)); ok {
		t.Error("a tag ref read as a branch")
	}
	fg := http.Header{"X-Forgejo-Event": {"push"}}
	ev, ok = parseGitPush(gitKindGitea, fg, []byte(`{"ref":"refs/heads/dev","after":"def","pusher":{"username":"ayse"},
		"commits":[{"modified":["x"]}],"repository":{"full_name":"ayse/app","default_branch":"main"}}`))
	if !ok || ev.repo != "ayse/app" || ev.branch != "dev" || ev.defaultBranch != "main" {
		t.Errorf("forgejo push: %+v %v", ev, ok)
	}
	if _, ok := parseGitPush(gitKindGitea, http.Header{"X-Gitea-Event": {"issues"}}, []byte(`{}`)); ok {
		t.Error("an issues event read as a push")
	}
}

func TestGitGrantsAndAccounts(t *testing.T) {
	c := GitConnection{ID: uuid.MustParse("01a2617f-d163-72e1-b2d5-2cb592687f58"), Kind: gitKindGitLab}
	if !(githubGrant{"gitlab:01a2617f-d163-72e1-b2d5-2cb592687f58": true}).connection(c) || !(githubGrant{"*": true}).connection(c) {
		t.Error("a given connection is not seen as given")
	}
	if (githubGrant{"tayfun": true, "gitea:01a2617f-d163-72e1-b2d5-2cb592687f58": true}).connection(c) {
		t.Error("another kind's grant of the same id gave the connection")
	}
	if got, ok := normalizeGitHubAccounts([]string{"Tayfun", "@token", "GITLAB:01a2617f-d163-72e1-b2d5-2cb592687f58", "*"}); !ok || len(got) != 4 {
		t.Errorf("accounts: %v %v", got, ok)
	}
	for _, bad := range []string{"gitlab:nope", "bitbucket:01a2617f-d163-72e1-b2d5-2cb592687f58", "a b", "gitea:"} {
		if _, ok := normalizeGitHubAccounts([]string{bad}); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Forgejo is told apart from Gitea by its own version endpoint; GitLab is never asked.
func TestGitFlavor(t *testing.T) {
	ctx := context.Background()
	f, c := newFakeGit(t, gitKindGitea, "gtok")
	if got := c.flavorOf(ctx); got != "" {
		t.Errorf("Gitea's flavor = %q, want none", got)
	}
	f.forgejo = true
	if got := c.flavorOf(ctx); got != "forgejo" {
		t.Errorf("Forgejo's flavor = %q", got)
	}
	g, gl := newFakeGit(t, gitKindGitLab, "glpat")
	g.forgejo = true
	if got := gl.flavorOf(ctx); got != "" {
		t.Errorf("GitLab's flavor = %q", got)
	}
	for _, call := range g.calls {
		if strings.Contains(call, "forgejo") {
			t.Errorf("GitLab was asked %s", call)
		}
	}
}

// A server that cannot be reached is described in words someone adding it can act on.
func TestGitUnreachable(t *testing.T) {
	ctx := context.Background()
	refused := GitConnection{Kind: gitKindGitea, BaseURL: "http://127.0.0.1:1", token: "x"}
	if _, err := refused.whoami(ctx); err == nil || !strings.Contains(err.Error(), "refused the connection") {
		t.Errorf("refused: %v", err)
	}
	_, c := newFakeGit(t, gitKindGitLab, "glpat")
	c.BaseURL += "/nothing-here"
	if _, err := c.whoami(ctx); err == nil || !strings.Contains(err.Error(), "has no GitLab API") {
		t.Errorf("no API: %v", err)
	}
}

func TestHookFailure(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&gitAPIError{status: 403, body: `{"message":"token does not have at least one of required scope(s)"}`}, "the token may not add webhooks to acme/app"},
		{&gitAPIError{status: 404}, "acme/app was not found, or the token may not manage its webhooks"},
		{&gitAPIError{status: 422, body: `{"error":"Invalid url given"}`}, "Outbound requests"},
	} {
		if got := hookFailure("acme/app", c.err); !strings.Contains(got, c.want) {
			t.Errorf("hookFailure(%v) = %q", c.err, got)
		}
	}
	if got := hookFailure("acme/app", errors.New(strings.Repeat("x", 400))); len(got) > 170 {
		t.Errorf("a long error is not shortened: %d", len(got))
	}
}

// A GitLab connection's merge requests, preview note and CI results (ADR 0045).
func TestGitLabChangesAndCI(t *testing.T) {
	ctx := context.Background()
	f, c := newFakeGit(t, gitKindGitLab, "glpat")
	crs, err := c.openChanges(ctx, "acme/sub/app")
	if err != nil || len(crs) != 2 {
		t.Fatalf("openChanges = %+v, %v", crs, err)
	}
	if mr := crs[0]; mr.Number != 3 || mr.HeadRef != "fast" || mr.BaseRef != "main" || mr.DefaultBranch != "main" || mr.HeadSHA != "aaa" || mr.Author != "tayfun" || mr.Fork {
		t.Errorf("merge request 3 = %+v", mr)
	}
	if !crs[1].Fork {
		t.Error("a merge request from another project is a fork")
	}
	if id, err := c.writeComment(ctx, "acme/sub/app", 3, 0, "hello"); err != nil || id != 91 || f.bodies[len(f.bodies)-1]["body"] != "hello" {
		t.Errorf("new note = %d, %v", id, err)
	}
	if id, err := c.writeComment(ctx, "acme/sub/app", 3, 91, "again"); err != nil || id != 91 {
		t.Errorf("edited note = %d, %v", id, err)
	}
	h := &connHost{s: &Server{log: slog.New(slog.DiscardHandler)}, c: c, repo: "acme/sub/app"}
	if id := h.writeComment(ctx, 5, 0, "x"); id != -1 {
		t.Errorf("a refused note answers %d, want -1 (asked no more)", id)
	}
	checks, err := c.commitChecks(ctx, "acme/sub/app", "abc")
	if err != nil || len(checks) != 4 {
		t.Fatalf("commitChecks = %+v, %v (Servera's own status must be left out)", checks, err)
	}
	if v, why := judgeCI(checks, time.Minute); v != ciWait || why != "Waiting for build" {
		t.Errorf("a running job holds the deployment: %v %q", v, why)
	}
	checks[3].Status, checks[3].Conclusion = "completed", "success"
	if v, _ := judgeCI(checks, time.Minute); v != ciPass {
		t.Error("a job allowed to fail and a manual job do not fail or hold CI")
	}
	if gitlabCheck("x", "failed", false).Conclusion != "failure" || gitlabCheck("x", "canceled", false).Conclusion != "cancelled" {
		t.Error("a failed or canceled job fails CI")
	}
	if !strings.Contains(h.ciHint(), c.Name) || h.changeName() != "merge request" {
		t.Error("GitLab's words")
	}
}

// A Gitea or Forgejo connection's pull requests, preview comment and CI results (ADR 0045).
func TestGiteaChangesAndCI(t *testing.T) {
	ctx := context.Background()
	_, c := newFakeGit(t, gitKindGitea, "gtok")
	crs, err := c.openChanges(ctx, "ayse/app")
	if err != nil || len(crs) != 2 || crs[0].Number != 4 || crs[0].HeadRef != "dark" || crs[0].Fork || crs[0].DefaultBranch != "main" {
		t.Fatalf("openChanges = %+v, %v", crs, err)
	}
	if !crs[1].Fork {
		t.Error("a pull request whose head repository is gone is a fork")
	}
	if id, err := c.writeComment(ctx, "ayse/app", 4, 0, "hi"); err != nil || id != 55 {
		t.Errorf("new comment = %d, %v", id, err)
	}
	if id, err := c.writeComment(ctx, "ayse/app", 4, 55, "hi again"); err != nil || id != 55 {
		t.Errorf("edited comment = %d, %v", id, err)
	}
	checks, err := c.commitChecks(ctx, "ayse/app", "abc")
	if err != nil || len(checks) != 3 {
		t.Fatalf("commitChecks = %+v, %v", checks, err)
	}
	if v, why := judgeCI(checks, time.Minute); v != ciWait || why != "Waiting for ci/test" {
		t.Errorf("judge = %v %q", v, why)
	}
	if giteaCheck("x", "error").Conclusion != "failure" || giteaCheck("x", "warning").Conclusion != "neutral" {
		t.Error("an error fails CI, a warning passes")
	}
	if (&connHost{c: c}).changeName() != "pull request" {
		t.Error("Gitea's word")
	}
}

// Webhook deliveries: a push, a change request or CI, and the repository they are about.
func TestGitEventOf(t *testing.T) {
	gl := func(event string) http.Header { return http.Header{"X-Gitlab-Event": {event}} }
	gt := func(event string) http.Header { return http.Header{"X-Gitea-Event": {event}} }
	glBody := []byte(`{"project":{"path_with_namespace":"acme/app"}}`)
	gtBody := []byte(`{"repository":{"full_name":"ayse/app"}}`)
	for _, c := range []struct {
		kind       string
		h          http.Header
		body       []byte
		what, repo string
	}{
		{gitKindGitLab, gl("Push Hook"), glBody, "push", "acme/app"},
		{gitKindGitLab, gl("Merge Request Hook"), glBody, "change", "acme/app"},
		{gitKindGitLab, gl("Pipeline Hook"), glBody, "ci", "acme/app"},
		{gitKindGitLab, gl("Note Hook"), glBody, "", "acme/app"},
		{gitKindGitea, gt("push"), gtBody, "push", "ayse/app"},
		{gitKindGitea, gt("pull_request"), gtBody, "change", "ayse/app"},
		{gitKindGitea, gt("status"), gtBody, "ci", "ayse/app"},
		{gitKindGitea, gt("issue_comment"), gtBody, "", "ayse/app"},
		{gitKindGitea, http.Header{"X-Forgejo-Event": {"pull_request"}}, gtBody, "change", "ayse/app"},
	} {
		if what, repo := gitEventOf(c.kind, c.h, c.body); what != c.what || (what != "" && repo != c.repo) {
			t.Errorf("%v: %q %q, want %q %q", c.h, what, repo, c.what, c.repo)
		}
	}
}
