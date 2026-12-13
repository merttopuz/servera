package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/railwayapp/railpack/core/plan"

	"github.com/tayfunerbilen/servera/internal/model"
)

// The static builder (ADR 0048) is Railpack's staticfile provider, forced past the providers that
// would otherwise match first (a package.json, a go.mod...) and pointed at the chosen directory.
// The image is built and cached exactly like a static site Railpack detects on its own.

// staticRoot checks the directory to serve and returns it relative to the build context, in the
// form Railpack's Caddyfile expects ("." for the context itself). Empty means public when the
// source has that folder, otherwise the root directory: the root also holds whatever else is in
// the repository, so it is served only when there is nothing more specific.
func staticRoot(appDir, dir string) (string, error) {
	// Checked again here, not only by the control plane: the folder goes into the Caddyfile.
	if err := model.ValidStaticDir(dir); err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(appDir)
	if err != nil {
		return "", err
	}
	rel := filepath.ToSlash(filepath.Clean("/" + dir))[1:]
	if dir == "" {
		if _, err := os.Lstat(filepath.Join(root, "public")); err != nil {
			return ".", nil
		}
		rel, dir = "public", "public" // checked below like a folder that was asked for
	}
	if rel == "" { // "." or "./": the root directory, asked for
		return ".", nil
	}
	real, err := containedPath(root, rel)
	if err != nil {
		return "", fmt.Errorf("the directory to serve, %q, does not exist in the source", dir)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", fmt.Errorf("the directory to serve, %q, is not a directory", dir)
	}
	return rel, nil
}

// staticIgnoredEnv are the Railpack variables that would undo what the static builder forces: another
// config file (and with it another provider), or commands that add a build step or replace Caddy.
var staticIgnoredEnv = []string{"RAILPACK_CONFIG_FILE", "RAILPACK_INSTALL_CMD", "RAILPACK_BUILD_CMD", "RAILPACK_START_CMD"}

// staticEnv is the build's variables for a static build: the service's, without staticIgnoredEnv,
// and with the folder to serve. They are also the build's secrets, so the plan and the secrets
// agree.
func staticEnv(env map[string]string, root string) map[string]string {
	out := make(map[string]string, len(env)+1)
	for k, v := range env {
		out[k] = v
	}
	for _, k := range staticIgnoredEnv {
		delete(out, k)
	}
	out["RAILPACK_STATIC_FILE_ROOT"] = root
	return out
}

// staticfileConfig writes a Railpack config file that selects the staticfile provider, outside the
// source so it is never copied into the image, and returns its path relative to appDir: Railpack
// reads a config file only from a path relative to the source. A railpack.json in the source is
// not read for a static build; nothing in it applies to serving files.
func staticfileConfig(appDir string) (rel string, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "servera-railpack-")
	if err != nil {
		return "", nil, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	file := filepath.Join(dir, "railpack.json")
	if err := os.WriteFile(file, []byte(`{"provider":"staticfile"}`), 0o600); err != nil {
		cleanup()
		return "", nil, err
	}
	if rel, err = filepath.Rel(appDir, file); err != nil {
		cleanup()
		return "", nil, err
	}
	return rel, cleanup, nil
}

// staticNoise is what Railpack logs about the config file the static builder hands it: a path in a
// temporary directory, and a warning about a file the user did not write.
func staticNoise(msg string) bool {
	return strings.HasPrefix(msg, "Using config file") || strings.HasPrefix(msg, "The `railpack.json` format")
}

// Railpack writes its Caddyfile with this try_files line and adds " /index.html" to it when a
// Staticfile in the source turns index_fallback on; there is no other way to turn it on.
const (
	caddyTryFiles    = "try_files {path} {path}.html {path}/index.html"
	caddyTryFilesSPA = caddyTryFiles + " /index.html"
)

var errNoTryFiles = errors.New("the Caddyfile has no try_files line to extend")

// withSPAFallback makes the plan's Caddyfile answer paths with no file with /index.html. It is a
// no-op when the fallback is already on (a Staticfile in the source asked for it), and fails when
// the source brings its own Caddyfile, which Railpack uses as it is.
func withSPAFallback(p *plan.BuildPlan) error {
	for i := range p.Steps {
		caddyfile, ok := p.Steps[i].Assets["Caddyfile"]
		if !ok {
			continue
		}
		var out []string
		found := false
		for _, line := range strings.Split(caddyfile, "\n") {
			switch strings.TrimSpace(line) {
			case caddyTryFilesSPA:
				found = true
			case caddyTryFiles:
				found = true
				line = strings.Replace(line, caddyTryFiles, caddyTryFilesSPA, 1)
			}
			out = append(out, line)
		}
		if !found {
			return errNoTryFiles
		}
		p.Steps[i].Assets["Caddyfile"] = strings.Join(out, "\n")
		return nil
	}
	return errNoTryFiles
}
