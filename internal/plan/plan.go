// Package plan reads a folder and says what Servera makes of it (ADR 0106): the apps in it, how each
// is built and started, the databases they need, and where the value of each variable comes from. It
// runs nothing, opens no connection and writes nothing: a tree of files goes in, a plan comes out.
package plan

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/servera-build/servera/internal/compose"
)

// What a folder is.
const (
	KindApp     = "app"
	KindApps    = "apps"
	KindStatic  = "static"
	KindCompose = "compose"
	KindUnclear = "unclear"
)

// Plan is what Servera makes of a folder.
type Plan struct {
	Kind string `json:"kind" enum:"app,apps,static,compose,unclear" description:"unclear: nothing in it says how to run it; problem says what is wrong."`
	// Name is the folder's, as a person would write it.
	Name      string     `json:"name"`
	Summary   string     `json:"summary" description:"What it becomes, in a few words: Next.js with Postgres."`
	Problem   string     `json:"problem,omitempty" description:"For unclear: what is wrong and what to do."`
	Compose   string     `json:"compose,omitempty" description:"The Compose file the plan follows."`
	Apps      []App      `json:"apps" nullable:"false"`
	Databases []Database `json:"databases" nullable:"false"`
	Variables []Variable `json:"variables" nullable:"false"`
	Notes     []string   `json:"notes" nullable:"false" description:"What will not work, or be lost, unless the person does something."`
	Left      []Left     `json:"left" nullable:"false" description:"What stayed behind, and why."`
	Files     int        `json:"files"`
	Bytes     int64      `json:"bytes"`

	code map[string][]string // CodeMounts
}

// App is one app of the folder.
type App struct {
	Name  string `json:"name"`
	Dir   string `json:"dir" description:"Where it is in the folder; empty is the folder itself."`
	Stack string `json:"stack" description:"What it is written with: Next.js, Django, Dockerfile."`
	// How it is built, in the words of a service's settings.
	RootDir      string            `json:"rootDir,omitempty" description:"The directory it is built in: the folder itself for an app of a workspace."`
	Builder      string            `json:"builder,omitempty" enum:"railpack,dockerfile,static," description:"Empty for an image of a Compose file."`
	Dockerfile   string            `json:"dockerfile,omitempty"`
	StaticDir    string            `json:"staticDir,omitempty"`
	Page         string            `json:"page,omitempty" description:"The only page of a website, when it is not called index.html: it is served as the front page."`
	BuildCommand string            `json:"buildCommand,omitempty"`
	Start        string            `json:"startCommand,omitempty"`
	PreDeploy    string            `json:"preDeployCommand,omitempty"`
	Port         int               `json:"port,omitempty" description:"The port it listens on when it does not read PORT."`
	Volume       string            `json:"volume,omitempty" description:"Where it keeps files that must stay."`
	Env          map[string]string `json:"env,omitempty" description:"Variables that make it build or start right."`
	Image        string            `json:"image,omitempty" description:"The image, for a service of a Compose file that is not built."`
	Answers      bool              `json:"answers" description:"It answers requests: it gets an address. A worker or a bot does not."`
	AskStart     bool              `json:"askStart,omitempty" description:"Nothing in it says how it starts: a start command is asked for."`

	front   bool            // it serves pages, not an API
	helper  bool            // it only starts other things: tools around the real apps
	dev     int             // the port it listens on while it is written, for addresses that name it
	kinds   []string        // the databases its packages talk to, the likely main one first
	lines   []envKnown      // what is known about the variables it reads
	reads   map[string]bool // every variable its sources read
	run     string          // the command that starts it when nothing else is said, for a Node app
	given   []Variable      // variables settled where the app was looked at
	scheme  string          // how its library wants an address of its database to begin
	settled []envKnown      // what its example says, where that needs to know the framework
	notes   []string
}

// Database is one database the apps share.
type Database struct {
	Kind    string   `json:"kind" enum:"postgres,mysql,mariadb,valkey,mongo" description:"The template it is made from."`
	Name    string   `json:"name"`
	Version string   `json:"version,omitempty"`
	Apps    []string `json:"apps" nullable:"false"`
	// Elsewhere says the folder's own .env names a server that is not this computer.
	Elsewhere bool `json:"elsewhere,omitempty" description:"The folder's .env already names one on another server."`
}

