// Package api serves the board's HTTP API (api/openapi.yaml), the live
// stream, the sign-in terminal and the React build.
package api

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/engine"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
)

type Server struct {
	E          *engine.Engine
	StaticDir  string   // web/dist
	Password   string   // required when exposed
	AllowHosts []string // extra Host header values allowed (when exposed)
	Version    string
	Terminal   *Terminal
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(s.guard)
	r.Route("/api", func(r chi.Router) {
		st, e := s.E.Store, s.E
		r.Get("/health", s.health)
		r.Get("/projects", s.listProjects)
		r.Post("/projects", s.createProject)
		r.Get("/sources", s.listSources)
		r.Get("/projects/{id}", get(st.GetProject))
		r.Patch("/projects/{id}", s.patchProject)
		r.Delete("/projects/{id}", s.deleteProject)
		r.Put("/projects/{id}/columns/{column}/mode", s.setColumnMode)
		r.Get("/projects/{id}/setup", get(e.Setup))
		r.Put("/projects/{id}/setup", s.saveSetup)
		r.Post("/projects/{id}/baseline", s.background("baseline", e.Baseline))
		r.Post("/projects/{id}/onboard", s.background("onboard", e.Onboard))
		r.Post("/projects/{id}/librarian", getStatus(http.StatusCreated, e.RunLibrarianNow))
		r.Post("/projects/{id}/merges/check", get(e.CheckMergesNow))
		r.Get("/projects/{id}/remote", get(e.Remote))
		r.Post("/projects/{id}/remote/test", s.testRemote)
		r.Get("/projects/{id}/cards", get(func(ctx context.Context, id int64) ([]*store.Card, error) { return st.ListCards(ctx, id) }))
		r.Post("/projects/{id}/cards", s.createCard)
		r.Get("/projects/{id}/metrics", get(e.Metrics))
		r.Get("/projects/{id}/run", get(e.GetRunKit))
		r.Post("/projects/{id}/run", s.startRunKit)
		r.Delete("/projects/{id}/run", get(func(ctx context.Context, id int64) (*engine.RunKitView, error) {
			if err := e.StopRunKit(ctx, id); err != nil {
				return nil, err
			}
			return e.GetRunKit(ctx, id)
		}))
		r.Get("/projects/{id}/run/logs", s.runKitLogs)

		r.Get("/cards/{id}", get(st.GetCard))
		r.Patch("/cards/{id}", s.patchCard)
		r.Delete("/cards/{id}", act(e.DeleteCard))
		r.Post("/cards/{id}/move", s.moveCard)
		r.Get("/cards/{id}/thread", get(st.ListThread))
		r.Post("/cards/{id}/thread", s.postThread)
		r.Get("/cards/{id}/events", get(st.ListCardEvents))
		r.Get("/cards/{id}/runs", get(st.ListRuns))
		r.Get("/cards/{id}/artifacts", get(st.ListArtifacts))
		r.Get("/cards/{id}/diff", get(e.CardDiff))
		r.Put("/cards/{id}/plan", s.editPlan)
		r.Post("/cards/{id}/retry", act(e.RetryCard))
		r.Post("/cards/{id}/cancel", act(invalidOnErr(e.CancelCardRun)))
		r.Post("/cards/{id}/unlock-tests", act(e.UnlockTests))
		r.Post("/cards/{id}/merged", act(e.MarkMergedByHand))
		r.Post("/cards/{id}/rebase", act(e.RefreshCard))
		r.Get("/cards/{id}/pr", get(e.CardPRView))

		r.Get("/artifacts/{id}", s.getArtifact)
		r.Get("/artifacts/{id}/files/*", s.getArtifactFile)

		r.Post("/projects/{id}/attachments", s.uploadAttachment(false))
		r.Get("/cards/{id}/attachments", get(st.ListCardAttachments))
		r.Post("/cards/{id}/attachments", s.uploadAttachment(true))
		r.Get("/attachments/{id}", s.getAttachment)
		r.Delete("/attachments/{id}", act(e.DeleteAttachment))

		r.Get("/gates", s.listGates)
		r.Post("/gates/{id}/approve", s.decide(true))
		r.Post("/gates/{id}/reject", s.decide(false))

		r.Get("/runs/{id}", get(st.GetRun))
		r.Get("/runs/{id}/events", s.listRunEvents)
		r.Post("/runs/{id}/cancel", s.cancelRun)

		r.Get("/backends", s.listBackends)
		r.Post("/backends/{name}/check", s.checkBackend)
		r.Get("/github/token", s.githubToken)
		r.Put("/github/token", s.setGitHubToken)
		r.Delete("/github/token", s.clearGitHubToken)
		r.Get("/settings", s.getSettings)
		r.Patch("/settings", s.patchSettings)

		r.Post("/ideas", s.ideaTurn)
		r.Get("/ideas/{id}", s.getIdea)

		r.Get("/stream", s.stream)
		if s.Terminal != nil {
			r.Get("/terminal", s.Terminal.ServeHTTP)
		}
		r.NotFound(func(w http.ResponseWriter, r *http.Request) { writeErr(w, http.StatusNotFound, "not found") })
	})
	r.Get("/*", s.static)
	return r
}

