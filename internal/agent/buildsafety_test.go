package agent

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tayfunerbilen/servera/internal/protocol"
)

func TestRemoveEscapingSymlinks(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "src")
	secret := filepath.Join(base, "secret")
	must(t, os.MkdirAll(filepath.Join(root, "sub"), 0o755))
	must(t, os.WriteFile(secret, []byte("node secret"), 0o600))
	must(t, os.WriteFile(filepath.Join(root, "package.json"), []byte("{}"), 0o644))

	links := map[string]string{
		"inside":      "package.json",        // stays
		"sub/up":      "..",                  // the source root itself: stays
		"Procfile":    secret,                // absolute, outside: removed
		"sub/rel":     "../../secret",        // relative, outside: removed
		"sub/via":     "up/../secret",        // through another link, outside: removed
		"hosts":       "/etc/hosts",          // node file: removed
		"dangling":    "/app/node_modules/x", // nothing to read: stays
		"sub/sibling": "../inside",           // chain inside: stays
	}
	for name, target := range links {
		must(t, os.Symlink(target, filepath.Join(root, name)))
	}
	removed, err := removeEscapingSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(sorted(removed), ",")
	if want := "Procfile,hosts,sub/rel,sub/via"; got != want {
		t.Fatalf("removed %s, want %s", got, want)
	}
	for _, keep := range []string{"inside", "sub/up", "dangling", "sub/sibling"} {
		if _, err := os.Lstat(filepath.Join(root, keep)); err != nil {
			t.Errorf("%s should stay: %v", keep, err)
		}
	}

	// A root directory that is a symlink out of the source is refused.
	must(t, os.Symlink(base, filepath.Join(root, "escape")))
	if _, err := containedPath(root, "escape"); err == nil {
		t.Error("containedPath followed a symlink out of the source")
	}
	if p, err := containedPath(root, "../../sub"); err != nil || p != filepath.Join(root, "sub") {
		t.Errorf("containedPath(../../sub) = %q, %v; want the sub directory", p, err)
	}
}

func TestCredentialScope(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/app.git":    "https://github.com/acme/",
		"https://gitlab.example.com/g/p.git": "https://gitlab.example.com/g/",
		"https://u:p@github.com/acme/app":    "",
		"http://github.com/acme/app":         "",
		"https://github.com/":                "",
		// Plain HTTP only to a Git server on a private network (ADR 0044).
		"http://192.168.1.5:3000/acme/app.git": "http://192.168.1.5:3000/acme/",
		"http://gitea.lan/acme/app.git":        "http://gitea.lan/acme/",
		"http://gitea:3000/acme/app.git":       "http://gitea:3000/acme/",
		"http://8.8.8.8/acme/app.git":          "",
		"http://git.example.com/acme/app.git":  "",
	} {
		got, ok := credentialScope(in)
		if got != want || ok != (want != "") {
			t.Errorf("credentialScope(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestIsolateCacheMounts(t *testing.T) {
	in := "FROM node\n" +
		"RUN --mount=type=cache,target=/root/.npm npm ci\n" +
		"RUN --mount=type=cache,id=shared,target=/x --mount=type=secret,id=TOKEN make\n" +
		"RUN --mount=type=bind,source=.,target=/src true\n"
	want := "FROM node\n" +
		"RUN --mount=type=cache,target=/root/.npm,id=servera-svc/root/.npm npm ci\n" +
		"RUN --mount=type=cache,id=servera-svc/shared,target=/x --mount=type=secret,id=TOKEN make\n" +
		"RUN --mount=type=bind,source=.,target=/src true\n"
	if got := string(isolateCacheMounts([]byte(in), "servera-svc")); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestGitAuthScope runs real git against a TLS server and checks that the credential is sent
// to the repository owner's namespace only, and that non-HTTPS remotes are refused.
func TestGitAuthScope(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	var mu sync.Mutex
	auth := map[string]string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth[strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")[0]] = r.Header.Get("Authorization")
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")

	args := gitAuthArgs(protocol.BuildRequest{RepoURL: srv.URL + "/acme/app.git", GitToken: "tok"})
	for _, repo := range []string{srv.URL + "/acme/app.git", srv.URL + "/acme/lib.git", srv.URL + "/evil/app.git"} {
		_ = exec.Command("git", append(args, "ls-remote", repo)...).Run()
	}
	mu.Lock()
	defer mu.Unlock()
	if auth["acme"] == "" {
		t.Error("credential not sent to the repository owner")
	}
	if auth["evil"] != "" {
		t.Error("credential sent to another owner")
	}

	out, err := exec.Command("git", append(args, "ls-remote", "file://"+t.TempDir())...).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "not allowed") {
		t.Errorf("file:// remote not refused: %v %s", err, out)
	}
}

// TestGitAuthPrivateHTTP runs real git against a plain HTTP server on loopback, as a Gitea on a
// private network would answer: the protocol is allowed and the provider's username is sent; a
// public address over HTTP is never allowed.
func TestGitAuthPrivateHTTP(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	var mu sync.Mutex
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r.Header.Get("Authorization")
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	repo := srv.URL + "/acme/app.git" // http://127.0.0.1:port
	args := gitAuthArgs(protocol.BuildRequest{RepoURL: repo, GitToken: "tok", GitUser: "oauth2"})
	_ = exec.Command("git", append(args, "ls-remote", repo)...).Run()
	mu.Lock()
	defer mu.Unlock()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:tok"))
	if got != want {
		t.Errorf("Authorization = %q, want %q", got, want)
	}
	public := gitAuthArgs(protocol.BuildRequest{RepoURL: "http://git.example.com/acme/app.git", GitToken: "tok"})
	if strings.Contains(strings.Join(public, " "), "protocol.http.allow") || strings.Contains(strings.Join(public, " "), "extraHeader") {
		t.Errorf("a public http:// remote got the protocol or the credential: %v", public)
	}
	def := gitAuthArgs(protocol.BuildRequest{RepoURL: "https://github.com/acme/app.git", GitToken: "tok"})
	if !strings.Contains(strings.Join(def, " "), base64.StdEncoding.EncodeToString([]byte("x-access-token:tok"))) {
		t.Errorf("without GitUser the credential is not GitHub's: %v", def)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