// Left is something that stayed behind.
type Left struct {
	Path  string `json:"path"`
	Why   string `json:"why" enum:"secret,installed,built,history,ignored,link,name"`
	Files int    `json:"files,omitempty" description:"How many files, for a folder."`
}

// envKnown is a variable an app reads, and what is known about it.
type envKnown struct {
	envLine
	file      string
	required  bool // the code stops without it
	inSource  bool // only the sources name it
	own       bool // the person has a .env of their own
	kept      bool // it has a value there, which stayed on their computer
	elsewhere bool // that value is a server that is not their computer
	ofStack   bool // what the app is written with needs it, whatever its files say
}

// Options are what the plan may rely on.
type Options struct {
	// Compose is how a Compose file is read (the versions of the databases that are offered).
	Compose compose.Options
}

// Folders in which no app of the project itself is looked for.
var notApps = map[string]bool{"test": true, "tests": true, "__tests__": true, "e2e": true, "examples": true, "example": true, "docs": true, "doc": true,
	"scripts": true, "script": true, "tools": true, "fixtures": true, "testdata": true, "infra": true, "deploy": true, "k8s": true, "terraform": true,
	"public": true, "static": true, "assets": true, "node_modules": true, "vendor": true, "migrations": true, "cypress": true, "playwright": true, "storybook": true}

// maxApps is how many apps one folder may become: more is a collection of projects, not one.
const maxApps = 8

// Make reads the folder. name is the dropped folder's own name.
func Make(name string, t *Tree, o Options) *Plan {
	p := &Plan{Name: Title(name), Apps: []App{}, Databases: []Database{}, Variables: []Variable{}, Notes: []string{}, Left: []Left{},
		Files: t.Files(), Bytes: t.Bytes()}
	if len(t.names) == 0 {
		return p.unclear("The folder is empty.")
	}
	root := entry(t)
	if root != "" {
		p.Name = Title(path.Base(root))
	}
	if p.compose(t, root, o) {
		return p.finish(t)
	}
	apps := p.find(t, root)
	switch {
	case len(apps) > maxApps:
		return p.unclear(fmt.Sprintf("There are %d apps in this folder. Drop one of them.", len(apps)))
	case len(apps) == 0:
		return p.unclear(why(t, root))
	}
	p.Apps = apps
	p.Kind = KindApp
	if len(apps) > 1 {
		p.Kind = KindApps
	} else {
		p.Apps[0].Name = p.Name
		if apps[0].Builder == "static" {
			p.Kind = KindStatic
		}
	}
	p.values(t, root)
	return p.finish(t)
}

func (p *Plan) unclear(problem string) *Plan {
	p.Kind, p.Problem = KindUnclear, problem
	return p
}

// entry is where the project begins: the folder itself, or the one folder in it when somebody
// dropped the folder around it.
func entry(t *Tree) string {
	dir := ""
	for range 4 {
		if marker(t, dir) || composeFile(t, dir) != "" {
			return dir
		}
		inner := t.Folders(dir)
		inner = slices.DeleteFunc(slices.Clone(inner), func(n string) bool { return strings.HasPrefix(n, ".") })
		if len(inner) != 1 || notApps[inner[0]] {
			return dir
		}
		if codeIn(t, dir) { // the folder has files of its own: it is the project
			return dir
		}
		dir = join(dir, inner[0])
	}
	return dir
}

// codeIn reports whether source files lie directly in a folder.
func codeIn(t *Tree, dir string) bool {
	return slices.ContainsFunc(t.In(dir), func(n string) bool { return t.Has(join(dir, n)) && sourceExts[path.Ext(n)] })
}

// marker reports whether a folder has something that says how to build it.
func marker(t *Tree, dir string) bool {
	return look(t, dir) != nil || workspace(t, dir) != nil
}

