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

// Package dispatch is the generic admission and lifecycle protocol for any
// unit of work an orchestrator dispatches, backed by the execution history
// projection. It owns no process state: every fact it decides is read from and
// appended to the *history.History it is given.
package dispatch

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

type wrappedRefusal struct {
	msg string
	err error
}

func (e wrappedRefusal) Error() string { return e.msg }
func (e wrappedRefusal) Unwrap() error { return e.err }

// CauseRepetition denies a second delegation of a unit whose current attempt
// is still in flight: it would duplicate execution rather than retry it
// (PR-HAR-17).
const CauseRepetition = "control/unit-in-flight"

// CauseWithdrawn denies delegating a unit its plan withdrew; the distinct
// cause keeps that refusal legible in history instead of reading as a
// repetition.
const CauseWithdrawn = "control/unit-withdrawn"

// CauseUnitName denies admitting a new unit whose name breaks the unit-name
// contract (PR-DAG-REP-8); the distinct cause lets a caller tell a malformed
// name from a policy bound.
const CauseUnitName = "control/unit-name"

// CurrentAttempt is the attempt a lifecycle fact belongs to: the one session's
// unit's latest admission opened.
func CurrentAttempt(p history.Projection, session, event string) string {
	if u, _ := p.Unit(session, event); u.AttemptID != "" {
		return u.AttemptID
	}
	return history.FirstAttempt
}

// AdmissionRequest identifies the unit an admission decision is made for: the
// work unit and session identities, the agent it would delegate to, and the
// dispatch identity to record against it.
type AdmissionRequest struct {
	Event    string
	Session  string
	Agent    string
	Dispatch string
}

// Admit is called before the host task tool. It reserves one concurrency slot
// indivisibly against the projection (PR-HAR-16); a refusal is recorded and
// stays visible.
func Admit(h *history.History, p AdmissionPolicy, journalRef string, req AdmissionRequest) error {
	if req.Event == "" || req.Session == "" {
		return errors.New("dispatch: identity required")
	}
	entry, e := decide(h.Project(), p, req)
	entry.JournalRef = journalRef
	return errors.Join(h.Append(entry), e)
}

