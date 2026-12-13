// Package board holds the column model and the rules for human moves
// (SPEC.md › Board and card lifecycle). It is pure: no I/O.
package board

import (
	"fmt"
	"slices"
)

const (
	ToDo      = "todo"
	Ready     = "ready"
	Planning  = "planning"
	Building  = "building"
	Review    = "review"
	Verifying = "verifying"
	Done      = "done"
	NeedsYou  = "needs_you"
)

// Columns in board order.
var Columns = []string{ToDo, Ready, Planning, Building, Review, Verifying, Done, NeedsYou}

// CardTypes are the allowed card types.
var CardTypes = []string{"feature", "bug", "chore", "spike"}

// Pipeline is the automatic path.
var Pipeline = []string{ToDo, Ready, Planning, Building, Review, Verifying, Done}

func Valid(col string) bool { return slices.Contains(Columns, col) }

// Next returns the column after col on the automatic path.
func Next(col string) string {
	i := slices.Index(Pipeline, col)
	if i < 0 || i == len(Pipeline)-1 {
		return ""
	}
	return Pipeline[i+1]
}

// Prev returns the column before col on the automatic path.
func Prev(col string) string {
	i := slices.Index(Pipeline, col)
	if i <= 0 {
		return ""
	}
	return Pipeline[i-1]
}

// Modal columns have an auto/manual switch. To do -> Ready is always a human
// drag, so Ready is not switchable.
var Modal = []string{Planning, Building, Review, Verifying, Done}

// Mode returns auto or manual for a column given the project's switches.
func Mode(modes map[string]string, col string) string {
	if !slices.Contains(Modal, col) {
		return "auto"
	}
	if modes[col] == "manual" {
		return "manual"
	}
	return "auto"
}

// CardState is the subset of a card the move rules look at.
type CardState struct {
	Column  string
	HeldFor string
	IsDraft bool
}

// MoveKind says what a human move means, so the engine can act on it.
type MoveKind int

const (
	MoveInvalid      MoveKind = iota
	MoveReorder               // same column
	MoveRequestReady          // To do -> Ready: starts the Spec Checker
	MoveRelease               // held card dragged into its manual next column
	MoveReset                 // any column -> To do: cancels the run and gates
)

// HumanMove validates a drag and classifies it.
func HumanMove(c CardState, to string) (MoveKind, error) {
	if !Valid(to) {
		return MoveInvalid, fmt.Errorf("unknown column %q", to)
	}
	switch {
	case to == c.Column:
		return MoveReorder, nil
	case c.Column == Done:
		return MoveInvalid, fmt.Errorf("cards in Done cannot move")
	case to == ToDo:
		return MoveReset, nil
	case c.IsDraft:
		return MoveInvalid, fmt.Errorf("send the draft to To do first")
	case c.Column == ToDo && to == Ready:
		return MoveRequestReady, nil
	case c.HeldFor != "" && to == c.HeldFor:
		return MoveRelease, nil
	case to == NeedsYou:
		return MoveInvalid, fmt.Errorf("only the factory moves cards into Needs you")
	case c.Column == NeedsYou:
		return MoveInvalid, fmt.Errorf("answer the open gate to move this card")
	}
	return MoveInvalid, fmt.Errorf("move %s -> %s is not allowed; the factory moves cards forward", c.Column, to)
}

// BuildStage reports whether a column uses a build slot (CI and previews).
func BuildStage(col string) bool { return col == Building || col == Verifying }

// Tier ranks.
const (
	TierLow    = "low"
	TierMedium = "medium"
	TierHigh   = "high"
)

func tierRank(t string) int {
	switch t {
	case TierHigh:
		return 3
	case TierMedium:
		return 2
	case TierLow:
		return 1
	}
	return 0
}

// MaxTier returns the higher tier. Unknown or empty tiers rank lowest, so an
// agent cannot lower a tier by returning garbage.
func MaxTier(tiers ...string) string {
	best := TierLow
	for _, t := range tiers {
		if tierRank(t) > tierRank(best) {
			best = t
		}
	}
	return best
}
