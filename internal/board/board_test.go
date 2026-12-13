package board

import "testing"

func TestHumanMove(t *testing.T) {
	cases := []struct {
		c    CardState
		to   string
		want MoveKind
	}{
		{CardState{Column: ToDo}, Ready, MoveRequestReady},
		{CardState{Column: ToDo}, ToDo, MoveReorder},
		{CardState{Column: Building}, ToDo, MoveReset},
		{CardState{Column: NeedsYou}, ToDo, MoveReset},
		{CardState{Column: Planning, HeldFor: Building}, Building, MoveRelease},
		{CardState{Column: Planning}, Building, MoveInvalid},
		{CardState{Column: ToDo}, Done, MoveInvalid},
		{CardState{Column: Done}, ToDo, MoveInvalid},
		{CardState{Column: Review}, NeedsYou, MoveInvalid},
		{CardState{Column: ToDo, IsDraft: true}, Ready, MoveInvalid},
		{CardState{Column: ToDo}, "nope", MoveInvalid},
	}
	for _, tc := range cases {
		got, err := HumanMove(tc.c, tc.to)
		if got != tc.want {
			t.Errorf("%+v -> %s: got %v (%v), want %v", tc.c, tc.to, got, err, tc.want)
		}
		if (err != nil) != (tc.want == MoveInvalid) {
			t.Errorf("%+v -> %s: err %v", tc.c, tc.to, err)
		}
	}
}

func TestMaxTier(t *testing.T) {
	if MaxTier("low", "high") != "high" || MaxTier("medium", "garbage") != "medium" || MaxTier("", "") != "low" {
		t.Fatal("MaxTier wrong")
	}
}

func TestModeAndNext(t *testing.T) {
	if Mode(map[string]string{Ready: "manual"}, Ready) != "auto" {
		t.Fatal("ready is not switchable")
	}
	if Mode(map[string]string{Review: "manual"}, Review) != "manual" {
		t.Fatal("review manual")
	}
	if Next(Verifying) != Done || Next(Done) != "" || Next(NeedsYou) != "" {
		t.Fatal("Next wrong")
	}
}
