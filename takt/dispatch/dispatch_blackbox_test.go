package dispatch_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/obs"
)

func newHistory(t *testing.T) *history.History {
	t.Helper()
	h, err := history.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatalf("history.Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Fatalf("h.Close() error = %v", err)
		}
	})
	return h
}

func loadPolicy(t *testing.T) catalog.AdmissionPolicy {
	t.Helper()
	p, err := catalog.LoadAdmissionPolicy()
	if err != nil {
		t.Fatalf("LoadAdmissionPolicy() error = %v", err)
	}
	return p
}

func TestRecordAppendsRawKind(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	if err := dispatch.Record(h, "", "a", "s1", history.KindSuspended); err != nil {
		t.Fatalf("Record() error = %v", err)
	}
	entries := h.Entries()
	last := entries[len(entries)-1]
	if last.Kind != history.KindSuspended || last.WorkUnitID != "a" {
		t.Errorf("Record() last entry = %+v, want Kind=%q WorkUnitID=a", last, history.KindSuspended)
	}
}

func TestLaunchIsIdempotentOnceObserved(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	if err := dispatch.Launch(h, "", "a", "s1"); err != nil {
		t.Fatalf("Launch() error = %v", err)
	}
	if !h.Project().Units[history.UnitKey("s1", "a")].Launched {
		t.Fatal("Launch() did not mark the unit launched")
	}
	before := len(h.Entries())
	if err := dispatch.Launch(h, "", "a", "s1"); err != nil {
		t.Fatalf("second Launch() error = %v, want nil (idempotent)", err)
	}
	if len(h.Entries()) != before {
		t.Errorf("second Launch() appended %d new entries, want 0 (idempotent)", len(h.Entries())-before)
	}
}

func TestLaunchRequiresAdmittedUnit(t *testing.T) {
	h := newHistory(t)
	if err := dispatch.Launch(h, "", "never-admitted", "s1"); err == nil {
		t.Fatal("Launch() on a never-admitted unit error = nil, want an error")
	}
}

func TestReconcileRunningRecordsLaunch(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	if err := dispatch.Record(h, "", "a", "s1", history.KindUncertain); err != nil {
		t.Fatalf("Record(KindUncertain) error = %v", err)
	}
	if err := dispatch.Reconcile(h, "", "a", "s1", true); err != nil {
		t.Fatalf("Reconcile(running=true) error = %v", err)
	}
	unit := h.Project().Units[history.UnitKey("s1", "a")]
	if !unit.Launched || unit.Flight != history.FlightRunning {
		t.Errorf("Reconcile(running=true) left unit = %+v, want launched and running", unit)
	}
}

func TestReconcileNotRunningFinishesAsInterrupted(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	if err := dispatch.Record(h, "", "a", "s1", history.KindUncertain); err != nil {
		t.Fatalf("Record(KindUncertain) error = %v", err)
	}
	if err := dispatch.Reconcile(h, "", "a", "s1", false); err != nil {
		t.Fatalf("Reconcile(running=false) error = %v", err)
	}
	unit := h.Project().Units[history.UnitKey("s1", "a")]
	if unit.State != history.StateSettled || unit.Outcome != history.OutcomeInterrupted {
		t.Errorf("Reconcile(running=false) left unit = %+v, want settled/interrupted", unit)
	}
	if err := dispatch.Record(h, "", "a", "s1", history.KindUncertain); err != nil {
		t.Fatal(err)
	}
	if err := dispatch.Reconcile(h, "", "a", "s1", false); err != nil {
		t.Fatalf("repeated recovery of settled delegation = %v", err)
	}
	// Another root's unit of the same name is not this one: nothing to do,
	// and this session's unit is untouched.
	recorded := len(h.Entries())
	if err := dispatch.Reconcile(h, "", "a", "other", false); err != nil {
		t.Fatalf("another session's Reconcile() of a name it never admitted = %v, want nothing to do", err)
	}
	if len(h.Entries()) != recorded {
		t.Fatal("another session's reconcile recorded against this session's unit")
	}
}

