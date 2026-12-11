package server

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"sort"
	"sync"

	"github.com/go-chi/chi/v5"
	"go.yaml.in/yaml/v4"

	"github.com/tayfunerbilen/servera/internal/compose"
	catalogfiles "github.com/tayfunerbilen/servera/templates"
)

// Stacks, or templates, are ready-made projects (ADR 0030): self-hosted apps people deploy as they
// are, each with the databases it needs. Each is a Compose file in templates/<key>/ (ADR 0040),
// created through the Compose importer, so a template makes exactly what importing its file
// would; its services are ordinary services afterwards.
type Stack struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Icon names the mark of the template's apps (their services keep it); the mark itself is
	// GET /stacks/{key}/icon.svg, drawn as Mark says.
	Icon     string         `json:"icon"`
	Mark     StackMark      `json:"mark"`
	Category string         `json:"category"`
	Website  string         `json:"website"`
	License  string         `json:"license"`
	Services []StackService `json:"services"`
	// content is the Compose file.
	content string
}

// StackMark says how a template's icon is drawn: a one-colour mark in Color (a CSS colour), or a
// full-colour logo as it is.
type StackMark struct {
	Color string `json:"color,omitempty"`
	Full  bool   `json:"full,omitempty"`
}

// StackService is what one service of a template becomes, for the catalog's listing.
type StackService struct {
	Ref      string `json:"ref"` // its Compose name
	Name     string `json:"name"`
	Image    string `json:"image,omitempty"`
	Database string `json:"database,omitempty"` // a database template key
	Version  string `json:"version,omitempty"`
	Port     int    `json:"port,omitempty"`
	Domain   bool   `json:"domain,omitempty"`
}

// stackMeta is a template's x-servera.
type stackMeta struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Category    string `yaml:"category"`
	Website     string `yaml:"website"`
	License     string `yaml:"license"`
	Icon        struct {
		ID    string `yaml:"id"`
		Color string `yaml:"color"`
		Full  bool   `yaml:"full"`
	} `yaml:"icon"`
}

var (
	stacksOnce sync.Once
	stackList  []Stack
	stackErrs  []error
)

// loadedStacks is the catalog, read from the embedded templates once.
func loadedStacks() ([]Stack, []error) {
	stacksOnce.Do(func() { stackList, stackErrs = loadStacks(catalogfiles.Files) })
	return stackList, stackErrs
}

// loadStacks reads every templates/<key>/compose.yaml; a template that does not load is left out,
// with why (its unit test fails first).
func loadStacks(fsys fs.FS) ([]Stack, []error) {
	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, []error{err}
	}
	var out []Stack
	var errs []error
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		st, err := loadStack(fsys, d.Name())
		if err != nil {
			errs = append(errs, fmt.Errorf("template %s: %w", d.Name(), err))
			continue
		}
		out = append(out, st)
	}
	sort.SliceStable(out, func(i, j int) bool { return stackOrder(out[i].Key) < stackOrder(out[j].Key) })
	return out, errs
}

// stackOrder keeps the first templates where people know them; the rest follow by name.
func stackOrder(key string) string {
	first := []string{"n8n", "uptime-kuma", "umami", "metabase", "gitea", "ghost", "directus", "glitchtip"}
	for i, k := range first {
		if k == key {
			return fmt.Sprintf("0%02d", i)
		}
	}
	return "1" + key
}

