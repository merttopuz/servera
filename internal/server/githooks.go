package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tayfunerbilen/servera/internal/model"
)

// Push webhooks on GitLab, Gitea and Forgejo repositories (ADR 0044). Servera makes one on each
// repository a service follows through a connection, with a secret of its own, and removes it
// when nothing follows the repository any more. The poller (autodeploy.go) keeps running beside
// them, so a hook that cannot be made, or an event that is lost, only delays a deploy.

type gitHook struct {
	repo, hookID, secret string
}

func (s *Store) gitHooks(ctx context.Context, connID uuid.UUID) ([]gitHook, error) {
	rows, err := s.db.Query(ctx, `SELECT repo,hook_id,secret_enc FROM git_hooks WHERE connection_id=$1`, connID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (gitHook, error) {
		var h gitHook
		var enc []byte
		if err := r.Scan(&h.repo, &h.hookID, &enc); err != nil {
			return h, err
		}
		sec, err := s.box.Open(enc, gitHookAAD(connID, h.repo))
		h.secret = string(sec)
		return h, err
	})
}

func (s *Store) saveGitHook(ctx context.Context, connID uuid.UUID, h gitHook) error {
	_, err := s.db.Exec(ctx, `INSERT INTO git_hooks (connection_id,repo,hook_id,secret_enc) VALUES ($1,$2,$3,$4)
		ON CONFLICT (connection_id,repo) DO UPDATE SET hook_id=EXCLUDED.hook_id, secret_enc=EXCLUDED.secret_enc`,
		connID, h.repo, h.hookID, s.box.Seal([]byte(h.secret), gitHookAAD(connID, h.repo)))
	return err
}

