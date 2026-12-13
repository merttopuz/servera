// Package model holds the domain types shared by the control plane, the agent and the API.
package model

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/robfig/cron/v3"
)

// ServiceConfig is the per-environment configuration of a service. It is stored as JSON
// in service_instances.config and frozen into every deployment.
type ServiceConfig struct {
	Source     SourceConfig     `json:"source"`
	Build      BuildConfig      `json:"build"`
	Deploy     DeployConfig     `json:"deploy"`
	Networking NetworkingConfig `json:"networking"`
	Backup     BackupConfig     `json:"backup"`
	Database   *DatabaseConfig  `json:"database,omitempty"`
}

// DatabaseConfig is what a database template's service declares about itself (ADR 0027).
type DatabaseConfig struct {
	// Extensions are the PostgreSQL extensions the database must have. Those that load at start
	// are added to its start command; after each deploy Servera creates the ones that are missing.
	Extensions []string `json:"extensions,omitempty"`
}

// Source types.
const (
	SourceRepo  = "repo"  // a Git repository
	SourceImage = "image" // a prebuilt container image
)

type SourceConfig struct {
	Type string `json:"type" enum:"repo,image,"` // repo | image; empty: no source yet
	// Repo source.
	Repo       string   `json:"repo,omitempty"`       // https clone URL or owner/name for GitHub
	Branch     string   `json:"branch,omitempty"`     // default: repository default branch
	RootDir    string   `json:"rootDir,omitempty"`    // monorepo subdirectory
	WatchPaths []string `json:"watchPaths,omitempty"` // only deploy when these paths change
	AutoDeploy bool     `json:"autoDeploy"`           // deploy on push
	WaitForCI  bool     `json:"waitForCI,omitempty"`  // a push deploys once the commit's CI passes (ADR 0045)
	// Image source.
	Image string `json:"image,omitempty"`
}

// Builders.
const (
	BuilderRailpack   = "railpack"
	BuilderDockerfile = "dockerfile"
	// BuilderStatic serves a directory of files with Caddy, without a build step (ADR 0048).
	BuilderStatic = "static"
)

type BuildConfig struct {
	Builder        string `json:"builder,omitempty" enum:"railpack,dockerfile,static,"` // railpack (default) | dockerfile | static
	DockerfilePath string `json:"dockerfilePath,omitempty"`
	BuildCommand   string `json:"buildCommand,omitempty"`
	// StaticDir is the directory the static builder serves, relative to the root directory
	// (default: public if the source has one, otherwise the root directory). See ValidStaticDir.
	StaticDir string `json:"staticDir,omitempty"`
	// SPAFallback makes the static builder answer paths with no file with index.html.
	SPAFallback bool `json:"spaFallback,omitempty"`
}

// Restart policies, matching Docker's.
const (
	RestartAlways    = "always"
	RestartOnFailure = "on-failure"
	RestartNever     = "never"
)

type DeployConfig struct {
	StartCommand       string    `json:"startCommand,omitempty"`
	PreDeployCommand   string    `json:"preDeployCommand,omitempty"`
	HealthcheckPath    string    `json:"healthcheckPath,omitempty"`
	HealthcheckTimeout int       `json:"healthcheckTimeout,omitempty"`                            // seconds, default 300
	RestartPolicy      string    `json:"restartPolicy,omitempty" enum:"always,on-failure,never,"` // default on-failure
	MaxRestarts        int       `json:"maxRestarts,omitempty"`                                   // for on-failure, default 10
	Replicas           int       `json:"replicas,omitempty"`                                      // default 1
	CronSchedule       string    `json:"cronSchedule,omitempty"`                                  // run as a cron job instead of a long-running service
	Resources          Resources `json:"resources"`
	DrainSeconds       int       `json:"drainSeconds,omitempty"` // grace period for the old deployment, default 10
}

type Resources struct {
	CPUs     float64 `json:"cpus,omitempty"`     // 0 = unlimited
	MemoryMB int     `json:"memoryMB,omitempty"` // 0 = unlimited
}

type NetworkingConfig struct {
	// Port the service listens on. If zero, the PORT variable is injected and used.
	Port int `json:"port,omitempty"`
	// Aliases are extra private hostnames the service answers to, besides its slug: each one
	// resolves as itself, <alias>.servera.internal and <alias>.railway.internal. The Railway
	// importer sets the service's Railway private name here when it differs from the slug, so
	// apps that call it by that name keep working.
	Aliases []string `json:"aliases,omitempty"`
}

var aliasRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type BackupConfig struct {
	Schedule      string `json:"schedule,omitempty"`      // cron expression; empty = no scheduled backups
	RetentionDays int    `json:"retentionDays,omitempty"` // default 14
	// DrillIntervalDays: how often the latest backup is restored into a throwaway database
	// to prove it works. 0 = every 7 days, -1 = never.
	DrillIntervalDays int `json:"drillIntervalDays,omitempty"`
	// Pause freezes an app while its volume is backed up, so every file is copied whole (ADR 0035).
	Pause bool `json:"pause,omitempty"`
	// PITR turns a Postgres database's point-in-time recovery on or off (ADR 0047); unset is on.
	// Preview environments start with it off.
	PITR *bool `json:"pitr,omitempty"`
	// PITRDays is how far back point-in-time recovery reaches. 0 = 7 days.
	PITRDays int `json:"pitrDays,omitempty"`
}

// PITROn reports whether point-in-time recovery is on (ADR 0047): it is unless turned off.
func (b BackupConfig) PITROn() bool { return b.PITR == nil || *b.PITR }

// Defaults returns the config with defaults filled in. It never mutates c.
//
// An empty builder is left empty on purpose: it means "automatic", and the agent picks the
// Dockerfile when the source has one at its root (as Railway does) and Railpack otherwise.
func (c ServiceConfig) Defaults() ServiceConfig {
	if c.Deploy.RestartPolicy == "" {
		c.Deploy.RestartPolicy = RestartOnFailure
	}
	if c.Deploy.MaxRestarts == 0 {
		c.Deploy.MaxRestarts = 10
	}
	if c.Deploy.Replicas == 0 {
		c.Deploy.Replicas = 1
	}
	if c.Deploy.HealthcheckTimeout == 0 {
		c.Deploy.HealthcheckTimeout = 300
	}
	if c.Deploy.DrainSeconds == 0 {
		c.Deploy.DrainSeconds = 10
	}
	if c.Backup.DrillIntervalDays == 0 {
		c.Backup.DrillIntervalDays = 7
	}
	if c.Backup.PITRDays == 0 {
		c.Backup.PITRDays = 7
	}
	if c.Backup.RetentionDays == 0 {
		c.Backup.RetentionDays = 14
	}
	return c
}

