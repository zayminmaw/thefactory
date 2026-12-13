package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"thefactory/internal/board"
	"thefactory/internal/risk"
	"thefactory/internal/store"
)

// holdForOverlap makes a freshly planned card wait for unfinished cards whose
// plans touch the same files, so two branches don't change the same code at
// once. It adds those cards to blocked_by; the scheduler keeps the card out
// of Building until they are Done (or deleted). Only cards past Ready with a
// saved plan count. A card never waits on one that already waits on it,
// directly or through others, so holds cannot form a cycle. The check runs
// under a per-project lock so two plans finishing together see each other's
// holds.
func (e *Engine) holdForOverlap(ctx context.Context, se *stageEnv, gen int64, files []string) error {
	if len(files) == 0 {
		return nil
	}
	unlock := e.overlapMu.lock(se.proj.ID)
	defer unlock()
	cards, err := e.Store.ListCards(ctx, se.proj.ID)
	if err != nil {
		return err
	}
	var self *store.Card
	var ids []int64
	for _, c := range cards {
		if c.ID == se.card.ID {
			self = c
		} else if c.Column != board.ToDo && c.Column != board.Ready && c.Column != board.Done {
			ids = append(ids, c.ID)
		}
	}
	if self == nil || len(ids) == 0 {
		return nil
	}
	plans, err := e.Store.LatestArtifactBlobs(ctx, "plan_json", ids)
	if err != nil {
		return err
	}
	waiting := waitingOn(cards, self.ID)
	var add []int64
	var why []string
	for _, c := range cards {
		blob, ok := plans[c.ID]
		if !ok || waiting[c.ID] || slices.Contains(self.BlockedBy, c.ID) {
			continue
		}
		var other struct {
			Files []string `json:"files"`
		}
		if json.Unmarshal(blob, &other) != nil {
			continue
		}
		shared := sharedPaths(files, other.Files)
		if len(shared) == 0 {
			continue
		}
		if len(shared) > 5 {
			shared = append(shared[:5], fmt.Sprintf("%d more", len(shared)-5))
		}
		add = append(add, c.ID)
		why = append(why, fmt.Sprintf("%s (%s)", c.Key, strings.Join(shared, ", ")))
	}
	if len(add) == 0 {
		return nil
	}
	err = e.updateCard(ctx, self.ID, gen, func(c *store.Card) {
		for _, id := range add {
			if !slices.Contains(c.BlockedBy, id) {
				c.BlockedBy = append(c.BlockedBy, id)
			}
		}
	})
	if err != nil {
		return err
	}
	e.note(ctx, self.ID, "system", "note", "Waits before Building until these cards are Done, because their plans touch the same files: "+
		strings.Join(why, "; ")+". Remove a dependency in the card editor to build now anyway.")
	return nil
}

// waitingOn returns the unfinished cards that wait on target through
// blocked_by, directly or through others: one walk back from target.
func waitingOn(cards []*store.Card, target int64) map[int64]bool {
	waiters := map[int64][]int64{} // blocker -> cards blocked by it
	for _, c := range cards {
		if c.Column == board.Done {
			continue
		}
		for _, b := range c.BlockedBy {
			waiters[b] = append(waiters[b], c.ID)
		}
	}
	seen := map[int64]bool{}
	stack := []int64{target}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, w := range waiters[id] {
			if !seen[w] {
				seen[w] = true
				stack = append(stack, w)
			}
		}
	}
	return seen
}

// sharedPaths lists paths in a that b also touches: the same file, or one
// inside a directory the other lists.
func sharedPaths(a, b []string) []string {
	var bs []string
	for _, y := range b {
		if y = risk.CleanPath(y); y != "" {
			bs = append(bs, y)
		}
	}
	var out []string
	for _, x := range a {
		x = risk.CleanPath(x)
		if x == "" || slices.Contains(out, x) {
			continue
		}
		if slices.ContainsFunc(bs, func(y string) bool {
			return x == y || strings.HasPrefix(x, y+"/") || strings.HasPrefix(y, x+"/")
		}) {
			out = append(out, x)
		}
	}
	slices.Sort(out)
	return out
}
