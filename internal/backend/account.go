package backend

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"thefactory/internal/sandbox"
)

// Accounts are named sign-ins of one CLI, each in its own config folder
// under the agent's home: claude reads CLAUDE_CONFIG_DIR, codex reads
// CODEX_HOME. The factory sets the variable and never opens the folder.
// The default account is the CLI's own folder (~/.claude, ~/.codex).

const defaultAccount = "default" // config.DefaultAccount

var accountEnvVar = map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}

// AccountDir is the config folder of a named account, e.g. ~/.claude-work.
// It is empty for the default account and for backends without accounts.
func AccountDir(backend, account, home string) string {
	if _, ok := accountEnvVar[backend]; !ok || account == "" || account == defaultAccount {
		return ""
	}
	return filepath.Join(home, "."+backend+"-"+account)
}

// AccountEnv points backend's CLI at the account's folder; nil for the
// default account.
func AccountEnv(backend, account, home string) []string {
	if d := AccountDir(backend, account, home); d != "" {
		return []string{accountEnvVar[backend] + "=" + d}
	}
	return nil
}

// SignIn is the vendor's own sign-in command for the active account.
type SignIn struct {
	Key  string   // the sign-in terminal's ?cmd= value
	Argv []string // run as the agent user
	Env  []string // the account's config folder, if not the default
}

// AccountUser is implemented by backends that can switch account.
type AccountUser interface {
	// SetAccount picks the account later commands use. Runs already
	// started keep the account they started with.
	SetAccount(name string)
	// SignIn returns the vendor's sign-in command for the active account;
	// ok is false when the backend has none (fake).
	SignIn() (s SignIn, ok bool)
}

type accountHolder struct {
	mu   sync.Mutex
	name string
}

func (a *accountHolder) SetAccount(name string) {
	a.mu.Lock()
	a.name = name
	a.mu.Unlock()
}

func (a *accountHolder) account() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cmp.Or(a.name, defaultAccount)
}

// makeAccountDir creates a named account's folder as the agent user. Codex
// refuses to start when CODEX_HOME does not exist; claude creates its own.
func makeAccountDir(ctx context.Context, rn *sandbox.Runner, env []string) error {
	if len(env) == 0 {
		return nil
	}
	_, dir, _ := strings.Cut(env[0], "=")
	out, code, err := rn.Run(ctx, "/", nil, 30*time.Second, nil, "mkdir", "-p", dir)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("could not create %s: %s", dir, strings.TrimSpace(out))
	}
	return nil
}
