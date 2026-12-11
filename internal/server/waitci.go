package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/tayfunerbilen/servera/internal/model"
)

// Wait for CI: a push to a service that waits for CI makes a 'waiting' deployment. The waiter reads
// the commit's GitHub check runs and commit statuses; it queues the deployment when they all pass
// and skips it when one fails. A webhook for a finished check suite or a status wakes it at once;
// otherwise it looks every ciPollInterval.

const (
	ciPollInterval = 20 * time.Second
	// ciGrace is how long a commit with no checks at all may still get them: GitHub Actions
	// registers its suites seconds after the push. After it, a commit without CI deploys.
	ciGrace = 2 * time.Minute
	// ciTimeout skips a deployment whose checks never finish.
	ciTimeout = 6 * time.Hour
)

type ciCheck struct {
	Name       string
	Status     string // queued | in_progress | completed | ... (check runs); pending | done (statuses)
	Conclusion string // success | failure | neutral | cancelled | skipped | timed_out | action_required | ...
}

type ciVerdict int

const (
	ciWait ciVerdict = iota
	ciPass
	ciFail
)

// judgeCI decides from a commit's checks: any failure fails, anything unfinished waits, all passed
// passes. No checks at all waits out the grace period and then passes.
func judgeCI(checks []ciCheck, age time.Duration) (ciVerdict, string) {
	if len(checks) == 0 {
		if age < ciGrace {
			return ciWait, "Waiting for CI"
		}
		return ciPass, "No CI checks on this commit"
	}
	pending := ""
	for _, c := range checks {
		if c.Status != "completed" {
			if pending == "" {
				pending = c.Name
			}
			continue
		}
		switch c.Conclusion {
		case "success", "neutral", "skipped":
		default:
			return ciFail, fmt.Sprintf("CI failed: %s (%s)", c.Name, strings.ReplaceAll(c.Conclusion, "_", " "))
		}
	}
	if pending != "" {
		return ciWait, "Waiting for " + pending
	}
	return ciPass, "CI passed"
}

// errCIUnreadable is a repository whose checks Servera may not read.
var errCIUnreadable = errors.New("unreadable")

// commitChecks lists a GitHub commit's check runs and commit statuses, leaving out the statuses
// Servera posts itself (it would wait for its own deployment).
func (s *Server) commitChecks(ctx context.Context, workspace uuid.UUID, repo, commit string) ([]ciCheck, error) {
	owner, name, ok := repoOwner(repo)
	if !ok {
		return nil, errCIUnreadable
	}
	auth := ""
	if tok := s.tokenForRepo(ctx, workspace, repo); tok != "" {
		auth = "Bearer " + tok
	}
	var runs struct {
		CheckRuns []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := s.github.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/%s/commits/%s/check-runs?per_page=100", owner, name, commit), auth, nil, &runs); err != nil {
		return nil, ciReadError(err)
	}
	var combined struct {
		Statuses []struct {
			Context string `json:"context"`
			State   string `json:"state"`
		} `json:"statuses"`
	}
	if err := s.github.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/%s/commits/%s/status?per_page=100", owner, name, commit), auth, nil, &combined); err != nil {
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

// ciReadError marks a refusal (no permission, no such repository) apart from a passing failure.
func ciReadError(err error) error {
	msg := err.Error()
	if strings.Contains(msg, " 403 ") || strings.Contains(msg, " 404 ") || strings.Contains(msg, " 401 ") {
		return fmt.Errorf("%w: %s", errCIUnreadable, msg)
	}
	return err
}

func (s *Server) runCIWaiter(ctx context.Context) {
	t := time.NewTicker(ciPollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.ciKick:
		}
		s.checkWaitingDeployments(ctx)
	}
}

// kickCI wakes the waiter (a check finished on GitHub).
func (s *Server) kickCI() {
	select {
	case s.ciKick <- struct{}{}:
	default:
	}
}

func (s *Server) checkWaitingDeployments(ctx context.Context) {
	rows, err := s.store.db.Query(ctx, `SELECT id, source->>'repo', source->>'commit', created_at, status_detail
		FROM deployments WHERE status='waiting' ORDER BY created_at`)
	if err != nil {
		s.log.Error("wait for ci", "err", err)
		return
	}
	type waiting struct {
		id           uuid.UUID
		repo, commit string
		created      time.Time
		detail       string
	}
	var list []waiting
	for rows.Next() {
		var w waiting
		var repo, commit *string
		if rows.Scan(&w.id, &repo, &commit, &w.created, &w.detail) == nil {
			if repo != nil {
				w.repo = *repo
			}
			if commit != nil {
				w.commit = *commit
			}
			list = append(list, w)
		}
	}
	rows.Close()
	changed := false
	for _, w := range list {
		age := time.Since(w.created)
		checks, err := s.commitChecks(ctx, s.workspaceOfDeployment(ctx, w.id), w.repo, w.commit)
		var verdict ciVerdict
		var detail string
		switch {
		case errors.Is(err, errCIUnreadable):
			verdict, detail = ciFail, "Servera cannot read this commit's checks: give the GitHub App read access to Checks and Commit statuses"
		case err != nil:
			s.log.Debug("wait for ci", "deployment", w.id, "err", err)
			verdict, detail = ciWait, w.detail
		default:
			verdict, detail = judgeCI(checks, age)
		}
		if verdict == ciWait && age > ciTimeout {
			verdict, detail = ciFail, "CI did not finish within 6 hours"
		}
		switch verdict {
		case ciWait:
			if detail != w.detail {
				_, _ = s.store.db.Exec(ctx, `UPDATE deployments SET status_detail=$2, updated_at=now() WHERE id=$1 AND status='waiting'`, w.id, detail)
				changed = true
			}
		case ciPass:
			tag, _ := s.store.db.Exec(ctx, `UPDATE deployments SET status='queued', status_detail=$2, updated_at=now() WHERE id=$1 AND status='waiting'`, w.id, detail)
			if tag.RowsAffected() > 0 {
				s.log.Info("wait for ci: deploying", "deployment", w.id, "why", detail)
				s.deployer.kick()
				changed = true
			}
		case ciFail:
			tag, _ := s.store.db.Exec(ctx, `UPDATE deployments SET status='skipped', status_detail=$2, finished_at=now(), updated_at=now() WHERE id=$1 AND status='waiting'`, w.id, detail)
			if tag.RowsAffected() > 0 {
				s.log.Info("wait for ci: skipped", "deployment", w.id, "why", detail)
				changed = true
			}
		}
	}
	if changed {
		s.hub.PushAll(ctx)
	}
}

// createPushDeployment queues a deployment for a pushed commit, or makes it wait for the commit's CI
// when the service asks for that. An older deployment still waiting for CI is replaced by it.
func (s *Server) createPushDeployment(ctx context.Context, d *Deployment) error {
	if d.Config.Source.WaitForCI && d.Config.Source.Type == model.SourceRepo {
		if _, _, ok := repoOwner(d.Config.Source.Repo); ok {
			d.Status, d.StatusDetail = "waiting", "Waiting for CI"
		}
	}
	if err := s.store.CreateDeployment(ctx, d); err != nil {
		return err
	}
	_, err := s.store.db.Exec(ctx, `UPDATE deployments SET status='skipped', status_detail='A newer commit replaced it', finished_at=now(), updated_at=now()
		WHERE service_id=$1 AND environment_id=$2 AND status='waiting' AND id<>$3`, d.ServiceID, d.EnvironmentID, d.ID)
	if d.Status == "waiting" {
		s.kickCI()
	}
	return err
}
