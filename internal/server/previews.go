package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tayfunerbilen/servera/internal/ids"
	"github.com/tayfunerbilen/servera/internal/model"
)

// Pull request previews (ADR 0041): an environment per open pull request of a repository a
// project builds, copied from a base environment, running the pull request's branch with empty
// databases, deleted when the pull request closes. One reconciler keeps them in step with the
// repository's host: GitHub, or a GitLab (merge requests), Gitea or Forgejo connection (ADR 0045).

// PreviewSettings are a project's preview settings.
type PreviewSettings struct {
	Enabled           bool       `json:"enabled"`
	BaseEnvironmentID *uuid.UUID `json:"baseEnvironmentId,omitempty"`
	Limit             int        `json:"limit,omitempty"`
}

const (
	defaultPreviewLimit = 5
	maxPreviewLimit     = 20
)

func (ps PreviewSettings) limit() int {
	if ps.Limit <= 0 {
		return defaultPreviewLimit
	}
	return min(ps.Limit, maxPreviewLimit)
}

// Preview is one open pull request a project sees, and what became of it.
type Preview struct {
	ID            uuid.UUID  `json:"id"`
	Repo          string     `json:"repo"`
	Number        int        `json:"number"`
	Title         string     `json:"title"`
	URL           string     `json:"url"`
	Author        string     `json:"author"`
	HeadRef       string     `json:"headRef"`
	HeadSHA       string     `json:"headSha"`
	BaseRef       string     `json:"baseRef"`
	State         string     `json:"state"` // active, waiting, fork, dismissed
	EnvironmentID *uuid.UUID `json:"environmentId,omitempty"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	commentID     *int64
	commentBody   string
}

func (s *Store) previewSettings(ctx context.Context, projectID uuid.UUID) (PreviewSettings, error) {
	var raw []byte
	var ps PreviewSettings
	if err := s.db.QueryRow(ctx, `SELECT previews FROM projects WHERE id=$1 AND deleted_at IS NULL`, projectID).Scan(&raw); err != nil {
		return ps, mapErr(err)
	}
	return ps, json.Unmarshal(raw, &ps)
}

func (s *Store) setPreviewSettings(ctx context.Context, projectID uuid.UUID, ps PreviewSettings) error {
	raw, err := json.Marshal(ps)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `UPDATE projects SET previews=$2, updated_at=now() WHERE id=$1`, projectID, raw)
	return err
}

const previewCols = `id,repo,number,title,url,author,head_ref,head_sha,base_ref,state,environment_id,comment_id,comment_body,updated_at`

func (s *Store) listPreviews(ctx context.Context, projectID uuid.UUID) ([]Preview, error) {
	rows, err := s.db.Query(ctx, `SELECT `+previewCols+` FROM previews WHERE project_id=$1 ORDER BY number`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Preview, error) {
		var p Preview
		return p, r.Scan(&p.ID, &p.Repo, &p.Number, &p.Title, &p.URL, &p.Author, &p.HeadRef, &p.HeadSHA, &p.BaseRef,
			&p.State, &p.EnvironmentID, &p.commentID, &p.commentBody, &p.UpdatedAt)
	})
}

func (s *Store) savePreview(ctx context.Context, projectID uuid.UUID, p *Preview) error {
	if p.ID == uuid.Nil {
		p.ID = ids.New()
	}
	_, err := s.db.Exec(ctx, `INSERT INTO previews (id,project_id,repo,number,title,url,author,head_ref,head_sha,base_ref,state,environment_id,comment_id,comment_body)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (project_id,repo,number) DO UPDATE SET title=$5, url=$6, author=$7, head_ref=$8, head_sha=$9, base_ref=$10,
			state=$11, environment_id=$12, comment_id=$13, comment_body=$14, updated_at=now()`,
		p.ID, projectID, p.Repo, p.Number, p.Title, p.URL, p.Author, p.HeadRef, p.HeadSHA, p.BaseRef, p.State, p.EnvironmentID, p.commentID, p.commentBody)
	return err
}

// previewMu keeps one reconciliation at a time: two must never create the same preview.
var previewMu sync.Mutex

// previewBase is the environment previews copy: the one the settings name, else production,
// else the project's first. Never a preview itself.
func (s *Server) previewBase(ctx context.Context, projectID uuid.UUID, ps PreviewSettings) (Environment, error) {
	envs, err := s.store.ListEnvironments(ctx, projectID)
	if err != nil {
		return Environment{}, err
	}
	var first *Environment
	for i, e := range envs {
		if e.Preview != nil {
			continue
		}
		if ps.BaseEnvironmentID != nil && e.ID == *ps.BaseEnvironmentID {
			return e, nil
		}
		if first == nil {
			first = &envs[i]
		}
	}
	for _, e := range envs {
		if e.Preview == nil && e.Slug == "production" {
			return e, nil
		}
	}
	if first == nil {
		return Environment{}, errors.New("the project has no environment to copy")
	}
	return *first, nil
}

// previewSource is a repository the base environment's services build, as a service names it,
// with the branches they follow ("" is the repository's default branch).
type previewSource struct {
	source   string
	branches map[string]bool
}

// previewSources are the repositories the base environment's services build, by repoKey in lower
// case.
func (s *Server) previewSources(ctx context.Context, projectID, baseID uuid.UUID) (map[string]*previewSource, error) {
	svcs, err := s.store.ListServices(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := map[string]*previewSource{}
	for _, sv := range svcs {
		inst, err := s.store.GetInstance(ctx, sv.ID, baseID)
		if err != nil || inst.Config.Source.Type != model.SourceRepo {
			continue
		}
		key, ok := repoKey(inst.Config.Source.Repo)
		if !ok {
			continue
		}
		key = strings.ToLower(key)
		if out[key] == nil {
			out[key] = &previewSource{source: inst.Config.Source.Repo, branches: map[string]bool{}}
		}
		out[key].branches[inst.Config.Source.Branch] = true
	}
	return out, nil
}

// reconcilePreviews brings a project's previews in step with its repositories' open pull requests:
// new ones get an environment (up to the limit), closed ones lose theirs. A repository whose pull
// requests could not be read changes nothing. anonymous allows reading without a token.
func (s *Server) reconcilePreviews(ctx context.Context, projectID uuid.UUID, anonymous bool) error {
	previewMu.Lock()
	defer previewMu.Unlock()
	p, err := s.store.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	ps, err := s.store.previewSettings(ctx, projectID)
	if err != nil {
		return err
	}
	existing, err := s.store.listPreviews(ctx, projectID)
	if err != nil {
		return err
	}
	key := func(repo string, n int) string { return fmt.Sprintf("%s#%d", strings.ToLower(repo), n) }
	rows := map[string]*Preview{}
	for i := range existing {
		rows[key(existing[i].Repo, existing[i].Number)] = &existing[i]
	}
	if !ps.Enabled {
		for _, row := range existing {
			s.removePreview(ctx, p, row, "Previews were turned off for this project.")
		}
		return nil
	}
	base, err := s.previewBase(ctx, projectID, ps)
	if err != nil {
		return err
	}
	sources, err := s.previewSources(ctx, projectID, base.ID)
	if err != nil {
		return err
	}

	type openChange struct {
		repo string // repoKey, as a new preview stores it
		cr   changeRequest
	}
	listed := map[string]gitHost{} // repositories whose change requests were read, with their host
	var open []openChange
	ws := s.workspaceOfProject(ctx, projectID)
	for k, src := range sources {
		host, err := s.hostOf(ctx, ws, src.source, anonymous)
		if err != nil {
			continue // no token this round, or a host Servera does not read
		}
		crs, err := host.openChanges(ctx)
		if err != nil {
			s.log.Warn("previews: list change requests", "repo", k, "err", err)
			continue
		}
		listed[k] = host
		repo, _ := repoKey(src.source)
		for _, cr := range crs {
			if src.branches[cr.BaseRef] || (src.branches[""] && cr.BaseRef == cr.DefaultBranch) {
				open = append(open, openChange{repo: repo, cr: cr})
			}
		}
	}
	sort.Slice(open, func(i, j int) bool {
		if open[i].repo != open[j].repo {
			return open[i].repo < open[j].repo
		}
		return open[i].cr.Number < open[j].cr.Number
	})

	// Closed (or no longer aimed at a branch the project builds): the preview goes.
	still := map[string]bool{}
	for _, o := range open {
		still[key(o.repo, o.cr.Number)] = true
	}
	for k, row := range rows {
		if host := listed[strings.ToLower(row.Repo)]; host != nil && !still[k] {
			s.removePreview(ctx, p, *row, "The "+host.changeName()+" was closed: its preview was deleted.")
			delete(rows, k)
		}
	}

	active := 0
	for _, row := range rows {
		if row.State == "active" {
			active++
		}
	}
	for _, o := range open {
		pr := o.cr
		k := key(o.repo, pr.Number)
		row := rows[k]
		if row == nil {
			// A row keeps the repository as first written (GitHub's casing before ADR 0045): it is
			// part of the row's unique key.
			row = &Preview{Repo: o.repo, Number: pr.Number}
			rows[k] = row
		}
		headMoved := row.HeadRef != "" && row.HeadRef != pr.HeadRef
		row.Title, row.URL, row.Author, row.HeadRef, row.HeadSHA, row.BaseRef = pr.Title, pr.URL, pr.Author, pr.HeadRef, pr.HeadSHA, pr.BaseRef
		switch {
		case pr.Fork:
			row.State = "fork"
		case row.State == "dismissed":
		case row.State == "active" && row.EnvironmentID != nil:
			if headMoved {
				s.followBranch(ctx, projectID, *row.EnvironmentID, row.Repo, pr)
			}
		case active < ps.limit():
			envID, err := s.createPreview(ctx, p, base, row.Repo, pr)
			if err != nil {
				s.log.Warn("previews: create", "repo", row.Repo, "number", pr.Number, "err", err)
				row.State = "waiting"
				break
			}
			row.State, row.EnvironmentID = "active", &envID
			active++
		default:
			row.State = "waiting"
		}
		if err := s.store.savePreview(ctx, projectID, row); err != nil {
			return err
		}
	}
	for _, row := range rows {
		if row.State == "active" && row.EnvironmentID != nil {
			s.updatePreviewComment(ctx, p, row)
		}
	}
	return nil
}

// sameBranch says whether a service following branch (empty: the default) builds base.
func sameBranch(branch, base, defaultBranch string) bool {
	return branch == base || branch == "" && base == defaultBranch
}

// createPreview makes a change request's environment: a copy of base whose services built from the
// change request's repository follow its branch, with empty databases under new passwords and a
// generated domain wherever base has one, and deploys it.
func (s *Server) createPreview(ctx context.Context, p Project, base Environment, repo string, pr changeRequest) (uuid.UUID, error) {
	env, err := s.store.CreateEnvironment(ctx, p.ID, fmt.Sprintf("pr-%d", pr.Number), &base.ID)
	if err != nil {
		return uuid.Nil, err
	}
	svcs, err := s.store.ListServices(ctx, p.ID)
	if err != nil {
		return env.ID, err
	}
	var deploy []Service
	for _, sv := range svcs {
		inst, err := s.store.GetInstance(ctx, sv.ID, env.ID)
		if err != nil {
			continue // a standby: it belongs to its environment only
		}
		cfg := inst.Config
		if cfg.Source.Type == model.SourceRepo {
			if sameRepo(cfg.Source.Repo, repo) && sameBranch(cfg.Source.Branch, pr.BaseRef, pr.DefaultBranch) {
				cfg.Source.Branch, cfg.Source.AutoDeploy = pr.HeadRef, true
				if err := s.store.UpdateInstanceConfig(ctx, sv.ID, env.ID, cfg); err != nil {
					return env.ID, err
				}
			}
		}
		if key := passwordVariable(engineOf(sv.Template)); key != "" {
			if err := s.store.UpsertVariables(ctx, p.ID, env.ID, &sv.ID, map[string]string{key: password(32)}, nil); err != nil {
				return env.ID, err
			}
		}
		if s.cfg.BaseDomain != "" {
			if ds, _ := s.store.ListDomains(ctx, sv.ID, base.ID); len(ds) > 0 {
				if _, err := s.store.CreateDomain(ctx, sv.ID, env.ID, s.importedHost(p, env, false, sv), "generated", nil); err != nil {
					s.log.Warn("previews: generated domain", "service", sv.Name, "err", err)
				}
			}
		}
		// What runs in the base environment runs in the preview; a service never deployed there
		// (no source yet) stays as it is.
		if _, err := s.store.ActiveDeployment(ctx, sv.ID, base.ID); err == nil || sv.Kind == "bucket" {
			deploy = append(deploy, sv)
		}
	}
	for _, sv := range deploy {
		if _, err := s.enqueueDeployment(ctx, sv.ID, env.ID, "create", nil); err != nil {
			s.log.Warn("previews: deploy", "service", sv.Name, "err", err)
		}
	}
	s.store.Audit(ctx, nil, &p.ID, "system", "preview.create", "environment", &env.ID,
		map[string]any{"repo": repo, "number": pr.Number, "branch": pr.HeadRef})
	s.hub.PushAll(ctx)
	return env.ID, nil
}

// followBranch points a preview's services at a change request's new head branch (its author
// renamed it) and deploys them.
func (s *Server) followBranch(ctx context.Context, projectID, envID uuid.UUID, repo string, pr changeRequest) {
	svcs, err := s.store.ListServices(ctx, projectID)
	if err != nil {
		return
	}
	for _, sv := range svcs {
		inst, err := s.store.GetInstance(ctx, sv.ID, envID)
		if err != nil || inst.Config.Source.Type != model.SourceRepo || !inst.Config.Source.AutoDeploy {
			continue
		}
		if !sameRepo(inst.Config.Source.Repo, repo) {
			continue
		}
		cfg := inst.Config
		cfg.Source.Branch = pr.HeadRef
		if s.store.UpdateInstanceConfig(ctx, sv.ID, envID, cfg) == nil {
			_, _ = s.enqueueDeployment(ctx, sv.ID, envID, "redeploy", nil)
		}
	}
}

// removePreview deletes a preview's environment (no final backup: it held a pull request's test
// data) and forgets the pull request, saying why on its comment.
func (s *Server) removePreview(ctx context.Context, p Project, row Preview, why string) {
	if row.EnvironmentID != nil {
		if err := s.store.RemoveEnvironment(ctx, *row.EnvironmentID); err != nil {
			s.log.Warn("previews: remove environment", "err", err)
			return
		}
		s.store.Audit(ctx, nil, &p.ID, "system", "preview.delete", "environment", row.EnvironmentID,
			map[string]any{"repo": row.Repo, "number": row.Number})
		s.hub.PushAll(ctx)
		go s.reconcileBuckets(context.Background())
	}
	if row.commentID != nil && *row.commentID > 0 {
		if host, err := s.hostOf(ctx, p.WorkspaceID, row.Repo, false); err == nil {
			s.writePreviewComment(ctx, host, row, "### Servera preview\n\n"+why)
		}
	}
	_, _ = s.store.db.Exec(ctx, `DELETE FROM previews WHERE id=$1`, row.ID)
}

// ---- the pull request comment ------------------------------------------------------------------

// previewCommentBody lists a preview's services with their links and how their deployments are.
func (s *Server) previewCommentBody(ctx context.Context, p Project, row *Preview, change string) string {
	envID := *row.EnvironmentID
	svcs, _ := s.store.ListServices(ctx, p.ID)
	latest, _ := s.store.LatestDeployments(ctx, envID)
	status := map[uuid.UUID]string{}
	for _, d := range latest {
		status[d.ServiceID] = d.Status
	}
	var b strings.Builder
	sha := row.HeadSHA
	if len(sha) > 7 {
		sha = sha[:7]
	}
	fmt.Fprintf(&b, "### Servera preview\n\n`pr-%d` of **%s**, running `%s` at `%s`.\n\n| Service | Link | Status |\n| --- | --- | --- |\n",
		row.Number, p.Name, row.HeadRef, sha)
	for _, sv := range svcs {
		st, ok := status[sv.ID]
		if !ok {
			continue
		}
		link := ""
		if ds, _ := s.store.ListDomains(ctx, sv.ID, envID); len(ds) > 0 {
			scheme := "https"
			if s.tlsMode(ds[0].Hostname) == "none" {
				scheme = "http"
			}
			link = fmt.Sprintf("[%s](%s://%s)", ds[0].Hostname, scheme, ds[0].Hostname)
		}
		word := map[string]string{"active": "✅ Live", "queued": "⏳ Queued", "building": "⏳ Building", "deploying": "⏳ Starting",
			"failed": "❌ Failed", "crashed": "❌ Crashed", "cancelled": "Cancelled"}[st]
		if word == "" {
			word = st
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", sv.Name, link, word)
	}
	fmt.Fprintf(&b, "\n[Open in Servera](%s/projects/%s?env=%s) · The preview starts with empty databases and is deleted when the %s is closed.\n",
		s.publicURL(), p.ID, envID, change)
	return b.String()
}

// updatePreviewComment keeps one comment on the change request current. On GitHub it needs the
// App's "Pull requests: write" permission; on every host, an installation the host's readers can
// reach (its links must open). Without them the commit statuses carry the links.
func (s *Server) updatePreviewComment(ctx context.Context, p Project, row *Preview) {
	if row.commentID != nil && *row.commentID < 0 {
		return
	}
	host, err := s.hostOf(ctx, p.WorkspaceID, row.Repo, false)
	if err != nil || !host.linksOpen() {
		return
	}
	body := s.previewCommentBody(ctx, p, row, host.changeName())
	if body == row.commentBody {
		return
	}
	id := s.writePreviewComment(ctx, host, *row, body)
	if id == 0 {
		return
	}
	row.commentID, row.commentBody = &id, body
	_ = s.store.savePreview(ctx, p.ID, row)
}

// writePreviewComment posts or edits the comment; it answers the comment's id, -1 when the host
// refuses comments (it is not asked again), 0 on another error.
func (s *Server) writePreviewComment(ctx context.Context, host gitHost, row Preview, body string) int64 {
	var id int64
	if row.commentID != nil {
		id = *row.commentID
	}
	return host.writeComment(ctx, row.Number, id, body)
}

// ---- running it ---------------------------------------------------------------------------------

// previewInterval is how often previews are reconciled; without a token, every fifth time.
const previewInterval = time.Minute

func (s *Server) runPreviews(ctx context.Context) {
	t := time.NewTicker(previewInterval)
	defer t.Stop()
	for tick := 1; ; tick++ {
		anonymous := tick%5 == 0
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.previewKick:
			anonymous = true
		}
		rows, err := s.store.db.Query(ctx, `SELECT id FROM projects WHERE deleted_at IS NULL AND (previews->>'enabled')::boolean`)
		if err != nil {
			continue
		}
		projects, _ := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		for _, id := range projects {
			if err := s.reconcilePreviews(ctx, id, anonymous); err != nil {
				s.log.Warn("previews", "project", id, "err", err)
			}
		}
	}
}

// kickPreviews reconciles at once (a pull_request webhook).
func (s *Server) kickPreviews() {
	select {
	case s.previewKick <- struct{}{}:
	default:
	}
}

// ---- API ----------------------------------------------------------------------------------------

type previewsOut struct {
	Settings PreviewSettings `json:"settings"`
	Base     *Environment    `json:"base,omitempty"`
	Previews []Preview       `json:"previews"`
	// Repos are the repositories the base environment builds: their change requests get previews.
	Repos []string `json:"repos"`
	// Apps are the base environment's app services and where they come from, so the dashboard can
	// point at the one to connect to a repository when none is.
	Apps []PreviewApp `json:"apps"`
	// GitHub says how pull requests are found: by webhook, or by polling (with a token or without).
	GitHub struct {
		App      bool `json:"app"`
		Webhooks bool `json:"webhooks"`
		Token    bool `json:"token"`
	} `json:"github"`
	// Unread are the repositories Servera cannot list change requests of: a host no connection
	// given to the workspace reaches (ADR 0045). GitHub.Token is also true when a connection reads
	// one of Repos.
	Unread []string `json:"unread"`
}

// PreviewApp is an app service of the base environment and its source.
type PreviewApp struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Source string    `json:"source"` // repo, image or "" (none yet)
	Repo   string    `json:"repo,omitempty"`
}

func (s *Server) previewsOf(ctx context.Context, projectID uuid.UUID) (previewsOut, error) {
	var out previewsOut
	ps, err := s.store.previewSettings(ctx, projectID)
	if err != nil {
		return out, err
	}
	out.Settings = ps
	if out.Settings.Limit == 0 {
		out.Settings.Limit = defaultPreviewLimit
	}
	if out.Previews, err = s.store.listPreviews(ctx, projectID); err != nil {
		return out, err
	}
	out.Repos, out.Apps, out.Unread = []string{}, []PreviewApp{}, []string{}
	if base, err := s.previewBase(ctx, projectID, ps); err == nil {
		out.Base = &base
		if svcs, err := s.store.ListServices(ctx, projectID); err == nil {
			for _, sv := range svcs {
				if sv.Kind != "app" || sv.StandbyOf != nil {
					continue
				}
				inst, err := s.store.GetInstance(ctx, sv.ID, base.ID)
				if err != nil {
					continue // not in the base environment
				}
				out.Apps = append(out.Apps, PreviewApp{ID: sv.ID, Name: sv.Name, Source: string(inst.Config.Source.Type), Repo: inst.Config.Source.Repo})
			}
		}
		if sources, err := s.previewSources(ctx, projectID, base.ID); err == nil {
			ws := s.workspaceOfProject(ctx, projectID)
			for _, src := range sources {
				repo, _ := repoKey(src.source)
				out.Repos = append(out.Repos, repo)
				switch _, err := s.hostOf(ctx, ws, src.source, false); {
				case err == nil:
					out.GitHub.Token = true
				case errors.Is(err, errNoHost):
					out.Unread = append(out.Unread, repo)
				}
			}
			sort.Strings(out.Repos)
			sort.Strings(out.Unread)
		}
	}
	a, _ := s.github.app(ctx)
	out.GitHub.App = a != nil
	out.GitHub.Webhooks = a != nil && s.reachableFromInternet()
	return out, nil
}

// GET /projects/{id}/previews
func (s *Server) getPreviews(w http.ResponseWriter, r *http.Request) {
	p, err := s.projectFromURL(r, "viewer")
	if err != nil {
		s.fail(w, err)
		return
	}
	out, err := s.previewsOf(r.Context(), p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /projects/{id}/previews {enabled, baseEnvironmentId, limit}: change the settings and
// reconcile at once (turning previews off deletes the open ones).
func (s *Server) putPreviews(w http.ResponseWriter, r *http.Request) {
	p, err := s.projectFromURL(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in PreviewSettings
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if in.Limit < 0 || in.Limit > maxPreviewLimit {
		writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf("the limit is 1 to %d previews", maxPreviewLimit))
		return
	}
	if in.BaseEnvironmentID != nil {
		envs, _ := s.store.ListEnvironments(r.Context(), p.ID)
		found := false
		for _, e := range envs {
			found = found || e.ID == *in.BaseEnvironmentID && e.Preview == nil
		}
		if !found {
			writeError(w, http.StatusUnprocessableEntity, "the base environment must be one of the project's, not a preview")
			return
		}
	}
	if err := s.store.setPreviewSettings(r.Context(), p.ID, in); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, &p.ID, "previews.update", "project", &p.ID, in)
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if err := s.reconcilePreviews(ctx, p.ID, true); err != nil {
		s.log.Warn("previews", "project", p.ID, "err", err)
	}
	out, err := s.previewsOf(r.Context(), p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /projects/{id}/previews/sync: look at the pull requests now.
func (s *Server) syncPreviews(w http.ResponseWriter, r *http.Request) {
	p, err := s.projectFromURL(r, "member")
	if err != nil {
		s.fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if err := s.reconcilePreviews(ctx, p.ID, true); err != nil {
		s.fail(w, err)
		return
	}
	out, err := s.previewsOf(r.Context(), p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