func TestReconcileNotRunningHasNothingToDoForUnitsNotInFlight(t *testing.T) {
	h := newHistory(t)
	if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "planned", Contract: "c"}}); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	for name, event := range map[string]string{"unknown": "never-admitted", "planned": "planned"} {
		if err := dispatch.Reconcile(h, "", event, "s1", false); err != nil {
			t.Errorf("%s unit: Reconcile(running=false) = %v, want nothing to do", name, err)
		}
	}
	recorded := len(h.Entries())
	if err := dispatch.Reconcile(h, "", "planned", "other", false); err != nil || len(h.Entries()) != recorded {
		t.Errorf("another session's Reconcile() of a same-named planned unit = %v, recorded %d entries; want nothing done", err, len(h.Entries())-recorded)
	}
	if err := dispatch.Reconcile(h, "", "never-admitted", "s1", true); err == nil {
		t.Error("Reconcile(running=true) of a unit that was never admitted = nil, want an error")
	}
}

func TestReconcileRequiresUncertainFlight(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	if err := dispatch.Reconcile(h, "", "a", "s1", true); err == nil {
		t.Fatal("Reconcile() on a unit that is not uncertain error = nil, want an error")
	}
}

func recoveryDeclaration(objective string) dispatch.RecoveryDeclaration {
	return dispatch.RecoveryDeclaration{Objective: objective, Result: "the fix works", Scope: []string{"a"}, Actions: 2, Attempts: 2}
}

func TestDeclareRecoveryAndCloseRecovery(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}

	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover-a", "s1", recoveryDeclaration("obj1")); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
	if !h.Project().Budgets("s1").Recoveries["obj1"].Open {
		t.Fatal("DeclareRecovery() did not open the recovery")
	}

	before := len(h.Entries())
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover-a", "s1", recoveryDeclaration("obj1")); err != nil {
		t.Fatalf("redeclaring an already-open recovery error = %v, want nil", err)
	}
	if len(h.Entries()) != before {
		t.Errorf("redeclaring an already-open recovery appended entries, want none")
	}

	if err := dispatch.CloseRecovery(h, "", "recover-a", "s1", "obj1", "", false); err != nil {
		t.Fatalf("CloseRecovery(demonstrated=false) error = %v", err)
	}
	closed := h.Project().Budgets("s1").Recoveries["obj1"]
	if closed.Open || closed.Failures != 1 {
		t.Errorf("CloseRecovery(demonstrated=false) = %+v, want closed with Failures=1", closed)
	}

	if err := dispatch.CloseRecovery(h, "", "recover-a", "s1", "obj1", "", false); err == nil {
		t.Fatal("CloseRecovery() on an already-closed objective error = nil, want an error")
	}
}

func TestDeclareRecoveryRejectsIncompleteDeclaration(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	incomplete := dispatch.RecoveryDeclaration{Objective: "obj1"} // missing Result, Scope, budgets
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover-a", "s1", incomplete); err == nil {
		t.Fatal("DeclareRecovery() with an incomplete declaration error = nil, want an error")
	}
	entries := h.Entries()
	last := entries[len(entries)-1]
	if last.Kind != history.KindDenied {
		t.Errorf("DeclareRecovery() with an incomplete declaration last entry = %+v, want a denial", last)
	}
}

func TestCloseRecoveryDemonstratedRequiresEvidence(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover-a", "s1", recoveryDeclaration("obj1")); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
	if err := dispatch.CloseRecovery(h, "", "recover-a", "s1", "obj1", "", true); err == nil {
		t.Fatal("CloseRecovery(demonstrated=true, evidence=\"\") error = nil, want an error")
	}
	if err := dispatch.CloseRecovery(h, "", "recover-a", "s1", "obj1", "saw it pass", true); err != nil {
		t.Fatalf("CloseRecovery(demonstrated=true) with evidence error = %v", err)
	}
	if got := h.Project().Budgets("s1").Recoveries["obj1"].Failures; got != 0 {
		t.Errorf("CloseRecovery(demonstrated=true) Failures = %d, want 0 (streak cleared)", got)
	}
}