func loadStack(fsys fs.FS, key string) (Stack, error) {
	raw, err := fs.ReadFile(fsys, path.Join(key, "compose.yaml"))
	if err != nil {
		return Stack{}, err
	}
	var top struct {
		Meta stackMeta `yaml:"x-servera"`
	}
	if err := yaml.Unmarshal(raw, &top); err != nil {
		return Stack{}, err
	}
	m := top.Meta
	st := Stack{Key: key, Name: m.Name, Description: m.Description, Category: m.Category, Website: m.Website,
		License: m.License, Icon: m.Icon.ID, Mark: StackMark{Color: m.Icon.Color, Full: m.Icon.Full}, content: string(raw)}
	if st.Icon == "" {
		st.Icon = key
	}
	plan, err := planStack(context.Background(), st, nil)
	if err != nil {
		return Stack{}, err
	}
	// The apps on a domain first (the first is the app people open), then private ones such as a
	// model server, then their databases, as the listing names them.
	rank := func(sv compose.Service) int {
		switch {
		case sv.Managed:
			return 2
		case sv.Public != "domain":
			return 1
		}
		return 0
	}
	for r := range 3 {
		for _, sv := range plan.Services {
			if rank(sv) != r {
				continue
			}
			name := sv.Title
			if name == "" {
				name = sv.Name
			}
			st.Services = append(st.Services, StackService{Ref: sv.Name, Name: name, Image: sv.Image, Database: sv.Database,
				Version: sv.Version, Port: sv.Port, Domain: sv.Public == "domain"})
		}
	}
	return st, nil
}

// planStack plans a template's file with its secrets filled in (new ones, unless given).
func planStack(ctx context.Context, st Stack, values map[string]string) (*compose.Plan, error) {
	if values == nil {
		var err error
		if values, err = stackSecrets(ctx, st); err != nil {
			return nil, err
		}
	}
	return compose.Parse(ctx, []byte(st.content), values, compose.Options{Offered: offeredVersions})
}

// stackSecrets are new values for a template's variables without a default: its secrets.
func stackSecrets(ctx context.Context, st Stack) (map[string]string, error) {
	plan, err := compose.Parse(ctx, []byte(st.content), nil, compose.Options{Offered: offeredVersions})
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, v := range plan.Variables {
		if v.Default == "" {
			values[v.Name] = password(32)
		}
	}
	return values, nil
}

// offeredVersions lists the versions a database template offers.
func offeredVersions(t string) []string {
	if tpl, ok := templateByKey(t); ok {
		return tpl.Versions
	}
	return nil
}

func stackByKey(key string) (Stack, bool) {
	list, _ := loadedStacks()
	for _, st := range list {
		if st.Key == key {
			return st, true
		}
	}
	return Stack{}, false
}

// GET /stacks: the templates a project can start from.
func (s *Server) listStacks(w http.ResponseWriter, r *http.Request) {
	list, _ := loadedStacks()
	if list == nil {
		list = []Stack{}
	}
	writeJSON(w, http.StatusOK, list)
}

// stackKey is the shape of a template's directory name.
var stackKey = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// GET /stacks/{key}/icon.svg: a template's mark. It is drawn from the dashboard's origin, so it is
// served as an image that can run nothing even when opened on its own.
func (s *Server) stackIcon(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if !stackKey.MatchString(key) {
		s.fail(w, ErrNotFound)
		return
	}
	svg, err := fs.ReadFile(catalogfiles.Files, key+"/icon.svg")
	if err != nil {
		s.fail(w, ErrNotFound)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(svg)
}

// POST /projects/{projectID}/stacks/{key}: create a template's services in the project, wired
// together, with new secrets, and deploy them in every environment. Answers the services, the
// apps first.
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
	values, err := stackSecrets(r.Context(), st)
	if err != nil {
		s.fail(w, err)
		return
	}
	pv, err := s.planCompose(r.Context(), composeRequest{Content: st.content, Values: values}, existing)
	if err != nil {
		s.fail(w, fmt.Errorf("template %s: %w", st.Key, err))
		return
	}
	created, err := s.createPlanned(r.Context(), p, pv, existing, plannedOptions{Icon: st.Icon, Prefix: st.Name})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, &p.ID, "stack.create", "project", &p.ID, map[string]string{"stack": st.Key})
	// In the template's own order: the app on its domain first, then private apps, then databases.
	out := slices.Clone(created)
	at := func(sv Service) int {
		for i, ss := range st.Services {
			if ss.Name == sv.Name {
				return i
			}
		}
		if sv.Kind == "database" {
			return len(st.Services) + 1
		}
		return len(st.Services)
	}
	slices.SortStableFunc(out, func(a, b Service) int { return at(a) - at(b) })
	writeJSON(w, http.StatusCreated, out)
}
