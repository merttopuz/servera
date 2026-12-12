package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// What previews and Wait for CI read from a GitLab, Gitea or Forgejo connection (ADR 0045).

// openChanges lists a repository's open merge requests (GitLab) or pull requests (Gitea, Forgejo).
func (c GitConnection) openChanges(ctx context.Context, repo string) ([]changeRequest, error) {
	if c.Kind == gitKindGitLab {
		var p struct {
			ID            int64  `json:"id"`
			DefaultBranch string `json:"default_branch"`
		}
		if _, err := c.api(ctx, http.MethodGet, "/projects/"+gitlabID(repo), nil, &p); err != nil {
			return nil, err
		}
		var mrs []struct {
			IID          int    `json:"iid"`
			Title        string `json:"title"`
			WebURL       string `json:"web_url"`
			SourceBranch string `json:"source_branch"`
			TargetBranch string `json:"target_branch"`
			SHA          string `json:"sha"`
			SourceID     int64  `json:"source_project_id"`
			TargetID     int64  `json:"target_project_id"`
			Author       struct {
				Username string `json:"username"`
			} `json:"author"`
		}
		if _, err := c.api(ctx, http.MethodGet, "/projects/"+gitlabID(repo)+"/merge_requests?state=opened&per_page=100", nil, &mrs); err != nil {
			return nil, err
		}
		out := make([]changeRequest, 0, len(mrs))
		for _, m := range mrs {
			out = append(out, changeRequest{
				Number: m.IID, Title: m.Title, URL: m.WebURL, Author: m.Author.Username,
				HeadRef: m.SourceBranch, HeadSHA: m.SHA, BaseRef: m.TargetBranch, DefaultBranch: p.DefaultBranch,
				Fork: m.SourceID != m.TargetID,
			})
		}
		return out, nil
	}
	var out []changeRequest
	for page := 1; page <= 5; page++ {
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
		if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls?state=open&limit=50&page=%d", repo, page), nil, &prs); err != nil {
			return nil, err
		}
		for _, pr := range prs {
			out = append(out, changeRequest{
				Number: pr.Number, Title: pr.Title, URL: pr.HTMLURL, Author: pr.User.Login,
				HeadRef: pr.Head.Ref, HeadSHA: pr.Head.SHA, BaseRef: pr.Base.Ref, DefaultBranch: pr.Base.Repo.DefaultBranch,
				Fork: pr.Head.Repo == nil || !strings.EqualFold(pr.Head.Repo.FullName, pr.Base.Repo.FullName),
			})
		}
		if len(prs) < 50 {
			break
		}
	}
	return out, nil
}

// writeComment posts the preview comment on a change request, or edits it (commentID > 0): a
// merge request note on GitLab, an issue comment on Gitea and Forgejo.
func (c GitConnection) writeComment(ctx context.Context, repo string, number int, commentID int64, body string) (int64, error) {
	var res struct {
		ID int64 `json:"id"`
	}
	in := map[string]string{"body": body}
	var err error
	switch {
	case c.Kind == gitKindGitLab && commentID > 0:
		_, err = c.api(ctx, http.MethodPut, fmt.Sprintf("/projects/%s/merge_requests/%d/notes/%d", gitlabID(repo), number, commentID), in, &res)
	case c.Kind == gitKindGitLab:
		_, err = c.api(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/merge_requests/%d/notes", gitlabID(repo), number), in, &res)
	case commentID > 0:
		_, err = c.api(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/issues/comments/%d", repo, commentID), in, &res)
	default:
		_, err = c.api(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", repo, number), in, &res)
	}
	return res.ID, err
}

// commitChecks lists a commit's CI results: its commit statuses, which on GitLab include each
// pipeline job and on Gitea and Forgejo each Actions job, beside what other CI posted.
func (c GitConnection) commitChecks(ctx context.Context, repo, commit string) ([]ciCheck, error) {
	var out []ciCheck
	if c.Kind == gitKindGitLab {
		var sts []struct {
			Name         string `json:"name"`
			Status       string `json:"status"`
			AllowFailure bool   `json:"allow_failure"`
		}
		if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/repository/commits/%s/statuses?per_page=100", gitlabID(repo), commit), nil, &sts); err != nil {
			return nil, err
		}
		for _, st := range sts {
			if strings.HasPrefix(st.Name, "servera/") {
				continue
			}
			out = append(out, gitlabCheck(st.Name, st.Status, st.AllowFailure))
		}
		return out, nil
	}
	var combined struct {
		Statuses []struct {
			Context string `json:"context"`
			Status  string `json:"status"` // Gitea and Forgejo name it status
			State   string `json:"state"`
		} `json:"statuses"`
	}
	if _, err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s/status", repo, commit), nil, &combined); err != nil {
		return nil, err
	}
	for _, st := range combined.Statuses {
		if strings.HasPrefix(st.Context, "servera/") {
			continue
		}
		state := st.Status
		if state == "" {
			state = st.State
		}
		out = append(out, giteaCheck(st.Context, state))
	}
	return out, nil
}

// gitlabCheck reads a GitLab commit status (a job or an external status): a job allowed to fail
// does not fail CI, and a manual or skipped one does not hold it.
func gitlabCheck(name, status string, allowFailure bool) ciCheck {
	c := ciCheck{Name: name, Status: "completed"}
	switch status {
	case "success":
		c.Conclusion = "success"
	case "failed":
		c.Conclusion = "failure"
		if allowFailure {
			c.Conclusion = "neutral"
		}
	case "canceled":
		c.Conclusion = "cancelled"
	case "skipped", "manual":
		c.Conclusion = "skipped"
	default: // created, waiting_for_resource, preparing, pending, running, scheduled
		c.Status = "pending"
	}
	return c
}

// giteaCheck reads a Gitea or Forgejo commit status: a warning passes.
func giteaCheck(name, state string) ciCheck {
	c := ciCheck{Name: name, Status: "completed"}
	switch state {
	case "success":
		c.Conclusion = "success"
	case "warning":
		c.Conclusion = "neutral"
	case "failure", "error":
		c.Conclusion = "failure"
	default: // pending
		c.Status = "pending"
	}
	return c
}
