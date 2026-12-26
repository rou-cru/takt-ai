package gc_test

import (
	"github.com/rou-cru/takt-ai/takt/gc"
	"testing"
)

func TestBarrierRequiresOrdinaryDrain(t *testing.T) {
	for _, tc := range []struct {
		name            string
		active, pending []string
		reason          string
	}{
		{"unfinished dispatch outside scope", []string{"u1"}, nil, gc.ReasonActiveUnits},
		{"idle session with pending delta", nil, []string{"d1"}, gc.ReasonPendingDeltas},
		{"drained", nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := gc.Barrier(gc.BarrierInput{Decision: gc.Decision{Outcome: gc.OutcomeRun}, ActiveUnitIDs: tc.active, PendingDeltaIdentities: tc.pending})
			if got.Reason != tc.reason || got.Proceed != (tc.reason == "") {
				t.Fatalf("verdict = %+v", got)
			}
			if tc.reason != "" && got.Deferrals != 1 {
				t.Fatalf("missing deferral: %+v", got)
			}
		})
	}
}