func (s *Store) deleteGitHook(ctx context.Context, connID uuid.UUID, repo string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM git_hooks WHERE connection_id=$1 AND repo=$2`, connID, repo)
	return err
}

// gitHookTarget is where a connection's server delivers push events, when it can reach the
// installation: from the internet, or from the same private network.
func (s *Server) gitHookTarget(c GitConnection) (string, bool) {
	if !s.reachableFromInternet() && !privateConn(c) {
		return "", false
	}
	return s.publicURL() + "/api/v1/git/" + c.ID.String() + "/push", true
}

// gitHookErrors holds, per connection, why its last webhook could not be made (shown in Settings);
// cleared when one is made.
var gitHookErrors sync.Map

var gitHookMu sync.Mutex

// reconcileGitHooks makes the webhooks the followed repositories need and removes those nothing
// needs any more. It runs every ten minutes, when a connection is added and when a service's
// source changes.
func (s *Server) reconcileGitHooks(ctx context.Context) {
	gitHookMu.Lock()
	defer gitHookMu.Unlock()
	conns, err := s.store.ListGitConnections(ctx)
	if err != nil || len(conns) == 0 {
		return
	}
	insts, err := s.autoDeployInstances(ctx)
	if err != nil {
		return
	}
	needed := map[uuid.UUID]map[string]bool{}
	for _, in := range insts {
		cred := s.gitCredential(ctx, s.workspaceOfService(ctx, in.ServiceID), in.Config.Source.Repo)
		if cred.conn == nil {
			continue
		}
		if needed[cred.conn.ID] == nil {
			needed[cred.conn.ID] = map[string]bool{}
		}
		needed[cred.conn.ID][strings.ToLower(cred.repo)] = true
	}
	for _, c := range conns {
		hooks, err := s.store.gitHooks(ctx, c.ID)
		if err != nil {
			continue
		}
		have := map[string]gitHook{}
		for _, h := range hooks {
			have[strings.ToLower(h.repo)] = h
		}
		target, reachable := s.gitHookTarget(c)
		for repo := range needed[c.ID] {
			if _, ok := have[repo]; ok || !reachable {
				continue
			}
			secret := hex.EncodeToString(randomBytes(32))
			id, err := c.createHook(ctx, repo, target, secret)
			if err != nil {
				gitHookErrors.Store(c.ID, hookFailure(repo, err))
				s.log.Warn("git connection: make webhook (the branch is polled instead)", "connection", c.Name, "repo", repo, "err", err)
				continue
			}
			gitHookErrors.Delete(c.ID)
			if err := s.store.saveGitHook(ctx, c.ID, gitHook{repo: repo, hookID: id, secret: secret}); err != nil {
				s.log.Warn("git connection: record webhook", "err", err)
			}
		}
		for repo, h := range have {
			if needed[c.ID][repo] {
				continue
			}
			if err := c.deleteHook(ctx, h.repo, h.hookID); err != nil {
				s.log.Warn("git connection: remove webhook", "connection", c.Name, "repo", h.repo, "err", err)
				continue
			}
			_ = s.store.deleteGitHook(ctx, c.ID, h.repo)
		}
	}
}

func (s *Server) runGitHooks(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		s.reconcileGitHooks(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// kickGitHooks reconciles soon, after a service's source changed.
func (s *Server) kickGitHooks() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		s.reconcileGitHooks(ctx)
	}()
}

// gitPush is POST /api/v1/git/{connectionID}/push: a push event from a connection's server. It is
// public; the secret Servera gave that repository's hook proves where it comes from (GitLab sends
// it as X-Gitlab-Token, Gitea and Forgejo sign the body with it).
func (s *Server) gitPush(w http.ResponseWriter, r *http.Request) {
	id, err := uuidParam(r, "connectionID")
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	c, err := s.store.GetGitConnection(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "unreadable body")
		return
	}
	what, repo := gitEventOf(c.Kind, r.Header, body)
	if what == "" {
		w.WriteHeader(http.StatusNoContent) // another event (a ping, a tag, a comment): nothing to do
		return
	}
	hooks, err := s.store.gitHooks(r.Context(), c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var hook *gitHook
	for i := range hooks {
		if strings.EqualFold(hooks[i].repo, repo) {
			hook = &hooks[i]
		}
	}
	if hook == nil || !gitHookAuthentic(c.Kind, r.Header, body, hook.secret) {
		writeError(w, http.StatusUnauthorized, "not an event from a webhook Servera made")
		return
	}
	switch what {
	case "change": // a merge or pull request opened, changed or closed
		s.kickPreviews()
		w.WriteHeader(http.StatusNoContent)
		return
	case "ci": // a pipeline or a commit status changed
		s.kickCI()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ev, ok := parseGitPush(c.Kind, r.Header, body)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if ev.deleted {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	n, err := s.deployOnPushWhere(r.Context(), func(repo string) bool {
		u, err := model.NormalizeRepoURL(repo)
		if err != nil {
			return false
		}
		p, ok := c.repoPath(u)
		return ok && strings.EqualFold(p, ev.repo)
	}, ev.branch, ev.defaultBranch, ev.commit, "", ev.changed) // a deployment's author login is GitHub's: none here
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"deployments": n})
}

// gitHookAuthentic checks a push came from the hook Servera made: GitLab's token header equals
// the secret; Gitea's and Forgejo's signature is the body's HMAC-SHA256 with it.
func gitHookAuthentic(kind string, h http.Header, body []byte, secret string) bool {
	if secret == "" {
		return false
	}
	if kind == gitKindGitLab {
		return subtle.ConstantTimeCompare([]byte(h.Get("X-Gitlab-Token")), []byte(secret)) == 1
	}
	sig := h.Get("X-Gitea-Signature")
	if sig == "" {
		sig = h.Get("X-Forgejo-Signature")
	}
	got, err := hex.DecodeString(strings.TrimPrefix(sig, "sha256="))
	if err != nil || len(got) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// gitEventOf says what a webhook delivery is: "push", "change" (a merge or pull request) or "ci" (a
// GitLab pipeline, a Gitea commit status), with the repository it is about; "" for anything else.
func gitEventOf(kind string, h http.Header, body []byte) (string, string) {
	var p struct {
		Project struct {
			Path string `json:"path_with_namespace"`
		} `json:"project"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if json.Unmarshal(body, &p) != nil {
		return "", ""
	}
	if kind == gitKindGitLab {
		what := map[string]string{"Push Hook": "push", "Merge Request Hook": "change", "Pipeline Hook": "ci"}[h.Get("X-Gitlab-Event")]
		return what, p.Project.Path
	}
	event := h.Get("X-Gitea-Event")
	if event == "" {
		event = h.Get("X-Forgejo-Event")
	}
	// Only the event itself: "pull_request" also groups comments and reviews under other headers.
	what := map[string]string{"push": "push", "pull_request": "change", "status": "ci"}[event]
	return what, p.Repository.FullName
}

