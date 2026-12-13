package model

import "testing"

func TestPrivateGitHost(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.5": true, "10.0.0.2": true, "172.21.0.4": true, "127.0.0.1": true, "::1": true, "[fd00::1]": true,
		"fe80::1": true, "localhost": true, "gitea": true, "git.lan": true, "nas.local": true, "git.home.arpa": true,
		"git.corp.internal": true, "8.8.8.8": false, "gitlab.com": false, "git.example.com": false, "lan.example.com": false, "": false,
	} {
		if got := PrivateGitHost(host); got != want {
			t.Errorf("PrivateGitHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestNormalizeRepoURLPlainHTTP(t *testing.T) {
	for in, ok := range map[string]bool{
		"http://192.168.1.5:3000/acme/app.git": true,
		"http://gitea.lan/acme/app":            true,
		"http://git.example.com/acme/app":      false,
		"http://user:pass@gitea.lan/acme/app":  false,
		"https://gitlab.com/group/sub/app.git": true,
	} {
		if _, err := NormalizeRepoURL(in); (err == nil) != ok {
			t.Errorf("NormalizeRepoURL(%q): err=%v, want ok=%v", in, err, ok)
		}
	}
}

func TestValidateStaticBuilder(t *testing.T) {
	for dir, ok := range map[string]bool{
		"": true, "public": true, "docs/site": true, "./dist": true, "site.v2/out_1": true, "çıktı": true,
		"../etc": false, "site/../../x": false, "..": false, "/srv": false,
		"site\nroot * /": false, "a b": false, "{env.HOME}": false, "site}": false, "x#y": false, `x"y`: false, "x\ty": false,
	} {
		c := ServiceConfig{Build: BuildConfig{Builder: BuilderStatic, StaticDir: dir, SPAFallback: true}}
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("staticDir %q: err = %v, want ok %v", dir, err, ok)
		}
	}
}
