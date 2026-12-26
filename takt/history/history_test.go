// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package history_test

import (
	"database/sql"
	"github.com/rou-cru/takt-ai/takt/history"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The on-disk contract the store promises: its file name and the owner-only
// modes that keep the execution history unreadable to other users.
const (
	storeFile                   = "history.sqlite"
	privateDirMode  os.FileMode = 0o700
	privateFileMode os.FileMode = 0o600
)

func open(t *testing.T, state string) *history.History {
	t.Helper()
	h, err := history.Open(state)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	})
	return h
}

// observed builds an entry attributed to the kind's own semantic author.
func observed(t *testing.T, unit string, kind history.Kind, outcome history.Outcome) history.Entry {
	t.Helper()
	e := history.Entry{Author: history.AuthorOf(kind), Kind: kind, SessionID: "root", WorkUnitID: unit,
		AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured, Outcome: outcome}
	return e
}

func TestProjectionLifecycleAndReplay(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	h := open(t, state)
	entries := []history.Entry{
		{Author: history.AuthorOrchestrator, Kind: history.KindPlanned, SessionID: "root", WorkUnitID: "a", AttemptID: history.FirstAttempt, Cause: history.CauseNone},
		{Author: history.AuthorOrchestrator, Kind: history.KindPlanned, SessionID: "root", WorkUnitID: "b", AttemptID: history.FirstAttempt, Cause: history.CauseNone},
		observed(t, "a", history.KindAdmitted, ""),
		observed(t, "a", history.KindLaunched, ""),
		observed(t, "a", history.KindCancelRequested, ""),
		observed(t, "b", history.KindWithdrawn, ""),
		observed(t, "c", history.KindAdmitted, ""),
		{Author: history.AuthorHarness, Kind: history.KindDenied, SessionID: "root", WorkUnitID: "d", AttemptID: history.FirstAttempt, Cause: history.BoundContests},
		observed(t, "e", history.KindAdmitted, ""),
		observed(t, "e", history.KindUncertain, ""),
	}
	for _, e := range entries {
		if err := h.Append(e); err != nil {
			t.Fatalf("append %+v: %v", e, err)
		}
	}
	p := h.Project()
	// Cancellation pending still holds its slot; a denial holds none.
	if p.InFlight() != 3 {
		t.Fatalf("in flight %d; want 3", p.InFlight())
	}
	want := map[string]history.Unit{
		history.UnitKey("root", "a"): {SessionID: "root", WorkUnitID: "a", AttemptID: history.FirstAttempt, State: history.StateInFlight, Flight: history.FlightCancelling, Launched: true, CancelRequested: true, Committed: true},
		history.UnitKey("root", "b"): {SessionID: "root", WorkUnitID: "b", AttemptID: history.FirstAttempt, State: history.StateWithdrawn, Committed: true},
		history.UnitKey("root", "c"): {SessionID: "root", WorkUnitID: "c", AttemptID: history.FirstAttempt, State: history.StateInFlight, Flight: history.FlightPendingLaunch},
		history.UnitKey("root", "e"): {SessionID: "root", WorkUnitID: "e", AttemptID: history.FirstAttempt, State: history.StateInFlight, Flight: history.FlightUncertain},
	}
	if !reflect.DeepEqual(p.Units, want) {
		t.Fatalf("projection %+v; want %+v", p.Units, want)
	}
	// A pending admission that terminates never appears executed.
	if err := h.Append(observed(t, "c", history.KindTerminated, history.OutcomeInterrupted)); err != nil {
		t.Fatal(err)
	}
	if u := h.Project().Units[history.UnitKey("root", "c")]; u.State != history.StateSettled || u.Outcome != history.OutcomeInterrupted || u.Launched {
		t.Fatalf("settled without launch: %+v", u)
	}
	// A later entry never rewrites a settled unit.
	if err := h.Append(observed(t, "c", history.KindLaunched, "")); err != nil {
		t.Fatal(err)
	}
	if u := h.Project().Units[history.UnitKey("root", "c")]; u.State != history.StateSettled || u.Launched {
		t.Fatalf("settled unit rewritten: %+v", u)
	}
	// A second consumer replaying the same prefix derives the same projection.
	reopened := open(t, state)
	if !reflect.DeepEqual(reopened.Project(), h.Project()) {
		t.Fatal("reopened store derived a different projection")
	}
	if n := len(reopened.Entries()); n != len(entries)+2 {
		t.Fatalf("entries %d; want %d", n, len(entries)+2)
	}
}

