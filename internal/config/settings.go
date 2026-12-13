package config

import (
	"cmp"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Concurrency struct {
	PerBackend int `yaml:"per_backend" json:"per_backend"` // agent runs at once, per backend
	Build      int `yaml:"build" json:"build"`             // Building + Verifying runs at once
}

type Retention struct {
	RunsDays       int `yaml:"runs_days" json:"runs_days"`
	EventsDays     int `yaml:"events_days" json:"events_days"`
	SignaturesDays int `yaml:"signatures_days" json:"signatures_days"`
	WorktreeHours  int `yaml:"worktree_hours" json:"worktree_hours"`
}

type PortRange struct {
	From int `yaml:"from" json:"from"`
	To   int `yaml:"to" json:"to"`
}

type Network struct {
	Listen   string `yaml:"listen" json:"listen"`   // address inside the container
	Exposed  bool   `yaml:"exposed" json:"exposed"` // true when published beyond loopback
	Password string `yaml:"password" json:"-"`      // required when exposed
	// AllowHosts lists extra Host header values accepted when exposed.
	AllowHosts []string `yaml:"allow_hosts" json:"allow_hosts"`
}

type Settings struct {
	Port        int                          `yaml:"port" json:"port"`
	DataDir     string                       `yaml:"data_dir" json:"data_dir"`
	SkillsDir   string                       `yaml:"skills_dir" json:"skills_dir"`
	GitdSocket  string                       `yaml:"gitd_socket" json:"gitd_socket"`
	Concurrency Concurrency                  `yaml:"concurrency" json:"concurrency"`
	Models      map[string]map[string]string `yaml:"models" json:"models"` // backend -> tier -> model
	// Efforts is backend -> tier -> reasoning effort; empty uses the CLI default.
	Efforts      map[string]map[string]string `yaml:"efforts" json:"efforts"`
	Retention    Retention                    `yaml:"retention" json:"retention"`
	PreviewPorts PortRange                    `yaml:"preview_ports" json:"preview_ports"`
	StallMinutes int                          `yaml:"stall_minutes" json:"stall_minutes"`
	GraceSeconds int                          `yaml:"cancel_grace_seconds" json:"cancel_grace_seconds"`
	Network      Network                      `yaml:"network" json:"network"`
	DockerSocket bool                         `yaml:"docker_socket" json:"docker_socket"`
	ColumnModes  map[string]string            `yaml:"column_modes" json:"column_modes"` // column -> auto|manual
	// DisabledBackends lists agent CLIs the user turned off. The scheduler never starts a run on one;
	// roles set to it fall back to an enabled backend.
	DisabledBackends []string `yaml:"disabled_backends,omitempty" json:"disabled_backends"`
	// Accounts holds, per backend, the extra sign-ins kept beside the CLI's
	// own one and which of them runs use. Each lives in its own CLI config
	// folder; the factory only points the CLI at it and never reads it.
	Accounts map[string]BackendAccounts `yaml:"accounts,omitempty" json:"accounts"`
}

// BackendAccounts lists one backend's named sign-ins and the active one.
type BackendAccounts struct {
	Names []string `yaml:"names" json:"names"`
	// Active is a name from Names, or DefaultAccount (also when empty).
	Active string `yaml:"active,omitempty" json:"active"`
}

// DefaultAccount is the CLI's own config folder (~/.claude, ~/.codex).
const DefaultAccount = "default"

var accountName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// CheckAccounts validates one backend's account list.
func CheckAccounts(a BackendAccounts) error {
	for i, n := range a.Names {
		if n == DefaultAccount || !accountName.MatchString(n) {
			return fmt.Errorf("account name %q: use 1-32 lowercase letters, digits or dashes, not %q", n, DefaultAccount)
		}
		if slices.Contains(a.Names[:i], n) {
			return fmt.Errorf("account %q is listed twice", n)
		}
	}
	if a.Active != "" && a.Active != DefaultAccount && !slices.Contains(a.Names, a.Active) {
		return fmt.Errorf("active account %q is not in the list", a.Active)
	}
	return nil
}

// Account is the active account for a backend: a name, or DefaultAccount.
func (s Settings) Account(backend string) string {
	return cmp.Or(s.Accounts[backend].Active, DefaultAccount)
}

// BackendEnabled reports whether the user has left a backend on.
func (s Settings) BackendEnabled(name string) bool { return !slices.Contains(s.DisabledBackends, name) }

func DefaultSettings() Settings {
	return Settings{
		Port:        7777,
		DataDir:     "/data",
		SkillsDir:   "/opt/factory/factory-skills",
		GitdSocket:  "/run/factory/gitd.sock",
		Concurrency: Concurrency{PerBackend: 2, Build: 2},
		Models: map[string]map[string]string{
			"claude": {"small": "haiku", "mid": "sonnet", "strong": "opus"},
			"codex":  {},
		},
		Efforts:      map[string]map[string]string{"claude": {}, "codex": {}},
		Retention:    Retention{RunsDays: 90, EventsDays: 30, SignaturesDays: 180, WorktreeHours: 24},
		PreviewPorts: PortRange{From: 4100, To: 4199},
		StallMinutes: 10,
		GraceSeconds: 20,
		Network:      Network{Listen: "0.0.0.0:7777"},
	}
}

func (s Settings) StallTimeout() time.Duration { return time.Duration(s.StallMinutes) * time.Minute }
func (s Settings) CancelGrace() time.Duration  { return time.Duration(s.GraceSeconds) * time.Second }

// Model maps a role tier to a model name for one backend. Empty means the
// CLI's own default.
func (s Settings) Model(backend, tier string) string {
	return s.Models[backend][tier]
}

// ModelTiers are the tiers roles name; settings map each to a model and an effort.
var ModelTiers = []string{"small", "mid", "strong"}

// EffortLevels lists the effort values each CLI accepts: claude --effort and
// codex -c model_reasoning_effort. Codex models may support only some of them.
var EffortLevels = map[string][]string{
	"claude": {"low", "medium", "high", "xhigh", "max"},
	"codex":  {"minimal", "low", "medium", "high", "xhigh"},
}

// CheckEffort reports whether effort is accepted by backend. Empty is valid
// (the CLI default). Backends without a list (fake) accept any value.
func CheckEffort(backend, effort string) error {
	levels, ok := EffortLevels[backend]
	if effort == "" || !ok || slices.Contains(levels, effort) {
		return nil
	}
	return fmt.Errorf("%s does not accept effort %q (use one of %s)", backend, effort, strings.Join(levels, ", "))
}

// Effort is the reasoning effort for a role: the role's own override when
// the backend running it accepts it (a card may move a role to another
// backend), else the tier's setting, else "" (CLI default).
func (s Settings) Effort(backend, tier, roleEffort string) string {
	if roleEffort != "" && CheckEffort(backend, roleEffort) == nil {
		return roleEffort
	}
	return s.Efforts[backend][tier]
}

// Validate checks the model and effort grids (known tiers, accepted
// efforts) and the account lists.
func (s Settings) Validate() error {
	for b, a := range s.Accounts {
		if err := CheckAccounts(a); err != nil {
			return fmt.Errorf("accounts.%s: %w", b, err)
		}
	}
	for name, grid := range map[string]map[string]map[string]string{"models": s.Models, "efforts": s.Efforts} {
		for b, tiers := range grid {
			for t, v := range tiers {
				if !slices.Contains(ModelTiers, t) {
					return fmt.Errorf("%s.%s: unknown tier %s", name, b, t)
				}
				if name == "efforts" {
					if err := CheckEffort(b, v); err != nil {
						return fmt.Errorf("efforts.%s.%s: %w", b, t, err)
					}
				}
			}
		}
	}
	return nil
}

// LoadSettings reads settings.yaml, creating it with defaults if missing.
func LoadSettings(path string) (Settings, error) {
	s := DefaultSettings()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, SaveSettings(path, s)
	}
	if err != nil {
		return s, err
	}
	if err := yaml.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("settings.yaml: %w", err)
	}
	if s.Network.Exposed && s.Network.Password == "" {
		return s, fmt.Errorf("settings.yaml: network.exposed needs network.password")
	}
	if s.Models == nil {
		s.Models = map[string]map[string]string{}
	}
	if s.Efforts == nil {
		s.Efforts = map[string]map[string]string{}
	}
	if err := s.Validate(); err != nil {
		return s, fmt.Errorf("settings.yaml: %w", err)
	}
	return s, nil
}

func SaveSettings(path string, s Settings) error {
	b, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
