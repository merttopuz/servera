package agent

import (
	"encoding/base64"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tayfunerbilen/servera/internal/model"
	"github.com/tayfunerbilen/servera/internal/protocol"
)

// removeEscapingSymlinks deletes every symlink under root that resolves to a path outside
// root, and returns their paths relative to root. root must already be a resolved path.
// Dangling links and loops stay: nothing can be read through them.
func removeEscapingSymlinks(root string) ([]string, error) {
	var removed []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil || within(root, real) {
			return nil
		}
		if err := os.Remove(p); err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		removed = append(removed, rel)
		return nil
	})
	return removed, err
}

// within reports whether p is root or below it. Both must be clean, resolved paths.
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// containedPath resolves rel (a path inside the source) under root and fails when the result,
// after following symlinks, is outside root or does not exist.
func containedPath(root, rel string) (string, error) {
	real, err := filepath.EvalSymlinks(filepath.Join(root, filepath.Clean("/"+rel)))
	if err != nil {
		return "", err
	}
	if !within(root, real) {
		return "", fmt.Errorf("%s is outside the source", rel)
	}
	return real, nil
}

// gitAuthArgs are the git -c options for a build checkout: only HTTPS remotes (and plain HTTP to a
// Git server on a private network, ADR 0044), for the repository and its submodules (no file://,
// ssh or ext:: submodule URLs that would reach the node itself), and the credential only for the
// repository owner's namespace on its host, never for a submodule hosted elsewhere.
func gitAuthArgs(req protocol.BuildRequest) []string {
	args := []string{"-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}
	if u, err := url.Parse(req.RepoURL); err == nil && u.Scheme == "http" && model.PrivateGitHost(u.Hostname()) {
		args = append(args, "-c", "protocol.http.allow=always")
	}
	if req.GitToken != "" {
		if scope, ok := credentialScope(req.RepoURL); ok {
			user := req.GitUser
			if user == "" {
				user = "x-access-token"
			}
			cred := base64.StdEncoding.EncodeToString([]byte(user + ":" + req.GitToken))
			args = append(args, "-c", "http."+scope+".extraHeader=Authorization: Basic "+cred)
		}
	}
	return args
}

// credentialScope returns the URL prefix a Git credential for repoURL may be sent to: the
// repository owner's namespace on the same host (https://github.com/owner/), over HTTPS, or over
// HTTP to a Git server on a private network.
func credentialScope(repoURL string) (string, bool) {
	u, err := url.Parse(repoURL)
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !model.PrivateGitHost(u.Hostname())) {
		return "", false
	}
	owner, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if owner == "" {
		return "", false
	}
	return u.Scheme + "://" + u.Host + "/" + owner + "/", true
}

// cacheScope keeps build caches apart per service, so one service's build can neither read
// nor poison another's dependency caches.
func cacheScope(req protocol.BuildRequest) string {
	id := req.CacheID
	if id == "" {
		id = "shared"
	}
	return "servera-" + id
}

var (
	mountFlagRe = regexp.MustCompile(`--mount=(\S+)`)
	syntaxRe    = regexp.MustCompile(`(?im)^#\s*syntax\s*=\s*(\S+)`)
)

// isolateCacheMounts gives every RUN --mount=type=cache in a Dockerfile an id under scope, so
// cache mounts of different services never share storage on the builder.
func isolateCacheMounts(dockerfile []byte, scope string) []byte {
	return mountFlagRe.ReplaceAllFunc(dockerfile, func(m []byte) []byte {
		parts := strings.Split(string(m[len("--mount="):]), ",")
		var typ, id, target string
		idAt := -1
		for i, p := range parts {
			k, v, _ := strings.Cut(p, "=")
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "type":
				typ = strings.ToLower(v)
			case "id":
				id, idAt = v, i
			case "target", "dst", "destination":
				target = v
			}
		}
		if typ != "cache" {
			return m
		}
		// BuildKit's default id for a cache mount is its target.
		newID := "id=" + scope + "/" + strings.TrimPrefix(firstNonEmpty(id, target), "/")
		if idAt >= 0 {
			parts[idAt] = newID
		} else {
			parts = append(parts, newID)
		}
		return []byte("--mount=" + strings.Join(parts, ","))
	})
}

// prepareDockerfile copies the service's Dockerfile (and its Dockerfile.dockerignore) into a
// fresh directory with cache mounts scoped to the service, and returns that directory.
func (b *Builder) prepareDockerfile(appDir, dockerfile, scope string, logf LogFunc) (string, error) {
	src, err := containedPath(appDir, dockerfile)
	if err != nil {
		return "", fmt.Errorf("dockerfile %q not found in the source", dockerfile)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("dockerfile %q: %w", dockerfile, err)
	}
	if m := syntaxRe.FindSubmatch(data); m != nil {
		logf("system", fmt.Sprintf("Ignoring the syntax directive (%s): builds use the built-in Dockerfile frontend", m[1]))
	}
	dir, err := os.MkdirTemp(b.WorkDir, "dockerfile-")
	if err != nil {
		return "", err
	}
	name := filepath.Base(dockerfile)
	if err := os.WriteFile(filepath.Join(dir, name), isolateCacheMounts(data, scope), 0o600); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	if ign, err := containedPath(appDir, dockerfile+".dockerignore"); err == nil {
		if data, err := os.ReadFile(ign); err == nil {
			_ = os.WriteFile(filepath.Join(dir, name+".dockerignore"), data, 0o600)
		}
	}
	return dir, nil
}