func TestAccountTracksScopedActionsAndForcesBacktrackAtExhaustion(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	declaration := recoveryDeclaration("obj1")
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover-a", "s1", declaration); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}

	bus := newControlBus(t)
	// Only the tool executions of the scope's units in this session consume, and
	// a call counts once however many events report it.
	bus.toolCall("s1", "a", "call-1")
	bus.toolCall("s1", "a", "call-1")
	bus.toolCall("s1", "elsewhere", "call-x")
	bus.toolCall("other-session", "a", "call-y")
	bus.toolCall("s1", "a", "")
	if err := dispatch.Account(h, "", bus.open); err != nil {
		t.Fatalf("Account() error = %v", err)
	}
	recovery := h.Project().Budgets("s1").Recoveries["obj1"]
	if !recovery.Open {
		t.Fatalf("Account() closed the recovery after only 1 of %d actions: %+v", declaration.Actions, recovery)
	}
	if recovery.Used != 1 || recovery.Cursor != bus.head() {
		t.Fatalf("Account() = %+v, want 1 action used and the cursor at the bus head %d", recovery, bus.head())
	}
	if err := dispatch.Account(h, "", bus.open); err != nil || h.Project().Budgets("s1").Recoveries["obj1"].Used != 1 {
		t.Fatalf("Account() again with nothing new: err = %v, recovery = %+v, want the same consumption", err, h.Project().Budgets("s1").Recoveries["obj1"])
	}

	// A second scoped call exhausts the 2-action budget and forces backtracking.
	bus.toolCall("s1", "a", "call-2")
	if err := dispatch.Account(h, "", bus.open); err != nil {
		t.Fatalf("second Account() error = %v", err)
	}
	recovery = h.Project().Budgets("s1").Recoveries["obj1"]
	if recovery.Open || !recovery.Backtracked || recovery.Cause != history.BoundRecoveryActions {
		t.Errorf("Account() at action exhaustion left recovery = %+v, want closed and backtracked by %s", recovery, history.BoundRecoveryActions)
	}
	entries := h.Entries()
	closed := entries[len(entries)-1]
	if closed.Kind != history.KindRecoveryClosed || closed.Bound != history.BoundRecoveryActions || closed.Cause != history.CauseReferenced || closed.CauseRef == nil || entries[*closed.CauseRef].Kind != history.KindRecoveryDeclared {
		t.Errorf("forced closure = %+v, want the spent bound in its own field and its declaration as its referenced cause", closed)
	}
}

// Tool executions before the declaration belong to no recovery: it counts from
// the bus position it was declared at.
func TestAccountCountsOnlyAfterTheDeclaredBusPosition(t *testing.T) {
	h, p, bus := newHistory(t), loadPolicy(t), newControlBus(t)
	bus.toolCall("s1", "a", "before")
	if err := dispatch.DeclareRecovery(h, p, "", bus.head(), "recover-a", "s1", recoveryDeclaration("obj1")); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
	bus.toolCall("s1", "a", "after")
	if err := dispatch.Account(h, "", bus.open); err != nil {
		t.Fatalf("Account() error = %v", err)
	}
	if used := h.Project().Budgets("s1").Recoveries["obj1"].Used; used != 1 {
		t.Errorf("Used = %d, want only the execution after the declaration", used)
	}
}

