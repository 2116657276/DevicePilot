package workorder

import "testing"

func TestCanTransitionMatchesWorkflow(t *testing.T) {
	tests := []struct {
		from Status
		to   Status
		want bool
	}{
		{StatusDraft, StatusSubmitted, true},
		{StatusDraft, StatusProcessing, false},
		{StatusSubmitted, StatusAssigned, true},
		{StatusSubmitted, StatusResolved, false},
		{StatusAssigned, StatusProcessing, true},
		{StatusProcessing, StatusResolved, true},
		{StatusResolved, StatusClosed, true},
		{StatusClosed, StatusReopened, true},
		{StatusCancelled, StatusReopened, false},
	}
	for _, test := range tests {
		if got := CanTransition(test.from, test.to); got != test.want {
			t.Fatalf("CanTransition(%q, %q) = %v, want %v", test.from, test.to, got, test.want)
		}
	}
}