// guard applies the network rules: a Host allowlist (against DNS
// rebinding), JSON-only mutations and same-origin checks (against CSRF from
// other sites open in the browser), and a password when exposed.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		allowed := host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]"
		for _, h := range s.AllowHosts {
			if strings.EqualFold(h, host) {
				allowed = true
			}
		}
		if !allowed {
			writeErr(w, http.StatusForbidden, "host not allowed: set network.exposed and allowed hosts to reach the board this way")
			return
		}
		if s.Password != "" {
			_, pw, ok := r.BasicAuth()
			if !ok || subtle.ConstantTimeCompare([]byte(pw), []byte(s.Password)) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="thefactory"`)
				writeErr(w, http.StatusUnauthorized, "password required")
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if o := r.Header.Get("Origin"); o != "" && !sameOrigin(o, r.Host) {
				writeErr(w, http.StatusForbidden, "cross-origin request refused")
				return
			}
			if r.ContentLength != 0 && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				writeErr(w, http.StatusUnsupportedMediaType, "use application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func sameOrigin(origin, host string) bool {
	o := strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://")
	return strings.EqualFold(o, host)
}

// ---- helpers

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func fail(w http.ResponseWriter, err error) {
	var inv *engine.ErrInvalid
	var busy *engine.ErrBusy
	switch {
	case errors.As(err, &inv):
		writeErr(w, http.StatusBadRequest, inv.Msg)
	case errors.As(err, &busy):
		writeErr(w, http.StatusConflict, busy.Msg)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	default:
		slog.Error("api", "err", err)
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func idParam(r *http.Request) (int64, error) {
	return strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
}

func decode(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<20))
	if err := dec.Decode(v); err != nil && err != io.EOF {
		return &engine.ErrInvalid{Msg: "bad JSON: " + err.Error()}
	}
	return nil
}

func ok(w http.ResponseWriter) { writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) }

// reply writes v, or the error.
func reply(w http.ResponseWriter, code int, v any, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, code, v)
}

// get serves fn(id) as JSON.
func get[T any](fn func(context.Context, int64) (T, error)) http.HandlerFunc {
	return getStatus(http.StatusOK, fn)
}

func getStatus[T any](code int, fn func(context.Context, int64) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withID(w, r, func(id int64) {
			v, err := fn(r.Context(), id)
			reply(w, code, v, err)
		})
	}
}

// act runs fn(id) and answers {"ok": true}.
func act(fn func(context.Context, int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withID(w, r, func(id int64) { reply(w, http.StatusOK, map[string]bool{"ok": true}, fn(r.Context(), id)) })
	}
}

// invalidOnErr reports fn's errors as bad requests.
func invalidOnErr(fn func(context.Context, int64) error) func(context.Context, int64) error {
	return func(ctx context.Context, id int64) error {
		if err := fn(ctx, id); err != nil {
			return &engine.ErrInvalid{Msg: err.Error()}
		}
		return nil
	}
}

// withID wraps handlers that take the {id} path param.
func withID(w http.ResponseWriter, r *http.Request, fn func(id int64)) {
	id, err := idParam(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad id")
		return
	}
	fn(id)
}

// ---- handlers

// deleteProject removes a project from the factory (never the user's repo).
// ?force=1 cancels its running work first; without it, running work is a 409.
func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		if err := s.E.DeleteProject(r.Context(), id, r.URL.Query().Get("force") == "1"); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "version": s.Version})
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.E.Store.ListProjects(r.Context())
	reply(w, http.StatusOK, ps, err)
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var np engine.NewProject
	if err := decode(r, &np); err != nil {
		fail(w, err)
		return
	}
	p, err := s.E.CreateProject(r.Context(), np)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) listSources(w http.ResponseWriter, r *http.Request) {
	src, err := s.E.ListSources(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"root": cmp.Or(s.E.SourceRoot, engine.DefaultSourceRoot), "sources": src})
}

func (s *Server) patchProject(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body engine.ProjectPatch
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		p, err := s.E.PatchProject(r.Context(), id, body)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, p)
	})
}

func (s *Server) setColumnMode(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			Mode string `json:"mode"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		p, err := s.E.SetColumnMode(r.Context(), id, chi.URLParam(r, "column"), body.Mode)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, p)
	})
}

