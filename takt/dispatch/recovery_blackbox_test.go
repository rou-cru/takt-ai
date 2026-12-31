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
	"github.com/rou-cru/takt-ai/takt/vfs"
)

const (
	recoverySession   = "s1"
	recoveryObjective = "obj"
)

// recoveryUnits are the units of the recovery scope the tests abandon.
var recoveryUnits = []string{"a", "b"}

func openRecoveryFS(t *testing.T) *vfs.FS {
	t.Helper()
	// The VFS registers its state under the user's home and keeps sandbox
	// roots in the user cache; a host test reaches neither.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	f, err := vfs.Open(t.TempDir(), filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatalf("vfs.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func admitUnit(t *testing.T, h *history.History, p catalog.AdmissionPolicy, unit, from string) error {
	t.Helper()
	return dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: unit, Session: recoverySession, Agent: "dev", Dispatch: from})
}

func mustAdmit(t *testing.T, h *history.History, p catalog.AdmissionPolicy, unit, from string) {
	t.Helper()
	if err := admitUnit(t, h, p, unit, from); err != nil {
		t.Fatalf("Admit(%s) error = %v", unit, err)
	}
}

func mustFinish(t *testing.T, h *history.History, unit string) {
	t.Helper()
	if err := dispatch.Finish(h, "", unit, recoverySession); err != nil {
		t.Fatalf("Finish(%s) error = %v", unit, err)
	}
}

// stagedUnits reports which units hold staged work in the filesystem.
func stagedUnits(f *vfs.FS) map[string]bool {
	staged := map[string]bool{}
	for _, claim := range f.OwnershipClaims(recoverySession) {
		if claim.Staged {
			staged[claim.WorkUnitID] = true
		}
	}
	return staged
}

// abandonedScope runs both units once with staged work, declares a recovery
// over them with a single attempt, spends it, closes it without the result,
// and returns the state after the harness abandoned the scope.
func abandonedScope(t *testing.T) (*history.History, catalog.AdmissionPolicy, *vfs.FS) {
	t.Helper()
	h, p, f := newHistory(t), loadPolicy(t), openRecoveryFS(t)
	for _, unit := range recoveryUnits {
		mustAdmit(t, h, p, unit, "first-"+unit)
		key, err := f.Bind(vfs.Identity{SessionID: recoverySession, WorkUnitID: unit, AttemptID: history.FirstAttempt, AgentID: vfs.AgentID("agent-" + unit), Specialist: "dev", InvariantsHash: "h"}, []string{unit + ".go"})
		if err != nil {
			t.Fatalf("Bind(%s) error = %v", unit, err)
		}
		if _, err := f.Apply(vfs.Operation{Key: key, CallID: "create-" + unit, Action: vfs.OpCreate, Path: unit + ".go", Content: []byte("x")}); err != nil {
			t.Fatalf("Apply(%s) error = %v", unit, err)
		}
		mustFinish(t, h, unit)
	}
	declaration := dispatch.RecoveryDeclaration{Objective: recoveryObjective, Result: "both units deliver", Scope: recoveryUnits, Actions: 10, Attempts: 1}
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover", recoverySession, declaration); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
	mustAdmit(t, h, p, "a", "retry-a")
	mustFinish(t, h, "a")
	if err := dispatch.CloseRecovery(h, "", "recover", recoverySession, recoveryObjective, "", false); err != nil {
		t.Fatalf("CloseRecovery() error = %v", err)
	}
	if recovery := h.Project().Budgets(recoverySession).Recoveries[recoveryObjective]; !recovery.Backtracked {
		t.Fatalf("the spent attempt left the recovery %+v, want it abandoned", recovery)
	}
	return h, p, f
}

// namesAll reports whether the error names every tool the agent continues with.
func namesAll(err error, tools ...string) bool {
	if err == nil {
		return false
	}
	for _, tool := range tools {
		if !strings.Contains(err.Error(), tool) {
			return false
		}
	}
	return true
}

