package config

import (
	"fmt"
	"os"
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
	Port         int                          `yaml:"port" json:"port"`
	DataDir      string                       `yaml:"data_dir" json:"data_dir"`
	SkillsDir    string                       `yaml:"skills_dir" json:"skills_dir"`
	GitdSocket   string                       `yaml:"gitd_socket" json:"gitd_socket"`
	Concurrency  Concurrency                  `yaml:"concurrency" json:"concurrency"`
	Models       map[string]map[string]string `yaml:"models" json:"models"` // backend -> tier -> model
	Retention    Retention                    `yaml:"retention" json:"retention"`
	PreviewPorts PortRange                    `yaml:"preview_ports" json:"preview_ports"`
	StallMinutes int                          `yaml:"stall_minutes" json:"stall_minutes"`
	GraceSeconds int                          `yaml:"cancel_grace_seconds" json:"cancel_grace_seconds"`
	Network      Network                      `yaml:"network" json:"network"`
	DockerSocket bool                         `yaml:"docker_socket" json:"docker_socket"`
	ColumnModes  map[string]string            `yaml:"column_modes" json:"column_modes"` // column -> auto|manual
}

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