func TestAccountWithNoOpenRecoveriesLeavesTheBusClosed(t *testing.T) {
	h := newHistory(t)
	opened := func() (*obs.Store, error) {
		t.Error("Account() opened the control bus with no open recovery")
		return nil, errors.New("unexpected")
	}
	if err := dispatch.Account(h, "", opened); err != nil {
		t.Errorf("Account() with no sessions error = %v, want nil", err)
	}
}

func TestExceptRecordsAllowance(t *testing.T) {
	h := newHistory(t)
	if err := dispatch.Except(h, "", "s1", history.BoundConcurrency, "", 3); err != nil {
		t.Fatalf("Except() error = %v", err)
	}
	entries := h.Entries()
	last := entries[len(entries)-1]
	if last.WorkUnitID != "" || last.AttemptID != "" {
		t.Errorf("Except() recorded the unit %q attempt %q, want a session record that names neither", last.WorkUnitID, last.AttemptID)
	}
	if last.Kind != history.KindException || last.Bound != history.BoundConcurrency || last.Allowance != 3 {
		t.Errorf("Except() last entry = %+v, want KindException Bound=%q Allowance=3", last, history.BoundConcurrency)
	}
	if got := h.Project().Budgets("s1").Allowance[history.BoundConcurrency]; got != 3 {
		t.Errorf("Allowance[%q] = %d, want 3", history.BoundConcurrency, got)
	}
}

// Two root sessions name their work alike: each plans, admits, retries,
// finishes, reconciles and withdraws only its own unit.
func TestSameUnitNameInTwoRootsNeverCrosses(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	unit := func(session string) history.Unit {
		u, _ := h.Project().Unit(session, "impl")
		return u
	}
	for _, session := range []string{"root-a", "root-b"} {
		if err := dispatch.Commit(h, "", session, "v1", []dispatch.PlanUnit{{Unit: "impl", Contract: "contract of " + session}}); err != nil {
			t.Fatalf("Commit(%s) = %v", session, err)
		}
	}
	if a, b := unit("root-a"), unit("root-b"); a.Contract != "contract of root-a" || b.Contract != "contract of root-b" {
		t.Fatalf("plans crossed: a %+v, b %+v", a, b)
	}
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "impl", Session: "root-a", Agent: "dev", Dispatch: "a:1"}); err != nil {
		t.Fatalf("Admit(root-a) = %v", err)
	}
	// root-a's unit in flight never denies root-b's own unit as a repetition.
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "impl", Session: "root-b", Agent: "dev", Dispatch: "b:1"}); err != nil {
		t.Fatalf("Admit(root-b) while root-a's unit is in flight = %v", err)
	}
	if b := unit("root-b"); b.AttemptID != history.FirstAttempt || b.Dispatch != "b:1" {
		t.Fatalf("root-b's admission continued root-a's unit: %+v", b)
	}
	// root-b's restart reconciling its own delegation never interrupts root-a's work.
	if err := dispatch.Record(h, "", "impl", "root-b", history.KindUncertain); err != nil {
		t.Fatal(err)
	}
	if err := dispatch.Reconcile(h, "", "impl", "root-b", false); err != nil {
		t.Fatal(err)
	}
	if a := unit("root-a"); a.State != history.StateInFlight || a.Flight == history.FlightUncertain {
		t.Fatalf("root-b's reconcile reached root-a's unit: %+v", a)
	}
	if err := dispatch.Finish(h, "", "impl", "root-a"); err != nil {
		t.Fatal(err)
	}
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "impl", Session: "root-a", Agent: "dev", Dispatch: "a:2"}); err != nil {
		t.Fatal(err)
	}
	if a, b := unit("root-a"), unit("root-b"); a.AttemptID != "2" || b.AttemptID != history.FirstAttempt {
		t.Fatalf("attempts shared across roots: a %+v, b %+v", a, b)
	}
}

