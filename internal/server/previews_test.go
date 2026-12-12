package server

import "testing"

func TestPreviewRules(t *testing.T) {
	for _, c := range []struct {
		branch, base, def string
		want              bool
	}{{"main", "main", "main", true}, {"", "main", "main", true}, {"", "dev", "main", false}, {"dev", "main", "main", false}} {
		if got := sameBranch(c.branch, c.base, c.def); got != c.want {
			t.Errorf("sameBranch(%q, %q, %q) = %v", c.branch, c.base, c.def, got)
		}
	}
	if (PreviewSettings{}).limit() != 5 || (PreviewSettings{Limit: 50}).limit() != 20 || (PreviewSettings{Limit: 2}).limit() != 2 {
		t.Error("limits")
	}
}

// A preview names its repository as GitHub's owner/name, or by its clone URL elsewhere (ADR 0045),
// and every way a service may write the same repository is the same one.
func TestRepoKey(t *testing.T) {
	for in, want := range map[string]string{
		"acme/app":                           "acme/app",
		"https://github.com/Acme/App.git":    "Acme/App",
		"https://gitlab.com/g/sub/app.git":   "https://gitlab.com/g/sub/app",
		"https://gitlab.com/g/sub/app":       "https://gitlab.com/g/sub/app",
		"http://gitea.lan:3000/ayse/app.git": "http://gitea.lan:3000/ayse/app",
	} {
		if got, ok := repoKey(in); !ok || got != want {
			t.Errorf("repoKey(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := repoKey("http://example.com/a/b"); ok {
		t.Error("a public plain-http address is not a repository")
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"acme/app", "https://github.com/ACME/app.git", true},
		{"https://gitlab.com/g/app.git", "https://GitLab.com/g/app", true},
		{"https://gitlab.com/g/app", "https://gitlab.com/g/other", false},
		{"acme/app", "https://gitlab.com/acme/app", false},
	} {
		if got := sameRepo(c.a, c.b); got != c.want {
			t.Errorf("sameRepo(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
