package gc_test

import (
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/obs"
)

func testPolicy(t *testing.T) gc.TriggerPolicy {
	t.Helper()
	p, err := gc.LoadTriggerPolicy()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestDecide covers cadence, proportionality, skip, abort and the user path through counters + policy only.
func TestDecide(t *testing.T) {
	p := testPolicy(t)
	u, m := p.Cadence.UnitsPerCycle, p.Cadence.MutationsPerCycle
	cases := []struct {
		name       string
		in         gc.TriggerInput
		wantOut    gc.Outcome
		wantTrig   gc.TriggerKind
		wantReason string
	}{
		{"below both shares", gc.TriggerInput{UnitsDispatched: 1, Mutations: 1}, gc.OutcomeIdle, gc.TriggerCadence, ""},
		{"units alone fill budget", gc.TriggerInput{UnitsDispatched: u, Mutations: 1}, gc.OutcomeRun, gc.TriggerCadence, ""},
		{"mutations alone fill budget", gc.TriggerInput{Mutations: m}, gc.OutcomeRun, gc.TriggerCadence, ""},
		{"half of each is proportional", gc.TriggerInput{UnitsDispatched: u / 2, Mutations: m / 2}, gc.OutcomeRun, gc.TriggerCadence, ""},
		{"just under half of each stays idle", gc.TriggerInput{UnitsDispatched: u/2 - 1, Mutations: m/2 - 1}, gc.OutcomeIdle, gc.TriggerCadence, ""},
		{"due but cycle in flight", gc.TriggerInput{Mutations: m, CycleInFlight: true}, gc.OutcomeSkip, gc.TriggerCadence, gc.ReasonInFlight},
		{"due by units but no mutations", gc.TriggerInput{UnitsDispatched: u}, gc.OutcomeSkip, gc.TriggerCadence, gc.ReasonNoDelta},
		{"deferral limit aborts", gc.TriggerInput{Mutations: m, Deferrals: p.Cadence.MaxDeferrals}, gc.OutcomeAbort, gc.TriggerCadence, gc.ReasonDeferralLimit},
		{"user request runs below cadence", gc.TriggerInput{Mutations: 1, UserRequested: true}, gc.OutcomeRun, gc.TriggerUser, ""},
		{"user request with cycle in flight skips", gc.TriggerInput{Mutations: 1, UserRequested: true, CycleInFlight: true}, gc.OutcomeSkip, gc.TriggerUser, gc.ReasonInFlight},
		{"user request with empty delta skips", gc.TriggerInput{UserRequested: true}, gc.OutcomeSkip, gc.TriggerUser, gc.ReasonNoDelta},
		{"user request past deferral limit aborts", gc.TriggerInput{Mutations: 1, UserRequested: true, Deferrals: p.Cadence.MaxDeferrals}, gc.OutcomeAbort, gc.TriggerUser, gc.ReasonDeferralLimit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := gc.Decide(c.in, p)
			if d.Outcome != c.wantOut || d.Trigger != c.wantTrig || d.Reason != c.wantReason {
				t.Fatalf("Decide(%+v)=%+v, want outcome=%s trigger=%s reason=%q", c.in, d, c.wantOut, c.wantTrig, c.wantReason)
			}
			if d.Units != c.in.UnitsDispatched || d.Mutations != c.in.Mutations || d.PolicyRef != gc.TriggerPolicyRef {
				t.Fatalf("record fields not echoed: %+v", d)
			}
		})
	}
}

// TestDecideFollowsPolicy proves parameters come from policy data: doubling the budget doubles the pace needed.
func TestDecideFollowsPolicy(t *testing.T) {
	p := testPolicy(t)
	in := gc.TriggerInput{UnitsDispatched: p.Cadence.UnitsPerCycle, Mutations: 1}
	if gc.Decide(in, p).Outcome != gc.OutcomeRun {
		t.Fatal("expected run at base policy")
	}
	p.Cadence.UnitsPerCycle *= 2
	if gc.Decide(in, p).Outcome != gc.OutcomeIdle {
		t.Fatal("expected idle once policy doubles the unit budget")
	}
}

// TestControlRecord verifies skipped and aborted cycles are recorded and idle ticks are not.
func TestControlRecord(t *testing.T) {
	p := testPolicy(t)
	m := p.Cadence.MutationsPerCycle
	if _, ok := gc.Decide(gc.TriggerInput{}, p).ControlRecord("harness"); ok {
		t.Fatal("idle must not be recorded")
	}
	var got []obs.ControlRecord
	for _, in := range []gc.TriggerInput{
		{Mutations: m},                      // run
		{Mutations: m, CycleInFlight: true}, // skip
		{Mutations: m, Deferrals: 99},       // abort
	} {
		rec, ok := gc.Decide(in, p).ControlRecord("harness")
		if !ok {
			t.Fatalf("decision for %+v not recorded", in)
		}
		got = append(got, rec)
	}
	if len(got) != 3 {
		t.Fatalf("recorded %d actions, want 3", len(got))
	}
	if !strings.Contains(got[1].TriggeringCondition, gc.ReasonInFlight) || got[1].ActionClass != obs.ActionObserve {
		t.Fatalf("skip record wrong: %+v", got[1])
	}
	if !strings.Contains(got[2].TriggeringCondition, gc.ReasonDeferralLimit) || got[2].ActionClass != obs.ActionThrottle {
		t.Fatalf("abort record wrong: %+v", got[2])
	}
}
