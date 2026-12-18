// Package config loads the per-project .factory/factory.yaml and the
// factory-wide /data/settings.yaml (docs/data-model.md).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"go.yaml.in/yaml/v3"
)

// ProjectFile is the path of the per-project config inside the target repo.
const ProjectFile = ".factory/factory.yaml"

type Commands struct {
	Setup       string `yaml:"setup" json:"setup"`
	Lint        string `yaml:"lint" json:"lint"`
	Typecheck   string `yaml:"typecheck" json:"typecheck"`
	Test        string `yaml:"test" json:"test"`
	TestRelated string `yaml:"test_related" json:"test_related"` // {files} is replaced
	Build       string `yaml:"build" json:"build"`
	E2E         string `yaml:"e2e" json:"e2e"` // Playwright E2E; BASE_URL is set to the preview
}

type Preview struct {
	Start    string   `yaml:"start" json:"start"`         // {port} is replaced
	ReadyURL string   `yaml:"ready_url" json:"ready_url"` // {port} is replaced
	Smoke    []string `yaml:"smoke" json:"smoke"`
	Browsers []string `yaml:"browsers" json:"browsers"` // extra browsers: firefox, webkit
}

// Run lists the app's services (docs/data-model.md › run). Card checks
// and the board's Run page both start them; without it, preview.start runs
// as a single service named "app".
type Run struct {
	Services []RunService `yaml:"services" json:"services"`
	App      string       `yaml:"app,omitempty" json:"app,omitempty"` // the service Playwright and the preview link use; default: the last
}

type RunService struct {
	Name     string            `yaml:"name" json:"name"`
	Command  string            `yaml:"command" json:"command"`                         // {port} and {port.<name>} are replaced
	ReadyURL string            `yaml:"ready_url,omitempty" json:"ready_url,omitempty"` // same placeholders
	Env      map[string]string `yaml:"env,omitempty" json:"env,omitempty"`             // same placeholders in values
}

var serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// AppServices is what starts the app: run.services, or else preview.start
// as one service "app" (ready at preview.ready_url, by default
// http://localhost:{port}/). It also names the app service. Nothing is
// returned when neither is set.
func (p Project) AppServices() ([]RunService, string) {
	if len(p.Run.Services) > 0 {
		app := p.Run.App
		if app == "" {
			app = p.Run.Services[len(p.Run.Services)-1].Name
		}
		return p.Run.Services, app
	}
	if strings.TrimSpace(p.Preview.Start) == "" {
		return nil, ""
	}
	ready := p.Preview.ReadyURL
	if ready == "" {
		ready = "http://localhost:{port}/"
	}
	return []RunService{{Name: "app", Command: p.Preview.Start, ReadyURL: ready}}, "app"
}

func checkRun(r Run) error {
	seen := map[string]bool{}
	for i, s := range r.Services {
		if !serviceName.MatchString(s.Name) {
			return fmt.Errorf("factory.yaml: run.services[%d].name %q: use 1-32 lowercase letters, digits, - or _", i, s.Name)
		}
		if s.Name == "setup" {
			return fmt.Errorf("factory.yaml: run.services[%d]: the name \"setup\" is reserved for the setup log", i)
		}
		if seen[s.Name] {
			return fmt.Errorf("factory.yaml: run.services: %q appears twice", s.Name)
		}
		seen[s.Name] = true
		if strings.TrimSpace(s.Command) == "" {
			return fmt.Errorf("factory.yaml: run.services[%d] (%s): command is empty", i, s.Name)
		}
	}
	if r.App != "" && !seen[r.App] {
		return fmt.Errorf("factory.yaml: run.app %q is not one of run.services", r.App)
	}
	return nil
}

type Role struct {
	Backend string `yaml:"backend,omitempty" json:"backend,omitempty"`
	Tier    string `yaml:"tier,omitempty" json:"tier,omitempty"`
	// Effort overrides the tier's reasoning effort for this role (see Settings.Effort).
	Effort    string  `yaml:"effort,omitempty" json:"effort,omitempty"`
	MaxTries  int     `yaml:"max_tries,omitempty" json:"max_tries,omitempty"`
	MaxRounds int     `yaml:"max_rounds,omitempty" json:"max_rounds,omitempty"`
	MaxTurns  int     `yaml:"max_turns,omitempty" json:"max_turns,omitempty"`
	BudgetUSD float64 `yaml:"max_budget_usd,omitempty" json:"max_budget_usd,omitempty"`
	Enabled   *bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Mode      string  `yaml:"mode,omitempty" json:"mode,omitempty"` // test_author: visible | holdout
	EveryRuns int     `yaml:"every_runs,omitempty" json:"every_runs,omitempty"`
}

