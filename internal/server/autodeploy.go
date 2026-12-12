package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tayfunerbilen/servera/internal/model"
)

// Auto-deploy watches the branches of repository-backed services and deploys new commits.
//
// It polls with Git's smart HTTP protocol (the same request `git ls-remote` makes), so it
// works for any HTTPS Git host and for installations without a public URL for webhooks.
// Webhooks (GitHub App) will be added on top for instant deploys; polling stays as the
// safety net that catches missed events.

const autoDeployInterval = 30 * time.Second

type watchedInstance struct {
	ServiceID     uuid.UUID
	EnvironmentID uuid.UUID
	Config        model.ServiceConfig
}

func (s *Server) runAutoDeploy(ctx context.Context) {
	client := s.gitHTTP
	t := time.NewTicker(autoDeployInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		insts, err := s.autoDeployInstances(ctx)
		if err != nil {
			s.log.Error("auto-deploy", "err", err)
			continue
		}
		for _, in := range insts {
			s.checkForNewCommit(ctx, client, in)
		}
	}
}

func (s *Server) autoDeployInstances(ctx context.Context) ([]watchedInstance, error) {
	rows, err := s.store.db.Query(ctx, `SELECT si.service_id, si.environment_id, si.config FROM service_instances si
		JOIN services s ON s.id=si.service_id AND s.deleted_at IS NULL
		JOIN environments e ON e.id=si.environment_id AND e.deleted_at IS NULL
		WHERE si.config->'source'->>'type'='repo' AND (si.config->'source'->>'autoDeploy')::boolean`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (watchedInstance, error) {
		var w watchedInstance
		var raw []byte
		if err := r.Scan(&w.ServiceID, &w.EnvironmentID, &raw); err != nil {
			return w, err
		}
		return w, jsonUnmarshal(raw, &w.Config)
	})
}

func (s *Server) checkForNewCommit(ctx context.Context, client *http.Client, in watchedInstance) {
	// Only compare against a service that has deployed from this source before; the first
	// deploy is always explicit.
	deps, err := s.store.ListDeployments(ctx, in.ServiceID, in.EnvironmentID, 1)
	if err != nil || len(deps) == 0 {
		return
	}
	last := deps[0]
	switch last.Status {
	case "queued", "building", "deploying":
		return // a deployment is already in progress
	}
	if last.Source.Commit == "" {
		return
	}
	url, err := model.NormalizeRepoURL(in.Config.Source.Repo)
	if err != nil {
		return
	}
	cred := s.gitCredential(ctx, s.workspaceOfService(ctx, in.ServiceID), in.Config.Source.Repo)
	// A private-network Git server is reached only through the connection the administrator made
	// for it; any other repository address goes through the guarded client (ADR 0044).
	if cred.conn != nil {
		client = cred.conn.httpClient()
	}
	head, err := remoteHead(ctx, client, url, in.Config.Source.Branch, cred.user, cred.token)
	if err != nil {
		s.log.Debug("auto-deploy: cannot read remote", "repo", in.Config.Source.Repo, "err", err)
		return
	}
	if head == "" || head == last.Source.Commit {
		return
	}
	// A failed or cancelled deployment of this exact commit is not retried automatically.
	if failed, _ := s.commitAlreadyAttempted(ctx, in.ServiceID, in.EnvironmentID, head); failed {
		return
	}
	// Watch paths: deploy only if a watched file changed since the deployed commit, as the
	// webhook does. When the changes cannot be listed (not GitHub, API error) it deploys.
	if len(in.Config.Source.WatchPaths) > 0 {
		key := in.ServiceID.String() + "/" + in.EnvironmentID.String()
		if v, ok := skippedHeads.Load(key); ok && v.(string) == head {
			return
		}
		repo := in.Config.Source.Repo
		var files []string
		var ok bool
		if cred.conn != nil {
			files, ok = cred.conn.compare(ctx, cred.repo, last.Source.Commit, head)
		} else {
			files, ok = compareFiles(ctx, client, repo, cred.token, last.Source.Commit, head)
		}
		if ok &&
			!watchPathsMatch(in.Config.Source.WatchPaths, in.Config.Source.RootDir, files) {
			skippedHeads.Store(key, head)
			s.log.Info("auto-deploy: no watched file changed", "service", in.ServiceID, "commit", head[:min(7, len(head))])
			return
		}
	}
	d := Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, Trigger: "push",
		Config: in.Config, Source: DeploymentSource{Repo: in.Config.Source.Repo, Branch: in.Config.Source.Branch, Commit: head}}
	if err := s.createPushDeployment(ctx, &d); err != nil {
		if !errors.Is(err, errStalePush) {
			s.log.Error("auto-deploy: create deployment", "err", err)
		}
		return
	}
	s.log.Info("auto-deploy: new commit", "service", in.ServiceID, "commit", head[:min(7, len(head))])
	s.store.Audit(ctx, nil, nil, "system", "deployment.push", "deployment", &d.ID, map[string]string{"commit": head})
	s.deployer.kick()
}