// find lists the apps of the project at root.
func (p *Plan) find(t *Tree, root string) []App {
	ws := workspace(t, root)
	self := look(t, root)
	if self != nil && self.Stack == "Website" && self.StaticDir != "." && ws == nil {
		// Pages in a folder of the project are its site only when nothing else in it is an app.
		if inner := p.below(t, root); slices.ContainsFunc(inner, func(a App) bool { return a.Stack != "Website" }) {
			return named(inner)
		}
	}
	if ws != nil {
		var apps []App
		for _, dir := range ws.members {
			a := look(t, dir)
			if a == nil || !starts(t, ws, a) {
				continue
			}
			ws.build(t, a)
			apps = append(apps, *a)
		}
		// The workspace's own folder can be the app, with its packages beside it.
		if self != nil && (len(apps) == 0 || !weak(t, self)) {
			if len(apps) == 0 || self.Builder == "dockerfile" {
				return []App{*self}
			}
			apps = append([]App{*self}, apps...)
		}
		return named(apps)
	}
	if self != nil && !weak(t, self) {
		apps := append([]App{*self}, extra(t, root, self)...)
		if self.front && self.static() {
			// A site at the top with its server in a folder beside its sources.
			for _, n := range []string{"server", "backend", "api"} {
				if a := look(t, join(root, n)); a != nil && !weak(t, a) && !a.static() {
					apps = append(apps, *a)
				}
			}
		}
		if len(apps) > 1 {
			apps[0].Name = "web"
		}
		return named(apps)
	}
	apps := p.below(t, root)
	if len(apps) == 0 && self != nil {
		return []App{*self}
	}
	return named(apps)
}

// below lists the apps in the folders of a project that is not an app itself.
func (p *Plan) below(t *Tree, root string) (apps []App) {
	for _, dir := range folders(t, root) {
		if a := look(t, dir); a != nil && !weak(t, a) {
			apps = append(apps, *a)
			apps = append(apps, extra(t, dir, a)...)
		}
	}
	return apps
}

// folders are where the apps of a project without a workspace may be: right inside it, or one
// deeper in the folders that are named for holding apps.
func folders(t *Tree, root string) (out []string) {
	for _, n := range t.Folders(root) {
		if notApps[strings.ToLower(n)] || strings.HasPrefix(n, ".") {
			continue
		}
		dir := join(root, n)
		if n == "apps" || n == "services" || n == "packages" || n == "projects" {
			for _, m := range t.Folders(dir) {
				if !strings.HasPrefix(m, ".") && (n != "packages" || startable(t, join(dir, m))) {
					out = append(out, join(dir, m))
				}
			}
			continue
		}
		out = append(out, dir)
	}
	return out
}

// startable is the Mac app's rule for packages/: only a package with a Dockerfile or a start script
// is an app, the others are libraries.
func startable(t *Tree, dir string) bool {
	if t.Has(join(dir, "Dockerfile")) {
		return true
	}
	pkg := readPackage(t, dir)
	return pkg != nil && pkg.Scripts["start"] != ""
}

// weak reports whether an app at the top is only tools around the real ones: a package.json that
// starts nothing itself, a page or a script that lies beside whole apps.
func weak(t *Tree, a *App) bool {
	switch a.Stack {
	case "Node.js":
		return a.AskStart || a.Start == "" && a.helper
	case "Shell", "Python":
		return a.AskStart
	}
	return false
}

func (a *App) static() bool { return a.Builder == "static" || a.Env["RAILPACK_SPA_OUTPUT_DIR"] != "" }