type Roles struct {
	SpecChecker  Role `yaml:"spec_checker" json:"spec_checker"`
	Planner      Role `yaml:"planner" json:"planner"`
	Implementer  Role `yaml:"implementer" json:"implementer"`
	Fixer        Role `yaml:"fixer" json:"fixer"`
	Reviewer     Role `yaml:"reviewer" json:"reviewer"`
	TestAuthor   Role `yaml:"test_author" json:"test_author"`
	Librarian    Role `yaml:"librarian" json:"librarian"`
	Release      Role `yaml:"release" json:"release"`
	TicketWriter Role `yaml:"ticket_writer" json:"ticket_writer"`
	// Answerer answers agents' questions in dark factory mode (docs/github.md).
	Answerer Role `yaml:"answerer" json:"answerer"`
}

// ByName maps each role's factory.yaml key to the role, so defaulting,
// validation and lookup share one list.
func (r *Roles) ByName() map[string]*Role {
	return map[string]*Role{
		"spec_checker": &r.SpecChecker, "planner": &r.Planner, "implementer": &r.Implementer,
		"fixer": &r.Fixer, "reviewer": &r.Reviewer, "test_author": &r.TestAuthor,
		"librarian": &r.Librarian, "release": &r.Release, "ticket_writer": &r.TicketWriter,
		"answerer": &r.Answerer,
	}
}

type MediumIf struct {
	FilesOver int `yaml:"files_over" json:"files_over"`
	LinesOver int `yaml:"lines_over" json:"lines_over"`
}

type Risk struct {
	HighPaths []string `yaml:"high_paths" json:"high_paths"`
	MediumIf  MediumIf `yaml:"medium_if" json:"medium_if"`
	// Gaming is what the test-gaming checks do (docs/risk-and-gates.md):
	// raise (default), hint or off.
	Gaming string `yaml:"gaming,omitempty" json:"gaming,omitempty"`
}

// Test-gaming check modes (risk.gaming).
const (
	GamingRaise = "raise" // strong signals raise the tier to at least medium; all reach the Reviewer
	GamingHint  = "hint"  // signals only reach the Reviewer
	GamingOff   = "off"
)

var GamingModes = []string{GamingRaise, GamingHint, GamingOff}

type Hooks struct {
	AfterCreate  string `yaml:"after_create" json:"after_create"`
	BeforeRun    string `yaml:"before_run" json:"before_run"`
	AfterRun     string `yaml:"after_run" json:"after_run"`
	BeforeRemove string `yaml:"before_remove" json:"before_remove"`
}

type Project struct {
	Version        int      `yaml:"version" json:"version"`
	Commands       Commands `yaml:"commands" json:"commands"`
	Preview        Preview  `yaml:"preview" json:"preview"`
	Run            Run      `yaml:"run,omitempty" json:"run"`
	Roles          Roles    `yaml:"roles" json:"roles"`
	Risk           Risk     `yaml:"risk" json:"risk"`
	ProtectedPaths []string `yaml:"protected_paths" json:"protected_paths"`
	Hooks          Hooks    `yaml:"hooks" json:"hooks"`
	Services       string   `yaml:"services" json:"services"` // needs the Docker socket
	Merge          Merge    `yaml:"merge" json:"merge"`
}

// Merge configures how the factory merges pull requests it may merge
// (auto-merge or dark factory mode; docs/github.md).
type Merge struct {
	Method string `yaml:"method" json:"method"` // squash | merge | rebase
}

// MergeMethods are the methods GitHub's merge endpoint accepts.
var MergeMethods = []string{"squash", "merge", "rebase"}