// decide is the admission decision over one projection: the entry to record
// and, for a denial, why.
func decide(projection history.Projection, p AdmissionPolicy, req AdmissionRequest) (history.Entry, error) {
	unit, known := projection.Unit(req.Session, req.Event)
	entry := history.Entry{
		Author: history.AuthorHarness, Kind: history.KindAdmitted, SessionID: req.Session,
		WorkUnitID: req.Event, NodeKind: history.NodeKindDelegated, AttemptID: projection.NextAttempt(req.Session, req.Event), Dispatch: req.Dispatch, Agent: req.Agent,
		Cause: history.CauseUncaptured, PolicyRef: AdmissionPolicyRef,
	}
	budgets := projection.Budgets(req.Session)
	// Only a unit never seen before is new work: a planned unit is covered by
	// its commitment, and a settled one is retried under its own identity, so
	// neither adds to the uncovered count (PR-HAR-19, PR-DAG-MUT-10).
	newUnit := !known
	var nameErr error
	if newUnit {
		nameErr = history.ValidateUnitName(req.Event)
	}
	// Scope membership is declared, so an admission inside a recovery scope is an
	// attempt of that recovery and records which one it belongs to.
	objective, recovery := budgets.Scope(req.Event)
	entry.Objective = objective
	ceiling := p.Concurrency.Specialists + budgets.Allowance[history.BoundConcurrency]
	attempts := recovery.Attempts + budgets.Allowance[history.AllowanceKey(history.BoundRecoveryAttempts, objective)]
	actions := recovery.Actions + budgets.Allowance[history.AllowanceKey(history.BoundRecoveryActions, objective)]
	qaVersion, qaRound := budgets.QARoundFor(req.Event)
	qaCeiling := p.Budgets.QARounds + budgets.Allowance[history.AllowanceKey(history.BoundQARounds, qaRound.Objective)]
	var e error
	switch {
	case nameErr != nil:
		entry.Kind, entry.Cause = history.KindDenied, CauseUnitName
		e = fmt.Errorf("harness: %w", nameErr)
	case projection.InFlight() >= ceiling:
		entry.Kind, entry.Cause = history.KindDenied, history.BoundConcurrency
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.concurrency_ceiling", map[string]string{
			"ceiling": strconv.Itoa(ceiling),
			"bound":   history.BoundConcurrency,
		}))
	case known && unit.State == history.StateInFlight:
		entry.Kind, entry.Cause = history.KindDenied, CauseRepetition
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.unit_in_flight", map[string]string{
			"unit":     strconv.Quote(req.Event),
			"dispatch": unit.Dispatch,
		}))
	case known && unit.State == history.StateWithdrawn:
		entry.Kind, entry.Cause = history.KindDenied, CauseWithdrawn
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.unit_withdrawn", map[string]string{
			"unit": strconv.Quote(req.Event),
		}))
	case newUnit && budgets.Unplanned >= p.Budgets.UnplannedUnits+budgets.Allowance[history.BoundUnplanned]:
		entry.Kind, entry.Cause = history.KindDenied, history.BoundUnplanned
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.unplanned_bound", map[string]string{
			"limit": strconv.Itoa(p.Budgets.UnplannedUnits),
			"bound": history.BoundUnplanned,
		}))
	case qaVersion != "" && !qaRound.Started && budgets.StrengtheningUsed(qaRound.Objective) >= qaCeiling:
		entry.Kind, entry.Cause = history.KindDenied, history.BoundQARounds
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.qa_rounds_exhausted", map[string]string{
			"limit":     strconv.Itoa(qaCeiling),
			"objective": strconv.Quote(qaRound.Objective),
			"bound":     history.BoundQARounds,
		}))
	case objective != "" && !recovery.Open:
		entry.Kind, entry.Cause = history.KindDenied, history.BoundRecoveryAttempts
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_abandoned", map[string]string{
			"objective": strconv.Quote(objective),
			"cause":     recovery.Cause,
			"exit":      scopeExit(objective, recovery.Cause),
		}))
	case objective != "" && recovery.Unreconciled:
		entry.Kind, entry.Cause = history.KindDenied, history.BoundRecoveryActions
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_unreconciled", map[string]string{
			"bound":     history.BoundRecoveryActions,
			"objective": strconv.Quote(objective),
		}))
	case objective != "" && len(recovery.Attempted) >= attempts:
		entry.Kind, entry.Cause = history.KindDenied, history.BoundRecoveryAttempts
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_attempts_exhausted", map[string]string{
			"attempts":  strconv.Itoa(attempts),
			"bound":     history.BoundRecoveryAttempts,
			"objective": strconv.Quote(objective),
		}))
	case objective != "" && recovery.Used >= actions:
		entry.Kind, entry.Cause = history.KindDenied, history.BoundRecoveryActions
		e = errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_actions_exhausted", map[string]string{
			"actions":   strconv.Itoa(actions),
			"bound":     history.BoundRecoveryActions,
			"objective": strconv.Quote(objective),
		}))
	}
	return entry, e
}

// Finish records the observed effective termination of a dispatched unit and
// releases its slot. Execution that was cancellation-pending or uncertain ends
// interrupted (PR-DAG-TMP-1), and a completed finish with no evaluated result is
// recorded as unverified delivery, never accepted work (PR-DAG-TMP-9).
func Finish(h *history.History, journalRef, event, session string) error {
	return terminate(h, journalRef, event, session, false)
}

// terminate records effective termination. nonStart is a reconciliation
// establishing that unestablished execution never ran: like a cancellation,
// it ends without a work result, so it is interrupted, never completed.
func terminate(h *history.History, journalRef, event, session string, nonStart bool) error {
	outcome := history.OutcomeCompleted
	projection := h.Project()
	unit, _ := projection.Unit(session, event)
	if nonStart || unit.CancelRequested || unit.Flight == history.FlightUncertain {
		outcome = history.OutcomeInterrupted
	}
	// Termination of work in an abandoned recovery scope is the second fact of
	// forced backtracking: the outcome is backtracked, and restoration is still
	// a later fact of its own (PR-DAG-TMP-5).
	objective, recovery := projection.Budgets(session).Scope(event)
	if recovery.Backtracked {
		outcome = history.OutcomeBacktracked
	}
	terminated := history.Entry{
		Author: history.AuthorHarness, Kind: history.KindTerminated, SessionID: session,
		WorkUnitID: event, AttemptID: CurrentAttempt(projection, session, event), Cause: history.CauseUncaptured,
		JournalRef: journalRef, Outcome: outcome, Objective: objective,
	}
	if outcome != history.OutcomeCompleted || unit.Assurance != nil {
		return h.Append(terminated)
	}
	unverified := terminated
	unverified.Kind, unverified.Author, unverified.Outcome, unverified.Objective = history.KindResult, history.AuthorHarness, "", ""
	unverified.Status = history.ResultUnverified
	return h.AppendBatch([]history.Entry{terminated, unverified})
}

