package history_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/history"
)

func planRecord(version string) history.Entry {
	return history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindRevised, SessionID: "root",
		Cause: history.CauseNone, BaseVersion: "v0", PlanVersion: version, Classification: history.ClassificationTactical}
}

// TestPlanRecordsNameOnlyTheirSession: a plan record carries no work unit or
// attempt, and recording one creates no unit.
func TestPlanRecordsNameOnlyTheirSession(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	if err := h.Append(planRecord("v1")); err != nil {
		t.Fatal(err)
	}
	p := h.Project()
	if len(p.Units) != 0 || p.Budgets("root").PlanVersion != "v1" {
		t.Fatalf("units = %v, plan version = %q; want no unit and v1", p.Units, p.Budgets("root").PlanVersion)
	}
	for name, mutate := range map[string]func(*history.Entry){
		"work unit":   func(e *history.Entry) { e.WorkUnitID = "root" },
		"attempt":     func(e *history.Entry) { e.AttemptID = history.FirstAttempt },
		"activity id": func(e *history.Entry) { e.ActivityID = "a" },
	} {
		e := planRecord("v2")
		mutate(&e)
		if err := h.Append(e); err == nil || !strings.Contains(err.Error(), "session alone") {
			t.Errorf("%s: Append() error = %v; want a session-only refusal", name, err)
		}
	}
}

func TestAppendRefusesANonNumericAttempt(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	for _, attempt := range []string{"a1", "0", "-1", "01", " 1"} {
		e := observed(t, "a", history.KindAdmitted, "")
		e.AttemptID = attempt
		if err := h.Append(e); err == nil || !strings.Contains(err.Error(), "positive decimal") {
			t.Errorf("attempt %q: Append() error = %v; want a refusal", attempt, err)
		}
	}
}

func TestOpenRefusesARecordedNonNumericAttempt(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	h := open(t, state)
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(state, storeFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	raw := `{"seq":0,"author":"orchestrator","kind":"admitted","session_id":"root","work_unit_id":"a","attempt_id":"x","cause":"none"}`
	if _, err := db.Exec("INSERT INTO history(seq,data) VALUES(0,?)", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := history.Open(state); err == nil || !strings.Contains(err.Error(), "positive decimal") {
		t.Fatalf("Open() error = %v; want the corrupt attempt refused", err)
	}
}

func TestAppendRefusesARepeatedLane(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	lane := history.Entry{Author: history.AuthorHarness, Kind: history.KindLane, SessionID: "root", WorkUnitID: "c1", AttemptID: history.FirstAttempt,
		Dispatch: "c1/collector", Agent: "simplify", Caller: "root", Child: "k1", CycleID: "c1", Role: "collector", Cause: history.CauseNone}
	if err := h.AppendBatch([]history.Entry{lane, lane}); err == nil || !strings.Contains(err.Error(), "already recorded") {
		t.Fatalf("AppendBatch(lane, lane) error = %v; want a repeated-lane refusal", err)
	}
	if err := h.Append(lane); err != nil {
		t.Fatal(err)
	}
	again := lane
	again.Child = "k2"
	if err := h.Append(again); err == nil || !strings.Contains(err.Error(), "already recorded") {
		t.Fatalf("Append(second lane) error = %v; want a repeated-lane refusal", err)
	}
	if got := h.Project().Executions["c1/collector"].Child; got != "k1" {
		t.Fatalf("lane child = %q; want k1", got)
	}
}

func TestProvenanceFieldsAreValidatedWhenWritten(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	if err := h.Append(planRecord("v1")); err != nil {
		t.Fatal(err)
	}
	seq := func(n int) *int { return &n }
	for name, tc := range map[string]struct {
		mutate func(*history.Entry)
		want   string
	}{
		"user order":                  {func(e *history.Entry) { e.Authority = history.AuthorityUser; e.Rationale = "the user asked" }, ""},
		"referenced cause":            {func(e *history.Entry) { e.Cause, e.CauseRef = history.CauseReferenced, seq(0) }, ""},
		"unknown authority":           {func(e *history.Entry) { e.Authority = "root" }, "unknown authority"},
		"reference without status":    {func(e *history.Entry) { e.CauseRef = seq(0) }, "referenced cause"},
		"status without reference":    {func(e *history.Entry) { e.Cause = history.CauseReferenced }, "referenced cause"},
		"reference to itself":         {func(e *history.Entry) { e.Cause, e.CauseRef = history.CauseReferenced, seq(len(h.Entries())) }, "earlier entry"},
		"reference to the future":     {func(e *history.Entry) { e.Cause, e.CauseRef = history.CauseReferenced, seq(7) }, "earlier entry"},
		"rationale beyond its length": {func(e *history.Entry) { e.Rationale = strings.Repeat("x", history.MaxRationale+1) }, "short"},
		"rationale on a withdrawal": {func(e *history.Entry) {
			e.Kind, e.Author, e.WorkUnitID, e.AttemptID, e.Rationale = history.KindWithdrawn, history.AuthorOrchestrator, "u", history.FirstAttempt, "why"
		}, "dispatch or a revision"},
	} {
		e := planRecord("v2")
		tc.mutate(&e)
		err := h.Append(e)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: Append() error = %v; want %q", name, err, tc.want)
		}
	}
}
