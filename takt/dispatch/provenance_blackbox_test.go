package dispatch_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/history"
)

// causeOf returns the entry the latest entry of kind names as its cause.
func causeOf(t *testing.T, h *history.History, kind history.Kind) history.Entry {
	t.Helper()
	entries := h.Entries()
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind != kind {
			continue
		}
		e := entries[i]
		if e.Cause != history.CauseReferenced || e.CauseRef == nil {
			t.Fatalf("%s names no referenced cause: %+v", kind, e)
		}
		return entries[*e.CauseRef]
	}
	t.Fatalf("no %s entry recorded", kind)
	return history.Entry{}
}

func TestTerminationAfterCancelNamesTheCancellation(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if e := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "dev", Dispatch: "d1"}); e != nil {
		t.Fatal(e)
	}
	if e := dispatch.Record(h, "", "a", "s1", history.KindCancelRequested); e != nil {
		t.Fatal(e)
	}
	if e := dispatch.Finish(h, "", "a", "s1"); e != nil {
		t.Fatal(e)
	}
	if got := causeOf(t, h, history.KindTerminated); got.Kind != history.KindCancelRequested {
		t.Fatalf("termination caused by %+v, want the cancellation", got)
	}
}

func TestContestNamesTheFailureItContests(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	settleWithoutResult(t, h, p, "impl")
	if e := dispatch.Contest(h, p, "", "impl", "session-1", history.FirstAttempt); e != nil {
		t.Fatal(e)
	}
	if got := causeOf(t, h, history.KindContested); got.Kind != history.KindTerminated || got.WorkUnitID != "impl" {
		t.Fatalf("contest caused by %+v, want the termination of impl", got)
	}
}

func TestRecoveryClosureAndRestorationNameTheirDeclaration(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if e := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}); e != nil {
		t.Fatal(e)
	}
	if e := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "agent", Dispatch: "d1"}); e != nil {
		t.Fatal(e)
	}
	if e := dispatch.DeclareRecovery(h, p, "", 0, "recover-a", "s1", recoveryDeclaration("obj1")); e != nil {
		t.Fatal(e)
	}
	if e := dispatch.CloseRecovery(h, "", "recover-a", "s1", "obj1", "", false); e != nil {
		t.Fatal(e)
	}
	if got := causeOf(t, h, history.KindRecoveryClosed); got.Kind != history.KindRecoveryDeclared || got.Objective != "obj1" {
		t.Fatalf("closure caused by %+v, want the declaration of obj1", got)
	}
}

func TestExceptionRecordsUserAuthority(t *testing.T) {
	h := newHistory(t)
	if e := dispatch.Except(h, "", "s1", history.BoundConcurrency, "", 1); e != nil {
		t.Fatal(e)
	}
	if last := h.Entries()[len(h.Entries())-1]; last.Authority != history.AuthorityUser {
		t.Fatalf("exception authority = %q, want the user's", last.Authority)
	}
}

func TestRationaleIsRecordedOnRevisionsAndAdmissionsOnly(t *testing.T) {
	h := newHistory(t)
	p := loadPolicy(t)
	if e := dispatch.Declare(h, "", "s1", "v1", "", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}, nil, "", ""); e != nil {
		t.Fatal(e)
	}
	if e := dispatch.Declare(h, "", "s1", "v2", "v1", []dispatch.PlanUnit{{Unit: "b", Contract: "c"}}, nil, "the user asked for b", ""); e != nil {
		t.Fatal(e)
	}
	if e := dispatch.Admit(h, p, "", dispatch.AdmissionRequest{Event: "a", Session: "s1", Agent: "dev", Dispatch: "d1", Rationale: "a first"}); e != nil {
		t.Fatal(e)
	}
	got := map[history.Kind]string{}
	for _, e := range h.Entries() {
		if e.Rationale != "" {
			got[e.Kind] = e.Rationale
		}
	}
	if len(got) != 2 || got[history.KindRevised] != "the user asked for b" || got[history.KindAdmitted] != "a first" {
		t.Fatalf("rationales = %v, want one on the revision and one on the admission", got)
	}
}

func TestAbortRecordsUserAuthorityOnlyForTheUsersOrigin(t *testing.T) {
	for origin, want := range map[string]history.Authority{"user": history.AuthorityUser, "harness": ""} {
		h := newHistory(t)
		if e := dispatch.Switch(h, "", "root-1", "child-1", interlocutorAgent, noBind); e != nil {
			t.Fatal(e)
		}
		if e := dispatch.Abort(h, "", "root-1", "child-1", "drift", origin); e != nil {
			t.Fatal(e)
		}
		if last := h.Entries()[len(h.Entries())-1]; last.Kind != history.KindInterlocutorAborted || last.Authority != want {
			t.Fatalf("abort from %s: %+v, want authority %q", origin, last, want)
		}
	}
}

// A revision the user directed records the user's authority; the orchestrator
// stays its author (PR-DAG-MUT-5).
func TestRevisionRecordsUserAuthorityOnlyForTheUsersOrigin(t *testing.T) {
	for origin, want := range map[string]history.Authority{"user": history.AuthorityUser, "": ""} {
		h := newHistory(t)
		if e := dispatch.Declare(h, "", "s1", "v1", "", []dispatch.PlanUnit{{Unit: "a", Contract: "c"}}, nil, "", origin); e != nil {
			t.Fatal(e)
		}
		if e := dispatch.Declare(h, "", "s1", "v2", "v1", []dispatch.PlanUnit{{Unit: "b", Contract: "c"}}, nil, "", origin); e != nil {
			t.Fatal(e)
		}
		for _, e := range h.Entries() {
			if e.Kind == history.KindRevised && (e.Authority != want || e.Author != history.AuthorOrchestrator) {
				t.Fatalf("revision from origin %q: %+v, want authority %q under the orchestrator", origin, e, want)
			}
		}
	}
}