// A revision sees only its own session's plan.
func TestRevisionSeesOnlyItsOwnPlan(t *testing.T) {
	h := newHistory(t)
	if err := dispatch.Commit(h, "", "root-a", "v1", []dispatch.PlanUnit{{Unit: "a1", Contract: "c"}}); err != nil {
		t.Fatal(err)
	}
	if err := dispatch.Commit(h, "", "root-b", "v1", []dispatch.PlanUnit{{Unit: "b1", Contract: "c"}}); err != nil {
		t.Fatal(err)
	}
	// root-b cannot depend on, nor withdraw, root-a's unit.
	if err := dispatch.Revise(h, "", "root-b", "v1", "v2", []dispatch.PlanUnit{{Unit: "b2", Contract: "c", Prerequisites: []string{"a1"}}}, nil, "", ""); err == nil {
		t.Fatal("root-b's revision took root-a's unit as a prerequisite")
	}
	if err := dispatch.Declare(h, "", "root-b", "v3", "v1", nil, []string{"a1"}, "", ""); err == nil {
		t.Fatal("root-b's revision withdrew root-a's unit")
	}
	if u, _ := h.Project().Unit("root-a", "a1"); u.State != history.StatePlanned {
		t.Fatalf("root-a's plan changed: %+v", u)
	}
}

// A prerequisite outside the plan must be settled work: a withdrawn unit, or a
// planned one the same revision withdraws, cannot satisfy it.
func TestReviseRejectsPrerequisitesThatAreNotSettled(t *testing.T) {
	h := newHistory(t)
	units := []dispatch.PlanUnit{{Unit: "a", Contract: "c"}, {Unit: "b", Contract: "c"}}
	if err := dispatch.Commit(h, "", "s1", "v1", units); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	dependent := dispatch.PlanUnit{Unit: "d", Contract: "c", Prerequisites: []string{"b"}}
	if err := dispatch.Revise(h, "", "s1", "v1", "v2", []dispatch.PlanUnit{dependent}, []string{"b"}, "", ""); err == nil {
		t.Fatal("Revise() depending on a unit it withdraws error = nil, want an invalid revision")
	}
	if err := dispatch.Revise(h, "", "s1", "v1", "v2", nil, []string{"b"}, "", ""); err != nil {
		t.Fatalf("Revise() withdrawing b error = %v", err)
	}
	if err := dispatch.Revise(h, "", "s1", "v2", "v3", []dispatch.PlanUnit{dependent}, nil, "", ""); err == nil {
		t.Fatal("Revise() depending on a withdrawn unit error = nil, want an invalid revision")
	}
}

// Admitted work is no longer planned, so no revision may withdraw it
// (PR-DAG-TMP-3).
func TestReviseRefusesWithdrawingAdmittedWork(t *testing.T) {
	h, p := newHistory(t), loadPolicy(t)
	if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}, {Unit: "b", Contract: "c"}}); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "dev", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit(a) error = %v", err)
	}
	if err := dispatch.Declare(h, "", "s1", "v2", "v1", nil, []string{"a"}, "", ""); err == nil {
		t.Fatal("Declare() withdrawing admitted a error = nil, want a refusal")
	}
	if u, _ := h.Project().Unit("s1", "a"); u.State == history.StateWithdrawn {
		t.Fatalf("a = %+v, want it still admitted", u)
	}
}

func TestReviseRejectsAUnitAddedAndWithdrawnTogether(t *testing.T) {
	h := newHistory(t)
	if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	err := dispatch.Revise(h, "", "s1", "v1", "v2", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}, []string{"a"}, "", "")
	if err == nil {
		t.Fatal("Revise() adding and withdrawing a error = nil, want an invalid revision")
	}
	if last := h.Entries()[len(h.Entries())-1]; last.Kind != history.KindInvalidRevision {
		t.Errorf("last entry = %+v, want the invalid revision recorded", last)
	}
}