// A recovery that spent its whole attempt allowance stays open until the
// orchestrator closes it, so a demonstrated result closes it completed (PR-HAR-6).
func TestSpentAttemptsCloseAsDemonstrated(t *testing.T) {
	h, p := newHistory(t), loadPolicy(t)
	declaration := dispatch.RecoveryDeclaration{Objective: recoveryObjective, Result: "r", Scope: recoveryUnits, Actions: 10, Attempts: 1}
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover", recoverySession, declaration); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
	mustAdmit(t, h, p, "a", "retry-a")
	mustFinish(t, h, "a")
	if err := dispatch.Account(h, "", newControlBus(t).open); err != nil {
		t.Fatalf("Account() error = %v", err)
	}
	if err := admitUnit(t, h, p, "b", "retry-b"); !namesAll(err, "dispatch_close_recovery", "dispatch_exception") {
		t.Errorf("Admit() past the attempt allowance error = %v, want it to name the close and the exception", err)
	}
	if err := dispatch.CloseRecovery(h, "", "recover", recoverySession, recoveryObjective, "entry #1", true); err != nil {
		t.Fatalf("CloseRecovery() of a demonstrated result error = %v", err)
	}
	if recovery := h.Project().Budgets(recoverySession).Recoveries[recoveryObjective]; recovery.Open || recovery.Backtracked || recovery.Failures != 0 {
		t.Errorf("the demonstrated close left the recovery %+v, want it closed completed", recovery)
	}
}

// An abandoning closure keeps the budget it spent in its own field, so its cause
// stays the causal reference to the declaration it closes (PR-DAG-REP-3).
func TestAbandoningClosureNamesItsBoundAndReferencesItsDeclaration(t *testing.T) {
	h, _, _ := abandonedScope(t)
	entries := h.Entries()
	closed := entries[len(entries)-1]
	if closed.Kind != history.KindRecoveryClosed || closed.Outcome != history.OutcomeBacktracked || closed.Bound != history.BoundRecoveryAttempts {
		t.Fatalf("last entry = %+v, want the abandoning closure naming %s as its bound", closed, history.BoundRecoveryAttempts)
	}
	if closed.Cause != history.CauseReferenced || closed.CauseRef == nil || entries[*closed.CauseRef].Kind != history.KindRecoveryDeclared {
		t.Errorf("closure cause = %q ref %v, want its declaration referenced", closed.Cause, closed.CauseRef)
	}
	if cause := h.Project().Budgets(recoverySession).Recoveries[recoveryObjective].Cause; cause != history.BoundRecoveryAttempts {
		t.Errorf("projected cause = %q, want the spent bound %s", cause, history.BoundRecoveryAttempts)
	}
}

func TestAbandonedScopeGuidesToTheUsersDecision(t *testing.T) {
	h, p, _ := abandonedScope(t)
	exit := []string{"dispatch_exception", "dispatch_restore", history.BoundRecoveryAttempts}
	if err := admitUnit(t, h, p, "b", "retry-b"); !namesAll(err, exit...) {
		t.Errorf("Admit() in an abandoned scope error = %v, want it to name %v", err, exit)
	}
	declaration := dispatch.RecoveryDeclaration{Objective: "other", Result: "r", Scope: recoveryUnits, Actions: 1, Attempts: 1}
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover", recoverySession, declaration); !namesAll(err, exit...) {
		t.Errorf("DeclareRecovery() over an abandoned scope error = %v, want it to name %v", err, exit)
	}
	if err := dispatch.CloseRecovery(h, "", "recover", recoverySession, recoveryObjective, "", false); !namesAll(err, exit...) {
		t.Errorf("CloseRecovery() of an abandoned recovery error = %v, want it to name %v", err, exit)
	}
}

func TestExceptionLiftsAnAbandonedScopeAndKeepsItsStagedWork(t *testing.T) {
	h, p, f := abandonedScope(t)
	// The check before the exception answers as the exception does and records nothing.
	recorded := len(h.Entries())
	if err := dispatch.ValidateExcept(h, recoverySession, history.BoundRecoveryActions, recoveryObjective); !namesAll(err, history.BoundRecoveryAttempts) {
		t.Fatalf("ValidateExcept() on the bound that did not abandon the scope error = %v, want it to name %s", err, history.BoundRecoveryAttempts)
	}
	if err := dispatch.ValidateExcept(h, recoverySession, history.BoundRecoveryAttempts, ""); err == nil {
		t.Fatal("ValidateExcept() on a recovery bound without its objective error = nil, want an error")
	}
	if err := dispatch.ValidateExcept(h, recoverySession, history.BoundRecoveryAttempts, recoveryObjective); err != nil || len(h.Entries()) != recorded {
		t.Fatalf("ValidateExcept() on the right bound: error = %v, recorded %d entries; want it accepted and nothing recorded", err, len(h.Entries())-recorded)
	}
	if err := dispatch.Except(h, "", recoverySession, history.BoundRecoveryActions, recoveryObjective, 1); !namesAll(err, history.BoundRecoveryAttempts) {
		t.Fatalf("Except() on the bound that did not abandon the scope error = %v, want it to name %s", err, history.BoundRecoveryAttempts)
	}
	if err := dispatch.Except(h, "", recoverySession, history.BoundRecoveryAttempts, "", 1); err == nil {
		t.Fatal("Except() on a recovery bound without its objective error = nil, want an error")
	}
	if err := dispatch.Except(h, "", recoverySession, history.BoundRecoveryAttempts, recoveryObjective, 1); err != nil {
		t.Fatalf("Except() on the bound that abandoned the scope error = %v", err)
	}
	if recovery := h.Project().Budgets(recoverySession).Recoveries[recoveryObjective]; !recovery.Open || recovery.Backtracked {
		t.Fatalf("the exception left the recovery %+v, want it open again", recovery)
	}
	if err := admitUnit(t, h, p, "b", "retry-b"); err != nil {
		t.Fatalf("Admit() after the exception error = %v", err)
	}
	if staged := stagedUnits(f); !staged["a"] || !staged["b"] {
		t.Errorf("staged work after the exception = %v, want both units kept", staged)
	}
}

