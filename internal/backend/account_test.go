package backend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thefactory/internal/sandbox"
)

func TestAccountEnv(t *testing.T) {
	for _, tc := range []struct{ backend, account, want string }{
		{"claude", "work", "CLAUDE_CONFIG_DIR=/h/.claude-work"},
		{"codex", "work", "CODEX_HOME=/h/.codex-work"},
		{"claude", "default", ""},
		{"claude", "", ""},
		{"fake", "work", ""},
	} {
		got := strings.Join(AccountEnv(tc.backend, tc.account, "/h"), " ")
		if got != tc.want {
			t.Errorf("AccountEnv(%s, %s) = %q, want %q", tc.backend, tc.account, got, tc.want)
		}
	}
}

func script(t *testing.T, body string) string {
	p := filepath.Join(t.TempDir(), "cli")
	os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755)
	return p
}

// Status and sign-in point the CLI at the active account's folder; the
// default account leaves the CLI's own folder alone.
func TestClaudeAccount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	bin := script(t, `case "$1" in
--version) echo "2.1.346 (Claude Code)";;
auth) echo "{\"loggedIn\": true, \"authMethod\": \"dir=$CLAUDE_CONFIG_DIR\"}";;
esac
`)
	c := &Claude{Bin: bin, Runner: &sandbox.Runner{}}
	st, _ := c.Status(context.Background())
	if st.Account != "default" || st.Detail != "signed in (dir=)" {
		t.Fatalf("default: %+v", st)
	}
	c.SetAccount("work")
	st, _ = c.Status(context.Background())
	want := filepath.Join(home, ".claude-work")
	if st.Account != "work" || st.Detail != "signed in (dir="+want+")" {
		t.Fatalf("work: %+v", st)
	}
	si, ok := c.SignIn()
	if !ok || si.Key != "claude-login" || strings.Join(si.Env, " ") != "CLAUDE_CONFIG_DIR="+want {
		t.Fatalf("sign-in %+v", si)
	}
}

// Codex will not start without its CODEX_HOME, so a named account's folder
// is created before the CLI runs.
func TestCodexAccountCreatesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := script(t, `case "$1" in
--version) echo "codex-cli 0.163.0";;
login) if [ -d "$CODEX_HOME" ]; then echo "Logged in using ChatGPT"; else echo "no home"; exit 1; fi;;
esac
`)
	c := &Codex{Bin: bin, Runner: &sandbox.Runner{}}
	c.SetAccount("work")
	st, _ := c.Status(context.Background())
	if !st.SignedIn || st.Account != "work" {
		t.Fatalf("status %+v", st)
	}
	if fi, err := os.Stat(filepath.Join(home, ".codex-work")); err != nil || !fi.IsDir() {
		t.Fatalf("account folder not created: %v", err)
	}
}
