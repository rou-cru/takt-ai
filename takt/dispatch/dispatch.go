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
	"errors"
	"slices"
	"strconv"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

type wrappedRefusal struct {
	msg string
	err error
}

func (e wrappedRefusal) Error() string { return e.msg }
func (e wrappedRefusal) Unwrap() error { return e.err }

// causedBy records the earlier entry at seq as the cause of entry (PR-DAG-REP-3).
func causedBy(entry history.Entry, seq int) history.Entry {
	entry.Cause, entry.CauseRef = history.CauseReferenced, &seq
	return entry
}

// lastEntry finds the latest recorded entry of kind that match accepts; the
// position of an entry is its Seq.
func lastEntry(entries []history.Entry, kind history.Kind, match func(history.Entry) bool) (int, bool) {
	for i, e := range slices.Backward(entries) {
		if e.Kind == kind && match(e) {
			return i, true
		}
	}
	return 0, false
}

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
	if u, _ := p.Unit(session, event); u.AttemptID != model.Empty {
		return u.AttemptID
	}
	return history.FirstAttempt
}

// AdmissionRequest identifies the unit an admission decision is made for: the
// work unit and session identities, the agent it would delegate to, and the
// dispatch identity to record against it. Accompany, when set, returns the
// entries written in the same batch as the admission, given its attempt.
type AdmissionRequest struct {
	Event    string
	Session  string
	Agent    string
	Dispatch string
	// Rationale is the orchestrator's short reason for the dispatch, recorded
	// on an admission and never on a denial (PR-DAG-MUT-5).
	Rationale string
	Accompany func(attempt string) []history.Entry
}

// Admit is called before the host task tool. It reserves one concurrency slot
// indivisibly against the projection (PR-HAR-16); a refusal is recorded and
// stays visible.
func Admit(h *history.History, p catalog.AdmissionPolicy, journalRef string, req AdmissionRequest) error {
	if req.Event == model.Empty || req.Session == model.Empty {
		return errors.New(texts.DispatchIdentityRequired)
	}
	entry, e := decide(h.Project(), p, req)
	entry.JournalRef = journalRef
	batch := []history.Entry{entry}
	if e == nil && req.Accompany != nil {
		batch = append(batch, req.Accompany(entry.AttemptID)...)
	}
	return errors.Join(h.AppendBatch(batch), e)
}

// decide is the admission decision over one projection: the entry to record
// and, for a denial, why. The first refusal in order wins: the unit's own
// standing, then the QA round bound, then the recovery scope bounds.
func decide(projection history.Projection, p catalog.AdmissionPolicy, req AdmissionRequest) (history.Entry, error) {
	entry := history.Entry{
		Author: history.AuthorHarness, Kind: history.KindAdmitted, SessionID: req.Session,
		WorkUnitID: req.Event, AttemptID: projection.NextAttempt(req.Session, req.Event), Dispatch: req.Dispatch, Agent: req.Agent,
		Cause: history.CauseUncaptured, PolicyRef: catalog.AdmissionPolicyRef,
	}
	budgets := projection.Budgets(req.Session)
	// Scope membership is declared, so an admission inside a recovery scope is an
	// attempt of that recovery and records which one it belongs to.
	objective, recovery := budgets.Scope(req.Event)
	entry.Objective = objective
	cause, err := unitRefusal(projection, budgets, p, req)
	if err == nil {
		cause, err = qaRefusal(budgets, p, req.Event)
	}
	if err == nil {
		cause, err = recoveryRefusal(budgets, p, objective, recovery)
	}
	if err != nil {
		entry.Kind, entry.Cause = history.KindDenied, cause
	} else {
		entry.Rationale = req.Rationale
	}
	return entry, err
}

// refusal renders a named refusal template as the error of a denial.
func refusal(key string, vars map[string]string) error {
	return errors.New(prompts.Default().MustRender(key, vars))
}

