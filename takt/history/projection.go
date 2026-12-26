// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package history

import (
	"fmt"
	"slices"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// State is the temporal state of PR-DAG-TMP-1. Every work unit holds exactly one.
type State string

// States are the closed set of temporal states; every work unit holds exactly
// one, so lifecycle queries read one value (PR-DAG-TMP-1).
const (
	// StatePlanned is declared work that has not been admitted.
	StatePlanned State = "planned"
	// StateInFlight is admitted work that has not effectively terminated.
	StateInFlight State = "in flight"
	// StateSettled is work whose effective termination is recorded.
	StateSettled State = "settled"
	// StateWithdrawn is work revoked while planned, never admitted.
	StateWithdrawn State = "withdrawn"
)

// Flight distinguishes the in-flight conditions PR-DAG-TMP-1 keeps visible.
// Reservation is not proof of execution.
type Flight string

// Flights are the closed set of in-flight conditions, keeping a reservation
// distinct from observed execution (PR-DAG-TMP-1).
const (
	// FlightPendingLaunch holds a reserved slot without observed execution.
	FlightPendingLaunch Flight = "admitted pending launch"
	// FlightRunning is execution observed running.
	FlightRunning Flight = "observed running"
	// FlightSuspended is execution held while it retains the ability to act.
	FlightSuspended Flight = "suspended"
	// FlightCancelling is cancellation requested but not yet effective.
	FlightCancelling Flight = "cancellation pending"
	// FlightUncertain is launch or liveness that could not be established.
	FlightUncertain Flight = "launch uncertain"
	// FlightUnmonitored is execution whose capture was lost. It stays in flight
	// and holds its reservation; it is neither hung nor failed (PR-OBS-BUS-7).
	FlightUnmonitored Flight = "capture unmonitored"
)

// flightOf maps each in-flight kind to its condition, so the transition
// resolves through one table instead of repeating the mapping.
var flightOf = map[Kind]Flight{
	KindAdmitted:        FlightPendingLaunch,
	KindLaunched:        FlightRunning,
	KindSuspended:       FlightSuspended,
	KindCancelRequested: FlightCancelling,
	KindUncertain:       FlightUncertain,
	KindUnmonitored:     FlightUnmonitored,
}

// Outcome is the prevailing outcome of settled work; it is set only once a
// unit settles, so in-flight work never carries one.
type Outcome string

// Outcomes are the closed set of settled results, so a terminal entry states
// one known result.
const (
	// OutcomeCompleted is work that ended with a result.
	OutcomeCompleted Outcome = "completed"
	// OutcomeFailed is work whose terminal failure is established.
	OutcomeFailed Outcome = "failed"
	// OutcomeBacktracked is work whose line was abandoned.
	OutcomeBacktracked Outcome = "backtracked"
	// OutcomeInterrupted is work cancelled or closed without a result.
	OutcomeInterrupted Outcome = "interrupted"
)

// ResultStatus is the typed status of a recorded result (PR-OBS-RES-1). A
// missing result never implies success: the absence of one is not a status.
type ResultStatus string

// ResultStatuses are the closed set of result statuses; the absence of a
// result is not a status, so missing assurance never reads as success
// (PR-OBS-RES-1).
const (
	ResultVerified   ResultStatus = "verified"
	ResultFailed     ResultStatus = "failed"
	ResultBlocked    ResultStatus = "blocked"
	ResultImpossible ResultStatus = "impossible"
	// ResultUnverified is delivery with no evaluated evidence (PR-DAG-TMP-9).
	ResultUnverified ResultStatus = "unverified"
)

// resultStatuses enumerates the statuses a result may carry, so a result
// naming an unknown status is refused at append.
var resultStatuses = map[ResultStatus]bool{
	ResultVerified: true, ResultFailed: true, ResultBlocked: true, ResultImpossible: true, ResultUnverified: true,
}

// Assurance is the prevailing result of a unit's current attempt, recorded
// apart from its delivery outcome so evidence can land after settlement
// without rewriting it (PR-DAG-TMP-9); Revision is nil when no revision was
// evaluated.
type Assurance struct {
	Status   ResultStatus `json:"status"`
	Revision *uint64      `json:"revision,omitempty"`
	Evidence string       `json:"evidence,omitempty"`
	Author   Author       `json:"author"`
}

// prevails says whether a result incoming replaces the current assurance:
// evidence for an earlier revision stays historical and never governs the
// current one, and later evidence for the same revision prevails.
func (a *Assurance) prevails(incoming Entry) bool {
	return a == nil || a.Revision == nil || incoming.Revision != nil && *incoming.Revision >= *a.Revision
}

// Bound names a deterministic budget, both the cause recorded on a denial and
// the limit a user exception scopes, so a refusal and its remedy name the same
// bound (PR-HAR-22).
const (
	// BoundConcurrency caps concurrently admitted specialists.
	BoundConcurrency = "ceiling/concurrent-specialists"
	// BoundUnplanned caps units admitted without plan coverage.
	BoundUnplanned = "budget/unplanned-units"
	// BoundContests caps contests of terminal failures.
	BoundContests = "budget/contests"
	// BoundRecovery caps consecutive recoveries closed without their result.
	BoundRecovery = "budget/recovery-failures"
	// BoundRecoveryActions and BoundRecoveryAttempts are the two distinct
	// budgets of one declared recovery (PR-HAR-6, PR-ORQ-13).
	BoundRecoveryActions  = "budget/recovery-actions"
	BoundRecoveryAttempts = "budget/recovery-attempts"
	// BoundQARounds caps forward strengthening per acceptance objective.
	BoundQARounds = "budget/qa-strengthening-rounds"
)

// bounds enumerates the limits a user exception may scope, so an exception
// naming an unknown bound is refused instead of granting an allowance over
// nothing.
var bounds = map[string]bool{
	BoundConcurrency: true, BoundUnplanned: true, BoundContests: true,
	BoundRecovery: true, BoundRecoveryActions: true, BoundRecoveryAttempts: true,
	BoundQARounds: true,
}

// QARound is a plan's explicit authoring membership. The plan version
// identifies the round across later replanning.
type QARound struct {
	Objective string   `json:"objective"`
	Units     []string `json:"units"`
}

// Strengthening is one declared round as replay derives it; the first
// admitted member starts it and siblings and later attempts continue it, so
// usage counts rounds rather than attempts.
type Strengthening struct {
	QARound
	Started bool `json:"started"`
}

// QARoundFor finds a unit's declared membership in this session's rounds, so
// an admission marks the round it belongs to from the declaration rather than
// from timing.
func (b Budgets) QARoundFor(unit string) (string, Strengthening) {
	for version, round := range b.QARounds {
		if slices.Contains(round.Units, unit) {
			return version, round
		}
	}
	return model.Empty, Strengthening{}
}

// StrengtheningUsed counts started rounds, because the bound limits rounds,
// so retries and plan revisions cannot spend it.
func (b Budgets) StrengtheningUsed(objective string) int {
	used := 0
	for _, round := range b.QARounds {
		if round.Objective == objective && round.Started {
			used++
		}
	}
	return used
}

// AllowanceKey names the scope an exception's allowance applies to: a bound,
// narrowed by objective where the exception is objective-scoped, so an
// exception never authorizes unrelated work (PR-HAR-22).
func AllowanceKey(bound, objective string) string {
	if objective == model.Empty {
		return bound
	}
	return bound + model.Slash + objective
}

// Unit is one work unit as replay derives it; every field comes from recorded
// entries, so the view never holds a fact the record lacks.
type Unit struct {
	SessionID string `json:"session_id"`
	// WorkUnitID is the unit's name within its root session.
	WorkUnitID string `json:"work_unit_id"`
	// AttemptID identifies the attempt; FirstAttempt for the first one.
	AttemptID string `json:"attempt_id"`
	// Dispatch is the host delegation that admitted the current attempt.
	Dispatch string `json:"dispatch,omitempty"`
	// Agent is the specialist instance admitted for the current attempt.
	Agent string `json:"agent,omitempty"`
	// State is the unit's temporal state.
	State State `json:"state"`
	// Flight is the in-flight condition while State is in flight.
	Flight Flight `json:"flight,omitempty"`
	// Outcome is the prevailing outcome once settled.
	Outcome Outcome `json:"outcome,omitempty"`
	// Assurance is the prevailing result of the current attempt; nil until one
	// is recorded, and never read as success (PR-OBS-RES-1).
	Assurance *Assurance `json:"assurance,omitempty"`
	// Launched says whether execution was ever observed, so a pending admission
	// that terminates without launch never appears executed.
	Launched bool `json:"launched"`
	// CancelRequested says a cancellation of the current attempt was requested,
	// so its termination is interrupted whatever its flight shows by then.
	CancelRequested bool `json:"-"`
	// Committed says a plan commitment declared this unit. Work admitted
	// without plan coverage is never committed.
	Committed bool `json:"committed,omitempty"`
	// Contract and Prerequisites are what a plan commitment declared for this
	// unit; both are empty for work admitted without plan coverage.
	Contract      string   `json:"contract,omitempty"`
	Prerequisites []string `json:"prerequisites,omitempty"`
}

// Activity is a non-work-unit execution record. Its ActivityID is a real
// activity identity and is never inserted into Projection.Units.
type Activity struct {
	ActivityID string  `json:"activity_id"`
	SessionID  string  `json:"session_id"`
	State      State   `json:"state"`
	Flight     Flight  `json:"flight,omitempty"`
	Outcome    Outcome `json:"outcome,omitempty"`
	// Owner is the harness instance that captures the activity.
	Owner string `json:"owner,omitempty"`
}

// Recovery is one objective's bounded-recovery accounting; both budgets are
// derived from recorded facts, so neither is reset by a runtime restart.
type Recovery struct {
	// Open marks a declared recovery that has not closed.
	Open bool `json:"open"`
	// Failures counts consecutive recoveries closed without the declared
	// result; only a demonstrated recovery clears the streak (PR-HAR-21).
	Failures int `json:"failures"`
	// Unit is the work unit the declaration was recorded against, so a forced
	// closure names it instead of inventing one.
	Unit string `json:"unit,omitempty"`
	// Result and Scope are what the declaration recorded before the uncertain
	// work began; empty means the declaration was absent. Cursor is its
	// recoverable point.
	Result string   `json:"result,omitempty"`
	Scope  []string `json:"scope,omitempty"`
	// Actions and Attempts are the declared allowances, Used and Attempted the
	// consumption derived from recorded facts alone. Neither budget is reset by
	// a runtime restart, because both are replayed rather than remembered.
	Actions   int             `json:"actions,omitempty"`
	Attempts  int             `json:"attempts,omitempty"`
	Used      int             `json:"used"`
	Attempted map[string]bool `json:"attempted,omitempty"`
	// Cursor is the control-bus position through which action consumption is
	// established; an interval with no recorded action consumes nothing.
	Cursor int64 `json:"cursor"`
	// Unreconciled marks consumption that could not be established: the
	// uncertainty stays visible and budgeted admission waits until the harness
	// reconciles it, never receiving a fresh allowance meanwhile
	// (PR-OBS-PRG-2).
	Unreconciled bool `json:"unreconciled,omitempty"`
	// Backtracked and Restored are the separate observable facts of the
	// abandonment decision and of confirmed restoration (PR-DAG-TMP-5).
	Backtracked bool `json:"backtracked,omitempty"`
	Restored    bool `json:"restored,omitempty"`
	// Cause is the bound whose exhaustion abandoned the scope, so the way
	// out of the abandonment names the allowance that lifts it.
	Cause string `json:"cause,omitempty"`
}

// Unresolved reports a recovery that still governs its declared scope: open,
// or abandoned and not yet restored. Both keep admission waiting until the
// scope is resolved.
func (r Recovery) Unresolved() bool { return r.Open || (r.Backtracked && !r.Restored) }

// Scope returns the objective of the unresolved recovery whose declared scope
// contains unit. Membership is declared, never inferred (PR-DAG-MUT-9), and an
// overlapping declaration is refused, so at most one recovery matches.
func (b Budgets) Scope(unit string) (string, Recovery) {
	for objective, r := range b.Recoveries {
		if r.Unresolved() && slices.Contains(r.Scope, unit) {
			return objective, r
		}
	}
	return model.Empty, Recovery{}
}

// Budgets is a session's derived consumption of the bounds of PR-HAR-19..21.
// Consumption only grows: a recorded exception adds allowance beside it rather
// than erasing it (PR-HAR-22).
type Budgets struct {
	QARounds map[string]Strengthening `json:"qa_rounds,omitempty"`
	// Unplanned counts distinct work units admitted without plan coverage,
	// including work never launched and work later cancelled (PR-DAG-MUT-10).
	Unplanned int `json:"unplanned"`
	// Contests is the set of contested failures, keyed by work unit and
	// attempt, so a transport duplicate collapses instead of counting again.
	Contests map[string]bool `json:"contests"`
	// Recoveries is the recovery accounting per objective identity.
	Recoveries map[string]Recovery `json:"recoveries"`
	// Allowance holds what recorded exceptions granted, by AllowanceKey.
	Allowance map[string]int `json:"allowance"`
	// Stopped and Escalated stay distinguishable from an enabling decision.
	Stopped   int `json:"stopped"`
	Escalated int `json:"escalated"`
	// PlanVersion is the session's currently committed or revised plan
	// version, so a later revision's declared base can be checked directly
	// against it without a separate plan cache (PR-DAG-MUT-6).
	PlanVersion string `json:"plan_version,omitempty"`
	// InterlocutorHolder is the session id currently holding the interface on
	// behalf of this root; empty means the base itself holds it (IR-14..17).
	InterlocutorHolder string `json:"interlocutor_holder,omitempty"`
	// InterlocutorAgent is the specialist agent id of the current holder, so a
	// caller's own agent identity can be checked against it directly.
	InterlocutorAgent string `json:"interlocutor_agent,omitempty"`
}

// Projection is the derived execution DAG state. It is never edited in place:
// it is recomputed from the record.
type Projection struct {
	Inputs map[string][]int64 `json:"inputs"`
	// Undelivered is keyed like Inputs: the declared producer units that had
	// delivered nothing.
	Undelivered map[string][]string  `json:"undelivered,omitempty"`
	Executions  map[string]Execution `json:"executions"`
	// Leases maps each harness instance to its last renewal, in Unix ms.
	Leases map[string]int64 `json:"leases"`
	// Units is keyed by UnitKey: a unit name belongs to the root session that
	// declared or admitted it, and another root may reuse it.
	Units map[string]Unit `json:"units"`
	// Activities contains direct orchestrator activity, outside
	// the work-unit map and its dispatch budgets.
	Activities map[string]Activity `json:"activities"`
	// Sessions holds each session's consumed budgets; the session-scoped bounds
	// are per session, never global.
	Sessions map[string]*Budgets `json:"sessions"`
}

// unitKeySeparator joins a session and a unit name in a UnitKey.
const unitKeySeparator = "\x00"

// UnitKey names session's work unit in Projection.Units, so two roots may
// reuse a unit name without sharing state.
func UnitKey(session, unit string) string {
	return session + unitKeySeparator + unit
}

// Unit returns session's work unit named unit and whether it is known; the
// session is part of the lookup, so a name from another root never matches.
func (p Projection) Unit(session, unit string) (Unit, bool) {
	u, known := p.Units[UnitKey(session, unit)]
	return u, known
}

// Budgets returns a session's consumption, and a session with nothing
// recorded returns the zero value, so callers never handle a missing session
// separately.
func (p Projection) Budgets(session string) Budgets {
	if b := p.Sessions[session]; b != nil {
		return *b
	}
	return Budgets{}
}

// budgets returns the session's mutable accounting, creating it with its maps
// on first sight, so folding never writes to a nil map.
func (p Projection) budgets(session string) *Budgets {
	b := p.Sessions[session]
	if b == nil {
		b = &Budgets{Contests: map[string]bool{}, Recoveries: map[string]Recovery{}, Allowance: map[string]int{}}
		p.Sessions[session] = b
	}
	return b
}

// InFlight counts the units holding a concurrency slot: admitted pending
// launch, running, suspended, cancellation-pending and uncertain alike
// (PR-HAR-16, PR-HAR-18), so the count never understates admitted work.
func (p Projection) InFlight() int {
	n := 0
	for _, u := range p.Units {
		if u.State == StateInFlight {
			n++
		}
	}
	return n
}

// Project derives the projection from a recorded prefix. It reads no external
// state and no clock, so the same prefix always yields the same projection.
func Project(entries []Entry) Projection {
	p := newProjection()
	for _, e := range entries {
		p.fold(e)
	}
	return p
}

func newProjection() Projection {
	return Projection{Inputs: map[string][]int64{}, Undelivered: map[string][]string{}, Executions: map[string]Execution{}, Leases: map[string]int64{}, Units: map[string]Unit{}, Activities: map[string]Activity{}, Sessions: map[string]*Budgets{}}
}

// fold applies one recorded entry; Project is the fold of every entry in
// order, and a caller that needs the state between entries folds them itself,
// so the prefix projection keeps one definition.
func (p *Projection) fold(e Entry) {
	if executionKind(e.Kind) {
		p.foldExecution(e)
		return
	}
	if e.Kind == KindTerminated {
		p.settleExecutions(e)
	}
	if isActivityRecord(e) {
		p.foldActivity(e)
		return
	}
	b := p.budgets(e.SessionID)
	// A commitment's own units carry the version it establishes; tracked
	// per session so a later revision's declared base can be checked
	// against it (PR-DAG-MUT-6). A valid revision advances it in turn,
	// handled alongside its session accounting in budgeted below.
	if e.Kind == KindPlanned {
		b.PlanVersion = e.PlanVersion
	}
	if budgeted(b, e) {
		return
	}
	u, known := p.Unit(e.SessionID, e.WorkUnitID)
	// Every kind of the closed set is routed (see init), so a missing rule is an unrecorded kind.
	rule, routed := unitRules[e.Kind]
	if !routed || !rule.accepts(u, known) {
		return
	}
	recordAdmissionBudgets(b, e, known)
	p.Units[UnitKey(e.SessionID, e.WorkUnitID)] = rule.apply(u, e)
}

func (p *Projection) settleExecutions(e Entry) {
	for id, d := range p.Executions {
		if d.Root == e.SessionID && d.Unit == e.WorkUnitID && d.Attempt == e.AttemptID {
			d.Settled = true
			p.Executions[id] = d
		}
	}
}

func recordAdmissionBudgets(b *Budgets, e Entry, known bool) {
	if e.Kind != KindAdmitted {
		return
	}
	// Admission with no prior planned identity is uncovered delegation; it
	// is counted once per unit and never given back (PR-HAR-19).
	if !known {
		b.Unplanned++
	}
	if version, round := b.QARoundFor(e.WorkUnitID); version != model.Empty {
		round.Started = true
		b.QARounds[version] = round
	}
	// An admission that declares its recovery scope membership consumes one
	// attempt of that recovery; a repeated request never reaches here
	// (PR-HAR-6, PR-HAR-17).
	if e.Objective != model.Empty {
		if r := b.Recoveries[e.Objective]; r.Attempted != nil {
			r.Attempted[e.WorkUnitID+model.Slash+e.AttemptID] = true
		}
	}
}

// init refuses a build in which a kind of the closed set has no fold, so adding a kind without
// deciding how it projects fails at once instead of being ignored.
func init() {
	for k := range authorOf {
		_, execution := executionFolds[k]
		_, unit := unitRules[k]
		_, budget := budgetFolds[k]
		if !execution && !unit && !budget && !isActivityStarted(k) && !isActivityFinished(k) {
			panic(fmt.Sprintf(texts.HistoryKindNoFoldFmt, k))
		}
	}
}

// unitRule is how one work-state kind folds into its unit: whether the unit's state takes the kind,
// and the unit it becomes. A later entry never rewrites an earlier one, so an act the lifecycle has
// passed is recorded without changing the projection.
type unitRule struct {
	accepts func(u Unit, known bool) bool
	apply   func(u Unit, e Entry) Unit
}

// unitRules maps each kind that changes a work unit to its rule: the one table that says which kinds
// are work-state kinds and how each folds.
var unitRules = map[Kind]unitRule{
	// A still-planned identity may be redeclared: a valid revision's changed unit reuses this same
	// shape to carry its new contract or prerequisites (PR-DAG-MUT-6). Anything past planned keeps
	// its identity frozen.
	KindPlanned: {
		accepts: func(u Unit, known bool) bool { return !known || u.State == StatePlanned },
		apply: func(u Unit, e Entry) Unit {
			u = u.at(e)
			u.State = StatePlanned
			u.Committed = true
			u.Contract, u.Prerequisites = e.Contract, e.Prerequisites
			return u
		},
	},
	KindWithdrawn: {
		accepts: func(u Unit, _ bool) bool { return u.State == StatePlanned },
		apply: func(u Unit, e Entry) Unit {
			u = u.at(e)
			u.State = StateWithdrawn
			return u
		},
	},
	// A settled unit is admitted again as its next attempt: a retry continues the same unit instead
	// of creating one (PR-DAG-MUT-8). Each attempt starts unlaunched, without an outcome or
	// assurance; the unit's contract and prerequisites carry over unchanged.
	KindAdmitted: {
		accepts: func(u Unit, known bool) bool {
			return !known || u.State == StatePlanned || u.State == StateSettled
		},
		apply: func(u Unit, e Entry) Unit {
			u = u.at(e)
			u.State, u.Flight, u.Outcome, u.Launched, u.Dispatch, u.Agent = StateInFlight, flightOf[e.Kind], model.Empty, false, e.Dispatch, e.Agent
			u.CancelRequested = false
			u.Assurance = nil
			return u
		},
	},
	KindTerminated: {
		accepts: unitInFlight,
		apply: func(u Unit, e Entry) Unit {
			u = u.at(e)
			u.State, u.Flight, u.Outcome = StateSettled, model.Empty, e.Outcome
			return u
		},
	},
	// A result changes no lifecycle fact. Assurance follows delivery: a verdict may land after the
	// unit settled, and a result for another attempt stays recorded without touching the unit.
	KindResult: {
		accepts: func(u Unit, known bool) bool {
			return known && (u.State == StateInFlight || u.State == StateSettled)
		},
		apply: func(u Unit, e Entry) Unit {
			if e.AttemptID == u.AttemptID && u.Assurance.prevails(e) {
				u.Assurance = &Assurance{Status: e.Status, Revision: e.Revision, Evidence: e.Evidence, Author: e.Author}
			}
			return u
		},
	},
	KindLaunched:        inFlightRule,
	KindSuspended:       inFlightRule,
	KindCancelRequested: inFlightRule,
	KindUncertain:       inFlightRule,
	KindUnmonitored:     inFlightRule,
}

// inFlightRule folds the kinds that keep an in-flight unit in flight under another condition.
var inFlightRule = unitRule{accepts: unitInFlight, apply: applyInFlight}

func unitInFlight(u Unit, _ bool) bool { return u.State == StateInFlight }

func applyInFlight(u Unit, e Entry) Unit {
	u = u.at(e)
	u.State, u.Flight = StateInFlight, flightOf[e.Kind]
	u.Launched = u.Launched || e.Kind == KindLaunched
	u.CancelRequested = u.CancelRequested || e.Kind == KindCancelRequested
	if u.CancelRequested && e.Kind == KindLaunched {
		u.Flight = FlightCancelling
	}
	return u
}

// at names the entry's attempt as the unit's current one.
func (u Unit) at(e Entry) Unit {
	u.SessionID, u.WorkUnitID, u.AttemptID = e.SessionID, e.WorkUnitID, e.AttemptID
	return u
}

func (p *Projection) foldActivity(e Entry) {
	a, exists := p.Activities[e.ActivityID]
	if isActivityStarted(e.Kind) {
		switch {
		case !exists:
			p.Activities[e.ActivityID] = Activity{
				ActivityID: e.ActivityID, SessionID: e.SessionID,
				State: StateInFlight, Flight: FlightRunning, Owner: e.Owner,
			}
		case a.State == StateInFlight && e.Owner != model.Empty:
			// Another instance took over the capture: it is observed again.
			a.Owner, a.Flight = e.Owner, FlightRunning
			p.Activities[e.ActivityID] = a
		}
		return
	}
	if !exists || a.SessionID != e.SessionID || a.State != StateInFlight {
		return
	}
	// Lost capture keeps the activity in flight; it is never settled or failed.
	if e.Kind == KindUnmonitored {
		a.Flight = FlightUnmonitored
	} else {
		a.State, a.Flight, a.Outcome = StateSettled, model.Empty, e.Outcome
	}
	p.Activities[e.ActivityID] = a
}

// budgetFolds maps each kind that carries session accounting rather than a work state to its fold;
// such an entry changes no unit. They stay recorded and visible; a denial in particular consumes
// nothing.
var budgetFolds = map[Kind]func(b *Budgets, e Entry){
	KindQARound: func(b *Budgets, e Entry) {
		if b.QARounds == nil {
			b.QARounds = map[string]Strengthening{}
		}
		b.QARounds[e.PlanVersion] = Strengthening{QARound: *e.QARound}
	},
	KindDenied:    func(*Budgets, Entry) {},
	KindContested: func(b *Budgets, e Entry) { b.Contests[e.WorkUnitID+model.Slash+e.AttemptID] = true },
	KindException: applyException,
	KindStopped:   func(b *Budgets, _ Entry) { b.Stopped++ },
	KindEscalated: func(b *Budgets, _ Entry) { b.Escalated++ },
	KindInterlocutorSwitched: func(b *Budgets, e Entry) {
		b.InterlocutorHolder, b.InterlocutorAgent = e.HolderSession, e.Agent
	},
	KindInterlocutorHandoff: clearInterlocutor,
	KindInterlocutorAborted: clearInterlocutor,
	// A valid revision advances the tracked plan version; the per-unit changes it produced are
	// recorded as ordinary KindPlanned/KindWithdrawn entries alongside it and fold through the
	// normal unit path.
	KindRevised: func(b *Budgets, e Entry) { b.PlanVersion = e.PlanVersion },
	// Recorded and visible, but touches no state: the last valid plan and its tracked version stay
	// untouched (PR-DAG-MUT-6).
	KindInvalidRevision: func(*Budgets, Entry) {},
	// A record for the completion report; the restored instance runs through the unit's ordinary
	// admission.
	KindSeatRestored: func(*Budgets, Entry) {},
	// A new declaration is a new budget origin, but the objective's failure streak is carried:
	// redeclaring never resets it (PR-HAR-22).
	KindRecoveryDeclared: func(b *Budgets, e Entry) {
		b.Recoveries[e.Objective] = Recovery{
			Open: true, Failures: b.Recoveries[e.Objective].Failures, Unit: e.WorkUnitID,
			Result: e.Result, Scope: e.Scope,
			Actions: e.Actions, Attempts: e.Attempts,
			Attempted: map[string]bool{}, Cursor: e.BusPosition,
		}
	},
	KindActions: onRecovery(func(r Recovery, e Entry) Recovery {
		r.Used += e.Actions
		r.Cursor = e.BusPosition
		return r
	}),
	KindActionsUncertain: onRecovery(func(r Recovery, _ Entry) Recovery {
		r.Unreconciled = true
		return r
	}),
	// What was already consumed stands; counting resumes from the position the harness
	// re-established.
	KindActionsReconciled: onRecovery(func(r Recovery, e Entry) Recovery {
		r.Unreconciled, r.Cursor = false, e.BusPosition
		return r
	}),
	KindRestored: onRecovery(func(r Recovery, _ Entry) Recovery {
		r.Restored = true
		return r
	}),
	KindRecoveryClosed: onRecovery(func(r Recovery, e Entry) Recovery {
		r.Open = false
		if e.Outcome == OutcomeBacktracked {
			r.Backtracked, r.Cause = true, e.Bound
		}
		if e.Outcome == OutcomeCompleted {
			r.Failures = 0
		} else {
			r.Failures++
		}
		return r
	}),
}

func budgeted(b *Budgets, e Entry) bool {
	fold, ok := budgetFolds[e.Kind]
	if ok {
		fold(b, e)
	}
	return ok
}

func clearInterlocutor(b *Budgets, _ Entry) {
	b.InterlocutorHolder, b.InterlocutorAgent = model.Empty, model.Empty
}

// onRecovery folds a fact into the recovery of its objective.
func onRecovery(f func(r Recovery, e Entry) Recovery) func(b *Budgets, e Entry) {
	return func(b *Budgets, e Entry) {
		b.Recoveries[e.Objective] = f(b.Recoveries[e.Objective], e)
	}
}

func applyException(b *Budgets, e Entry) {
	b.Allowance[AllowanceKey(e.Bound, e.Objective)] += e.Allowance
	if e.Bound == BoundRecoveryActions || e.Bound == BoundRecoveryAttempts {
		// The user's decision to continue lifts an abandonment: the scope
		// reopens with the allowance beside what it already consumed, and
		// its staged work was never touched.
		if r := b.Recoveries[e.Objective]; e.Objective != model.Empty && r.Backtracked && !r.Restored {
			r.Open, r.Backtracked, r.Cause = true, false, model.Empty
			// The lifted closure no longer counts as a failed recovery; the
			// reopened recovery's own closure decides the streak.
			if r.Failures > 0 {
				r.Failures--
			}
			b.Recoveries[e.Objective] = r
		}
	}
}

// HeldRoot returns the root whose interlocutor holder is session, so a caller
// can tell from a false result that the base still holds the interface itself
// (IR-14..17).
func (p Projection) HeldRoot(session string) (root string, ok bool) {
	if session == model.Empty {
		return model.Empty, false
	}
	for root, b := range p.Sessions {
		if b != nil && b.InterlocutorHolder == session {
			return root, true
		}
	}
	return model.Empty, false
}