func (s *Server) saveSetup(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			Files map[string]string `json:"files"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		p, err := s.E.Store.GetProject(r.Context(), id)
		if err != nil {
			fail(w, err)
			return
		}
		if err := s.E.SaveDrafts(p, body.Files); err != nil {
			fail(w, err)
			return
		}
		v, err := s.E.Setup(r.Context(), id)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, v)
	})
}

// background starts fn(id) and answers 202 at once.
func (s *Server) background(name string, fn func(context.Context, int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withID(w, r, func(id int64) {
			if err := s.E.ProjectBackground(id, name, func(ctx context.Context) error { return fn(ctx, id) }); err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
		})
	}
}

type acInput struct {
	Key   string `json:"key"`
	Given string `json:"given"`
	When  string `json:"when"`
	Then  string `json:"then"`
}

func toAC(in []acInput) []store.AC {
	out := []store.AC{}
	for _, a := range in {
		out = append(out, store.AC{Key: a.Key, Given: a.Given, When: a.When, Then: a.Then})
	}
	return out
}

func (s *Server) createCard(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			Title            string            `json:"title"`
			Description      string            `json:"description"`
			Type             string            `json:"type"`
			Priority         *int              `json:"priority"`
			Labels           []string          `json:"labels"`
			BlockedBy        []int64           `json:"blocked_by"`
			BackendOverrides map[string]string `json:"backend_overrides"`
			TestAuthor       *bool             `json:"test_author"`
			IsDraft          bool              `json:"is_draft"`
			AC               []acInput         `json:"acceptance_criteria"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		if _, err := s.E.Store.GetProject(r.Context(), id); err != nil {
			fail(w, err)
			return
		}
		prio := 2
		if body.Priority != nil {
			prio = *body.Priority
		}
		c := &store.Card{ProjectID: id, Title: body.Title, Description: body.Description, Type: body.Type, Priority: prio, Labels: body.Labels,
			BlockedBy: body.BlockedBy, BackendOverrides: body.BackendOverrides, TestAuthor: body.TestAuthor, IsDraft: body.IsDraft, AC: toAC(body.AC)}
		if err := s.E.CreateCard(r.Context(), c); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, c)
	})
}

func (s *Server) patchCard(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			engine.CardPatch
			AC *[]acInput `json:"acceptance_criteria"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		p := body.CardPatch
		if body.AC != nil {
			ac := toAC(*body.AC)
			p.AC = &ac
		}
		c, err := s.E.PatchCard(r.Context(), id, p)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, c)
	})
}

func (s *Server) moveCard(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			To       string   `json:"to_column"`
			Position *float64 `json:"position"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		c, err := s.E.MoveCard(r.Context(), id, body.To, body.Position)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, c)
	})
}

func (s *Server) testRemote(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			URL string `json:"url"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		v, err := s.E.TestRemote(r.Context(), id, body.URL)
		reply(w, http.StatusOK, v, err)
	})
}

// GitHub token: status only; the token itself passes through once to gitd.
func (s *Server) githubToken(w http.ResponseWriter, r *http.Request) {
	st, err := s.E.GitHubToken(r.Context())
	reply(w, http.StatusOK, st, err)
}

func (s *Server) setGitHubToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := decode(r, &body); err != nil {
		fail(w, err)
		return
	}
	st, err := s.E.SetGitHubToken(r.Context(), body.Token)
	reply(w, http.StatusOK, st, err)
}

func (s *Server) clearGitHubToken(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, map[string]bool{"ok": true}, s.E.ClearGitHubToken(r.Context()))
}

// startRunKit starts the project's app: card_id null runs the default
// branch, otherwise that card's worktree.
func (s *Server) startRunKit(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			CardID *int64 `json:"card_id"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		v, err := s.E.StartRunKit(r.Context(), id, body.CardID)
		reply(w, http.StatusAccepted, v, err)
	})
}