// A refused recovery declaration records the cause that refused it: the
// exceeded ceiling by name, and an overlap as neither budget.
func TestDeclareRecoveryRecordsTheRefusingCause(t *testing.T) {
	p := loadPolicy(t)
	causeOf := func(t *testing.T, declare func(h *history.History) dispatch.RecoveryDeclaration, prior bool) string {
		t.Helper()
		h := newHistory(t)
		if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}); err != nil {
			t.Fatalf("Commit() error = %v", err)
		}
		if err := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
			t.Fatalf("Admit() error = %v", err)
		}
		if prior {
			if err := dispatch.DeclareRecovery(h, p, "", 0, "recover-a", "s1", recoveryDeclaration("obj1")); err != nil {
				t.Fatalf("DeclareRecovery() error = %v", err)
			}
		}
		if err := dispatch.DeclareRecovery(h, p, "", 0, "recover-b", "s1", declare(h)); err == nil {
			t.Fatal("DeclareRecovery() error = nil, want a refusal")
		}
		last := h.Entries()[len(h.Entries())-1]
		if last.Kind != history.KindDenied {
			t.Fatalf("last entry = %+v, want a denial", last)
		}
		return last.Cause
	}
	tooManyActions := recoveryDeclaration("obj2")
	tooManyActions.Actions = p.Recovery.MaxActions + 1
	tooManyAttempts := recoveryDeclaration("obj2")
	tooManyAttempts.Attempts = p.Recovery.MaxAttempts + 1
	overlap := recoveryDeclaration("obj2")
	for name, tc := range map[string]struct {
		declaration dispatch.RecoveryDeclaration
		prior       bool
		want        string
	}{
		"actions over the ceiling":  {tooManyActions, false, history.BoundRecoveryActions},
		"attempts over the ceiling": {tooManyAttempts, false, history.BoundRecoveryAttempts},
	} {
		if got := causeOf(t, func(*history.History) dispatch.RecoveryDeclaration { return tc.declaration }, tc.prior); got != tc.want {
			t.Errorf("%s: cause = %q, want %q", name, got, tc.want)
		}
	}
	got := causeOf(t, func(*history.History) dispatch.RecoveryDeclaration { return overlap }, true)
	if got == history.BoundRecoveryActions || got == history.BoundRecoveryAttempts {
		t.Errorf("overlap: cause = %q, want one that names no budget", got)
	}
}

// The unit-name contract (PR-DAG-REP-8) holds at every way a unit enters the
// execution history: a commitment, a revision's additions and the admission of
// work without a plan.
// A baseline that forms a cycle is recorded with its reason and covers nothing.
func TestCommitRecordsAnInvalidBaseline(t *testing.T) {
	h := newHistory(t)
	cycle := []dispatch.PlanUnit{{Unit: "a", Contract: "c", Prerequisites: []string{"b"}}, {Unit: "b", Contract: "c", Prerequisites: []string{"a"}}}
	if err := dispatch.Commit(h, "", "s1", "v1", cycle); err == nil {
		t.Fatal("Commit() of a cycle error = nil, want a refusal")
	}
	if last := h.Entries()[len(h.Entries())-1]; last.Kind != history.KindInvalidRevision || last.Reason == "" {
		t.Errorf("last entry = %+v, want the invalid commitment and its reason recorded", last)
	}
	if _, known := h.Project().Unit("s1", "a"); known {
		t.Error("the refused commitment left a unit planned")
	}
}

