// Command factory runs thefactory.
//
//	factory serve   the board, API and scheduler (runs as OS user factory)
//	factory gitd    the push helper (runs as OS user factory-git)
//	factory version
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"thefactory/internal/api"
	"thefactory/internal/backend"
	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/engine"
	"thefactory/internal/gitd"
	"thefactory/internal/preview"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

var version = "dev"

func env(k, def string) string { return cmp.Or(os.Getenv(k), def) }

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(os.Args[min(2, len(os.Args)):])
	case "gitd":
		err = runGitd(os.Args[2:])
	case "add":
		err = runAdd(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, "factory add:", err)
			os.Exit(1)
		}
	case "version":
		fmt.Println(version)
	default:
		err = fmt.Errorf("unknown command %q (serve, gitd, add, version)", cmd)
	}
	if err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

func runGitd(args []string) error {
	fs := flag.NewFlagSet("gitd", flag.ExitOnError)
	sock := fs.String("socket", env("FACTORY_GITD_SOCKET", "/run/factory/gitd.sock"), "Unix socket")
	dir := fs.String("dir", env("FACTORY_GITD_DIR", "/data/gitd"), "mirror directory")
	key := fs.String("key", env("FACTORY_PUSH_KEY", filepath.Join(os.Getenv("HOME"), ".ssh", "id_ed25519")), "SSH push key")
	fs.Parse(args)
	ctx, cancel := signalContext()
	defer cancel()
	os.MkdirAll(*dir, 0o755)
	svc := &gitd.Service{Dir: *dir, KeyPath: *key, Home: filepath.Dir(*key)}
	slog.Info("gitd listening", "socket", *sock, "key", svc.HasKey())
	return gitd.Serve(ctx, svc, *sock)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := fs.String("data", env("FACTORY_DATA", "/data"), "data directory")
	settingsPath := fs.String("settings", env("FACTORY_SETTINGS", ""), "settings.yaml (default <data>/settings.yaml)")
	webDir := fs.String("web", env("FACTORY_WEB", "/opt/factory/web"), "built React board")
	skillsDir := fs.String("skills", env("FACTORY_SKILLS", ""), "factory skills directory")
	smoke := fs.String("smoke", env("FACTORY_SMOKE", "/opt/factory/smoke/smoke.cjs"), "Playwright smoke script")
	listen := fs.String("listen", env("FACTORY_LISTEN", ""), "listen address (default from settings)")
	agentUser := fs.String("agent-user", env("FACTORY_AGENT_USER", ""), "OS user for agent work (empty: current user)")
	gitdSocket := fs.String("gitd", env("FACTORY_GITD_SOCKET", ""), "gitd socket (empty: push in-process; dev only)")
	gitdDir := fs.String("gitd-dir", env("FACTORY_GITD_DIR", ""), "gitd mirror directory")
	sources := fs.String("sources", env("FACTORY_SOURCES", "/mnt/source"), "folder holding the user's repos (the New project picker lists them)")
	fake := fs.Bool("fake-backends", os.Getenv("FACTORY_FAKE_BACKENDS") == "1", "use scripted fake backends (testing)")
	fs.Parse(args)

	// Git and agents run with other working directories, so relative paths
	// (e.g. -data ./.dev-data) must be resolved once, here.
	for _, p := range []*string{dataDir, skillsDir, smoke, gitdDir, settingsPath, sources} {
		if *p != "" {
			abs, err := filepath.Abs(*p)
			if err != nil {
				return fmt.Errorf("resolve %s: %w", *p, err)
			}
			*p = abs
		}
	}

	if *settingsPath == "" {
		*settingsPath = filepath.Join(*dataDir, "settings.yaml")
	}
	if err := os.MkdirAll(filepath.Join(*dataDir, "db"), 0o700); err != nil {
		return err
	}
	settings, err := config.LoadSettings(*settingsPath)
	if err != nil {
		return err
	}
	settings.DataDir = *dataDir
	if g := settings.CancelGrace(); g > 0 {
		backend.Grace = g // SIGINT, then SIGTERM after this grace
	}
	if *skillsDir != "" {
		settings.SkillsDir = *skillsDir
	}
	if *gitdDir == "" {
		*gitdDir = filepath.Join(*dataDir, "gitd")
	}
	st, err := store.Open(filepath.Join(*dataDir, "db", "factory.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	runner := &sandbox.Runner{AgentUser: *agentUser}
	if *agentUser != "" {
		runner.AgentHome = env("FACTORY_AGENT_HOME", "/home/"+*agentUser)
	}
	// API keys (optional alternatives to subscription sign-in) and a few
	// tool settings pass through to agent processes; nothing else does.
	apiKey := os.Getenv("ANTHROPIC_API_KEY") != ""
	for _, k := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "CODEX_API_KEY", "DISABLE_AUTOUPDATER",
		"PLAYWRIGHT_BROWSERS_PATH", "NODE_PATH", "COREPACK_ENABLE_DOWNLOAD_PROMPT", "TZ",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if v := os.Getenv(k); v != "" {
			runner.Env = append(runner.Env, k+"="+v)
		}
	}

	var pusher gitd.Pusher
	if *gitdSocket != "" {
		pusher = &gitd.Client{Socket: *gitdSocket, MirrorDir: *gitdDir}
	} else {
		slog.Warn("no gitd socket: pushing in-process (development only; agents share the server's user)")
		pusher = &gitd.Service{Dir: *gitdDir}
	}
	ws := &workspace.Manager{DataDir: *dataDir, SkillsDir: settings.SkillsDir, Run: runner, Git: pusher}

	claudeBin, codexBin := env("FACTORY_CLAUDE_BIN", "claude"), env("FACTORY_CODEX_BIN", "codex")
	backs := map[string]backend.Backend{}
	if *fake {
		backs["claude"] = &backend.Fake{BackendName: "claude", Delay: time.Second, Runner: runner}
		backs["codex"] = &backend.Fake{BackendName: "codex", Delay: time.Second, Runner: runner}
	} else {
		backs["claude"] = &backend.Claude{Bin: claudeBin, Runner: runner, Bypass: runner.Sandboxed(), APIKey: apiKey}
		backs["codex"] = &backend.Codex{Bin: codexBin, Runner: runner, Bypass: runner.Sandboxed()}
	}
	b := bus.New()
	pv := preview.New(runner, settings.PreviewPorts.From, settings.PreviewPorts.To)
	e := engine.New(st, b, settings, backs, ws, runner, pusher, pv)
	e.SettingsPath = *settingsPath
	e.SourceRoot = *sources
	if _, err := os.Stat(*smoke); err == nil {
		e.SmokeScript = *smoke
	} else {
		slog.Warn("smoke script not found; Verifying runs without the smoke check", "path", *smoke, "err", err)
	}

	addr := *listen
	if addr == "" {
		addr = settings.Network.Listen
	}
	srv := &api.Server{E: e, StaticDir: *webDir, Version: version,
		Terminal: &api.Terminal{Runner: runner, Lookup: api.BackendSignIns(backs),
			OnExit: func() { go e.RefreshBackends(context.Background()) }}}
	if settings.Network.Exposed {
		srv.Password = settings.Network.Password
		srv.AllowHosts = settings.Network.AllowHosts
	}
	httpSrv := &http.Server{Addr: addr, Handler: srv.Router(), ReadHeaderTimeout: 10 * time.Second}

	ctx, cancel := signalContext()
	defer cancel()
	engineDone := make(chan struct{})
	var runErr error
	go func() {
		if runErr = e.Run(ctx); runErr != nil {
			cancel() // shut the HTTP server down too
		}
		close(engineDone)
	}()
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		httpSrv.Shutdown(sctx)
	}()
	slog.Info("thefactory listening", "addr", addr, "version", version, "agent_user", *agentUser, "fake", *fake)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// Let cancelled stages stop their agent CLIs (SIGINT, SIGTERM, SIGKILL)
	// before the process exits and orphans them.
	select {
	case <-engineDone:
		return runErr
	case <-time.After(30 * time.Second):
		slog.Warn("stages still stopping after 30s; exiting")
	}
	return nil
}