func (s *Server) runKitLogs(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		svc := r.URL.Query().Get("service")
		if svc == "" {
			writeErr(w, http.StatusBadRequest, "service is required")
			return
		}
		v, err := s.E.RunKitLog(r.Context(), id, svc)
		reply(w, http.StatusOK, v, err)
	})
}

func (s *Server) postThread(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			Body string `json:"body"`
			Kind string `json:"kind"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		if _, err := s.E.Store.GetCard(r.Context(), id); err != nil {
			fail(w, err)
			return
		}
		m, err := s.E.PostThread(r.Context(), id, body.Body, body.Kind)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, m)
	})
}

func (s *Server) editPlan(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		var body struct {
			Markdown string `json:"markdown"`
		}
		if err := decode(r, &body); err != nil {
			fail(w, err)
			return
		}
		if err := s.E.EditPlan(r.Context(), id, body.Markdown); err != nil {
			fail(w, err)
			return
		}
		ok(w)
	})
}

func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		a, err := s.E.Store.GetArtifact(r.Context(), id)
		if err != nil {
			fail(w, err)
			return
		}
		type view struct {
			*store.Artifact
			Content string   `json:"content"`
			Files   []string `json:"files"`
		}
		writeJSON(w, 200, view{Artifact: a, Content: string(a.Blob), Files: engine.ArtifactFiles(a.Path)})
	})
}

func (s *Server) getArtifactFile(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		a, err := s.E.Store.GetArtifact(r.Context(), id)
		if err != nil || a.Path == "" {
			writeErr(w, 404, "no files")
			return
		}
		rel := filepath.Clean("/" + chi.URLParam(r, "*"))
		path := filepath.Join(a.Path, rel)
		b, err := sandbox.ReadFile(a.Path, path)
		if err != nil {
			writeErr(w, 404, "not found")
			return
		}
		// Reports are agent-written HTML: sandbox them from the board's origin.
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts")
		http.ServeContent(w, r, filepath.Base(path), time.Time{}, strings.NewReader(string(b)))
	})
}

func (s *Server) listGates(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseInt(r.URL.Query().Get("project_id"), 10, 64)
	gs, err := s.E.Store.ListOpenGates(r.Context(), pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, gs)
}

func (s *Server) decide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withID(w, r, func(id int64) {
			var d engine.GateDecision
			if err := decode(r, &d); err != nil {
				fail(w, err)
				return
			}
			g, err := s.E.Decide(r.Context(), id, approve, d)
			if err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, 200, g)
		})
	}
}

func (s *Server) listRunEvents(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		ev, err := s.E.Store.ListRunEvents(r.Context(), id, after, limit)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, ev)
	})
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		run, err := s.E.Store.GetRun(r.Context(), id)
		if err != nil {
			fail(w, err)
			return
		}
		if run.CardID == nil || run.Status != "running" {
			writeErr(w, http.StatusBadRequest, "run is not running")
			return
		}
		reply(w, http.StatusOK, map[string]bool{"ok": true}, invalidOnErr(s.E.CancelCardRun)(r.Context(), *run.CardID))
	})
}

func (s *Server) listBackends(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.E.BackendStatuses())
}

func (s *Server) checkBackend(w http.ResponseWriter, r *http.Request) {
	err := s.E.CheckBackend(r.Context(), chi.URLParam(r, "name"))
	var inv *engine.ErrInvalid
	if errors.As(err, &inv) {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": err == nil, "error": errString(err)})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) settingsView() map[string]any {
	st := s.E.Settings
	off := st.DisabledBackends
	if off == nil {
		off = []string{}
	}
	accounts := map[string]config.BackendAccounts{}
	for name := range s.E.Backends {
		a := st.Accounts[name]
		if a.Names == nil {
			a.Names = []string{}
		}
		a.Active = st.Account(name)
		accounts[name] = a
	}
	return map[string]any{"accounts": accounts, "port": st.Port, "concurrency": st.Concurrency, "models": st.Models, "efforts": st.Efforts,
		"tiers": config.ModelTiers, "effort_levels": config.EffortLevels, "retention": st.Retention,
		"preview_ports": st.PreviewPorts, "stall_minutes": st.StallMinutes, "docker_socket": st.DockerSocket, "exposed": st.Network.Exposed,
		"disabled_backends": off}
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.settingsView())
}

func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request) {
	var p engine.SettingsPatch
	if err := decode(r, &p); err != nil {
		fail(w, err)
		return
	}
	if _, err := s.E.PatchSettings(p); err != nil {
		fail(w, err)
		return
	}
	s.E.Bus.Publish(bus.Event{Type: "backend.status", Data: s.E.BackendStatuses()})
	s.E.Wake()
	writeJSON(w, 200, s.settingsView())
}

func (s *Server) ideaView(ctx context.Context, is *store.IdeaSession) (map[string]any, error) {
	cards, err := s.E.Store.ListCards(ctx, is.ProjectID)
	if err != nil {
		return nil, err
	}
	drafts := []*store.Card{}
	for _, c := range cards {
		if c.IsDraft {
			drafts = append(drafts, c)
		}
	}
	return map[string]any{"id": is.ID, "project_id": is.ProjectID, "messages": is.Messages, "busy": s.E.IdeaBusy(is.ID), "drafts": drafts}, nil
}

func (s *Server) ideaTurn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProjectID int64   `json:"project_id"`
		SessionID int64   `json:"session_id"`
		Message   string  `json:"message"`
		ImageIDs  []int64 `json:"image_ids"`
	}
	if err := decode(r, &body); err != nil {
		fail(w, err)
		return
	}
	is, err := s.E.IdeaTurn(r.Context(), body.ProjectID, body.SessionID, body.Message, body.ImageIDs)
	if err != nil {
		fail(w, err)
		return
	}
	v, err := s.ideaView(r.Context(), is)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, v)
}

func (s *Server) getIdea(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		is, err := s.E.Store.GetIdeaSession(r.Context(), id)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := s.ideaView(r.Context(), is)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, v)
	})
}

// stream is the single SSE feed the board listens to.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	fl, okf := w.(http.Flusher)
	if !okf {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.E.Bus.Subscribe()
	defer cancel()
	hello, _ := json.Marshal(bus.Event{Type: "hello", Data: map[string]any{"backends": s.E.BackendStatuses(), "version": s.Version}})
	fmt.Fprintf(w, "retry: 3000\ndata: %s\n\n", hello)
	fl.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", msg)
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// static serves the React build with SPA fallback.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if s.StaticDir == "" {
		writeErr(w, 404, "board not built")
		return
	}
	p := filepath.Join(s.StaticDir, filepath.Clean("/"+r.URL.Path))
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		if strings.Contains(p, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFile(w, r, p)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(s.StaticDir, "index.html"))
}

// uploadAttachment stores an image sent as JSON {name, data} with data in
// base64 (the guard admits only JSON bodies). onCard: {id} is a card;
// otherwise a project, and the upload waits for an idea chat message.
func (s *Server) uploadAttachment(onCard bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withID(w, r, func(id int64) {
			var body struct {
				Name string `json:"name"`
				Data []byte `json:"data"`
			}
			// base64 is 4/3 of the bytes; leave room for the name.
			if err := json.NewDecoder(io.LimitReader(r.Body, engine.MaxAttachmentBytes*4/3+64<<10)).Decode(&body); err != nil {
				writeErr(w, http.StatusBadRequest, "bad upload: "+err.Error())
				return
			}
			var a *store.Attachment
			var err error
			if onCard {
				a, err = s.E.AddAttachment(r.Context(), 0, id, body.Name, body.Data)
			} else {
				a, err = s.E.AddAttachment(r.Context(), id, 0, body.Name, body.Data)
			}
			reply(w, http.StatusCreated, a, err)
		})
	}
}

// getAttachment serves an image's bytes. The type was sniffed on upload;
// nosniff and a locked-down CSP keep the browser from reading it as
// anything else.
func (s *Server) getAttachment(w http.ResponseWriter, r *http.Request) {
	withID(w, r, func(id int64) {
		a, err := s.E.Store.GetAttachment(r.Context(), id)
		if err != nil {
			fail(w, err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", a.Mime)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, max-age=31536000, immutable") // ids are never reused (AUTOINCREMENT), so an id's bytes never change
		h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": a.Name}))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.Blob))
	})
}