// DefaultProject returns the defaults used for any field factory.yaml omits.
func DefaultProject() Project {
	t := true
	return Project{
		Version: 1,
		Roles: Roles{
			SpecChecker:  Role{Backend: "claude", Tier: "small", MaxTurns: 30},
			Planner:      Role{Backend: "claude", Tier: "strong", MaxTurns: 60},
			Implementer:  Role{Backend: "claude", Tier: "mid", MaxTurns: 150},
			Fixer:        Role{Backend: "claude", Tier: "mid", MaxTries: 3, MaxTurns: 80},
			Reviewer:     Role{Backend: "codex", Tier: "strong", MaxRounds: 2, MaxTurns: 80},
			TestAuthor:   Role{Backend: "claude", Tier: "mid", Enabled: &t, Mode: "visible", MaxTurns: 80},
			Librarian:    Role{Backend: "claude", Tier: "strong", EveryRuns: 20, MaxTurns: 60},
			Release:      Role{Backend: "claude", Tier: "small", MaxTurns: 20},
			TicketWriter: Role{Backend: "claude", Tier: "strong", MaxTurns: 30},
			Answerer:     Role{Backend: "claude", Tier: "strong", MaxTurns: 40},
		},
		Merge:          Merge{Method: "squash"},
		Risk:           Risk{MediumIf: MediumIf{FilesOver: 10, LinesOver: 300}, Gaming: GamingRaise},
		ProtectedPaths: []string{".factory/**", ".github/**"},
	}
}

// ParseProject parses factory.yaml bytes on top of the defaults.
func ParseProject(b []byte) (Project, error) {
	p := DefaultProject()
	if err := yaml.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("factory.yaml: %w", err)
	}
	if p.Version != 1 {
		return p, fmt.Errorf("factory.yaml: unsupported version %d", p.Version)
	}
	d := DefaultProject().Roles
	defaults := d.ByName()
	for name, r := range p.Roles.ByName() {
		mergeRole(r, *defaults[name])
		if err := CheckEffort(r.Backend, r.Effort); err != nil {
			return p, fmt.Errorf("factory.yaml: roles.%s.effort: %w", name, err)
		}
	}
	if err := checkRun(p.Run); err != nil {
		return p, err
	}
	if err := checkPatterns("protected_paths", p.ProtectedPaths); err != nil {
		return p, err
	}
	if err := checkPatterns("risk.high_paths", p.Risk.HighPaths); err != nil {
		return p, err
	}
	if p.Merge.Method == "" {
		p.Merge.Method = "squash"
	}
	if !slices.Contains(MergeMethods, p.Merge.Method) {
		return p, fmt.Errorf("factory.yaml: merge.method must be one of %v", MergeMethods)
	}
	if p.Risk.Gaming == "" {
		p.Risk.Gaming = GamingRaise
	}
	if !slices.Contains(GamingModes, p.Risk.Gaming) {
		return p, fmt.Errorf("factory.yaml: risk.gaming must be one of %v", GamingModes)
	}
	if p.Risk.MediumIf.FilesOver == 0 {
		p.Risk.MediumIf.FilesOver = 10
	}
	if p.Risk.MediumIf.LinesOver == 0 {
		p.Risk.MediumIf.LinesOver = 300
	}
	return p, nil
}

// checkPatterns rejects glob patterns doublestar cannot parse.
func checkPatterns(field string, patterns []string) error {
	for i, pat := range patterns {
		if !doublestar.ValidatePattern(pat) {
			return fmt.Errorf("factory.yaml: %s[%d]: invalid glob pattern %q", field, i, pat)
		}
	}
	return nil
}

// mergeRole fills zero fields of r from d. A YAML mapping replaces the whole
// struct, so without this a partial role entry would lose its defaults.
func mergeRole(r *Role, d Role) {
	if r.Backend == "" {
		r.Backend = d.Backend
	}
	if r.Tier == "" {
		r.Tier = d.Tier
	}
	if r.MaxTries == 0 {
		r.MaxTries = d.MaxTries
	}
	if r.MaxRounds == 0 {
		r.MaxRounds = d.MaxRounds
	}
	if r.MaxTurns == 0 {
		r.MaxTurns = d.MaxTurns
	}
	if r.Enabled == nil {
		r.Enabled = d.Enabled
	}
	if r.Mode == "" {
		r.Mode = d.Mode
	}
	if r.EveryRuns == 0 {
		r.EveryRuns = d.EveryRuns
	}
}

// IsEnabled reports whether an optional role is on.
func (r Role) IsEnabled() bool { return r.Enabled != nil && *r.Enabled }

// LoadProject reads factory.yaml from a worktree or clone. A missing file
// yields the defaults and ok=false.
func LoadProject(root string) (Project, bool, error) {
	b, err := os.ReadFile(filepath.Join(root, ProjectFile))
	if os.IsNotExist(err) {
		return DefaultProject(), false, nil
	}
	if err != nil {
		return DefaultProject(), false, err
	}
	p, err := ParseProject(b)
	return p, true, err
}

// MarshalProject renders a Project as YAML.
func MarshalProject(p Project) ([]byte, error) { return yaml.Marshal(p) }
