package store

import (
	"context"
	"encoding/json"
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