type gitPushEvent struct {
	repo, branch, defaultBranch, commit string
	changed                             []string
	deleted                             bool
}

// parseGitPush reads a push to a branch; ok is false for any other event.
func parseGitPush(kind string, h http.Header, body []byte) (gitPushEvent, bool) {
	var ev gitPushEvent
	type files struct {
		Added    []string `json:"added"`
		Modified []string `json:"modified"`
		Removed  []string `json:"removed"`
	}
	var commits []files
	var ref string
	if kind == gitKindGitLab {
		if h.Get("X-Gitlab-Event") != "Push Hook" {
			return ev, false
		}
		var p struct {
			Ref     string  `json:"ref"`
			After   string  `json:"after"`
			Total   int     `json:"total_commits_count"`
			Commits []files `json:"commits"`
			Project struct {
				Path          string `json:"path_with_namespace"`
				DefaultBranch string `json:"default_branch"`
			} `json:"project"`
		}
		if json.Unmarshal(body, &p) != nil {
			return ev, false
		}
		ref, ev.commit, ev.repo, ev.defaultBranch, commits = p.Ref, p.After, p.Project.Path, p.Project.DefaultBranch, p.Commits
		if p.Total > len(p.Commits) {
			commits = nil // GitLab lists 20 commits at most: which files changed is not known
		}
	} else {
		event := h.Get("X-Gitea-Event")
		if event == "" {
			event = h.Get("X-Forgejo-Event")
		}
		if event != "push" {
			return ev, false
		}
		var p struct {
			Ref        string  `json:"ref"`
			After      string  `json:"after"`
			Commits    []files `json:"commits"`
			Repository struct {
				FullName      string `json:"full_name"`
				DefaultBranch string `json:"default_branch"`
			} `json:"repository"`
		}
		if json.Unmarshal(body, &p) != nil {
			return ev, false
		}
		ref, ev.commit, ev.repo, ev.defaultBranch, commits = p.Ref, p.After, p.Repository.FullName, p.Repository.DefaultBranch, p.Commits
	}
	branch, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok || ev.repo == "" || ev.commit == "" {
		return ev, false
	}
	ev.branch = branch
	ev.deleted = strings.Trim(ev.commit, "0") == ""
	for _, c := range commits {
		ev.changed = append(append(append(ev.changed, c.Added...), c.Modified...), c.Removed...)
	}
	return ev, true
}

// hookFailure says in a few words why a repository's webhook could not be made, for Settings.
func hookFailure(repo string, err error) string {
	switch {
	case gitStatusIs(err, http.StatusUnauthorized), gitStatusIs(err, http.StatusForbidden):
		return "the token may not add webhooks to " + repo
	case gitStatusIs(err, http.StatusNotFound):
		return repo + " was not found, or the token may not manage its webhooks"
	case gitStatusIs(err, http.StatusUnprocessableEntity):
		// GitLab refuses an address on its own network unless its administrator allows it.
		return "the server refused the webhook's address; a self-managed GitLab allows local addresses in Admin → Settings → Network → Outbound requests"
	}
	msg := err.Error()
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	return msg
}
