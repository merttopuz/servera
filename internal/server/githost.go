package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/tayfunerbilen/servera/internal/model"
)

// Git hosts (ADR 0045): what pull request previews and Wait for CI need from where a repository
// lives, the same on GitHub and on a GitLab, Gitea or Forgejo connection (ADR 0044).

// changeRequest is an open pull request (GitHub, Gitea, Forgejo) or merge request (GitLab).
type changeRequest struct {
	Number        int
	Title, URL    string
	Author        string
	HeadRef       string
	HeadSHA       string
	BaseRef       string
	DefaultBranch string // the repository's default branch
	Fork          bool   // from another repository (or one since deleted)
}

// gitHost is one repository on its host.
type gitHost interface {
	// openChanges lists the repository's open change requests.
	openChanges(ctx context.Context) ([]changeRequest, error)
	// writeComment posts the preview comment on a change request, or edits it when commentID is
	// set; it answers the comment's id, -1 when the host refuses comments (asked no more), 0 on
	// another error.
	writeComment(ctx context.Context, number int, commentID int64, body string) int64
	// commitChecks lists a commit's CI results, without Servera's own statuses. A refusal to read
	// them is errCIUnreadable.
	commitChecks(ctx context.Context, commit string) ([]ciCheck, error)
	// linksOpen says whether links to the installation open where the host shows them.
	linksOpen() bool
	// ciHint says what to give Servera when it cannot read the checks.
	ciHint() string
	// changeName is what the host calls a change request.
	changeName() string
}

// repoKey is how previews name a repository: owner/name on GitHub, otherwise its clone URL
// without ".git". ok is false for a source that is not a repository.
func repoKey(source string) (string, bool) {
	if owner, name, ok := repoOwner(source); ok {
		return owner + "/" + name, true
	}
	u, err := model.NormalizeRepoURL(source)
	if err != nil {
		return "", false
	}
	return strings.TrimSuffix(u, ".git"), true
}

// sameRepo says whether two sources name the same repository.
func sameRepo(a, b string) bool {
	ka, ok1 := repoKey(a)
	kb, ok2 := repoKey(b)
	return ok1 && ok2 && strings.EqualFold(ka, kb)
}

// errNoHost: the repository's host is not one Servera reads (a public repository on a server no
// connection reaches).
var errNoHost = errors.New("no Git host for this repository")

// hostOf finds where a workspace's repository lives: GitHub (anonymous allows reading GitHub
// without a token), or the connection given to the workspace that reaches it.
func (s *Server) hostOf(ctx context.Context, workspace uuid.UUID, source string, anonymous bool) (gitHost, error) {
	if owner, name, ok := repoOwner(source); ok {
		h := &githubHost{s: s, repo: owner + "/" + name}
		h.token = s.tokenForRepo(ctx, workspace, "https://github.com/"+h.repo)
		if h.token == "" && !anonymous {
			return nil, errNoToken
		}
		return h, nil
	}
	cred := s.gitCredential(ctx, workspace, source)
	if cred.conn == nil {
		return nil, errNoHost
	}
	return &connHost{s: s, c: *cred.conn, repo: cred.repo}, nil
}

// ---- GitHub ----------------------------------------------------------------------------------------

// errNoToken: a repository's pull requests are not read without a token this time round (GitHub
// allows 60 anonymous requests an hour).
var errNoToken = errors.New("no GitHub token")

type githubHost struct {
	s     *Server
	repo  string // owner/name
	token string // "" reads anonymously
}

func (h *githubHost) auth() string {
	if h.token == "" {
		return ""
	}
	return "Bearer " + h.token
}

func (h *githubHost) openChanges(ctx context.Context) ([]changeRequest, error) {
	var prs []struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		HTMLURL string `json:"html_url"`
		User    struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			Ref  string `json:"ref"`
			SHA  string `json:"sha"`
			Repo *struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
		Base struct {
			Ref  string `json:"ref"`
			Repo struct {
				FullName      string `json:"full_name"`
				DefaultBranch string `json:"default_branch"`
			} `json:"repo"`
		} `json:"base"`
	}
	if err := h.s.github.do(ctx, http.MethodGet, "/repos/"+h.repo+"/pulls?state=open&per_page=100", h.auth(), nil, &prs); err != nil {
		return nil, err
	}
	out := make([]changeRequest, 0, len(prs))
	for _, pr := range prs {
		out = append(out, changeRequest{
			Number: pr.Number, Title: pr.Title, URL: pr.HTMLURL, Author: pr.User.Login,
			HeadRef: pr.Head.Ref, HeadSHA: pr.Head.SHA, BaseRef: pr.Base.Ref, DefaultBranch: pr.Base.Repo.DefaultBranch,
			Fork: pr.Head.Repo == nil || !strings.EqualFold(pr.Head.Repo.FullName, pr.Base.Repo.FullName),
		})
	}
	return out, nil
}

