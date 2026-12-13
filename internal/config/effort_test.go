package config

import (
	"strings"
	"testing"
)

func TestEffortResolution(t *testing.T) {
	s := DefaultSettings()
	s.Efforts = map[string]map[string]string{"claude": {"strong": "high"}, "codex": {"mid": "low"}}
	cases := []struct {
		backend, tier, role, want string
	}{
		{"claude", "strong", "", "high"},   // tier setting
		{"claude", "strong", "max", "max"}, // role override wins
		{"claude", "small", "", ""},        // nothing set: CLI default
		{"codex", "mid", "", "low"},
		{"codex", "mid", "max", "low"}, // codex has no "max": fall back to the tier (role moved to codex)
		{"fake", "mid", "anything", "anything"},
	}
	for _, c := range cases {
		if got := s.Effort(c.backend, c.tier, c.role); got != c.want {
			t.Errorf("Effort(%s, %s, %q) = %q, want %q", c.backend, c.tier, c.role, got, c.want)
		}
	}
}

func TestProjectRejectsUnknownEffort(t *testing.T) {
	_, err := ParseProject([]byte("version: 1\nroles:\n  planner:\n    effort: max\n"))
	if err != nil {
		t.Fatalf("claude planner with max: %v", err)
	}
	_, err = ParseProject([]byte("version: 1\nroles:\n  reviewer:\n    effort: max\n"))
	if err == nil || !strings.Contains(err.Error(), "roles.reviewer.effort") {
		t.Fatalf("codex reviewer with max should fail, got %v", err)
	}
}

func TestSettingsValidate(t *testing.T) {
	s := DefaultSettings()
	s.Efforts["codex"] = map[string]string{"mid": "max"}
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "efforts.codex.mid") {
		t.Fatalf("codex max should fail, got %v", err)
	}
	s = DefaultSettings()
	s.Models["claude"]["huge"] = "opus"
	if err := s.Validate(); err == nil {
		t.Fatal("unknown tier should fail")
	}
}

func TestProjectRejectsBadPattern(t *testing.T) {
	for _, y := range []string{
		"version: 1\nprotected_paths: [\"secrets/[ab\"]\n",
		"version: 1\nrisk:\n  high_paths: [\"src/{a,b\"]\n",
	} {
		_, err := ParseProject([]byte(y))
		if err == nil || !strings.Contains(err.Error(), "invalid glob pattern") {
			t.Fatalf("%q: want invalid glob error, got %v", y, err)
		}
	}
	if _, err := ParseProject([]byte("version: 1\nprotected_paths: [\"infra/**\", \"*.pem\"]\n")); err != nil {
		t.Fatalf("valid patterns rejected: %v", err)
	}
}

func TestCheckAccounts(t *testing.T) {
	for _, tc := range []struct {
		a  BackendAccounts
		ok bool
	}{
		{BackendAccounts{Names: []string{"work", "personal-2"}, Active: "work"}, true},
		{BackendAccounts{Names: []string{"work"}}, true},
		{BackendAccounts{Names: []string{"work"}, Active: "default"}, true},
		{BackendAccounts{Names: []string{"default"}}, false},
		{BackendAccounts{Names: []string{"Work"}}, false},
		{BackendAccounts{Names: []string{"../x"}}, false},
		{BackendAccounts{Names: []string{"-x"}}, false},
		{BackendAccounts{Names: []string{"a", "a"}}, false},
		{BackendAccounts{Names: []string{"a"}, Active: "b"}, false},
	} {
		if err := CheckAccounts(tc.a); (err == nil) != tc.ok {
			t.Errorf("CheckAccounts(%+v) = %v, want ok=%v", tc.a, err, tc.ok)
		}
	}
	s := DefaultSettings()
	if s.Account("claude") != DefaultAccount {
		t.Fatal("no accounts should mean the default account")
	}
}
