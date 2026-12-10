package server

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/tayfunerbilen/servera/internal/model"
)

// Stacks are ready-made projects (ADR 0030): self-hosted apps people deploy as they are, each with
// the database it needs, wired together by references and given a domain. A stack is created in
// one step, like a database template, and its services are ordinary services afterwards.
type Stack struct {
	Key         string         `json:"key"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Icon        string         `json:"icon"`
	Category    string         `json:"category"`
	Website     string         `json:"website"`
	License     string         `json:"license"`
	Services    []StackService `json:"services"`
}

// StackService is one service of a stack: an image, or a database template.
type StackService struct {
	// Ref names the service within the stack: ${{@ref.VAR}} in another service's variables
	// becomes a reference to it, by the slug it gets.
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	Image    string `json:"image,omitempty"`
	Database string `json:"database,omitempty"` // a database template key
	Version  string `json:"version,omitempty"`  // the database's version, when not the newest
	Port     int    `json:"port,omitempty"`
	Volume   string `json:"volume,omitempty"` // mount path of the app's own volume
	Domain   bool   `json:"domain,omitempty"` // gets a generated domain
	// Variables may hold ${{secret}} (a new random secret) and ${{@ref.VAR}} (another service's
	// variable); ${{VAR}} and ${{SERVERA_…}} keep their usual meaning.
	Variables map[string]string `json:"variables,omitempty"`
	// Settings are server settings a Postgres database starts with (name=value), added to its
	// start command as -c options, for apps that need more than the defaults. They stay in the
	// service's start command, where they can be changed like any other.
	Settings []string `json:"settings,omitempty"`
}

var stacks = []Stack{
	{
		Key: "n8n", Name: "n8n", Icon: "n8n", Category: "Automation", License: "Sustainable Use License",
		Website: "https://n8n.io", Description: "Workflow automation with 400+ integrations, on Postgres.",
		Services: []StackService{
			{Ref: "app", Name: "n8n", Image: "n8nio/n8n:latest", Port: 5678, Volume: "/home/node/.n8n", Domain: true, Variables: map[string]string{
				"DB_TYPE":                               "postgresdb",
				"DB_POSTGRESDB_HOST":                    "${{@db.PGHOST}}",
				"DB_POSTGRESDB_PORT":                    "${{@db.PGPORT}}",
				"DB_POSTGRESDB_DATABASE":                "${{@db.PGDATABASE}}",
				"DB_POSTGRESDB_USER":                    "${{@db.PGUSER}}",
				"DB_POSTGRESDB_PASSWORD":                "${{@db.PGPASSWORD}}",
				"N8N_ENCRYPTION_KEY":                    "${{secret}}",
				"N8N_PORT":                              "5678",
				"N8N_PROTOCOL":                          "https",
				"N8N_HOST":                              "${{SERVERA_PUBLIC_DOMAIN}}",
				"WEBHOOK_URL":                           "https://${{SERVERA_PUBLIC_DOMAIN}}/",
				"N8N_RUNNERS_ENABLED":                   "true",
				"N8N_DIAGNOSTICS_ENABLED":               "false",
				"GENERIC_TIMEZONE":                      "UTC",
				"N8N_SECURE_COOKIE":                     "true",
				"N8N_ENFORCE_SETTINGS_FILE_PERMISSIONS": "true",
			}},
			{Ref: "db", Name: "Postgres", Database: "postgres"},
		},
	},
	{
		Key: "uptime-kuma", Name: "Uptime Kuma", Icon: "uptimekuma", Category: "Monitoring", License: "MIT",
		Website: "https://uptime.kuma.pet", Description: "Uptime monitoring and status pages for your sites and services.",
		Services: []StackService{
			{Ref: "app", Name: "Uptime Kuma", Image: "louislam/uptime-kuma:1", Port: 3001, Volume: "/app/data", Domain: true},
		},
	},
	{
		Key: "umami", Name: "Umami", Icon: "umami", Category: "Analytics", License: "MIT",
		Website: "https://umami.is", Description: "Privacy-friendly web analytics, a Google Analytics alternative, on Postgres.",
		Services: []StackService{
			{Ref: "app", Name: "Umami", Image: "ghcr.io/umami-software/umami:postgresql-latest", Port: 3000, Domain: true, Variables: map[string]string{
				"DATABASE_URL": "${{@db.DATABASE_URL}}",
				"APP_SECRET":   "${{secret}}",
			}},
			{Ref: "db", Name: "Postgres", Database: "postgres"},
		},
	},
	{
		Key: "metabase", Name: "Metabase", Icon: "metabase", Category: "Analytics", License: "AGPL-3.0",
		Website: "https://www.metabase.com", Description: "Business intelligence: dashboards and questions over your databases.",
		Services: []StackService{
			{Ref: "app", Name: "Metabase", Image: "metabase/metabase:latest", Port: 3000, Domain: true, Variables: map[string]string{
				"MB_DB_TYPE":   "postgres",
				"MB_DB_DBNAME": "${{@db.PGDATABASE}}",
				"MB_DB_PORT":   "${{@db.PGPORT}}",
				"MB_DB_USER":   "${{@db.PGUSER}}",
				"MB_DB_PASS":   "${{@db.PGPASSWORD}}",
				"MB_DB_HOST":   "${{@db.PGHOST}}",
				"MB_SITE_URL":  "https://${{SERVERA_PUBLIC_DOMAIN}}",
			}},
			{Ref: "db", Name: "Postgres", Database: "postgres"},
		},
	},
	{
		Key: "gitea", Name: "Gitea", Icon: "gitea", Category: "Developer tools", License: "MIT",
		Website: "https://about.gitea.com", Description: "Git hosting with pull requests, issues and CI, on Postgres.",
		Services: []StackService{
			{Ref: "app", Name: "Gitea", Image: "gitea/gitea:1", Port: 3000, Volume: "/data", Domain: true, Variables: map[string]string{
				"GITEA__database__DB_TYPE":        "postgres",
				"GITEA__database__HOST":           "${{@db.PGHOST}}:${{@db.PGPORT}}",
				"GITEA__database__NAME":           "${{@db.PGDATABASE}}",
				"GITEA__database__USER":           "${{@db.PGUSER}}",
				"GITEA__database__PASSWD":         "${{@db.PGPASSWORD}}",
				"GITEA__server__ROOT_URL":         "https://${{SERVERA_PUBLIC_DOMAIN}}/",
				"GITEA__server__DOMAIN":           "${{SERVERA_PUBLIC_DOMAIN}}",
				"GITEA__server__HTTP_PORT":        "3000",
				"GITEA__security__SECRET_KEY":     "${{secret}}",
				"GITEA__security__INTERNAL_TOKEN": "${{secret}}",
			}},
			{Ref: "db", Name: "Postgres", Database: "postgres"},
		},
	},
	{
		Key: "ghost", Name: "Ghost", Icon: "ghost", Category: "Publishing", License: "MIT",
		Website: "https://ghost.org", Description: "Publishing for blogs and newsletters, on MySQL 8.4.",
		Services: []StackService{
			{Ref: "app", Name: "Ghost", Image: "ghost:6", Port: 2368, Volume: "/var/lib/ghost/content", Domain: true, Variables: map[string]string{
				"url":                            "https://${{SERVERA_PUBLIC_DOMAIN}}",
				"database__client":               "mysql",
				"database__connection__host":     "${{@db.MYSQLHOST}}",
				"database__connection__port":     "${{@db.MYSQLPORT}}",
				"database__connection__user":     "${{@db.MYSQLUSER}}",
				"database__connection__password": "${{@db.MYSQLPASSWORD}}",
				"database__connection__database": "${{@db.MYSQLDATABASE}}",
			}},
			{Ref: "db", Name: "MySQL", Database: "mysql", Version: "8.4"},
		},
	},
	{
		Key: "directus", Name: "Directus", Icon: "directus", Category: "Content", License: "BSL-1.1",
		Website: "https://directus.io", Description: "A headless CMS and data studio over Postgres, with a REST and GraphQL API.",
		Services: []StackService{
			{Ref: "app", Name: "Directus", Image: "directus/directus:11", Port: 8055, Volume: "/directus/uploads", Domain: true, Variables: map[string]string{
				"SECRET":               "${{secret}}",
				"DB_CLIENT":            "pg",
				"DB_CONNECTION_STRING": "${{@db.DATABASE_URL}}",
				"PUBLIC_URL":           "https://${{SERVERA_PUBLIC_DOMAIN}}",
				"ADMIN_EMAIL":          "admin@example.com",
				"ADMIN_PASSWORD":       "${{secret}}",
			}},
			{Ref: "db", Name: "Postgres", Database: "postgres"},
		},
	},
	{
		Key: "glitchtip", Name: "GlitchTip", Icon: "glitchtip", Category: "Monitoring", License: "MIT",
		Website: "https://glitchtip.com", Description: "Error tracking that works with Sentry's SDKs, with uptime monitoring, on Postgres and Redis.",
		Services: []StackService{
			// all_in_one runs the background worker inside the web process, so one service is
			// enough. Self-signup closes once the first account exists.
			{Ref: "app", Name: "GlitchTip", Image: "glitchtip/glitchtip:7", Port: 8000, Volume: "/code/uploads", Domain: true, Variables: map[string]string{
				"SERVER_ROLE":              "all_in_one",
				"DATABASE_URL":             "${{@db.DATABASE_URL}}",
				"VALKEY_URL":               "${{@cache.REDIS_URL}}",
				"SECRET_KEY":               "${{secret}}",
				"GLITCHTIP_DOMAIN":         "https://${{SERVERA_PUBLIC_DOMAIN}}",
				"DEFAULT_FROM_EMAIL":       "glitchtip@${{SERVERA_PUBLIC_DOMAIN}}",
				"EMAIL_URL":                "consolemail://",
				"ENABLE_USER_REGISTRATION": "False",
			}},
			// GlitchTip's tables are partitioned and take more locks than Postgres's default pool
			// holds; its install guide requires 512.
			{Ref: "db", Name: "Postgres", Database: "postgres", Settings: []string{"max_locks_per_transaction=512"}},
			{Ref: "cache", Name: "Redis", Database: "valkey"},
		},
	},
}

func stackByKey(key string) (Stack, bool) {
	for _, st := range stacks {
		if st.Key == key {
			return st, true
		}
	}
	return Stack{}, false
}

var (
	stackSecretRe = regexp.MustCompile(`\$\{\{\s*secret\s*\}\}`)
	stackRefRe    = regexp.MustCompile(`\$\{\{\s*@([a-z0-9-]+)\.`)
)

// stackValue turns a stack variable into a service variable: a new secret for each ${{secret}},
// and the slug the referenced service got for each ${{@ref.
func stackValue(v string, slugs map[string]string) string {
	v = stackSecretRe.ReplaceAllStringFunc(v, func(string) string { return password(32) })
	return stackRefRe.ReplaceAllStringFunc(v, func(m string) string {
		ref := stackRefRe.FindStringSubmatch(m)[1]
		return "${{" + slugs[ref] + "."
	})
}

// GET /stacks: the stacks a project can start from.
func (s *Server) listStacks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, stacks)
}

// POST /projects/{projectID}/stacks/{key}: create a stack's services in the project, wired
// together, and deploy them in every environment. Answers the services, the app first.
func (s *Server) createStack(w http.ResponseWriter, r *http.Request) {
	p, err := s.projectFromURL(r, "member")
	if err != nil {
		s.fail(w, err)
		return
	}
	st, ok := stackByKey(chi.URLParam(r, "key"))
	if !ok {
		s.fail(w, ErrNotFound)
		return
	}
	existing, err := s.store.ListServices(r.Context(), p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Placed beside what the project has, laid out as an import is: the app above its database.
	var nodes []layoutNode
	var edges [][2]string
	for _, ss := range st.Services {
		nodes = append(nodes, layoutNode{ID: ss.Ref, Name: ss.Name, Database: ss.Database != ""})
		for _, v := range ss.Variables {
			for _, m := range stackRefRe.FindAllStringSubmatch(v, -1) {
				edges = append(edges, [2]string{ss.Ref, m[1]})
			}
		}
	}
	layout := layeredLayout(nodes, edges)
	offsetX := 0.0
	for _, sv := range existing {
		offsetX = max(offsetX, sv.CanvasX+layoutColumn)
	}

	// Databases first: their slugs are what the apps' references name.
	slugs := map[string]string{}
	created := map[string]Service{}
	order := make([]StackService, 0, len(st.Services))
	for _, ss := range st.Services {
		if ss.Database != "" {
			order = append(order, ss)
		}
	}
	for _, ss := range st.Services {
		if ss.Database == "" {
			order = append(order, ss)
		}
	}
	names := map[string]bool{}
	for _, sv := range existing {
		names[strings.ToLower(sv.Name)] = true
	}
	for _, ss := range order {
		pos := layout[ss.Ref]
		name := ss.Name
		if names[strings.ToLower(name)] {
			name = st.Name + " " + ss.Name // a second "Postgres" says whose it is
		}
		names[strings.ToLower(name)] = true
		ns := NewService{ProjectID: p.ID, Name: name, Kind: "app", CanvasX: offsetX + pos[0], CanvasY: pos[1]}
		if ss.Database != "" {
			t, ok := templateByKey(ss.Database)
			if !ok {
				s.fail(w, fmt.Errorf("stack %s: unknown database %q", st.Key, ss.Database))
				return
			}
			ns.Kind, ns.Template, ns.Icon, ns.VolumeMount = "database", t.Key, t.Icon, t.MountPath
			// The slug the store will give, so the template's own references name it.
			slug := nextSlug(model.Slugify(name), existing, created)
			cfg, vars, err := s.instantiate(t, ss.Version, slug, "")
			if err != nil {
				s.fail(w, err)
				return
			}
			for _, setting := range ss.Settings {
				cfg.Deploy.StartCommand += " -c " + setting
			}
			ns.Config, ns.Variables = cfg, vars
		} else {
			ns.Icon = st.Icon
			ns.Config.Source = model.SourceConfig{Type: model.SourceImage, Image: ss.Image}
			ns.Config.Networking.Port = ss.Port
			ns.VolumeMount = ss.Volume
			ns.Variables = map[string]string{}
			for k, v := range ss.Variables {
				ns.Variables[k] = stackValue(v, slugs)
			}
		}
		if err := ns.Config.Validate(); err != nil {
			s.fail(w, fmt.Errorf("stack %s: %w", st.Key, err))
			return
		}
		sv, err := s.store.CreateService(r.Context(), ns)
		if err != nil {
			s.fail(w, err)
			return
		}
		slugs[ss.Ref] = sv.Slug
		created[ss.Ref] = sv
	}

	envs, err := s.store.ListEnvironments(r.Context(), p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, ss := range order {
		sv := created[ss.Ref]
		for _, e := range envs {
			if ss.Domain && s.cfg.BaseDomain != "" {
				label := sv.Slug + "-" + p.Slug
				if e.Slug != "production" {
					label += "-" + e.Slug
				}
				if len(label) > 63 {
					label = strings.Trim(label[:63], "-")
				}
				if _, err := s.store.CreateDomain(r.Context(), sv.ID, e.ID, label+"."+s.cfg.BaseDomain, "generated", nil); err != nil {
					s.log.Warn("stack: generated domain", "service", sv.Name, "err", err)
				}
			}
			if _, err := s.enqueueDeployment(r.Context(), sv.ID, e.ID, "create", nil); err != nil {
				s.log.Warn("stack: initial deploy", "service", sv.Name, "err", err)
			}
		}
	}
	s.hub.PushAll(r.Context())
	s.audit(r, &p.ID, "stack.create", "project", &p.ID, map[string]string{"stack": st.Key})
	out := []Service{}
	for _, ss := range st.Services {
		out = append(out, created[ss.Ref])
	}
	writeJSON(w, http.StatusCreated, out)
}

// nextSlug is the slug the store gives a new service (store.go uniqueSlug): its own, or with a
// number when the project has it already.
func nextSlug(slug string, existing []Service, created map[string]Service) string {
	taken := map[string]bool{}
	for _, sv := range existing {
		taken[sv.Slug] = true
	}
	for _, sv := range created {
		taken[sv.Slug] = true
	}
	if !taken[slug] {
		return slug
	}
	for i := 2; ; i++ {
		if c := fmt.Sprintf("%s-%d", slug, i); !taken[c] {
			return c
		}
	}
}