// TestBudgetsDerivedFromReplay pins the accounting the enforcement reads: only
// a demonstrated recovery breaks an objective's streak, unplanned admission is
// counted once per unit, plan coverage is not, and duplicates collapse.
func TestBudgetsDerivedFromReplay(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	contest := func(unit, attempt string) history.Entry {
		e := observed(t, unit, history.KindContested, "")
		e.AttemptID = attempt
		return e
	}
	recovery := func(kind history.Kind, objective string, outcome history.Outcome) history.Entry {
		e := observed(t, "scope", kind, outcome)
		e.Objective = objective
		return e
	}
	for _, e := range []history.Entry{
		{Author: history.AuthorOrchestrator, Kind: history.KindPlanned, SessionID: "root", WorkUnitID: "covered", AttemptID: history.FirstAttempt, Cause: history.CauseNone, Contract: "c"},
		observed(t, "covered", history.KindAdmitted, ""),
		observed(t, "loose", history.KindAdmitted, ""),
		observed(t, "loose", history.KindAdmitted, ""),
		contest("loose", history.FirstAttempt),
		contest("loose", history.FirstAttempt),
		contest("loose", "2"),
		recovery(history.KindRecoveryDeclared, "goal", ""),
		recovery(history.KindRecoveryClosed, "goal", history.OutcomeFailed),
		recovery(history.KindRecoveryDeclared, "goal", ""),
		recovery(history.KindRecoveryClosed, "goal", history.OutcomeFailed),
		recovery(history.KindRecoveryDeclared, "other", ""),
		recovery(history.KindRecoveryClosed, "other", history.OutcomeFailed),
		recovery(history.KindRecoveryDeclared, "other", ""),
		recovery(history.KindRecoveryClosed, "other", history.OutcomeCompleted),
		{Author: history.AuthorHarness, Kind: history.KindException, SessionID: "root",
			Cause: history.CauseUncaptured, Bound: history.BoundRecovery, Objective: "goal", Allowance: 1},
	} {
		if err := h.Append(e); err != nil {
			t.Fatalf("append %+v: %v", e, err)
		}
	}
	want := history.Budgets{
		Unplanned: 1,
		Contests:  map[string]bool{"loose/1": true, "loose/2": true},
		Recoveries: map[string]history.Recovery{
			"goal":  {Failures: 2, Unit: "scope", Attempted: map[string]bool{}},
			"other": {Unit: "scope", Attempted: map[string]bool{}},
		},
		Allowance: map[string]int{history.AllowanceKey(history.BoundRecovery, "goal"): 1},
	}
	if got := h.Project().Budgets("root"); !reflect.DeepEqual(got, want) {
		t.Fatalf("budgets %+v; want %+v", got, want)
	}
	// Another session's budgets are its own.
	if got := h.Project().Budgets("elsewhere"); !reflect.DeepEqual(got, history.Budgets{}) {
		t.Fatalf("budgets leaked across sessions: %+v", got)
	}
}

// TestRecoveryConsumptionFollowsTheBusPosition pins how a recovery's position
// on the control bus moves: an observation advances it, an uncertainty marks the
// consumption unestablished, and only the harness's reconciliation clears that and
// re-establishes the position, with what was already consumed standing.
func TestRecoveryConsumptionFollowsTheBusPosition(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	at := func(kind history.Kind, position int64, actions int) history.Entry {
		e := observed(t, "scope", kind, "")
		e.Objective, e.BusPosition, e.Actions = "goal", position, actions
		return e
	}
	state := func() history.Recovery { return h.Project().Budgets("root").Recoveries["goal"] }
	for step, want := range []struct {
		entry        history.Entry
		cursor       int64
		used         int
		unreconciled bool
	}{
		{at(history.KindRecoveryDeclared, 4, 0), 4, 0, false},
		{at(history.KindActions, 9, 3), 9, 3, false},
		{at(history.KindActionsUncertain, 0, 0), 9, 3, true},
		{at(history.KindActionsReconciled, 2, 0), 2, 3, false},
	} {
		if err := h.Append(want.entry); err != nil {
			t.Fatalf("step %d: append %+v: %v", step, want.entry, err)
		}
		if got := state(); got.Cursor != want.cursor || got.Used != want.used || got.Unreconciled != want.unreconciled {
			t.Fatalf("step %d: recovery = %+v, want cursor %d used %d unreconciled %v", step, got, want.cursor, want.used, want.unreconciled)
		}
	}
}

// TestInterlocutorBudgets pins the interlocutor holder accounting a switch,
// a denial and a handoff produce.
func TestInterlocutorBudgets(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	switched := history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindInterlocutorSwitched, SessionID: "root", HolderSession: "child", Cause: history.CauseUncaptured, Agent: "specialist"}
	denied := observed(t, "child", history.KindDenied, "")
	denied.Cause = history.CauseUncaptured
	for _, e := range []history.Entry{switched, denied} {
		if err := h.Append(e); err != nil {
			t.Fatalf("append %+v: %v", e, err)
		}
	}
	got := h.Project().Budgets("root")
	if got.InterlocutorHolder != "child" || got.InterlocutorAgent != "specialist" {
		t.Fatalf("holder state %+v", got)
	}
	handoff := history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindInterlocutorHandoff, SessionID: "root", HolderSession: "child", Cause: history.CauseUncaptured, Result: "Handoff"}
	if err := h.Append(handoff); err != nil {
		t.Fatal(err)
	}
	got = h.Project().Budgets("root")
	if got.InterlocutorHolder != "" || got.InterlocutorAgent != "" {
		t.Fatalf("holder not cleared after handoff: %+v", got)
	}
}