// unitRefusal denies a unit by its own standing: a name outside the unit-name
// contract, no free specialist slot, a unit already in flight or withdrawn, or
// new work over the unplanned bound. Only a unit never seen before is new work:
// a planned unit is covered by its commitment, and a settled one is retried
// under its own identity, so neither adds to the uncovered count (PR-HAR-19,
// PR-DAG-MUT-10).
func unitRefusal(projection history.Projection, budgets history.Budgets, p catalog.AdmissionPolicy, req AdmissionRequest) (string, error) {
	unit, known := projection.Unit(req.Session, req.Event)
	if !known {
		if err := history.ValidateUnitName(req.Event); err != nil {
			return CauseUnitName, err
		}
	}
	ceiling := p.Concurrency.Specialists + budgets.Allowance[history.BoundConcurrency]
	switch {
	case projection.InFlight() >= ceiling:
		return history.BoundConcurrency, refusal(refusalConcurrencyCeiling, map[string]string{
			prompts.VarCeiling: strconv.Itoa(ceiling),
			prompts.VarBound:   history.BoundConcurrency,
		})
	case known && unit.State == history.StateInFlight:
		return CauseRepetition, refusal(refusalUnitInFlight, map[string]string{
			prompts.VarUnit:     strconv.Quote(req.Event),
			prompts.VarDispatch: unit.Dispatch,
		})
	case known && unit.State == history.StateWithdrawn:
		return CauseWithdrawn, refusal(refusalUnitWithdrawn, map[string]string{
			prompts.VarUnit: strconv.Quote(req.Event),
		})
	case !known && budgets.Unplanned >= p.Budgets.UnplannedUnits+budgets.Allowance[history.BoundUnplanned]:
		return history.BoundUnplanned, refusal(refusalUnplannedBound, map[string]string{
			prompts.VarLimit: strconv.Itoa(p.Budgets.UnplannedUnits),
			prompts.VarBound: history.BoundUnplanned,
		})
	}
	return model.Empty, nil
}

// qaRefusal denies the first member of a QA round once the rounds already
// started for its objective reach the ceiling.
func qaRefusal(budgets history.Budgets, p catalog.AdmissionPolicy, event string) (string, error) {
	version, round := budgets.QARoundFor(event)
	ceiling := p.Budgets.QARounds + budgets.Allowance[history.AllowanceKey(history.BoundQARounds, round.Objective)]
	if version == model.Empty || round.Started || budgets.StrengtheningUsed(round.Objective) < ceiling {
		return model.Empty, nil
	}
	return history.BoundQARounds, refusal(refusalQaRoundsExhausted, map[string]string{
		prompts.VarLimit:     strconv.Itoa(ceiling),
		prompts.VarObjective: strconv.Quote(round.Objective),
		prompts.VarBound:     history.BoundQARounds,
	})
}

