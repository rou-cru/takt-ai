// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package dispatch_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/texts"
)

func TestStatusEmptyPlan(t *testing.T) {
	h := newHistory(t)
	policy := loadPolicy(t)
	status := dispatch.Status(h.Project(), 0, policy, "s1")

	if status.PlanVersion != "" {
		t.Errorf("PlanVersion = %q, want empty", status.PlanVersion)
	}
	if status.Remaining != 0 {
		t.Errorf("Remaining = %d, want 0", status.Remaining)
	}
	if status.Ready == nil {
		t.Fatal("Ready is nil, want non-nil empty slice")
	}
	if len(status.Ready) != 0 {
		t.Errorf("len(Ready) = %d, want 0", len(status.Ready))
	}
	wantCeiling := policy.Concurrency.Specialists
	if status.Slots != (dispatch.SlotBudget{InFlight: 0, Ceiling: wantCeiling, Available: wantCeiling}) {
		t.Errorf("Slots = %+v, want {InFlight:0 Ceiling:%d Available:%d}", status.Slots, wantCeiling, wantCeiling)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if !strings.Contains(string(raw), `"ready":[]`) {
		t.Errorf("JSON = %s, want empty array for ready", raw)
	}
}

func TestStatusReadyBlockedAndDownstreamDepth(t *testing.T) {
	h := newHistory(t)
	policy := loadPolicy(t)
	units := []dispatch.PlanUnit{
		// Chain of depth 2: c1 -> c2 -> c3.
		{Unit: "c1", Contract: "chain-root"},
		{Unit: "c2", Contract: "chain-mid", Prerequisites: []string{"c1"}},
		{Unit: "c3", Contract: "chain-leaf", Prerequisites: []string{"c2"}},
		// Chain of depth 1: a1 -> a2 (lexicographically before b1).
		{Unit: "a1", Contract: "pair-root"},
		{Unit: "a2", Contract: "pair-leaf", Prerequisites: []string{"a1"}},
		// Chain of depth 1: b1 -> b2 (tie-break after a1).
		{Unit: "b1", Contract: "pair-root-b"},
		{Unit: "b2", Contract: "pair-leaf-b", Prerequisites: []string{"b1"}},
		// Standalone depth 0.
		{Unit: "solo", Contract: "solo"},
		// Blocked on multiple prerequisites declared out of order.
		{Unit: "join", Contract: "join", Prerequisites: []string{"c1", "b1", "a1"}},
	}
	if err := dispatch.Commit(h, "", "s1", "v1", units); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	// Admit and settle another session's unit to verify session isolation on counts/ready.
	if err := dispatch.Commit(h, "", "other", "v1", []dispatch.PlanUnit{{Unit: "ext", Contract: "ext"}}); err != nil {
		t.Fatalf("Commit(other) error = %v", err)
	}

	entries := h.Entries()
	status := dispatch.Status(h.Project(), len(entries), policy, "s1")

	if status.PlanVersion != "v1" || status.Revision != len(entries) {
		t.Errorf("PlanVersion/Revision = %q/%d, want v1/%d", status.PlanVersion, status.Revision, len(entries))
	}
	if status.Counts.Planned != len(units) || status.Remaining != len(units) {
		t.Errorf("Counts.Planned=%d Remaining=%d, want %d", status.Counts.Planned, status.Remaining, len(units))
	}

	wantReady := []dispatch.ReadyUnit{
		{Unit: "c1", Contract: "chain-root", DownstreamDepth: 2},
		{Unit: "a1", Contract: "pair-root", DownstreamDepth: 1},
		{Unit: "b1", Contract: "pair-root-b", DownstreamDepth: 1},
		{Unit: "solo", Contract: "solo", DownstreamDepth: 0},
	}
	if !slices.Equal(status.Ready, wantReady) {
		t.Errorf("Ready = %+v, want %+v", status.Ready, wantReady)
	}

	var joinBlocked *dispatch.BlockedUnit
	for i := range status.Blocked {
		if status.Blocked[i].Unit == "join" {
			joinBlocked = &status.Blocked[i]
		}
	}
	if joinBlocked == nil {
		t.Fatalf("join missing from Blocked: %+v", status.Blocked)
	}
	wantWaiting := []string{"a1", "b1", "c1"}
	if !slices.Equal(joinBlocked.WaitingOn, wantWaiting) {
		t.Errorf("join.WaitingOn = %v, want %v", joinBlocked.WaitingOn, wantWaiting)
	}

	// Completing c1 should unblock c2 with DownstreamDepth 1.
	if err := dispatch.Admit(h, policy, "", dispatch.AdmissionRequest{Event: "c1", Session: "s1", Agent: "dev", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit(c1) error = %v", err)
	}
	inFlightStatus := dispatch.Status(h.Project(), len(h.Entries()), policy, "s1")
	if inFlightStatus.Slots.InFlight != 1 || inFlightStatus.Slots.Available != policy.Concurrency.Specialists-1 {
		t.Errorf("in-flight Slots = %+v, want InFlight=1 Available=%d", inFlightStatus.Slots, policy.Concurrency.Specialists-1)
	}
	if len(inFlightStatus.InFlight) != 1 || inFlightStatus.InFlight[0].Unit != "c1" || inFlightStatus.InFlight[0].Agent != "dev" {
		t.Errorf("InFlight = %+v, want [{Unit:c1 Agent:dev ...}]", inFlightStatus.InFlight)
	}
	if err := dispatch.Finish(h, "", "c1", "s1"); err != nil {
		t.Fatalf("Finish(c1) error = %v", err)
	}
	afterC1 := dispatch.Status(h.Project(), len(h.Entries()), policy, "s1")
	if afterC1.Counts.Completed != 1 || afterC1.Remaining != len(units)-1 {
		t.Errorf("after c1 Counts=%+v Remaining=%d, want Completed=1 Remaining=%d", afterC1.Counts, afterC1.Remaining, len(units)-1)
	}
	wantAfterC1 := []dispatch.ReadyUnit{
		{Unit: "a1", Contract: "pair-root", DownstreamDepth: 1},
		{Unit: "b1", Contract: "pair-root-b", DownstreamDepth: 1},
		{Unit: "c2", Contract: "chain-mid", DownstreamDepth: 1},
		{Unit: "solo", Contract: "solo", DownstreamDepth: 0},
	}
	if !slices.Equal(afterC1.Ready, wantAfterC1) {
		t.Errorf("after c1 Ready = %+v, want %+v", afterC1.Ready, wantAfterC1)
	}
}

func TestStatusNonCompletedOutcomesBlockAndRaiseAttention(t *testing.T) {
	h := newHistory(t)
	policy := loadPolicy(t)
	units := []dispatch.PlanUnit{
		{Unit: "fail-u", Contract: "c"},
		{Unit: "after-fail", Contract: "c", Prerequisites: []string{"fail-u"}},
		{Unit: "int-u", Contract: "c"},
		{Unit: "after-int", Contract: "c", Prerequisites: []string{"int-u"}},
		{Unit: "bt-u", Contract: "c"},
		{Unit: "after-bt", Contract: "c", Prerequisites: []string{"bt-u"}},
		{Unit: "wd-u", Contract: "c"},
		{Unit: "after-wd", Contract: "c", Prerequisites: []string{"wd-u"}},
	}
	if err := dispatch.Commit(h, "", "s1", "v1", units); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	// Failed prerequisite.
	if err := dispatch.Admit(h, policy, "", dispatch.AdmissionRequest{Event: "fail-u", Session: "s1", Agent: "a", Dispatch: "d1"}); err != nil {
		t.Fatalf("Admit(fail-u) error = %v", err)
	}
	if err := h.Append(history.Entry{
		Author: history.AuthorHarness, Kind: history.KindTerminated, SessionID: "s1",
		WorkUnitID: "fail-u", AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		Outcome: history.OutcomeFailed,
	}); err != nil {
		t.Fatalf("Append(failed) error = %v", err)
	}

	// Interrupted prerequisite.
	if err := dispatch.Admit(h, policy, "", dispatch.AdmissionRequest{Event: "int-u", Session: "s1", Agent: "a", Dispatch: "d2"}); err != nil {
		t.Fatalf("Admit(int-u) error = %v", err)
	}
	if err := dispatch.Record(h, "", "int-u", "s1", history.KindCancelRequested); err != nil {
		t.Fatalf("Record(cancel) error = %v", err)
	}
	if err := dispatch.Finish(h, "", "int-u", "s1"); err != nil {
		t.Fatalf("Finish(int-u) error = %v", err)
	}

	// Backtracked prerequisite.
	if err := dispatch.Admit(h, policy, "", dispatch.AdmissionRequest{Event: "bt-u", Session: "s1", Agent: "a", Dispatch: "d3"}); err != nil {
		t.Fatalf("Admit(bt-u) error = %v", err)
	}
	if err := h.Append(history.Entry{
		Author: history.AuthorHarness, Kind: history.KindTerminated, SessionID: "s1",
		WorkUnitID: "bt-u", AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		Outcome: history.OutcomeBacktracked,
	}); err != nil {
		t.Fatalf("Append(backtracked) error = %v", err)
	}

	// Withdrawn prerequisite via revision.
	if err := dispatch.Revise(h, "", "s1", "v1", "v2", nil, []string{"wd-u"}, "drop", ""); err != nil {
		t.Fatalf("Revise(withdraw) error = %v", err)
	}

	status := dispatch.Status(h.Project(), len(h.Entries()), policy, "s1")
	if status.PlanVersion != "v2" {
		t.Errorf("PlanVersion = %q, want v2", status.PlanVersion)
	}
	if len(status.Ready) != 0 {
		t.Errorf("Ready = %+v, want empty (all dependents blocked)", status.Ready)
	}
	wantBlocked := []dispatch.BlockedUnit{
		{Unit: "after-bt", WaitingOn: []string{"bt-u"}},
		{Unit: "after-fail", WaitingOn: []string{"fail-u"}},
		{Unit: "after-int", WaitingOn: []string{"int-u"}},
		{Unit: "after-wd", WaitingOn: []string{"wd-u"}},
	}
	if len(status.Blocked) != len(wantBlocked) {
		t.Fatalf("Blocked = %+v, want %+v", status.Blocked, wantBlocked)
	}
	for i := range wantBlocked {
		if status.Blocked[i].Unit != wantBlocked[i].Unit || !slices.Equal(status.Blocked[i].WaitingOn, wantBlocked[i].WaitingOn) {
			t.Errorf("Blocked[%d] = %+v, want %+v", i, status.Blocked[i], wantBlocked[i])
		}
	}
	wantAttention := []dispatch.AttentionUnit{
		{Unit: "bt-u", Outcome: history.OutcomeBacktracked},
		{Unit: "fail-u", Outcome: history.OutcomeFailed},
		{Unit: "int-u", Outcome: history.OutcomeInterrupted},
	}
	if !slices.Equal(status.Attention, wantAttention) {
		t.Errorf("Attention = %+v, want %+v", status.Attention, wantAttention)
	}
	if status.Counts.Failed != 1 || status.Counts.Interrupted != 1 || status.Counts.Backtracked != 1 || status.Counts.Withdrawn != 1 {
		t.Errorf("Counts = %+v, want Failed=1 Interrupted=1 Backtracked=1 Withdrawn=1", status.Counts)
	}
	if status.Remaining != 4 {
		t.Errorf("Remaining = %d, want 4", status.Remaining)
	}
}

func TestStatusSlotsReflectConcurrencyException(t *testing.T) {
	h := newHistory(t)
	policy := loadPolicy(t)
	if err := dispatch.Except(h, "", "s1", history.BoundConcurrency, "", 2); err != nil {
		t.Fatalf("Except() error = %v", err)
	}
	status := dispatch.Status(h.Project(), len(h.Entries()), policy, "s1")
	wantCeiling := policy.Concurrency.Specialists + 2
	if status.Slots.Ceiling != wantCeiling || status.Slots.Available != wantCeiling {
		t.Errorf("Slots = %+v, want Ceiling=%d Available=%d", status.Slots, wantCeiling, wantCeiling)
	}
}

func TestStatusUpdatesAcrossPlanRevisionsAndWithdrawals(t *testing.T) {
	h := newHistory(t)
	policy := loadPolicy(t)
	if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{
		{Unit: "a", Contract: "old"},
		{Unit: "b", Contract: "drop"},
	}); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if err := dispatch.Revise(h, "", "s1", "v1", "v2",
		[]dispatch.PlanUnit{{Unit: "a", Contract: "new"}, {Unit: "c", Contract: "added", Prerequisites: []string{"a"}}},
		[]string{"b"}, "reshape", ""); err != nil {
		t.Fatalf("Revise() error = %v", err)
	}
	status := dispatch.Status(h.Project(), len(h.Entries()), policy, "s1")
	if status.PlanVersion != "v2" {
		t.Errorf("PlanVersion = %q, want v2", status.PlanVersion)
	}
	if status.Counts.Withdrawn != 1 || status.Counts.Planned != 2 || status.Remaining != 2 {
		t.Errorf("Counts=%+v Remaining=%d, want Withdrawn=1 Planned=2 Remaining=2", status.Counts, status.Remaining)
	}
	wantReady := []dispatch.ReadyUnit{{Unit: "a", Contract: "new", DownstreamDepth: 1}}
	if !slices.Equal(status.Ready, wantReady) {
		t.Errorf("Ready = %+v, want %+v", status.Ready, wantReady)
	}
	if len(status.Blocked) != 1 || status.Blocked[0].Unit != "c" || !slices.Equal(status.Blocked[0].WaitingOn, []string{"a"}) {
		t.Errorf("Blocked = %+v, want [{Unit:c WaitingOn:[a]}]", status.Blocked)
	}
}

func TestCycleDiagnosticFormatting(t *testing.T) {
	t.Run("commit 2-cycle", func(t *testing.T) {
		h := newHistory(t)
		units := []dispatch.PlanUnit{
			{Unit: "a", Contract: "c", Prerequisites: []string{"b"}},
			{Unit: "b", Contract: "c", Prerequisites: []string{"a"}},
		}
		err := dispatch.Commit(h, "", "s1", "v1", units)
		want := fmt.Sprintf(texts.DispatchPrerequisiteCycleFmt, "a -> b -> a")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Commit() error = %v, want containing %q", err, want)
		}
	})

	t.Run("commit 3-cycle in causal order", func(t *testing.T) {
		h := newHistory(t)
		units := []dispatch.PlanUnit{
			{Unit: "a", Contract: "c", Prerequisites: []string{"b"}},
			{Unit: "b", Contract: "c", Prerequisites: []string{"c"}},
			{Unit: "c", Contract: "c", Prerequisites: []string{"a"}},
		}
		err := dispatch.Commit(h, "", "s1", "v1", units)
		want := fmt.Sprintf(texts.DispatchPrerequisiteCycleFmt, "a -> c -> b -> a")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Commit() error = %v, want containing %q", err, want)
		}
	})

	t.Run("revise cycle closed through executed unit", func(t *testing.T) {
		h := newHistory(t)
		policy := loadPolicy(t)
		units := []dispatch.PlanUnit{
			{Unit: "s", Contract: "c", Prerequisites: []string{"x"}},
			{Unit: "x", Contract: "c"},
		}
		if err := dispatch.Commit(h, "", "s1", "v1", units); err != nil {
			t.Fatalf("Commit() error = %v", err)
		}
		if err := dispatch.Admit(h, policy, "", dispatch.AdmissionRequest{Event: "s", Session: "s1", Agent: "a", Dispatch: "d1"}); err != nil {
			t.Fatalf("Admit(s) error = %v", err)
		}
		if err := dispatch.Finish(h, "", "s", "s1"); err != nil {
			t.Fatalf("Finish(s) error = %v", err)
		}
		back := dispatch.PlanUnit{Unit: "x", Contract: "c", Prerequisites: []string{"s"}}
		err := dispatch.Revise(h, "", "s1", "v1", "v2", []dispatch.PlanUnit{back}, nil, "", "")
		want := fmt.Sprintf(texts.DispatchPrerequisiteCycleFmt, "x -> x")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Revise() error = %v, want containing %q", err, want)
		}
		last := h.Entries()[len(h.Entries())-1]
		if last.Kind != history.KindInvalidRevision || !strings.Contains(last.Reason, want) {
			t.Errorf("last entry = %+v, want KindInvalidRevision with reason containing %q", last, want)
		}
	})

	t.Run("revise 2-cycle among planned additions", func(t *testing.T) {
		h := newHistory(t)
		if err := dispatch.Commit(h, "", "s1", "v1", []dispatch.PlanUnit{{Unit: "root", Contract: "c"}}); err != nil {
			t.Fatalf("Commit() error = %v", err)
		}
		adds := []dispatch.PlanUnit{
			{Unit: "p", Contract: "c", Prerequisites: []string{"q"}},
			{Unit: "q", Contract: "c", Prerequisites: []string{"p"}},
		}
		err := dispatch.Revise(h, "", "s1", "v1", "v2", adds, nil, "", "")
		want := fmt.Sprintf(texts.DispatchPrerequisiteCycleFmt, "p -> q -> p")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Revise() error = %v, want containing %q", err, want)
		}
	})
}