// named gives every app a name of its own.
func named(apps []App) []App {
	taken := map[string]bool{}
	for i := range apps {
		base := apps[i].Name
		if base == "" {
			base = path.Base(apps[i].Dir)
		}
		name := base
		for n := 2; taken[name]; n++ {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		taken[name], apps[i].Name = true, name
	}
	return apps
}

var (
	archiveEnd = regexp.MustCompile(`(?i)\.(?:zip|tar\.gz|tgz)$`)
	branchEnd  = regexp.MustCompile(`(.)-(?:main|master)$`)
	notName    = regexp.MustCompile(`[^\p{L}\p{N}._ -]+`)
)

// Title is a folder's name as the project's: without the ending of an archive, and without the
// branch that a repository's download carries (shop-main.zip).
func Title(name string) string {
	name = path.Base(strings.TrimRight(strings.ReplaceAll(name, `\`, "/"), "/"))
	name = archiveEnd.ReplaceAllString(strings.TrimSpace(name), "")
	name = branchEnd.ReplaceAllString(name, "$1")
	name = strings.Trim(notName.ReplaceAllString(name, "-"), "-_. ")
	if r := []rune(name); len(r) > 60 {
		name = strings.TrimSpace(string(r[:60]))
	}
	if name == "" {
		return "app"
	}
	return name
}

// finish writes the summary and puts everything in a steady order.
func (p *Plan) finish(t *Tree) *Plan {
	if p.Kind == KindUnclear {
		return p
	}
	var what string
	apps := p.Apps
	switch {
	case p.Kind == KindStatic:
		what = "Website"
	case len(apps) == 1:
		what = apps[0].Stack
	default:
		var names []string
		for _, a := range apps {
			if a.Stack != "" && a.Stack != "Dockerfile" && a.Image == "" {
				names = append(names, a.Name+" ("+a.Stack+")")
			} else {
				names = append(names, a.Name)
			}
		}
		what = list(names)
	}
	var dbs []string
	for _, d := range p.Databases {
		dbs = append(dbs, d.Name)
	}
	if len(dbs) > 0 {
		if what == "" {
			what = list(dbs)
		} else {
			what += " with " + list(dbs)
		}
	}
	p.Summary = what
	return p
}

// list joins words as a sentence does: a, b and c.
func list(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func (p *Plan) note(s string) {
	if !slices.Contains(p.Notes, s) {
		p.Notes = append(p.Notes, s)
	}
}

// why says what an unclear folder is, and what to do.
func why(t *Tree, root string) string {
	kinds := map[string]int{}
	for _, f := range t.names {
		ext := strings.ToLower(path.Ext(f))
		switch {
		case sourceExts[ext]:
			kinds["code"]++
		case matches([]string{"*.jpg", "*.jpeg", "*.png", "*.gif", "*.webp", "*.heic", "*.svg", "*.avif"}, path.Base(f)):
			kinds["pictures"]++
		case matches([]string{"*.mp4", "*.mov", "*.mp3", "*.wav", "*.m4a", "*.mkv"}, path.Base(f)):
			kinds["recordings"]++
		case matches([]string{"*.pdf", "*.docx", "*.xlsx", "*.pptx", "*.txt", "*.md", "*.csv"}, path.Base(f)):
			kinds["documents"]++
		}
	}
	switch {
	case slices.ContainsFunc(t.Folders(root), func(n string) bool { return strings.HasSuffix(n, ".xcodeproj") }), t.Has(join(root, "Package.swift")), t.Has(join(root, "pubspec.yaml")), t.Has(join(root, "AndroidManifest.xml")):
		return "This is an app for a phone or a computer. Servera runs what answers on the web."
	case t.Has(join(root, "_config.yml")), t.First(root, "hugo.toml", "hugo.yaml", "config.toml", "mkdocs.yml", "book.toml") != "" && kinds["documents"] > 0:
		return "This is the source of a website that another program makes. Build it, and drop the folder with its index.html (often public or _site)."
	case kinds["code"] > 0:
		var up string
		for ext, file := range map[string]string{".ts": "package.json", ".tsx": "package.json", ".js": "package.json", ".jsx": "package.json", ".vue": "package.json", ".svelte": "package.json",
			".py": "requirements.txt", ".rb": "Gemfile", ".go": "go.mod", ".rs": "Cargo.toml", ".php": "composer.json", ".java": "pom.xml"} {
			if slices.ContainsFunc(t.names, func(f string) bool { return path.Ext(f) == ext }) && (up == "" || file < up) {
				up = file
			}
		}
		return "This looks like the inside of a project. Drop the folder that has its " + up + ", or add a Dockerfile."
	}
	most := ""
	for _, k := range []string{"pictures", "recordings", "documents"} {
		if kinds[k] > kinds[most] {
			most = k
		}
	}
	if most != "" {
		return "There are only " + most + " in this folder, and nothing that shows them. Add an index.html."
	}
	return "Nothing in this folder says how to run it. Add a Dockerfile, a package.json or an index.html."
}

// values settles every variable of every app, and the databases they need.
func (p *Plan) values(t *Tree, root string) {
	needs := map[string]*Database{}
	need := func(kind, app string) *Database {
		d := needs[kind]
		if d == nil {
			d = &Database{Kind: kind, Name: databaseNames[kind]}
			needs[kind] = d
		}
		if !slices.Contains(d.Apps, app) {
			d.Apps = append(d.Apps, app)
		}
		return d
	}
	p.shared(t, root)
	hint := hinted(t, root)
	for i := range p.Apps {
		a := &p.Apps[i]
		for _, n := range a.notes {
			p.note(n)
		}
		generic := ""
		for _, l := range a.lines {
			if databaseWhich.MatchString(l.Key) && !l.Off && generic == "" {
				generic = kindOfWord(l.Value)
			}
		}
		if generic == "" {
			generic = first(append(slices.Clone(a.kinds), hint...), func(k string) bool { return k != Redis && k != foreign })
		}
		have := map[string]bool{}
		for _, l := range a.lines {
			v, kind, ok := p.settle(l, i, generic)
			if !ok || a.Env[v.Name] != "" || a.static() && !publicPrefix.MatchString(v.Name) && !a.reads[v.Name] {
				continue
			}
			if v.From == FromDatabase {
				if a.static() {
					continue // pages in a browser talk to no database
				}
				if a.scheme != "" && scheme.FindString(l.Value) == "" && v.Value == parts[kind]["url"] {
					if of, _ := kindOfScheme(a.scheme); of == kind {
						v.Value = connection(kind, a.scheme+"localhost")
					}
				}
				if kind == sqlite {
					p.sqlite(a, &v)
				} else if d := need(kind, a.Name); true {
					v.Of = d.Name
					d.Elsewhere = d.Elsewhere || l.elsewhere
				}
				have[kind] = true
			}
			p.add(v, a.Name)
		}
		for _, v := range a.given {
			v.Of = need(v.Of, a.Name).Name
			have[kindNamed(v.Of)] = true
			p.add(v, a.Name)
		}
		// A driver without a variable for it: the names its libraries read by themselves.
		for _, kind := range a.kinds {
			main := kind != Redis
			if have[kind] || kind == sqlite || kind == foreign || a.static() ||
				main && slices.ContainsFunc([]string{Postgres, MySQL, MariaDB, Mongo, sqlite}, func(k string) bool { return have[k] }) {
				continue // DB_HOST for Postgres already covers the MySQL driver of the same library
			}
			have[kind] = true
			names := usual[kind]
			if a.Builder != "dockerfile" && !slices.Contains([]string{"Python", "Flask", "FastAPI", "Go"}, a.Stack) && a.run == "" {
				names = names[:1] // the PG names are read by the drivers of Node, Python and Go
			}
			for _, name := range names {
				p.add(Variable{Name: name, From: FromDatabase, Of: need(kind, a.Name).Name, Value: parts[kind][usualPart(name)], Secret: hides(name) || name == "DATABASE_URL"}, a.Name)
			}
		}
	}
	for i := range p.Apps {
		p.Apps[i].migrateAtStart()
	}
	for _, kind := range []string{Postgres, MySQL, MariaDB, Mongo, Redis} {
		if d := needs[kind]; d != nil {
			p.Databases = append(p.Databases, *d)
		}
	}
	// What is in a database that stays where it is was written with the secrets it has now: with new
	// ones nobody could sign in, and nothing encrypted could be read again.
	for i := range p.Variables {
		v := &p.Variables[i]
		for _, d := range p.Databases {
			if v.kept && d.Elsewhere && v.Of == "" && slices.ContainsFunc(v.Apps, func(a string) bool { return slices.Contains(d.Apps, a) }) {
				v.Of, v.Own = d.Name, true
			}
		}
	}
	sort.SliceStable(p.Variables, func(i, j int) bool { return rank(p.Variables[i]) < rank(p.Variables[j]) })
}

// migrateAtStart moves the migrations of a database file to where the file is: the command before a
// deployment runs without the app's volume.
func (a *App) migrateAtStart() {
	if a.Volume == "" || a.PreDeploy == "" || a.Start == "" && a.run == "" {
		return
	}
	start := a.Start
	if start == "" {
		start = a.run
	}
	a.Start, a.PreDeploy = a.PreDeploy+" && "+start, ""
}

func kindNamed(name string) string {
	for kind, n := range databaseNames {
		if n == name {
			return kind
		}
	}
	return ""
}

// shared gives the apps below the project's top what is written there for all of them: each the
// variables it reads, and those that no source names to every app that is not only pages.
func (p *Plan) shared(t *Tree, root string) {
	if !slices.ContainsFunc(p.Apps, func(a App) bool { return a.Dir != root }) {
		return
	}
	for _, l := range written(t, root) {
		read := slices.ContainsFunc(p.Apps, func(a App) bool { return a.reads[l.Key] })
		for i := range p.Apps {
			a := &p.Apps[i]
			if a.Dir == root {
				continue
			}
			at := slices.IndexFunc(a.lines, func(k envKnown) bool { return k.Key == l.Key })
			switch {
			case at >= 0 && a.lines[at].inSource: // the source names it, the file tells about it
				l.required = a.lines[at].required
				a.lines[at] = l
			case at < 0 && !l.Off && (a.reads[l.Key] || !read && !a.static()):
				a.lines = append(a.lines, l)
			}
		}
	}
}

// settle decides where one variable of an app gets its value.
func (p *Plan) settle(l envKnown, app int, generic string) (v Variable, kind string, ok bool) {
	v, kind, ok = decide(l.envLine, app, p.Apps, generic)
	if !ok && l.kept && !l.Off && databaseWhich.MatchString(l.Key) && !testOnly.MatchString(l.Key) {
		v.From, ok = FromPerson, true // it says more than the kind of the database, so it was not sent
	}
	if !ok {
		return v, kind, false
	}
	v.File = l.file
	if v.From == FromPerson {
		switch {
		case l.required:
			v.Optional = false
		case l.own && !l.kept: // their own .env does without it
			v.Optional = true
		}
		v.Hint = hintOf(l.envLine)
	}
	v.kept = l.kept && v.From == FromSecret
	v.Own = l.kept && (v.From == FromPerson || v.From == FromFolder || v.From == FromDatabase && l.elsewhere)
	return v, kind, true
}

// add puts a variable into the plan, once for all the apps that get the same value.
func (p *Plan) add(v Variable, app string) {
	for i := range p.Variables {
		if a := &p.Variables[i]; a.Name == v.Name && a.From == v.From && a.Of == v.Of && a.Value == v.Value {
			if !slices.Contains(a.Apps, app) {
				a.Apps = append(a.Apps, app)
			}
			a.Optional, a.Own, a.kept = a.Optional && v.Optional, a.Own || v.Own, a.kept || v.kept
			if a.Hint == "" {
				a.Hint = v.Hint
			}
			return
		}
	}
	v.Apps = []string{app}
	p.Variables = append(p.Variables, v)
}

// rank puts what is asked for first.
func rank(v Variable) int {
	switch {
	case v.From == FromPerson && !v.Optional:
		return 0
	case v.From == FromPerson:
		return 1
	}
	return 2
}

func first(list []string, ok func(string) bool) string {
	for _, k := range list {
		if ok(k) {
			return k
		}
	}
	return ""
}

// usual are the variables a database's libraries read without being told.
var usual = map[string][]string{
	Postgres: {"DATABASE_URL", "PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE"},
	MySQL:    {"DATABASE_URL"}, MariaDB: {"DATABASE_URL"},
	Mongo: {"MONGODB_URI", "MONGO_URL"},
	Redis: {"REDIS_URL"},
}

func usualPart(name string) string {
	return map[string]string{"PGHOST": "host", "PGPORT": "port", "PGUSER": "user", "PGPASSWORD": "password", "PGDATABASE": "name"}[name] +
		map[bool]string{true: "url"}[!strings.HasPrefix(name, "PG")]
}

// sqlite keeps a database file on a volume: the app's own folder is new with every deployment.
func (p *Plan) sqlite(a *App, v *Variable) {
	head, rest := scheme.FindString(v.Value), ""
	if head == "" {
		if i := strings.IndexByte(v.Value, ':'); i > 0 {
			head = v.Value[:i+1] // file:./dev.db
		}
	}
	rest = v.Value[len(head):]
	file, query, _ := strings.Cut(rest, "?")
	v.From, v.Of, v.Secret = FromFolder, "", false
	if strings.Contains(v.Value, ":memory:") {
		return
	}
	name := path.Base(strings.TrimRight(file, "/"))
	if name == "." || name == "/" {
		name = "app.db"
	}
	if strings.HasSuffix(head, "://") && strings.HasPrefix(rest, "/") {
		head += "/" // sqlite:///app.db is beside the app, sqlite:////data/app.db is a full path
	}
	v.Value, a.Volume = head+dataDir+"/"+name, dataDir
	if query != "" {
		v.Value += "?" + query
	}
}

// dataDir is where an app that keeps its database in a file gets a volume.
const dataDir = "/data"

// noHint are values that only stand there for one.
var noHint = regexp.MustCompile(`(?i)^(?:change[-_ ]?(?:me|this)|null|none|undefined|x+|secret|password|token|key|value|string|\.\.\.|…|<.*>|\*+)$`)

// hintOf is what the folder says about a value: the comment beside it, or an example of its form.
func hintOf(l envLine) string {
	hint := strings.TrimSpace(l.Comment)
	if hint == "" && !noHint.MatchString(l.Value) {
		hint = l.Value
	}
	if r := []rune(hint); len(r) > 160 {
		hint = strings.TrimSpace(string(r[:157])) + "…"
	}
	return hint
}