// Settled work keeps its recorded prerequisites, so a planned unit cannot be
// revised to depend on work that already depends on it; depending on settled
// work that does not lead back is still allowed.
func TestReviseRejectsACycleClosedThroughSettledWork(t *testing.T) {
	h := newHistory(t)
	units := []dispatch.PlanUnit{{Unit: "s", Contract: "c", Prerequisites: []string{"x"}}, {Unit: "x", Contract: "c"}}
	if err := dispatch.Commit(h, "", "s1", "v1", units); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if err := dispatch.Admit(h, loadPolicy(t), "", dispatch.AdmissionRequest{Event: "s", Session: "s1", Agent: "agent", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit() error = %v", err)
	}
	if err := dispatch.Finish(h, "", "s", "s1"); err != nil {
		t.Fatalf("Finish() error = %v", err)
	}
	back := dispatch.PlanUnit{Unit: "x", Contract: "c", Prerequisites: []string{"s"}}
	if err := dispatch.Revise(h, "", "s1", "v1", "v2", []dispatch.PlanUnit{back}, nil, "", ""); err == nil {
		t.Fatal("Revise() closing a cycle through settled work error = nil, want an invalid revision")
	}
	if last := h.Entries()[len(h.Entries())-1]; last.Kind != history.KindInvalidRevision {
		t.Errorf("last entry = %+v, want the invalid revision recorded", last)
	}
	after := dispatch.PlanUnit{Unit: "y", Contract: "c", Prerequisites: []string{"s"}}
	if err := dispatch.Revise(h, "", "s1", "v1", "v2", []dispatch.PlanUnit{after}, nil, "", ""); err != nil {
		t.Fatalf("Revise() depending on settled work error = %v", err)
	}
	layers := map[string]int{}
	for _, n := range history.BuildSnapshot(h.Entries()).Nodes {
		layers[n.ID] = n.Layer
	}
	if layers["x"] != 0 || layers["s"] != 1 || layers["y"] != 2 {
		t.Errorf("layers = %v, want x, s, y in order", layers)
	}
}

func TestUnitNameContractHoldsAtEveryEntryPoint(t *testing.T) {
	tooLong := strings.Repeat("x", history.MaxUnitNameCells+1)
	t.Run("a commitment with a bad name covers nothing", func(t *testing.T) {
		h := newHistory(t)
		if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: tooLong, Contract: "c"}}); err == nil {
			t.Fatal("Commit() with a name over the bound error = nil, want a refusal")
		}
		if _, known := h.Project().Unit("s1", tooLong); known {
			t.Error("the refused commitment left the unit planned")
		}
		if last := h.Entries()[len(h.Entries())-1]; last.Kind != history.KindInvalidRevision || last.Reason == "" {
			t.Errorf("last entry = %+v, want the invalid commitment and its reason recorded", last)
		}
		if version := h.Project().Budgets("s1").PlanVersion; version != "" {
			t.Errorf("plan version = %q, want none invented by an invalid commitment", version)
		}
	})
	t.Run("a revision adding a bad name is recorded invalid", func(t *testing.T) {
		h := newHistory(t)
		if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}); err != nil {
			t.Fatalf("Commit() error = %v", err)
		}
		if err := dispatch.Revise(h, "", "s1", "v1", "v2", []dispatch.PlanUnit{{Unit: tooLong, Contract: "c"}}, nil, "", ""); err == nil {
			t.Fatal("Revise() adding a name over the bound error = nil, want an invalid revision")
		}
		if last := h.Entries()[len(h.Entries())-1]; last.Kind != history.KindInvalidRevision {
			t.Errorf("last entry = %+v, want the invalid revision recorded", last)
		}
	})
	t.Run("admission of unplanned work with a bad name is denied", func(t *testing.T) {
		h := newHistory(t)
		err := dispatch.Admit(h, loadPolicy(t), "", dispatch.AdmissionRequest{Event: tooLong, Session: "s1", Agent: "agent", Dispatch: "d1"})
		if err == nil {
			t.Fatal("Admit() with a name over the bound error = nil, want a denial")
		}
		last := h.Entries()[len(h.Entries())-1]
		if last.Kind != history.KindDenied || last.Cause != dispatch.CauseUnitName {
			t.Errorf("last entry = %+v, want a denial caused by %s", last, dispatch.CauseUnitName)
		}
		if _, known := h.Project().Unit("s1", tooLong); known {
			t.Error("the denied admission left the unit in the projection")
		}
	})
}
