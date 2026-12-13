package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/railwayapp/railpack/core"
	rpapp "github.com/railwayapp/railpack/core/app"
	"github.com/railwayapp/railpack/core/plan"
)

func TestStaticRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "site", "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in, want string
		fails    bool
	}{
		{"", ".", false}, // no public folder at the root: the root directory
		{".", ".", false},
		{"site", "site", false},
		{"./site/public/", "site/public", false},
		{"/", "", true},
		{"../site", "", true},
		{"missing", "", true},
		{"README.md", "", true},
		// The folder is written into Caddy's config unquoted: nothing that could add to it.
		{"site\nroot * /", "", true},
		{"site }", "", true},
		{"{env.HOME}", "", true},
		{"site #", "", true},
		{"my site", "", true},
	} {
		got, err := staticRoot(dir, tc.in)
		if tc.fails != (err != nil) || got != tc.want {
			t.Errorf("staticRoot(%q) = %q, %v; want %q (fails %v)", tc.in, got, err, tc.want, tc.fails)
		}
	}
}

func TestStaticRootDefaultsToPublic(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"", "."} {
		got, err := staticRoot(dir, in)
		want := map[string]string{"": "public", ".": "."}[in]
		if err != nil || got != want {
			t.Errorf("staticRoot(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestStaticEnv(t *testing.T) {
	in := map[string]string{"API_URL": "https://x", "RAILPACK_CONFIG_FILE": "other.json", "RAILPACK_BUILD_CMD": "npm run build",
		"RAILPACK_INSTALL_CMD": "npm ci", "RAILPACK_START_CMD": "node server.js", "RAILPACK_STATIC_FILE_ROOT": "dist"}
	got := staticEnv(in, "site")
	want := map[string]string{"API_URL": "https://x", "RAILPACK_STATIC_FILE_ROOT": "site"}
	if len(got) != len(want) || got["API_URL"] != want["API_URL"] || got["RAILPACK_STATIC_FILE_ROOT"] != "site" {
		t.Fatalf("staticEnv = %v, want %v", got, want)
	}
	if in["RAILPACK_CONFIG_FILE"] != "other.json" {
		t.Fatal("staticEnv changed the service's variables")
	}
}

func TestStaticRootRejectsSymlinkOut(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if _, err := staticRoot(dir, "out"); err == nil {
		t.Fatal("a directory that links out of the source was accepted")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "public")); err != nil {
		t.Fatal(err)
	}
	if _, err := staticRoot(dir, ""); err == nil {
		t.Fatal("a public folder that links out of the source was served by default")
	}
}

func TestWithSPAFallback(t *testing.T) {
	caddy := "root * dist\n\n\t# Try files\n\t" + caddyTryFiles + "\n\n\thandle_errors {\n"
	p := &plan.BuildPlan{Steps: []plan.Step{{Name: "packages:caddy"}, {Name: "build", Assets: map[string]string{"Caddyfile": caddy}}}}
	if err := withSPAFallback(p); err != nil {
		t.Fatal(err)
	}
	got := p.Steps[1].Assets["Caddyfile"]
	if !strings.Contains(got, "\t"+caddyTryFilesSPA+"\n") {
		t.Fatalf("fallback not added:\n%s", got)
	}
	// A second pass, or a Staticfile that already turned it on, changes nothing.
	if err := withSPAFallback(p); err != nil || p.Steps[1].Assets["Caddyfile"] != got {
		t.Fatalf("not idempotent: %v\n%s", err, p.Steps[1].Assets["Caddyfile"])
	}

	own := &plan.BuildPlan{Steps: []plan.Step{{Name: "build", Assets: map[string]string{"Caddyfile": ":80 {\n\treverse_proxy app:3000\n}\n"}}}}
	if err := withSPAFallback(own); err == nil {
		t.Fatal("a Caddyfile without try_files was changed")
	}
	if err := withSPAFallback(&plan.BuildPlan{}); err == nil {
		t.Fatal("a plan without a Caddyfile was accepted")
	}
}

// TestStaticPlan runs Railpack itself: a repository that Railpack would build as a Node app is
// served as files from the chosen directory, and the config file stays out of the source.
func TestStaticPlan(t *testing.T) {
	if testing.Short() {
		t.Skip("resolves Caddy's version like a real build")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"name":"x","scripts":{"start":"node server.js"}}`)
	write("site/index.html", "<h1>hi</h1>")

	root, err := staticRoot(dir, "site")
	if err != nil {
		t.Fatal(err)
	}
	cfg, cleanup, err := staticfileConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("the config file was written into the source: %v", entries)
	}

	app, err := rpapp.NewApp(dir)
	if err != nil {
		t.Fatal(err)
	}
	write("railpack.json", `{"provider":"node"}`)
	env := staticEnv(map[string]string{"RAILPACK_CONFIG_FILE": "railpack.json"}, root)
	res, err := core.GenerateBuildPlan(app, rpapp.NewEnvironment(&env), &core.GenerateBuildPlanOptions{ConfigFilePath: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success || res.Plan == nil {
		t.Fatalf("no plan: %+v", res.Logs)
	}
	noise := 0
	for _, l := range res.Logs {
		if staticNoise(l.Msg) {
			noise++
		}
	}
	if noise != 2 {
		t.Errorf("Railpack's config file messages changed (%d matched): %+v", noise, res.Logs)
	}
	if !strings.HasPrefix(res.Plan.Deploy.StartCmd, "caddy run") {
		t.Fatalf("start command %q, want Caddy", res.Plan.Deploy.StartCmd)
	}
	var caddyfile string
	for _, s := range res.Plan.Steps {
		if c, ok := s.Assets["Caddyfile"]; ok {
			caddyfile = c
		}
	}
	if !strings.Contains(caddyfile, "root * site") || !strings.Contains(caddyfile, caddyTryFiles+"\n") {
		t.Fatalf("Caddyfile does not serve site/ without a fallback:\n%s", caddyfile)
	}
	if err := withSPAFallback(res.Plan); err != nil {
		t.Fatalf("Railpack's Caddyfile no longer has the try_files line: %v", err)
	}
}
