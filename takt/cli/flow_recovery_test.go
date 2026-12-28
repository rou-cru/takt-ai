package main_test

import (
	"reflect"
	"testing"

	"github.com/rou-cru/takt-ai/takt/gc"
)

func TestExecutionQueriesNeverPersistOrRebindCoordination(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	if err := saveCoordinator(t, s.root, s.state, &gc.Coordinator{Session: "bound-root", Cursor: 91, Units: 7, Mutations: 9, Since: 23}); err != nil {
		t.Fatal(err)
	}
	before := s.coordinator()
	for _, action := range []string{"resolve", "execution", "executions"} {
		s.must(request{Action: action, Session: "unrelated", Child: "unrelated", Dispatch: "missing"})
		if after := s.coordinator(); !reflect.DeepEqual(before, after) {
			t.Fatalf("query %s mutated coordinator: %+v -> %+v", action, before, after)
		}
	}
}

func TestGCAdmissionWaitsForExactLaneTermination(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	cycle := func(phase gc.Phase) gc.Coordinator {
		return gc.Coordinator{Session: "root", Cycle: &gc.Cycle{Plan: gc.Plan{Request: gc.Request{SessionID: "root", CycleID: "cycle"}}, Phase: phase}}
	}
	stopped := func(attempt string) []map[string]string {
		return []map[string]string{{"dispatch": "cycle/verifier", "attempt": attempt, "child": "lane"}}
	}
	openCycle(t, s, cycle("baseline"))
	if _, err := gcCall(s, map[string]any{"action": "attach", "owner": testOwnerInstance, "event": "cycle", "role": "verifier", "child": "lane"}); err != nil {
		t.Fatal(err)
	}
	if _, err := gcCall(s, map[string]any{"action": "abort", "event": "cycle"}); err == nil {
		t.Fatal("abort released a running lane")
	}
	if d := s.projection().Executions["cycle/verifier"]; d.Settled || d.Terminated {
		t.Fatal("host failure was treated as termination")
	}
	if _, err := gcCall(s, map[string]any{"action": "abort", "event": "cycle", "stopped": stopped("old")}); err == nil {
		t.Fatal("stale proof accepted")
	}
	c, err := gcCall(s, map[string]any{"action": "abort", "event": "cycle", "stopped": stopped("1")})
	if err != nil || c.Cycle != nil {
		t.Fatalf("normal abort failed after terminal observation: %+v %v", c, err)
	}
	if d := s.projection().Executions["cycle/verifier"]; !d.Settled || !d.Terminated {
		t.Fatal("termination not persisted")
	}
	if _, err := gcCall(s, map[string]any{"action": "abort", "event": "cycle"}); err != nil {
		t.Fatal("repeat closure not idempotent", err)
	}
	// Reopen with the last close update missing but interruption already durable.
	openCycle(t, s, cycle("aborting"))
	if c, err := gcCall(s, map[string]any{"action": "abort", "event": "cycle"}); err != nil || c.Cycle != nil {
		t.Fatalf("restart could not complete recorded interruption: %+v %v", c, err)
	}
}
