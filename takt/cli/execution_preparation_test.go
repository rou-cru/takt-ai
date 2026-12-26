package main_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/catalog"
	protocol "github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// refusalRendered reports whether err carries the registry refusal id rendered with vars.
func refusalRendered(err error, id string, vars map[string]string) bool {
	return err != nil && strings.Contains(err.Error(), prompts.Default().MustRender(id, vars))
}

// TestExecutionPreparation runs the preparation scenarios against one build of the command, each in its own installation.
func TestExecutionPreparation(t *testing.T) {
	bin := buildTaktAI(t)
	for _, tc := range []struct {
		name string
		run  func(*testing.T, string)
	}{
		{"a unit that declared no inputs consumes none", scenarioPrepareWithoutDeclaredInputsConsumesNone},
		{"an invalid second author leaves no gate behind", scenarioPrepareInvalidSecondAuthorDoesNotLeaveFirstGate},
		{"a readiness persistence failure is compensated", scenarioPrepareReadyPersistenceFailureCompensates},
		{"an interrupted preparation resumes its attempt and gates", scenarioInterruptedPreparationResumesItsExactAttemptAndGates},
		{"an interrupted preparation uses the current inputs and exact identity", scenarioInterruptedPreparationUsesCurrentInputsAndExactIdentity},
		{"a claim needs no inputs and any spelling names one unit", scenarioClaimBeforeInputsAndUnitSpelling},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, bin) })
	}
}

// scenarioPrepareWithoutDeclaredInputsConsumesNone launches a unit that never
// called dispatch_inputs: it consumes nothing, so nothing refuses it (PR-HAR-37).
func scenarioPrepareWithoutDeclaredInputsConsumesNone(t *testing.T, bin string) {
	fx := newVFSFixture(t, bin)
	r := request{Action: "prepare", Owner: testOwnerInstance, Session: rootA, Event: "brief", Dispatch: "call", Caller: rootA, Agent: "pm", Rationale: "the brief comes first"}
	got, err := fx.exec(r)
	if err != nil || got["attempt"] != "1" || got["launchable"] != true {
		t.Fatalf("launch without declared inputs: %v %v", got, err)
	}
	// The dispatch's rationale is recorded on its admission and its execution.
	recorded := map[history.Kind]string{}
	for _, e := range fx.s.entries() {
		if e.Rationale != "" {
			recorded[e.Kind] = e.Rationale
		}
	}
	if recorded[history.KindAdmitted] != "the brief comes first" || recorded[history.KindExecution] != "the brief comes first" {
		t.Fatalf("rationale recorded on %v, want the admission and the execution", recorded)
	}
	if inputs, ok := got["inputs"].([]any); !ok || len(inputs) != 0 {
		t.Fatalf("a unit without declared inputs consumed %+v", got["inputs"])
	}
	if p := fx.s.projection(); len(p.Executions) != 1 || p.InFlight() != 1 {
		t.Fatalf("executions = %d, in flight = %d; want one admitted execution", len(p.Executions), p.InFlight())
	}
	// The record names no model, and a retry naming one runs another seat.
	r.Model = "p/a"
	if _, err := fx.exec(r); !refusalRendered(err, "refusal.cli.dispatch.execution_seat_mismatch", map[string]string{"dispatch": r.Dispatch, "model": `""`, "substitute": "false"}) {
		t.Fatalf("retry under a model the execution never recorded: %v", err)
	}
}

// scenarioClaimBeforeInputsAndUnitSpelling issues a claim before its unit's
// inputs, as concurrent orchestrator calls may, and names the unit with
// different case and surrounding space in each call: the launch takes the
// claim and the inputs the history holds when it runs.
func scenarioClaimBeforeInputsAndUnitSpelling(t *testing.T, bin string) {
	fx := newVFSFixture(t, bin)
	var claim reply
	if err := fx.call("assign", claimReq(rootA, "Lead Brief", "dev", map[string]any{"scope": []string{"a.go"}}), &claim); err != nil || !claim.OK {
		t.Fatalf("claim before inputs: %+v %v", claim, err)
	}
	if _, err := fx.exec(request{Action: "inputs", Session: rootA, Event: "lead brief"}); err != nil {
		t.Fatal(err)
	}
	got, err := fx.exec(request{Action: "prepare", Owner: testOwnerInstance, Session: rootA, Event: " LEAD brief ", Dispatch: "call", Caller: rootA, Agent: "dev"})
	if err != nil || got["attempt"] != "1" || got["launchable"] != true {
		t.Fatalf("launch: %v %v", got, err)
	}
	if u, known := fx.s.projection().Unit(rootA, "lead brief"); !known || u.State != history.StateInFlight {
		t.Fatalf("unit lead brief = %+v (known %v); want it in flight", u, known)
	}
}