// skippedHeads remembers, per service instance, the newest commit the poller chose not to deploy
// because no watched file changed, so it does not ask GitHub again every interval.
var skippedHeads sync.Map

// githubCompareURL is the compare API; a variable so tests can point it at a fake.
var githubCompareURL = githubAPI + "/repos/%s/%s/compare/%s...%s"

// compareFiles lists the files that differ between two commits of a GitHub repository. ok is
// false when that cannot be known: another Git host, an API error, or a diff larger than the
// 300 files the API returns.
func compareFiles(ctx context.Context, client *http.Client, repo, token, base, head string) ([]string, bool) {
	owner, name, ok := repoOwner(repo)
	if !ok || base == "" || head == "" {
		return nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(githubCompareURL, owner, name, base, head), nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "servera")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var body struct {
		Files []struct {
			Filename         string `json:"filename"`
			PreviousFilename string `json:"previous_filename"`
		} `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&body); err != nil || len(body.Files) >= 300 {
		return nil, false
	}
	files := make([]string, 0, len(body.Files))
	for _, f := range body.Files {
		files = append(files, f.Filename)
		if f.PreviousFilename != "" {
			files = append(files, f.PreviousFilename)
		}
	}
	return files, true
}

func (s *Server) commitAlreadyAttempted(ctx context.Context, serviceID, envID uuid.UUID, commit string) (bool, error) {
	var n int
	err := s.store.db.QueryRow(ctx, `SELECT count(*) FROM deployments WHERE service_id=$1 AND environment_id=$2
		AND source->>'commit'=$3 AND trigger='push'`, serviceID, envID, commit).Scan(&n)
	return n > 0, err
}

// remoteHead returns the commit a branch points to (the default branch when branch is
// empty), using one smart-HTTP ref advertisement request.
func remoteHead(ctx context.Context, client *http.Client, repoURL, branch, user, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(repoURL, "/")+"/info/refs?service=git-upload-pack", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "git/2.47.0 (servera)")
	// The credential was found for this repository's host (gitCredential), so it goes to it alone.
	if token != "" {
		if user == "" {
			user = "x-access-token"
		}
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+token)))
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ref advertisement returned %s", resp.Status)
	}
	refs, symHead, err := parseRefAdvertisement(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", err
	}
	if branch == "" {
		if symHead != "" {
			return refs[symHead], nil
		}
		return refs["HEAD"], nil
	}
	if sha, ok := refs["refs/heads/"+branch]; ok {
		return sha, nil
	}
	if sha, ok := refs["refs/tags/"+branch+"^{}"]; ok {
		return sha, nil
	}
	return refs["refs/tags/"+branch], nil
}

// parseRefAdvertisement parses Git's pkt-line ref advertisement (protocol v0/v1).
// It returns ref → sha and the target of the HEAD symref, if advertised.
func parseRefAdvertisement(r io.Reader) (map[string]string, string, error) {
	br := bufio.NewReader(r)
	refs := map[string]string{}
	symHead := ""
	for {
		var lenHex [4]byte
		if _, err := io.ReadFull(br, lenHex[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return refs, symHead, nil
			}
			return nil, "", err
		}
		n, err := strconv.ParseUint(string(lenHex[:]), 16, 16)
		if err != nil {
			return nil, "", fmt.Errorf("invalid pkt-line length %q", lenHex)
		}
		if n == 0 {
			continue // flush packet
		}
		if n < 4 {
			return nil, "", errors.New("invalid pkt-line")
		}
		line := make([]byte, n-4)
		if _, err := io.ReadFull(br, line); err != nil {
			return nil, "", err
		}
		text := strings.TrimRight(string(line), "\n")
		if strings.HasPrefix(text, "# service=") {
			continue
		}
		caps := ""
		if i := strings.IndexByte(text, 0); i >= 0 {
			text, caps = text[:i], text[i+1:]
		}
		sha, ref, ok := strings.Cut(text, " ")
		if !ok || len(sha) != 40 {
			continue
		}
		refs[ref] = sha
		for _, c := range strings.Fields(caps) {
			if strings.HasPrefix(c, "symref=HEAD:") {
				symHead = strings.TrimPrefix(c, "symref=HEAD:")
			}
		}
	}
}

func jsonUnmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }
