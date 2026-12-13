package engine

import (
	"regexp"
	"strings"

	"thefactory/internal/backend"
	"thefactory/internal/ci"
)

// SignInView is a vendor sign-in command for the user to run themselves.
type SignInView struct {
	Key     string `json:"key"`     // the sign-in terminal's ?cmd= value (the board's fallback)
	Command string `json:"command"` // shell command for the user's own terminal
}

// signInView renders the active account's sign-in command. In the
// container it goes through `docker compose exec` as the agent user, so the
// CLI writes its sign-in to the agent's home volume; on the host it runs
// as is.
func (e *Engine) signInView(name string) *SignInView {
	u, ok := e.Backends[name].(backend.AccountUser)
	if !ok {
		return nil
	}
	si, ok := u.SignIn()
	if !ok {
		return nil
	}
	var parts []string
	if e.Runner.Sandboxed() {
		parts = append(parts, "docker", "compose", "exec", "-u", e.Runner.AgentUser)
		for _, kv := range si.Env {
			parts = append(parts, "-e", kv)
		}
		parts = append(parts, "factory")
	} else {
		parts = append(parts, si.Env...)
	}
	parts = append(parts, si.Argv...)
	for i, p := range parts {
		parts[i] = shellQuote(p)
	}
	return &SignInView{Key: si.Key, Command: strings.Join(parts, " ")}
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+,-]+$`)

// shellQuote leaves words that need no quoting bare, so the shown command reads cleanly.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return ci.ShellQuote(s)
}