func scenarioPrepareInvalidSecondAuthorDoesNotLeaveFirstGate(t *testing.T, bin string) {
	fx := newVFSFixture(t, bin)
	a := fx.delegate(rootA, "writer", "dev", "a.txt")
	fx.must("op", vfsReq("writer", "dev", map[string]any{"call_id": "write", "action": "create", "path": "a.txt", "content": "valid work"}))
	fx.dispatch("finish", rootA, "writer", "dev")
	_, err := fx.exec(request{Action: "inputs", Session: rootA, Event: "review"})
	if err != nil {
		t.Fatal(err)
	}
	r := request{Action: "prepare", Owner: testOwnerInstance, Session: rootA, Event: "review", Dispatch: "review-call", Caller: rootA, Agent: "verify", AuthorKeys: []vfs.BindingKey{vfs.BindingKey(a), "missing-author"}}
	if _, err = fx.exec(r); err == nil {
		t.Fatal("invalid second author admitted")
	}
	p := fx.s.projection()
	if _, ok := p.Executions[r.Dispatch]; ok {
		t.Fatal("invalid authors spent attempt")
	}
	claims := fx.must("claims", orchReq(rootA, nil))
	for _, c := range claims.Claims {
		if c.AuthorKey != "" {
			t.Fatalf("orphan gate: %+v", c)
		}
	}
	r.AuthorKeys = []vfs.BindingKey{vfs.BindingKey(a)}
	got, err := fx.exec(r)
	if err != nil || got["attempt"] != "1" {
		t.Fatalf("valid retry: %v %v", got, err)
	}
}

func scenarioPrepareReadyPersistenceFailureCompensates(t *testing.T, bin string) {
	fx := newVFSFixture(t, bin)
	a := fx.delegate(rootA, "writer", "dev", "a.txt")
	fx.must("op", vfsReq("writer", "dev", map[string]any{"call_id": "write", "action": "create", "path": "a.txt", "content": "valid work"}))
	fx.dispatch("finish", rootA, "writer", "dev")
	if _, err := fx.exec(request{Action: "inputs", Session: rootA, Event: "review"}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(fx.state, "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err = db.Exec(`CREATE TRIGGER fail_ready BEFORE INSERT ON history WHEN json_extract(CAST(NEW.data AS TEXT),'$.kind')='execution-ready' BEGIN SELECT RAISE(ABORT,'injected readiness failure'); END;`); err != nil {
		t.Fatal(err)
	}
	r := request{Action: "prepare", Owner: testOwnerInstance, Session: rootA, Event: "review", Dispatch: "failed-call", Caller: rootA, Agent: "verify", AuthorKeys: []vfs.BindingKey{vfs.BindingKey(a)}}
	if _, err = fx.exec(r); !refusalRendered(err, "refusal.cli.dispatch.prepare_compensated_continuation", nil) {
		t.Fatalf("preparation failure continuation: %v", err)
	}
	p := fx.s.projection()
	if p.InFlight() != 0 || !p.Executions[r.Dispatch].Settled {
		t.Fatalf("attempt stranded: %+v", p.Executions)
	}
	claims := fx.must("claims", orchReq(rootA, nil))
	for _, c := range claims.Claims {
		if c.AuthorKey != "" {
			t.Fatalf("prepared gate left behind: %+v", c)
		}
	}
	if _, err = db.Exec(`DROP TRIGGER fail_ready`); err != nil {
		t.Fatal(err)
	}
	r.Dispatch = "next-call"
	got, err := fx.exec(r)
	if err != nil || got["attempt"] != "2" {
		t.Fatalf("orchestrator continuation: %v %v", got, err)
	}
	got, err = fx.exec(r)
	if err != nil || got["launchable"] != false {
		t.Fatalf("duplicate effect allowed: %v %v", got, err)
	}
	p = fx.s.projection()
	if p.InFlight() != 1 || p.Executions[r.Dispatch].Settled {
		t.Fatal("duplicate refusal cancelled existing admission")
	}
	// Failure and retry retain the author's staged content and ownership.
	fx.must("consolidate", orchReq(rootA, map[string]any{"author_key": a}))
	if p.Executions[r.Dispatch].Inputs == nil {
		t.Fatal("none declaration replaced with absence")
	}
}

func scenarioInterruptedPreparationResumesItsExactAttemptAndGates(t *testing.T, bin string) {
	fx := newVFSFixture(t, bin)
	a := fx.delegate(rootA, "writer", "dev", "a.txt")
	fx.dispatch("finish", rootA, "writer", "dev")
	b := fx.delegate(rootA, "writer-b", "dev", "b.txt")
	fx.dispatch("finish", rootA, "writer-b", "dev")
	r := request{Action: "inputs", Session: rootA, Event: "review"}
	if _, err := fx.exec(r); err != nil {
		t.Fatal(err)
	}
	r = request{Session: rootA, Event: "review", Dispatch: "interrupted-call", Caller: rootA, Agent: "verify", Model: "p/a"}
	// Simulate process loss after the admission and core gate transaction, before
	// execution-ready was appended. No plugin cache or host liveness is invented.
	h, err := history.Open(fx.state)
	if err != nil {
		t.Fatal(err)
	}
	interruptedAdmission(t, h, r)
	u, _ := h.Project().Unit(rootA, "review")
	if _, err = h.AttachChild(r.Dispatch, "too-early", "verify"); err == nil {
		t.Fatal("incomplete preparation acquired native child")
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	fs, err := vfs.Open(fx.root, fx.state)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := fs.AssignVerifier(vfs.Identity{SessionID: rootA, WorkUnitID: "review", AttemptID: u.AttemptID, AgentID: "verify", Specialist: "verify"}, vfs.BindingKey(a))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fs.AssignVerifier(vfs.Identity{SessionID: rootA, WorkUnitID: "review", AttemptID: u.AttemptID, AgentID: "verify", Specialist: "verify"}, vfs.BindingKey(b)); err != nil {
		t.Fatal(err)
	}
	if err = fs.Close(); err != nil {
		t.Fatal(err)
	}
	// The retry names the model the interrupted record names and resumes it.
	r.Action, r.Owner, r.Previous = "prepare", testOwnerInstance, "p/a"
	r.AuthorKeys = []vfs.BindingKey{vfs.BindingKey(a)}
	got, err := fx.exec(r)
	if err != nil || got["attempt"] != u.AttemptID || got["launchable"] != true {
		t.Fatalf("interrupted retry: %v %v", got, err)
	}
	claims := fx.must("claims", orchReq(rootA, nil))
	count := 0
	for _, c := range claims.Claims {
		if c.AuthorKey != "" {
			count++
			if c.Key != gate {
				t.Fatalf("retry replaced reserved gate %s with %s", gate, c.Key)
			}
		}
	}
	if count != 1 {
		t.Fatalf("retry gate count=%d", count)
	}
}

// interruptedAdmission records what a preparation had committed when its
// process was lost: the admission and its execution, in one batch, before
// execution-ready.
func interruptedAdmission(t *testing.T, h *history.History, r request) {
	t.Helper()
	p, err := catalog.LoadAdmissionPolicy()
	if err != nil {
		t.Fatal(err)
	}
	err = protocol.Admit(h, p, "", protocol.AdmissionRequest{Event: r.Event, Session: r.Session, Agent: r.Agent, Dispatch: r.Dispatch, Accompany: func(attempt string) []history.Entry {
		return []history.Entry{{Author: history.AuthorHarness, Kind: history.KindExecution, SessionID: r.Session, WorkUnitID: r.Event, AttemptID: attempt, Dispatch: r.Dispatch, Agent: r.Agent, Caller: r.Caller, Model: r.Model, Cause: history.CauseNone}}
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func scenarioInterruptedPreparationUsesCurrentInputsAndExactIdentity(t *testing.T, bin string) {
	fx := newVFSFixture(t, bin)
	r := request{Session: rootA, Event: "brief", Dispatch: "interrupted-call", Caller: rootA, Agent: "pm"}
	h, err := history.Open(fx.state)
	if err != nil {
		t.Fatal(err)
	}
	// The first input was valid at preparation time. Its validation is not the
	// authority for a replay after the orchestrator declares a different set.
	if err = h.Append(history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindInputs, SessionID: rootA, WorkUnitID: r.Event, ResultIDs: []int64{7}, Cause: history.CauseNone}); err != nil {
		t.Fatal(err)
	}
	interruptedAdmission(t, h, r)
	if err = h.Append(history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindInputs, SessionID: rootA, WorkUnitID: r.Event, None: true, Cause: history.CauseNone}); err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	r.Action, r.Owner = "prepare", testOwnerInstance
	wrong := r
	wrong.Agent = "analyst"
	if _, err = fx.exec(wrong); !refusalRendered(err, "refusal.cli.dispatch.execution_identity_mismatch", map[string]string{"dispatch": r.Dispatch, "root": r.Session, "unit": r.Event, "agent": r.Agent}) {
		t.Fatalf("identity mismatch: %v", err)
	}
	if fx.s.projection().Executions[r.Dispatch].Settled {
		t.Fatal("wrong caller cancelled preparation")
	}
	if _, err = fx.exec(r); !refusalRendered(err, "refusal.cli.dispatch.inputs_changed_during_prepare", map[string]string{"unit": r.Event}) || !refusalRendered(err, "refusal.cli.dispatch.prepare_compensated_continuation", nil) {
		t.Fatalf("stale input snapshot: %v", err)
	}
	if !fx.s.projection().Executions[r.Dispatch].Settled {
		t.Fatal("stale preparation left admission stranded")
	}
	r.Dispatch = "next-call"
	got, err := fx.exec(r)
	if err != nil || got["attempt"] != "2" {
		t.Fatalf("current-input continuation: %v %v", got, err)
	}
}