// recoveryRefusal denies an admission inside a recovery scope that was
// abandoned, is unreconciled, or has spent its attempts or actions. Outside any
// scope there is nothing to refuse.
func recoveryRefusal(budgets history.Budgets, p catalog.AdmissionPolicy, objective string, recovery history.Recovery) (string, error) {
	if objective == model.Empty {
		return model.Empty, nil
	}
	quoted := strconv.Quote(objective)
	attempts := recovery.Attempts + budgets.Allowance[history.AllowanceKey(history.BoundRecoveryAttempts, objective)]
	actions := recovery.Actions + budgets.Allowance[history.AllowanceKey(history.BoundRecoveryActions, objective)]
	switch {
	case !recovery.Open:
		return history.BoundRecoveryAttempts, refusal(refusalRecoveryAbandoned, map[string]string{
			prompts.VarObjective: quoted,
			prompts.VarCause:     recovery.Cause,
			prompts.VarExit:      scopeExit(objective, recovery.Cause),
		})
	case recovery.Unreconciled:
		return history.BoundRecoveryActions, refusal(refusalRecoveryUnreconciled, map[string]string{
			prompts.VarObjective: quoted,
		})
	case len(recovery.Attempted) >= attempts:
		return history.BoundRecoveryAttempts, refusal(refusalRecoveryAttemptsExhausted, map[string]string{
			prompts.VarAttempts:  strconv.Itoa(attempts),
			prompts.VarBound:     history.BoundRecoveryAttempts,
			prompts.VarObjective: quoted,
		})
	case recovery.Used >= actions:
		return history.BoundRecoveryActions, refusal(refusalRecoveryActionsExhausted, map[string]string{
			prompts.VarActions:   strconv.Itoa(actions),
			prompts.VarBound:     history.BoundRecoveryActions,
			prompts.VarObjective: quoted,
		})
	}
	return model.Empty, nil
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
	attempt := CurrentAttempt(projection, session, event)
	terminated := history.Entry{
		Author: history.AuthorHarness, Kind: history.KindTerminated, SessionID: session,
		WorkUnitID: event, AttemptID: attempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, Outcome: outcome, Objective: objective,
	}
	if unit.CancelRequested {
		cancel, found := lastEntry(h.Entries(), history.KindCancelRequested, func(e history.Entry) bool {
			return e.SessionID == session && e.WorkUnitID == event && e.AttemptID == attempt
		})
		if found {
			terminated = causedBy(terminated, cancel)
		}
	}
	if outcome != history.OutcomeCompleted || unit.Assurance != nil {
		return h.Append(terminated)
	}
	unverified := terminated
	unverified.Kind, unverified.Author, unverified.Outcome, unverified.Objective = history.KindResult, history.AuthorHarness, model.Empty, model.Empty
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
		return errors.New(texts.DispatchLaunchNotInFlight)
	case u.Launched:
		return nil
	case UncertainFlight(u.Flight):
		return errors.New(prompts.Default().MustRender(refusalUncertainLaunch, nil))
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
		return errors.New(texts.DispatchNothingUncertain)
	}
	if running {
		return Record(h, journalRef, event, session, history.KindLaunched)
	}
	return terminate(h, journalRef, event, session, true)
}

// Except records a scoped user exception before it enables further work: the
// bound, the scope and a finite allowance, since consumption already recorded
// stands (PR-HAR-22). An exception that could enable nothing is refused with
// the one that would. It belongs to the session, never to a work unit.
func Except(h *history.History, journalRef, session, bound, objective string, allowance int) error {
	if e := ValidateExcept(h, session, bound, objective); e != nil {
		return e
	}
	return h.Append(history.Entry{
		Author: history.AuthorHarness, Kind: history.KindException, SessionID: session,
		Cause: history.CauseUncaptured, JournalRef: journalRef, PolicyRef: catalog.AdmissionPolicyRef,
		Bound: bound, Objective: objective, Allowance: allowance, Authority: history.AuthorityUser,
	})
}

// ValidateExcept runs, read-only, the checks Except runs before it records, so
// the user is asked only about an exception that will be recorded (PR-HAR-23).
func ValidateExcept(h *history.History, session, bound, objective string) error {
	return checkException(h.Project().Budgets(session), bound, objective)
}

// checkException refuses an exception that would be recorded and read by
// nothing: a recovery bound without its objective, or the wrong recovery bound
// for the one that abandoned a scope.
func checkException(budgets history.Budgets, bound, objective string) error {
	switch bound {
	case history.BoundRecovery, history.BoundRecoveryActions, history.BoundRecoveryAttempts, history.BoundQARounds:
		if objective == model.Empty {
			return errors.New(prompts.Default().MustRender(refusalExceptionMissingObjective, map[string]string{
				prompts.VarBound: bound,
			}))
		}
	}
	recovery := budgets.Recoveries[objective]
	spentLimit := bound == history.BoundRecoveryActions || bound == history.BoundRecoveryAttempts
	if spentLimit && recovery.Backtracked && !recovery.Restored && bound != recovery.Cause {
		return errors.New(prompts.Default().MustRender(refusalExceptionWrongBound, map[string]string{
			prompts.VarObjective: strconv.Quote(objective),
			prompts.VarCause:     recovery.Cause,
		}))
	}
	return nil
}