func TestStoreIsAppendOnly(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	h := open(t, state)
	if err := h.Append(observed(t, "a", history.KindAdmitted, "")); err != nil {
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
	for _, statement := range []string{"UPDATE history SET data=x'00' WHERE seq=0", "DELETE FROM history WHERE seq=0"} {
		if _, err := db.Exec(statement); err == nil || !strings.Contains(err.Error(), "append-only execution history") {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func TestAppendRejectsInvalidEntries(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	valid := observed(t, "a", history.KindAdmitted, "")
	cases := map[string]func(history.Entry) history.Entry{
		"author":   func(e history.Entry) history.Entry { e.Author = "auditor"; return e },
		"kind":     func(e history.Entry) history.Entry { e.Kind = "consolidated"; return e },
		"identity": func(e history.Entry) history.Entry { e.WorkUnitID = ""; return e },
		"cause":    func(e history.Entry) history.Entry { e.Cause = ""; return e },
		"outcome":  func(e history.Entry) history.Entry { e.Outcome = history.OutcomeCompleted; return e },
		"terminal": func(e history.Entry) history.Entry { e.Kind = history.KindTerminated; return e },
		"objective": func(e history.Entry) history.Entry {
			e.Kind, e.Author = history.KindRecoveryDeclared, history.AuthorOrchestrator
			return e
		},
		"unknown bound": func(e history.Entry) history.Entry {
			e.Kind, e.Bound, e.Allowance, e.WorkUnitID, e.AttemptID = history.KindException, "budget/invented", 1, "", ""
			return e
		},
		"open-ended allowance": func(e history.Entry) history.Entry {
			e.Kind, e.Bound, e.WorkUnitID, e.AttemptID = history.KindException, history.BoundContests, "", ""
			return e
		},
		"exception naming an invented unit": func(e history.Entry) history.Entry {
			e.Kind, e.Bound, e.Allowance = history.KindException, history.BoundContests, 1
			return e
		},
		"interlocutor switch naming an invented unit": func(e history.Entry) history.Entry {
			e.Kind, e.Author, e.HolderSession = history.KindInterlocutorSwitched, history.AuthorOrchestrator, "child"
			return e
		},
		"interlocutor switch without its holder": func(e history.Entry) history.Entry {
			e.Kind, e.Author, e.WorkUnitID, e.AttemptID = history.KindInterlocutorSwitched, history.AuthorOrchestrator, "", ""
			return e
		},
		"holder on a work record": func(e history.Entry) history.Entry { e.HolderSession = "child"; return e },
		"abandonment without the spent budget": func(e history.Entry) history.Entry {
			e.Kind, e.Objective, e.Outcome = history.KindRecoveryClosed, "goal", history.OutcomeBacktracked
			return e
		},
	}
	for name, mutate := range cases {
		if err := h.Append(mutate(valid)); err == nil {
			t.Fatalf("%s: invalid entry recorded", name)
		}
	}
	if n := len(h.Entries()); n != 0 {
		t.Fatalf("rejected entries recorded: %d", n)
	}
}

// TestSeatRestorationNamesInstanceModelAndReason covers PR-CRW-13's record: a
// restoration without its instance, model, or reason is refused, and a
// complete one is recorded without changing the unit it names.
func TestSeatRestorationNamesInstanceModelAndReason(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "state"))
	if err := h.Append(observed(t, "a", history.KindAdmitted, "")); err != nil {
		t.Fatal(err)
	}
	before, _ := h.Project().Unit("root", "a")
	seat := history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindSeatRestored, SessionID: "root", WorkUnitID: "a",
		AttemptID: history.FirstAttempt, Agent: "dev", Model: "m2", Reason: "provider outage", Cause: history.CauseNone}
	for name, mutate := range map[string]func(*history.Entry){
		"instance": func(e *history.Entry) { e.Agent = "" },
		"model":    func(e *history.Entry) { e.Model = "" },
		"reason":   func(e *history.Entry) { e.Reason = "" },
	} {
		incomplete := seat
		mutate(&incomplete)
		if err := h.Append(incomplete); err == nil {
			t.Fatalf("restoration without its %s recorded", name)
		}
	}
	if err := h.Append(seat); err != nil {
		t.Fatalf("complete restoration: %v", err)
	}
	if after, _ := h.Project().Unit("root", "a"); !reflect.DeepEqual(after, before) {
		t.Fatalf("restoration changed the unit: %+v, want %+v", after, before)
	}
}
