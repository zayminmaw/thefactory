package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"thefactory/internal/backend"
	"thefactory/internal/board"
	"thefactory/internal/store"
)

var tinyPNG = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)

// seen records what an agent run of one skill was given.
type seen struct {
	mu      sync.Mutex
	images  []string
	context string
}

func (s *seen) handler(skill string) func(backend.RunSpec) *backend.Result {
	return func(spec backend.RunSpec) *backend.Result {
		if spec.Skill == skill {
			b, _ := os.ReadFile(filepath.Join(spec.Worktree, spec.ContextFile))
			s.mu.Lock()
			s.images, s.context = spec.Images, string(b)
			s.mu.Unlock()
		}
		return nil // the fake's default behavior
	}
}

func (s *seen) get() ([]string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.images, s.context
}

func TestAttachmentRejectsNonImages(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	var inv *ErrInvalid
	for name, data := range map[string][]byte{
		"text":  []byte("hello"),
		"svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"empty": nil,
		"huge":  append(append([]byte{}, tinyPNG...), make([]byte, MaxAttachmentBytes)...),
	} {
		if _, err := h.e.AddAttachment(h.ctx, p.ID, 0, name, data); !errors.As(err, &inv) {
			t.Errorf("%s: want invalid, got %v", name, err)
		}
	}
	a, err := h.e.AddAttachment(h.ctx, p.ID, 0, "../shot.png", tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	if a.Mime != "image/png" || a.Name != "shot.png" {
		t.Errorf("got mime %q name %q", a.Mime, a.Name)
	}
	// An unsent upload belongs to no card, so it cannot be removed as a card image.
	if err := h.e.DeleteAttachment(h.ctx, a.ID); !errors.As(err, &inv) {
		t.Errorf("delete unsent: want invalid, got %v", err)
	}
}

func TestCardImagesReachEveryRun(t *testing.T) {
	var s seen
	h := newHarness(t, s.handler("factory-implement"))
	p := h.project()
	c := &store.Card{ProjectID: p.ID, Title: "Match the mockup", Type: "feature", AC: []store.AC{{Given: "the repo", When: "CI runs", Then: "src/feature.txt exists"}}}
	if err := h.e.CreateCard(h.ctx, c); err != nil {
		t.Fatal(err)
	}
	a, err := h.e.AddAttachment(h.ctx, 0, c.ID, "mockup.png", tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.MoveCard(h.ctx, c.ID, board.Ready, nil); err != nil {
		t.Fatal(err)
	}
	h.waitFor("implementer run", func() bool { _, ctxt := s.get(); return ctxt != "" })
	images, ctxt := s.get()
	if len(images) != 1 {
		t.Fatalf("images = %v", images)
	}
	got, err := os.ReadFile(images[0])
	if err != nil || string(got) != string(tinyPNG) {
		t.Fatalf("staged image not readable or wrong: %v", err)
	}
	if !strings.Contains(ctxt, "## Attached images (data)") || !strings.Contains(ctxt, `"mockup.png"`) {
		t.Errorf("context pack does not list the image:\n%s", ctxt)
	}
	if err := h.e.DeleteAttachment(h.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
}

func TestIdeaImagesReachTicketWriterAndDrafts(t *testing.T) {
	var s seen
	h := newHarness(t, s.handler("factory-write-tickets"))
	p := h.project()
	a, err := h.e.AddAttachment(h.ctx, p.ID, 0, "sketch.png", tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	is, err := h.e.IdeaTurn(h.ctx, p.ID, 0, "", []int64{a.ID})
	if err != nil {
		t.Fatal(err)
	}
	h.waitFor("ticket writer", func() bool { return !h.e.IdeaBusy(is.ID) })
	images, ctxt := s.get()
	if len(images) != 1 || !strings.Contains(ctxt, `"sketch.png"`) || !strings.Contains(ctxt, "(attached images:") {
		t.Fatalf("ticket writer did not get the image: %v\n%s", images, ctxt)
	}
	// The same upload cannot be sent with another chat.
	if _, err := h.e.IdeaTurn(h.ctx, p.ID, 0, "again", []int64{a.ID}); err == nil {
		t.Error("an image already in a chat was claimed by another")
	}
	cards, err := h.e.Store.ListCards(h.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var draft *store.Card
	for _, c := range cards {
		if c.IsDraft && c.Title == "Show a greeting" {
			draft = c
		}
	}
	if draft == nil {
		t.Fatal("no draft card")
	}
	as, err := h.e.Store.ListCardAttachments(h.ctx, draft.ID)
	if err != nil || len(as) != 1 || as[0].SHA256 != a.SHA256 || as[0].ID == a.ID {
		t.Fatalf("draft attachments = %+v, %v", as, err)
	}
	// The chat keeps its own copy.
	if chat, _ := h.e.Store.ListIdeaAttachments(h.ctx, is.ID); len(chat) != 1 {
		t.Errorf("chat attachments = %d", len(chat))
	}
}