// Record appends an observed lifecycle fact or an orchestrator declaration
// that consumes no budget and needs no disposition: launch, uncertainty,
// suspension, a cancellation request, a withdrawal, a stop declaration, an
// escalation. It is the one path for facts that only need recording.
func Record(h *history.History, journalRef, event, session string, kind history.Kind) error {
	return h.Append(history.Entry{
		Author: history.AuthorOf(kind), Kind: kind, SessionID: session, WorkUnitID: event,
		AttemptID: CurrentAttempt(h.Project(), session, event), Cause: history.CauseUncaptured, JournalRef: journalRef,
	})
}

// Launch records execution observed running. A repeat of an observed launch
// yields its recorded disposition, and a launch left uncertain by a
// communication failure must be reconciled before any repeat that could
// duplicate execution (PR-HAR-17).
func Launch(h *history.History, journalRef, event, session string) error {
	u, _ := h.Project().Unit(session, event)
	switch {
	case u.State != history.StateInFlight:
		return errors.New("dispatch: launch requires an admitted unit in flight")
	case u.Launched:
		return nil
	case UncertainFlight(u.Flight):
		return errors.New(prompts.Default().MustRender("refusal.dispatch.uncertain_launch", nil))
	}
	return Record(h, journalRef, event, session, history.KindLaunched)
}

// UncertainFlight says whether execution is unestablished: its launch or
// liveness is uncertain, or its capture was lost. Both are reconciled the same
// way and hold their reservation until then (PR-HAR-18, PR-OBS-BUS-7).
func UncertainFlight(f history.Flight) bool {
	return f == history.FlightUncertain || f == history.FlightUnmonitored
}

// Reconcile establishes what an uncertain launch did: execution observed
// running, or non-start, which is the effective termination that finally
// releases the reservation. Uncertainty alone never releases it (PR-HAR-18).
func Reconcile(h *history.History, journalRef, event, session string, running bool) error {
	u, _ := h.Project().Unit(session, event)
	// A restarted host can retain a delegation record for a unit that is no longer
	// in flight (settled, or never admitted): there is nothing left to reconcile,
	// and it must not block new dispatches. Only session's own unit is looked at:
	// another root's unit of the same name is never touched.
	if !running && u.State != history.StateInFlight {
		return nil
	}
	if !UncertainFlight(u.Flight) {
		return errors.New("dispatch: nothing uncertain to reconcile")
	}
	if running {
		return Record(h, journalRef, event, session, history.KindLaunched)
	}
	return terminate(h, journalRef, event, session, true)
}

// Withdraw revokes still-planned work. Admitted work's contract and
// prerequisites are frozen, so it can no longer be withdrawn (PR-DAG-TMP-3).
func Withdraw(h *history.History, journalRef, event, session string) error {
	if u, _ := h.Project().Unit(session, event); u.State != history.StatePlanned {
		return errors.New(prompts.Default().MustRender("refusal.dispatch.withdraw_not_planned", nil))
	}
	return Record(h, journalRef, event, session, history.KindWithdrawn)
}

// Except records a scoped user exception before it enables further work: the
// bound, the scope and a finite allowance, since consumption already recorded
// stands (PR-HAR-22). An exception that could enable nothing is refused with
// the one that would; event only labels the record, defaulting to the objective
// or the bound.
func Except(h *history.History, journalRef, event, session, bound, objective string, allowance int) error {
	if e := checkException(h.Project().Budgets(session), bound, objective); e != nil {
		return e
	}
	if event == "" {
		event = cmp.Or(objective, bound)
	}
	return h.Append(history.Entry{
		Author: history.AuthorHarness, Kind: history.KindException, SessionID: session,
		WorkUnitID: event, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: AdmissionPolicyRef,
		Bound: bound, Objective: objective, Allowance: allowance,
	})
}

// checkException refuses an exception that would be recorded and read by
// nothing: a recovery bound without its objective, or the wrong recovery bound
// for the one that abandoned a scope.
func checkException(budgets history.Budgets, bound, objective string) error {
	switch bound {
	case history.BoundRecovery, history.BoundRecoveryActions, history.BoundRecoveryAttempts, history.BoundQARounds:
		if objective == "" {
			return errors.New(prompts.Default().MustRender("refusal.dispatch.exception_missing_objective", map[string]string{
				"bound": bound,
			}))
		}
	}
	recovery := budgets.Recoveries[objective]
	spentLimit := bound == history.BoundRecoveryActions || bound == history.BoundRecoveryAttempts
	if spentLimit && recovery.Backtracked && !recovery.Restored && bound != recovery.Cause {
		return errors.New(prompts.Default().MustRender("refusal.dispatch.exception_wrong_bound", map[string]string{
			"objective": strconv.Quote(objective),
			"cause":     recovery.Cause,
		}))
	}
	return nil
}