// writeComment needs the GitHub App's "Pull requests: write" permission.
func (h *githubHost) writeComment(ctx context.Context, number int, commentID int64, body string) int64 {
	if h.token == "" {
		return 0
	}
	var res struct {
		ID int64 `json:"id"`
	}
	var err error
	if commentID > 0 {
		err = h.s.github.do(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/issues/comments/%d", h.repo, commentID), h.auth(), map[string]string{"body": body}, &res)
	} else {
		err = h.s.github.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", h.repo, number), h.auth(), map[string]string{"body": body}, &res)
	}
	if err != nil {
		if strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "Resource not accessible") {
			h.s.log.Info("previews: the GitHub App may not comment on pull requests (Pull requests: write)", "repo", h.repo)
			return -1
		}
		h.s.log.Warn("previews: comment", "repo", h.repo, "number", number, "err", err)
		return 0
	}
	return res.ID
}

// commitChecks lists the commit's check runs and commit statuses.
func (h *githubHost) commitChecks(ctx context.Context, commit string) ([]ciCheck, error) {
	var runs struct {
		CheckRuns []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := h.s.github.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=100", h.repo, commit), h.auth(), nil, &runs); err != nil {
		return nil, ciReadError(err)
	}
	var combined struct {
		Statuses []struct {
			Context string `json:"context"`
			State   string `json:"state"`
		} `json:"statuses"`
	}
	if err := h.s.github.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s/status?per_page=100", h.repo, commit), h.auth(), nil, &combined); err != nil {
		return nil, ciReadError(err)
	}
	out := make([]ciCheck, 0, len(runs.CheckRuns)+len(combined.Statuses))
	for _, r := range runs.CheckRuns {
		out = append(out, ciCheck{Name: r.Name, Status: r.Status, Conclusion: r.Conclusion})
	}
	for _, st := range combined.Statuses {
		if strings.HasPrefix(st.Context, "servera/") {
			continue
		}
		c := ciCheck{Name: st.Context, Status: "completed", Conclusion: st.State}
		if st.State == "pending" {
			c.Status = "pending"
		}
		out = append(out, c)
	}
	return out, nil
}

func (h *githubHost) linksOpen() bool { return h.s.reachableFromInternet() }

func (h *githubHost) changeName() string { return "pull request" }

func (h *githubHost) ciHint() string {
	return "give the GitHub App read access to Checks and Commit statuses"
}

// ---- GitLab, Gitea and Forgejo ---------------------------------------------------------------------

type connHost struct {
	s    *Server
	c    GitConnection
	repo string // the repository's path on the connection
}

func (h *connHost) openChanges(ctx context.Context) ([]changeRequest, error) {
	return h.c.openChanges(ctx, h.repo)
}

func (h *connHost) writeComment(ctx context.Context, number int, commentID int64, body string) int64 {
	id, err := h.c.writeComment(ctx, h.repo, number, commentID, body)
	if err != nil {
		if gitStatusIs(err, http.StatusForbidden) || gitStatusIs(err, http.StatusUnauthorized) {
			h.s.log.Info("previews: the token may not comment", "connection", h.c.Name, "repo", h.repo)
			return -1
		}
		h.s.log.Warn("previews: comment", "connection", h.c.Name, "repo", h.repo, "number", number, "err", err)
		return 0
	}
	return id
}

func (h *connHost) commitChecks(ctx context.Context, commit string) ([]ciCheck, error) {
	checks, err := h.c.commitChecks(ctx, h.repo, commit)
	if gitStatusIs(err, http.StatusForbidden) || gitStatusIs(err, http.StatusUnauthorized) || gitStatusIs(err, http.StatusNotFound) {
		return nil, fmt.Errorf("%w: %v", errCIUnreadable, err)
	}
	return checks, err
}

func (h *connHost) linksOpen() bool { return h.s.reachableFromInternet() || privateConn(h.c) }

func (h *connHost) changeName() string {
	if h.c.Kind == gitKindGitLab {
		return "merge request"
	}
	return "pull request"
}

func (h *connHost) ciHint() string {
	return "give the token of " + h.c.Name + " read access to the repository's commit statuses"
}
