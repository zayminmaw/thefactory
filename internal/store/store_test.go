package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCardRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	p := &Project{Name: "demo", KeyPrefix: "FAC", ClonePath: "/x"}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	c := &Card{ProjectID: p.ID, Title: "Add button", AC: []AC{{Given: "a page", When: "I click", Then: "it works"}}}
	if err := s.CreateCard(ctx, c); err != nil {
		t.Fatal(err)
	}
	if c.Key != "FAC-1" {
		t.Fatalf("key = %s", c.Key)
	}
	c2 := &Card{ProjectID: p.ID, Title: "Second", BlockedBy: []int64{c.ID}}
	if err := s.CreateCard(ctx, c2); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCard(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.AC) != 1 || got.AC[0].Key != "AC-1" || got.Column != "todo" {
		t.Fatalf("bad card %+v", got)
	}
	got.Column = "ready"
	tr := true
	got.TestAuthor = &tr
	if err := s.UpdateCard(ctx, got); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAC(ctx, got.ID, []AC{{Given: "g", When: "w", Then: "t"}, {Given: "g2", When: "w2", Then: "t2"}}); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.GetCard(ctx, got.ID); len(again.AC) != 2 || again.AC[1].Key != "AC-2" {
		t.Fatalf("SetAC: %+v", again.AC)
	}
	got2, _ := s.GetCard(ctx, c2.ID)
	if len(got2.BlockedBy) != 1 || got2.BlockedBy[0] != c.ID {
		t.Fatalf("blocked_by %v", got2.BlockedBy)
	}
	cards, err := s.ListCards(ctx, p.ID, "ready")
	if err != nil || len(cards) != 1 || cards[0].TestAuthor == nil || !*cards[0].TestAuthor {
		t.Fatalf("list %v %v", cards, err)
	}
}

func TestRunEventsCompressed(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	p := &Project{Name: "demo", KeyPrefix: "FAC", ClonePath: "/x"}
	s.CreateProject(ctx, p)
	r := &Run{ProjectID: p.ID, Role: "implementer", Backend: "claude", Attempt: 1}
	if err := s.CreateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := s.AddRunEvent(ctx, &RunEvent{RunID: r.ID, Seq: int64(i), Type: "text", Payload: json.RawMessage(`{"n":1}`)}); err != nil {
			t.Fatal(err)
		}
	}
	ev, err := s.ListRunEvents(ctx, r.ID, 1, 10)
	if err != nil || len(ev) != 2 || string(ev[0].Payload) != `{"n":1}` {
		t.Fatalf("%v %v", ev, err)
	}
}

func TestSignaturesAndGates(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	p := &Project{Name: "demo", KeyPrefix: "FAC", ClonePath: "/x"}
	s.CreateProject(ctx, p)
	for card := int64(1); card <= 3; card++ {
		n, err := s.RecordSignature(ctx, p.ID, card, 0, "abc", "TypeError x")
		if err != nil || n != int(card) {
			t.Fatalf("n=%d err=%v", n, err)
		}
	}
	rec, err := s.RecurringSignatures(ctx, p.ID, 3)
	if err != nil || len(rec) != 1 || len(rec[0].Cards) != 3 {
		t.Fatalf("%v %v", rec, err)
	}
	g := &Gate{ProjectID: p.ID, Kind: "push_approval"}
	if err := s.CreateGate(ctx, g); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideGate(ctx, g.ID, "approved", "human", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideGate(ctx, g.ID, "approved", "human", ""); err == nil {
		t.Fatal("deciding twice should fail")
	}
}

// CreateCard must keep the fields the engine sets on special cards: the
// initializer's allow_protected and risk reasons were once dropped on insert.
func TestCreateCardKeepsProtectedAndReasons(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	p := &Project{Name: "demo", KeyPrefix: "FAC", ClonePath: "/x"}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	c := &Card{ProjectID: p.ID, Title: "Init", Kind: KindInitializer, AllowProtected: true, RiskReasons: []string{"high: initializer card"}}
	if err := s.CreateCard(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCard(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AllowProtected || len(got.RiskReasons) != 1 {
		t.Fatalf("allow_protected=%v reasons=%v", got.AllowProtected, got.RiskReasons)
	}
}

// A blocker named twice (by the Ticket Writer and by the initializer rule)
// is stored and shown once.
func TestBlockedByDeduped(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	p := &Project{Name: "demo", KeyPrefix: "FAC", ClonePath: "/x"}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	a := &Card{ProjectID: p.ID, Title: "A"}
	if err := s.CreateCard(ctx, a); err != nil {
		t.Fatal(err)
	}
	b := &Card{ProjectID: p.ID, Title: "B", BlockedBy: []int64{a.ID, a.ID}}
	if err := s.CreateCard(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCard(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.BlockedBy) != 1 || got.BlockedBy[0] != a.ID {
		t.Fatalf("blocked_by = %v", got.BlockedBy)
	}
	// Rows written before the fix still hold duplicates; reads drop them.
	if _, err := s.w.ExecContext(ctx, `UPDATE cards SET blocked_by_json=? WHERE id=?`, fmt.Sprintf("[%d,%d]", a.ID, a.ID), b.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetCard(ctx, b.ID); len(got.BlockedBy) != 1 {
		t.Fatalf("legacy row: blocked_by = %v", got.BlockedBy)
	}
}

// A card that others wait on stays unfinished after it is pushed, until its
// branch is merged: they start from the default branch and need its work.
// The same holds for the initializer's hold on its project.
func TestUnfinishedUntilMerged(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	p := &Project{Name: "demo", KeyPrefix: "FAC", ClonePath: "/x"}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	init := &Card{ProjectID: p.ID, Title: "Init", Kind: KindInitializer}
	noPush := &Card{ProjectID: p.ID, Title: "Done without a push"}
	for _, c := range []*Card{init, noPush} {
		if err := s.CreateCard(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	noPush.Column = "done"
	if err := s.UpdateCard(ctx, noPush); err != nil {
		t.Fatal(err)
	}
	check := func(stage string, wantPending, wantGated bool) {
		t.Helper()
		pending, err := s.PendingAmong(ctx, []int64{init.ID, noPush.ID})
		if err != nil {
			t.Fatal(err)
		}
		gated, err := s.GatedProjects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if pending[init.ID] != wantPending || gated[p.ID] != wantGated || pending[noPush.ID] {
			t.Fatalf("%s: pending=%v gated=%v", stage, pending, gated)
		}
	}
	check("in to do", true, true)
	init.Column, init.PushedSHA = "done", "abc123"
	if err := s.UpdateCard(ctx, init); err != nil {
		t.Fatal(err)
	}
	check("pushed", true, true)
	init.Merged = true
	if err := s.UpdateCard(ctx, init); err != nil {
		t.Fatal(err)
	}
	check("merged", false, false)
}

// The board caches an image by its id forever, so a deleted attachment's id
// must never come back.
func TestAttachmentIDsAreNotReused(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	p := &Project{Name: "demo", KeyPrefix: "FAC", ClonePath: "/x"}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	a := &Attachment{ProjectID: p.ID, Mime: "image/png", Blob: []byte("a")}
	if err := s.AddAttachment(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAttachment(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	b := &Attachment{ProjectID: p.ID, Mime: "image/png", Blob: []byte("b")}
	if err := s.AddAttachment(ctx, b); err != nil {
		t.Fatal(err)
	}
	if b.ID == a.ID {
		t.Fatalf("id %d reused after delete", a.ID)
	}
}
