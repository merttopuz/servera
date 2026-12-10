package server

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Every stack wires only what exists: references to services of the stack and to variables their
// database template sets, databases Servera offers, in an offered version.
func TestStacksAreWired(t *testing.T) {
	varRef := regexp.MustCompile(`\$\{\{\s*@([a-z0-9-]+)\.([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)
	seen := map[string]bool{}
	for _, st := range stacks {
		if seen[st.Key] || st.Name == "" || st.Description == "" || st.Icon == "" || st.License == "" {
			t.Errorf("%s: key, name, description, icon and licence are required, once", st.Key)
		}
		seen[st.Key] = true
		refs := map[string]StackService{}
		apps := 0
		for _, ss := range st.Services {
			refs[ss.Ref] = ss
			if ss.Database == "" {
				apps++
				if ss.Image == "" || ss.Port == 0 {
					t.Errorf("%s/%s: an app needs an image and its port", st.Key, ss.Ref)
				}
			}
		}
		if apps == 0 || !st.Services[0].Domain {
			t.Errorf("%s: the first service is the app, with a domain", st.Key)
		}
		for _, ss := range st.Services {
			if ss.Database != "" {
				tpl, ok := templateByKey(ss.Database)
				if !ok {
					t.Errorf("%s/%s: no database template %q", st.Key, ss.Ref, ss.Database)
					continue
				}
				if ss.Version != "" && !slices.Contains(tpl.Versions, ss.Version) {
					t.Errorf("%s/%s: %s %s is not offered (%v)", st.Key, ss.Ref, ss.Database, ss.Version, tpl.Versions)
				}
			}
			if len(ss.Settings) > 0 && ss.Database != "postgres" {
				t.Errorf("%s/%s: settings are for Postgres databases only", st.Key, ss.Ref)
			}
			for _, setting := range ss.Settings {
				if !stackSetting.MatchString(setting) {
					t.Errorf("%s/%s: setting %q is not name=value", st.Key, ss.Ref, setting)
				}
			}
			for k, v := range ss.Variables {
				for _, m := range varRef.FindAllStringSubmatch(v, -1) {
					target, ok := refs[m[1]]
					if !ok {
						t.Errorf("%s/%s: %s references unknown service @%s", st.Key, ss.Ref, k, m[1])
						continue
					}
					if target.Database == "" {
						continue
					}
					tpl, _ := templateByKey(target.Database)
					if _, ok := tpl.variables("db")[m[2]]; !ok {
						t.Errorf("%s/%s: %s references %s.%s, which the %s template does not set", st.Key, ss.Ref, k, m[1], m[2], target.Database)
					}
				}
			}
		}
	}
}

// stackSetting is a Postgres setting a stack may start its database with: a lowercase name and a
// plain value, without spaces or quotes, so it stays one -c option in the start command.
var stackSetting = regexp.MustCompile(`^[a-z_.]+=[A-Za-z0-9_.]+$`)

func TestStackValue(t *testing.T) {
	slugs := map[string]string{"db": "postgres-2"}
	got := stackValue("${{@db.PGHOST}}:${{ @db.PGPORT }}", slugs)
	if got != "${{postgres-2.PGHOST}}:${{postgres-2.PGPORT }}" {
		t.Errorf("refs: %q", got)
	}
	a, b := stackValue("${{secret}}", slugs), stackValue("${{ secret }}", slugs)
	if len(a) != 32 || a == b || strings.Contains(a, "{") {
		t.Errorf("secrets must be new and 32 characters: %q %q", a, b)
	}
	if v := stackValue("https://${{SERVERA_PUBLIC_DOMAIN}}/", slugs); v != "https://${{SERVERA_PUBLIC_DOMAIN}}/" {
		t.Errorf("other references stay: %q", v)
	}
}