func TestRestoreRevertsTheStagedWorkOfTheWholeScope(t *testing.T) {
	h, p, f := abandonedScope(t)
	if err := dispatch.Restore(h, f, "", recoverySession, recoveryObjective); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if staged := stagedUnits(f); len(staged) != 0 {
		t.Errorf("staged work after Restore = %v, want none", staged)
	}
	if !h.Project().Budgets(recoverySession).Recoveries[recoveryObjective].Restored {
		t.Error("Restore() did not record the restoration")
	}
	if err := dispatch.Restore(h, f, "", recoverySession, recoveryObjective); err == nil {
		t.Error("Restore() of an already restored recovery error = nil, want an error")
	}
	declaration := dispatch.RecoveryDeclaration{Objective: "again", Result: "both units deliver", Scope: recoveryUnits, Actions: 10, Attempts: 2}
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover", recoverySession, declaration); err != nil {
		t.Errorf("DeclareRecovery() after the restoration error = %v", err)
	}
}

func TestRestoreNeedsNoStagedWork(t *testing.T) {
	h, p := newHistory(t), loadPolicy(t)
	for _, unit := range recoveryUnits {
		mustAdmit(t, h, p, unit, "first-"+unit)
		mustFinish(t, h, unit)
	}
	declaration := dispatch.RecoveryDeclaration{Objective: recoveryObjective, Result: "r", Scope: recoveryUnits, Actions: 10, Attempts: 1}
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover", recoverySession, declaration); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
	mustAdmit(t, h, p, "a", "retry-a")
	mustFinish(t, h, "a")
	if err := dispatch.CloseRecovery(h, "", "recover", recoverySession, recoveryObjective, "", false); err != nil {
		t.Fatalf("CloseRecovery() error = %v", err)
	}
	if err := dispatch.Restore(h, openRecoveryFS(t), "", recoverySession, recoveryObjective); err != nil {
		t.Errorf("Restore() of a scope with nothing staged error = %v", err)
	}
}

func TestRestoreWaitsForWorkThatCanStillAct(t *testing.T) {
	h, p, f := newHistory(t), loadPolicy(t), openRecoveryFS(t)
	mustAdmit(t, h, p, "a", "first-a")
	mustFinish(t, h, "a")
	declaration := dispatch.RecoveryDeclaration{Objective: recoveryObjective, Result: "r", Scope: recoveryUnits, Actions: 1, Attempts: 2}
	if err := dispatch.DeclareRecovery(h, p, "", 0, "recover", recoverySession, declaration); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
	mustAdmit(t, h, p, "a", "retry-a")
	// One governed call spends the action budget while the retry still runs.
	bus := newControlBus(t)
	bus.toolCall(recoverySession, "a", "call-1")
	if err := dispatch.Account(h, "", bus.open); err != nil {
		t.Fatalf("Account() error = %v", err)
	}
	if err := dispatch.Restore(h, f, "", recoverySession, recoveryObjective); !namesAll(err, "dispatch_restore") {
		t.Fatalf("Restore() while the scope's work still runs error = %v, want it to say when to call again", err)
	}
	mustFinish(t, h, "a")
	if err := dispatch.Restore(h, f, "", recoverySession, recoveryObjective); err != nil {
		t.Errorf("Restore() once the work ended error = %v", err)
	}
}

// declaredRecovery opens a recovery over unit a with its first attempt running.
func declaredRecovery(t *testing.T, h *history.History, p catalog.AdmissionPolicy, bus int64) {
	t.Helper()
	declaration := dispatch.RecoveryDeclaration{Objective: recoveryObjective, Result: "r", Scope: recoveryUnits, Actions: 5, Attempts: 3}
	if err := dispatch.DeclareRecovery(h, p, "", bus, "recover", recoverySession, declaration); err != nil {
		t.Fatalf("DeclareRecovery() error = %v", err)
	}
}