var (
	imageRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]*$`)
	branchRe = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)
)

// staticDirRe is what a folder to serve may be made of. Railpack writes the folder into its
// Caddyfile unquoted (`root * <dir>`), so whitespace, braces, quotes, # and control characters
// could add directives or cut the line; only letters, digits and . _ - @ + ~ / are allowed.
var staticDirRe = regexp.MustCompile(`^[\p{L}\p{N}._@+~/-]*$`)

// ValidStaticDir checks the static builder's folder: empty, or a relative path inside the root
// directory made only of safe characters. The agent checks it again before a build.
func ValidStaticDir(dir string) error {
	if !staticDirRe.MatchString(dir) {
		return errors.New("use only letters, digits and . _ - @ + ~ / in the folder to serve")
	}
	if strings.HasPrefix(dir, "/") || dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, "/../") || strings.HasSuffix(dir, "/..") {
		return errors.New("the folder to serve must be inside the root directory")
	}
	return nil
}

// Validate checks a config for errors a user can fix.
var extensionName = regexp.MustCompile(`^[a-z0-9_-]{1,63}$`)

func (c ServiceConfig) Validate() error {
	var errs []error
	if c.Database != nil {
		for _, e := range c.Database.Extensions {
			if !extensionName.MatchString(e) {
				errs = append(errs, fmt.Errorf("database.extensions: %q is not an extension name", e))
			}
		}
	}
	switch c.Source.Type {
	case SourceRepo:
		if c.Source.Repo == "" {
			errs = append(errs, errors.New("source.repo is required"))
		} else if _, err := NormalizeRepoURL(c.Source.Repo); err != nil {
			errs = append(errs, err)
		}
		if c.Source.Branch != "" && !branchRe.MatchString(c.Source.Branch) {
			errs = append(errs, errors.New("source.branch contains invalid characters"))
		}
		if strings.Contains(c.Source.RootDir, "..") {
			errs = append(errs, errors.New("source.rootDir must not contain .."))
		}
	case SourceImage:
		if !imageRe.MatchString(c.Source.Image) {
			errs = append(errs, errors.New("source.image is not a valid image reference"))
		}
	case "":
		// A service without a source yet (e.g. created empty) is valid but cannot deploy.
	default:
		errs = append(errs, fmt.Errorf("source.type %q is not supported", c.Source.Type))
	}
	switch c.Build.Builder {
	case "", BuilderRailpack, BuilderDockerfile, BuilderStatic:
	default:
		errs = append(errs, fmt.Errorf("build.builder %q is not supported", c.Build.Builder))
	}
	if err := ValidStaticDir(c.Build.StaticDir); err != nil {
		errs = append(errs, fmt.Errorf("build.staticDir: %w", err))
	}
	if strings.Contains(c.Build.DockerfilePath, "..") {
		errs = append(errs, errors.New("build.dockerfilePath must not contain .."))
	}
	switch c.Deploy.RestartPolicy {
	case "", RestartAlways, RestartOnFailure, RestartNever:
	default:
		errs = append(errs, fmt.Errorf("deploy.restartPolicy %q is not supported", c.Deploy.RestartPolicy))
	}
	if c.Deploy.Replicas < 0 || c.Deploy.Replicas > 50 {
		errs = append(errs, errors.New("deploy.replicas must be between 1 and 50"))
	}
	if len(c.Networking.Aliases) > 10 {
		errs = append(errs, errors.New("networking.aliases: at most 10"))
	}
	for _, a := range c.Networking.Aliases {
		if !aliasRe.MatchString(a) {
			errs = append(errs, fmt.Errorf("networking.aliases: %q is not a lowercase DNS label", a))
		}
	}
	if c.Deploy.HealthcheckPath != "" && !strings.HasPrefix(c.Deploy.HealthcheckPath, "/") {
		errs = append(errs, errors.New("deploy.healthcheckPath must start with /"))
	}
	if c.Deploy.CronSchedule != "" {
		if _, err := cron.ParseStandard(c.Deploy.CronSchedule); err != nil {
			errs = append(errs, fmt.Errorf("deploy.cronSchedule: %w", err))
		}
	}
	if c.Backup.Schedule != "" {
		if _, err := cron.ParseStandard(c.Backup.Schedule); err != nil {
			errs = append(errs, fmt.Errorf("backup.schedule: %w", err))
		}
	}
	if c.Networking.Port < 0 || c.Networking.Port > 65535 {
		errs = append(errs, errors.New("networking.port must be between 1 and 65535"))
	}
	if c.Deploy.Resources.CPUs < 0 || c.Deploy.Resources.MemoryMB < 0 {
		errs = append(errs, errors.New("deploy.resources must not be negative"))
	}
	if c.Backup.PITRDays < 0 || c.Backup.PITRDays > 30 {
		errs = append(errs, errors.New("backup.pitrDays must be between 1 and 30"))
	}
	if c.Backup.DrillIntervalDays < -1 || c.Backup.DrillIntervalDays > 365 {
		errs = append(errs, errors.New("backup.drillIntervalDays must be -1 (off), 0 (default, 7) or 1-365"))
	}
	return errors.Join(errs...)
}

var ghShortRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// NormalizeRepoURL accepts "owner/name", "github.com/owner/name" or an https URL and
// returns an https clone URL. Only https is accepted so credentials are never sent in clear.
func NormalizeRepoURL(repo string) (string, error) {
	r := strings.TrimSpace(repo)
	r = strings.TrimSuffix(r, "/")
	switch {
	case ghShortRe.MatchString(r):
		return "https://github.com/" + strings.TrimSuffix(r, ".git") + ".git", nil
	case strings.HasPrefix(r, "github.com/"):
		return "https://" + strings.TrimSuffix(r, ".git") + ".git", nil
	case strings.HasPrefix(r, "https://"), strings.HasPrefix(r, "http://"):
		u, err := url.Parse(r)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("source.repo %q is not a valid URL", repo)
		}
		if u.User != nil {
			return "", fmt.Errorf("source.repo must not contain credentials: connect its Git server in Settings → Git instead")
		}
		if u.Scheme == "http" && !PrivateGitHost(u.Hostname()) {
			return "", fmt.Errorf("source.repo %q: plain http:// is only for a Git server on a private network; use https://", repo)
		}
		return r, nil
	}
	return "", fmt.Errorf("source.repo %q must be owner/name or an https URL", repo)
}

// PrivateGitHost reports whether a Git server's host is on a private network, the only place a
// repository may be reached over plain HTTP (ADR 0044): a private, loopback or link-local address,
// a single-label name, or a name under a suffix reserved for local use.
func PrivateGitHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".lan", ".local", ".home.arpa", ".internal", ".localhost"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns a display name into a DNS-safe label (max 48 chars).
// latinFold spells common accented Latin letters in plain ASCII, so "Kültür" becomes
// "kultur" rather than "k-lt-r".
var latinFold = strings.NewReplacer(
	"ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u", "â", "a", "î", "i", "û", "u",
	"á", "a", "à", "a", "ä", "a", "ã", "a", "å", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ø", "o", "ú", "u",
	"ù", "u", "ñ", "n", "ß", "ss", "æ", "ae", "œ", "oe", "ý", "y", "ÿ", "y", "ł", "l", "ž", "z",
	"š", "s", "č", "c", "ř", "r", "ď", "d", "ť", "t", "ň", "n", "ę", "e", "ą", "a", "ś", "s",
	"ź", "z", "ż", "z", "ć", "c", "ń", "n",
)

func Slugify(name string) string {
	// Lower-case first: "İ" lower-cases to "i̇", whose dot then becomes a hyphen; map it directly.
	lower := strings.ToLower(strings.ReplaceAll(name, "İ", "i"))
	s := slugRe.ReplaceAllString(latinFold.Replace(lower), "-")
	s = strings.Trim(s, "-")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-")
	}
	if s == "" {
		s = "service"
	}
	return s
}