// A control bus that cannot be read leaves consumption unestablished: the
// uncertainty is recorded and budgeted admission waits, and the harness itself
// reconciles it once the bus reads again, with no user decision (PR-OBS-PRG-2).
func TestAccountReconcilesUnreadableConsumptionWithoutTheUser(t *testing.T) {
	h, p, bus := newHistory(t), loadPolicy(t), newControlBus(t)
	declaredRecovery(t, h, p, bus.head())
	bus.toolCall(recoverySession, "a", "call-1")
	unreadable := func() (*obs.Store, error) { return nil, errors.New("event store unreadable") }
	recovery := func() history.Recovery { return h.Project().Budgets(recoverySession).Recoveries[recoveryObjective] }
	for range 2 {
		if err := dispatch.Account(h, "", unreadable); err != nil {
			t.Fatalf("Account() with an unreadable bus error = %v, want the uncertainty recorded", err)
		}
	}
	if r := recovery(); !r.Unreconciled || r.Used != 0 {
		t.Fatalf("recovery after the failed reads = %+v, want it unreconciled with nothing consumed", r)
	}
	uncertain := 0
	for _, e := range h.Entries() {
		if e.Kind == history.KindActionsUncertain {
			uncertain++
		}
	}
	if uncertain != 1 {
		t.Errorf("uncertainty recorded %d times, want once however often the read failed", uncertain)
	}
	if err := admitUnit(t, h, p, "a", "retry-a"); !namesAll(err, recoveryObjective, "reconciled") {
		t.Fatalf("Admit() while consumption is unreconciled error = %v, want a refusal naming the pending reconciliation", err)
	}
	// An exception raising the actions bound grants allowance; it never reconciles.
	if err := dispatch.Except(h, "", recoverySession, history.BoundRecoveryActions, recoveryObjective, 1); err != nil {
		t.Fatalf("Except() error = %v", err)
	}
	if !recovery().Unreconciled {
		t.Fatal("a user exception reconciled consumption, which only the harness does")
	}

	if err := dispatch.Account(h, "journal/7", bus.open); err != nil {
		t.Fatalf("Account() once the bus reads error = %v", err)
	}
	entries := h.Entries()
	reconciled := entries[len(entries)-1]
	if reconciled.Kind != history.KindActionsReconciled || reconciled.Author != history.AuthorHarness || reconciled.BusPosition != bus.head() {
		t.Fatalf("last entry = %+v, want the harness's reconciliation at the bus head %d", reconciled, bus.head())
	}
	if r := recovery(); r.Unreconciled || r.Cursor != bus.head() || r.Used != 1 {
		t.Errorf("recovery after reconciliation = %+v, want it reconciled at the head with call-1 consumed", r)
	}
	if err := admitUnit(t, h, p, "a", "retry-a"); err != nil {
		t.Errorf("Admit() after reconciliation error = %v", err)
	}
	// Counting resumes from the re-established position.
	bus.toolCall(recoverySession, "a", "call-2")
	if err := dispatch.Account(h, "", bus.open); err != nil || recovery().Used != 2 {
		t.Errorf("Account() after reconciliation: err = %v, used = %d, want 2", err, recovery().Used)
	}
}

// A bus that stands before the established position has lost what it recorded:
// the harness records the uncertainty and re-establishes the position in one
// step, so no admission ever sees a half-reconciled recovery.
func TestAccountReconcilesABusThatLostItsHistory(t *testing.T) {
	h, p, bus := newHistory(t), loadPolicy(t), newControlBus(t)
	declaredRecovery(t, h, p, bus.head()+50)
	bus.toolCall(recoverySession, "a", "call-1")
	if err := dispatch.Account(h, "", bus.open); err != nil {
		t.Fatalf("Account() error = %v", err)
	}
	entries := h.Entries()
	last, before := entries[len(entries)-1], entries[len(entries)-2]
	if before.Kind != history.KindActionsUncertain || last.Kind != history.KindActionsReconciled || last.BusPosition != bus.head() {
		t.Fatalf("last entries = %v, %v; want the uncertainty then the reconciliation at the head", before.Kind, last.Kind)
	}
	if r := h.Project().Budgets(recoverySession).Recoveries[recoveryObjective]; r.Unreconciled || r.Cursor != bus.head() {
		t.Errorf("recovery = %+v, want it reconciled at the bus head", r)
	}
}

func TestExceptionRaisesTheConcurrencyCeiling(t *testing.T) {
	h, p := newHistory(t), loadPolicy(t)
	// A committed plan covers the units, so only the ceiling is at stake.
	plan := []dispatch.PlanUnit{{Unit: "over", Contract: "c"}}
	for i := 0; i < p.Concurrency.Specialists; i++ {
		plan = append(plan, dispatch.PlanUnit{Unit: "unit-" + string(rune('a'+i)), Contract: "c"})
	}
	if err := dispatch.Commit(h, "", recoverySession, "v1", plan); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	for i := 0; i < p.Concurrency.Specialists; i++ {
		mustAdmit(t, h, p, "unit-"+string(rune('a'+i)), "d")
	}
	if err := admitUnit(t, h, p, "over", "d"); !namesAll(err, "dispatch_exception", history.BoundConcurrency) {
		t.Fatalf("Admit() past the ceiling error = %v, want it to name the exception that raises it", err)
	}
	if err := dispatch.Except(h, "", recoverySession, history.BoundConcurrency, "", 1); err != nil {
		t.Fatalf("Except() error = %v", err)
	}
	if err := admitUnit(t, h, p, "over", "d"); err != nil {
		t.Errorf("Admit() after the exception error = %v", err)
	}
}

func TestRestoreReleasesAllAuthorReservationsDurably(t *testing.T) {
	for _, scenario := range []string{"active", "pending", "mixed"} {
		t.Run(scenario, func(t *testing.T) {
			h, _, original := abandonedScope(t)
			_ = original.Close()
			workspace, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
			f, err := vfs.Open(workspace, state)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			for i, unit := range recoveryUnits {
				identity := vfs.Identity{SessionID: recoverySession, WorkUnitID: unit, AgentID: vfs.AgentID(unit), Specialist: "dev"}
				bind := f.Bind
				if scenario == "pending" || scenario == "mixed" && i == 1 {
					bind = f.AssignScope
				}
				key, err := bind(identity, []string{unit + ".go"})
				if err != nil {
					t.Fatal(err)
				}
				if scenario == "mixed" && i == 0 {
					if _, err := f.Apply(vfs.Operation{Key: key, CallID: "create", Action: vfs.OpCreate, Path: unit + ".go", Content: []byte("x")}); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, identity := range []vfs.Identity{
				{SessionID: recoverySession, WorkUnitID: "outside", AgentID: "outside", Specialist: "dev"},
				{SessionID: "other", WorkUnitID: "a", AgentID: "other", Specialist: "dev"},
			} {
				key, err := f.Bind(identity, []string{string(identity.AgentID) + ".go"})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.Apply(vfs.Operation{Key: key, CallID: string(identity.AgentID), Action: vfs.OpCreate, Path: string(identity.AgentID) + ".go", Content: []byte("keep")}); err != nil {
					t.Fatal(err)
				}
			}
			if err := dispatch.Restore(h, f, "", recoverySession, recoveryObjective); err != nil {
				t.Fatal(err)
			}
			check := func() {
				claims := f.OwnershipClaims(recoverySession)
				if len(claims) != 2 {
					t.Fatalf("claims after restore: %+v", claims)
				}
				for _, claim := range claims {
					if !claim.Staged {
						t.Fatalf("unrelated delta lost: %+v", claim)
					}
				}
			}
			check()
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			f, err = vfs.Open(workspace, state)
			if err != nil {
				t.Fatal(err)
			}
			check()
			for _, unit := range recoveryUnits {
				if _, err := f.AssignScope(vfs.Identity{SessionID: recoverySession, WorkUnitID: "replacement-" + unit, AgentID: "replacement", Specialist: "dev"}, []string{unit + ".go"}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// A script spends the calls it makes, never itself on top of them; one that
// makes none is still an action, so a loop of empty scripts exhausts the budget.
func TestAccountCountsScriptsByTheirInnerCalls(t *testing.T) {
	h, p, bus := newHistory(t), loadPolicy(t), newControlBus(t)
	declaredRecovery(t, h, p, bus.head())
	bus.toolCall(recoverySession, "a", "inner-1")
	bus.toolCall(recoverySession, "a", "inner-2")
	bus.scriptCall(recoverySession, "a", "script", 2)
	bus.toolCallWith(recoverySession, "a", "empty-script", map[string]any{"tool": "execute"})
	if err := dispatch.Account(h, "", bus.open); err != nil {
		t.Fatalf("Account() error = %v", err)
	}
	if r := h.Project().Budgets(recoverySession).Recoveries[recoveryObjective]; r.Used != 3 || !r.Open {
		t.Fatalf("recovery = %+v; want 3 actions used and still open", r)
	}
}
