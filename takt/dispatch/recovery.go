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

package dispatch

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// scopeExit is how an abandoned recovery scope goes on: the user decides, and
// each decision is one call (PR-ORQ-13, PR-HAR-22). Naming each decision
// keeps the refusal actionable, so the orchestrator never improvises a way
// out.
func scopeExit(objective, bound string) string {
	return prompts.Default().MustRender(refusalRecoveryScopeExit, map[string]string{
		prompts.VarObjective: strconv.Quote(objective),
		prompts.VarBound:     bound,
	})
}

// RecoveryDeclaration is what PR-ORQ-13 requires recorded before uncertain work
// begins: the binary expected result, both budgets, the objective identity and
// the explicit scope. The prior recoverable point is the harness's own: the
// journal position the declaration is recorded at.
type RecoveryDeclaration struct {
	Objective string `json:"objective"`
	Result    string `json:"result"`

	Scope    []string `json:"scope"`
	Actions  int      `json:"actions"`
	Attempts int      `json:"attempts"`
}

// causeIncomplete records a recovery declaration that did not declare
// everything PR-ORQ-13 requires; recording it as missing keeps an incomplete
// declaration visible and never lets it pass as bounded recovery.
const causeIncomplete = "declaration/recovery-incomplete"

// causeRecoveryOverlap records a recovery declaration whose scope already
// belongs to an unresolved recovery; no budget is involved.
const causeRecoveryOverlap = "declaration/recovery-overlap"

// DeclareRecovery admits bounded recovery of an objective. Consecutive failed
// recoveries close autonomous recovery for it until an enabling user decision
// is recorded; the objective identity carries that history (PR-HAR-21,
// PR-HAR-22). bus is the control-bus position the declaration is recorded at:
// only the tool executions after it consume the recovery's actions.
func DeclareRecovery(h *history.History, p catalog.AdmissionPolicy, journalRef string, bus int64, event, session string, d RecoveryDeclaration) error {
	budgets := h.Project().Budgets(session)
	if budgets.Recoveries[d.Objective].Open {
		return nil
	}
	entry := history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindRecoveryDeclared, SessionID: session,
		WorkUnitID: event, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, BusPosition: bus, PolicyRef: catalog.AdmissionPolicyRef, Objective: d.Objective,
		Result: d.Result, Scope: d.Scope, Actions: d.Actions, Attempts: d.Attempts,
	}
	var e error
	deny := func(cause string, reason error) {
		entry.Author, entry.Kind, entry.Cause = history.AuthorHarness, history.KindDenied, cause
		e = reason
	}
	allowed := p.Budgets.RecoveryFailures + budgets.Allowance[history.AllowanceKey(history.BoundRecovery, d.Objective)]
	owner, owned := scopeOwner(budgets, d.Scope)
	switch {
	case d.Objective == model.Empty || d.Result == model.Empty || len(d.Scope) == 0 || d.Actions <= 0 || d.Attempts <= 0:
		deny(causeIncomplete, errors.New(prompts.Default().MustRender(refusalRecoveryIncomplete, nil)))
	case d.Actions > p.Recovery.MaxActions:
		deny(history.BoundRecoveryActions, ceilingError(p))
	case d.Attempts > p.Recovery.MaxAttempts:
		deny(history.BoundRecoveryAttempts, ceilingError(p))
	case owner != model.Empty:
		deny(causeRecoveryOverlap, overlapError(owner, owned))
	case budgets.Recoveries[d.Objective].Failures >= allowed:
		deny(history.BoundRecovery, errors.New(prompts.Default().MustRender(refusalRecoveryEscalationRequired, map[string]string{
			prompts.VarAllowed:   strconv.Itoa(allowed),
			prompts.VarBound:     history.BoundRecovery,
			prompts.VarObjective: strconv.Quote(d.Objective),
		})))
	}
	return errors.Join(h.Append(entry), e)
}

// ceilingError refuses declared budgets above the admissible ceiling.
func ceilingError(p catalog.AdmissionPolicy) error {
	return errors.New(prompts.Default().MustRender(refusalRecoveryBudgetCeiling, map[string]string{
		prompts.VarMaxActions:  strconv.Itoa(p.Recovery.MaxActions),
		prompts.VarMaxAttempts: strconv.Itoa(p.Recovery.MaxAttempts),
	}))
}

// scopeOwner names the unresolved recovery a declared scope's work already
// belongs to, which would make scope membership ambiguous; empty when none.
func scopeOwner(budgets history.Budgets, scope []string) (string, history.Recovery) {
	for _, unit := range scope {
		if objective, recovery := budgets.Scope(unit); objective != model.Empty {
			return objective, recovery
		}
	}
	return model.Empty, history.Recovery{}
}

// overlapError says what resolves the recovery a declared scope collides
// with, so a refused declaration always names the exit instead of leaving
// scope membership ambiguous.
func overlapError(objective string, recovery history.Recovery) error {
	if recovery.Open {
		return errors.New(prompts.Default().MustRender(refusalRecoveryOverlapOpen, map[string]string{
			prompts.VarObjective: strconv.Quote(objective),
		}))
	}
	return errors.New(prompts.Default().MustRender(refusalRecoveryOverlapAbandoned, map[string]string{
		prompts.VarObjective: strconv.Quote(objective),
		prompts.VarCause:     recovery.Cause,
		prompts.VarExit:      scopeExit(objective, recovery.Cause),
	}))
}

// CloseRecovery closes a declared recovery, recording whether its result was
// demonstrated and linking the evidence. Only a demonstrated recovery breaks the
// objective's streak, and a claimed result without evidence is not one.
func CloseRecovery(h *history.History, journalRef, event, session, objective, evidence string, demonstrated bool) error {
	if recovery := h.Project().Budgets(session).Recoveries[objective]; !recovery.Open {
		if recovery.Backtracked && !recovery.Restored {
			return errors.New(prompts.Default().MustRender(refusalRecoveryCloseAbandoned, map[string]string{
				prompts.VarObjective: strconv.Quote(objective),
				prompts.VarExit:      scopeExit(objective, recovery.Cause),
			}))
		}
		return errors.New(prompts.Default().MustRender(refusalRecoveryNotOpen, map[string]string{
			prompts.VarObjective: strconv.Quote(objective),
		}))
	}
	if demonstrated && evidence == model.Empty {
		return errors.New(prompts.Default().MustRender(refusalRecoveryMissingEvidence, nil))
	}
	budgets := h.Project().Budgets(session)
	recovery := budgets.Recoveries[objective]
	entry := history.Entry{
		Author: history.AuthorHarness, Kind: history.KindRecoveryClosed, SessionID: session,
		WorkUnitID: event, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: catalog.AdmissionPolicyRef, Objective: objective,
		Outcome: history.OutcomeFailed, Evidence: evidence,
	}
	switch {
	case demonstrated:
		entry.Outcome = history.OutcomeCompleted
	case len(recovery.Attempted) >= recovery.Attempts+budgets.Allowance[history.AllowanceKey(history.BoundRecoveryAttempts, objective)]:
		// The attempt allowance is spent without the demonstrated result: the scope is abandoned (PR-HAR-6).
		entry.WorkUnitID, entry.Bound, entry.Outcome, entry.Scope = recovery.Unit, history.BoundRecoveryAttempts, history.OutcomeBacktracked, recovery.Scope
	}
	return h.Append(causedByDeclaration(h, entry))
}

// Account attributes the tool executions the control bus recorded to the
// recovery scope that declared them and forces backtracking at exhaustion of
// either budget (PR-OBS-PRG-2, PR-HAR-6). Consumption that the bus cannot
// establish is recorded as uncertain and reconciled by the harness itself,
// never by a user decision. openBus opens the bus only when a recovery is open.
func Account(h *history.History, journalRef string, openBus func() (*obs.Store, error)) (err error) {
	bus := &lazyBus{open: openBus}
	defer func() { err = errors.Join(err, bus.close()) }()
	projection := h.Project()
	for _, session := range slices.Sorted(maps.Keys(projection.Sessions)) {
		budgets := projection.Budgets(session)
		for _, objective := range slices.Sorted(maps.Keys(budgets.Recoveries)) {
			recovery := budgets.Recoveries[objective]
			if !recovery.Open {
				continue
			}
			scope := recoveryScope{Session: session, Objective: objective, Recovery: recovery, Budgets: budgets}
			if e := accountRecovery(h, journalRef, bus, scope); e != nil {
				return e
			}
		}
	}
	return nil
}

// lazyBus opens the control bus on the first recovery that needs reading it,
// so a workspace with no open recovery never touches the event store.
type lazyBus struct {
	open   func() (*obs.Store, error)
	store  *obs.Store
	err    error
	opened bool
}

func (b *lazyBus) get() (*obs.Store, error) {
	if !b.opened {
		b.opened = true
		b.store, b.err = b.open()
	}
	return b.store, b.err
}

func (b *lazyBus) close() error {
	if b.store == nil {
		return nil
	}
	return b.store.Close()
}

// recoveryScope is one open recovery scope being accounted: the session and
// objective it belongs to and its current recovery and budget state.
type recoveryScope struct {
	Session   string
	Objective string
	Recovery  history.Recovery
	Budgets   history.Budgets
}

// accountRecovery records the consumption of one open recovery scope observed
// on the bus, then forces backtracking if that exhausts its budget. A bus that
// cannot be read, or that stands before the established position, leaves the
// consumption unestablished: the harness records the uncertainty, and once the
// bus reads again it counts what the bus recorded since the established
// position and resumes from where the bus stands.
func accountRecovery(h *history.History, journalRef string, bus *lazyBus, scope recoveryScope) error {
	recovery := scope.Recovery
	head, used, err := readConsumption(bus, scope.Session, recovery)
	switch {
	case err != nil:
		if recovery.Unreconciled {
			return nil
		}
		return h.Append(actionsEntry(scope, journalRef, history.KindActionsUncertain, 0, 0))
	case recovery.Unreconciled || head < recovery.Cursor:
		batch := []history.Entry{actionsEntry(scope, journalRef, history.KindActionsReconciled, 0, head)}
		if used > 0 {
			scope.Recovery.Used += used
			batch = slices.Insert(batch, 0, actionsEntry(scope, journalRef, history.KindActions, used, head))
		}
		if !recovery.Unreconciled {
			batch = slices.Insert(batch, 0, actionsEntry(scope, journalRef, history.KindActionsUncertain, 0, 0))
		}
		if e := h.AppendBatch(batch); e != nil {
			return e
		}
	case used > 0:
		scope.Recovery.Used += used
		if e := h.Append(actionsEntry(scope, journalRef, history.KindActions, used, head)); e != nil {
			return e
		}
	}
	return forceBacktrackIfExhausted(h, journalRef, scope)
}

// readConsumption reads where the control bus stands and how many distinct
// tool executions of the recovery's scope it recorded after the recovery's
// position; a bus that stands before that position reports none.
func readConsumption(bus *lazyBus, session string, recovery history.Recovery) (head int64, used int, err error) {
	store, err := bus.get()
	if err != nil {
		return 0, 0, err
	}
	if head, err = store.Head(); err != nil || head < recovery.Cursor {
		return head, 0, err
	}
	events, err := store.Events(session, obs.EventToolActivity, recovery.Cursor, head, 0)
	return head, scopeActions(events, recovery), err
}

// recoveryMetaTools are Code Mode and delegation-protocol wrappers whose
// inner calls emit their own tool_activity events or carry no workspace work.
var recoveryMetaTools = map[string]bool{
	"execute":        true,
	"search":         true,
	"skill":          true,
	"deliver_result": true,
}

// scopeActions counts the tool executions of the events whose work unit the
// recovery scope declares, whichever attempt performed them; a call ID counts
// once, so a repeated event never consumes budget twice.
func scopeActions(events []obs.StoredEvent, recovery history.Recovery) int {
	calls := map[string]bool{}
	for _, event := range events {
		if tool, _ := event.Envelope.Attributes[obs.AttrTool].(string); recoveryMetaTools[tool] {
			continue
		}
		call, _ := event.Envelope.Attributes[obs.AttrCallID].(string)
		if call != model.Empty && slices.Contains(recovery.Scope, event.Envelope.Correlations.WorkUnitID) {
			calls[call] = true
		}
	}
	return len(calls)
}

// forceBacktrackIfExhausted abandons the recovery scope when the action budget is
// spent; it needs no renewed orchestrator approval (PR-DAG-TMP-5). A spent
// attempt allowance stops further admissions and leaves the close to the
// orchestrator, which states whether the result was demonstrated (PR-HAR-6).
func forceBacktrackIfExhausted(h *history.History, journalRef string, scope recoveryScope) error {
	recovery := scope.Recovery
	if recovery.Used < recovery.Actions+scope.Budgets.Allowance[history.AllowanceKey(history.BoundRecoveryActions, scope.Objective)] {
		return nil
	}
	// At exhaustion missing evidence is not success: the scope is abandoned with
	// its result undemonstrated, and no evidence is linked.
	return h.Append(causedByDeclaration(h, history.Entry{
		Author: history.AuthorHarness, Kind: history.KindRecoveryClosed, SessionID: scope.Session,
		WorkUnitID: recovery.Unit, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: catalog.AdmissionPolicyRef, Objective: scope.Objective,
		Outcome: history.OutcomeBacktracked, Bound: history.BoundRecoveryActions, Scope: recovery.Scope,
	}))
}

// actionsEntry is one action-accounting observation. Its BusPosition is the bus
// position through which consumption is established, so replay reads these
// records and never the bus's current state.
func actionsEntry(scope recoveryScope, journalRef string, kind history.Kind, actions int, bus int64) history.Entry {
	return history.Entry{
		Author: history.AuthorHarness, Kind: kind, SessionID: scope.Session,
		WorkUnitID: scope.Recovery.Unit, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, BusPosition: bus, PolicyRef: catalog.AdmissionPolicyRef,
		Objective: scope.Objective, Actions: actions,
	}
}

// restoreCallBytes is the entropy of a rollback's call identity: every attempt
// gets a fresh one, so a rollback that failed after consuming its call can be
// repeated.
const restoreCallBytes = 8

// restoreCall names one rollback of a recovery's staged work; the random
// suffix gives each attempt a fresh identity, so a rollback that failed after
// consuming its call can be retried.
func restoreCall(objective string) string {
	random := make([]byte, restoreCallBytes)
	_, _ = rand.Read(random)
	return restoreCallPrefix + objective + model.Slash + hex.EncodeToString(random)
}

// Restore confirms restoration of an abandoned recovery scope's virtual state:
// it releases every author claim, rolling back staged work, and records the
// restoration only once all operations succeed, leaving unrelated progress
// untouched (PR-VFS-STG-6, PR-HAR-18). A failed rollback leaves the scope
// unresolved and a repeat call retries what remains.
func Restore(h *history.History, fs *vfs.FS, journalRef, session, objective string) error {
	projection := h.Project()
	recovery := projection.Budgets(session).Recoveries[objective]
	switch {
	case recovery.Open:
		return errors.New(prompts.Default().MustRender(refusalRestoreStillOpen, map[string]string{
			prompts.VarObjective: strconv.Quote(objective),
		}))
	case recovery.Restored:
		return errors.New(prompts.Default().MustRender(refusalRestoreAlreadyRestored, map[string]string{
			prompts.VarObjective: strconv.Quote(objective),
		}))
	case !recovery.Backtracked:
		return errors.New(prompts.Default().MustRender(refusalRestoreNotAbandoned, map[string]string{
			prompts.VarObjective: strconv.Quote(objective),
		}))
	case slices.ContainsFunc(recovery.Scope, func(unit string) bool {
		u, _ := projection.Unit(session, unit)
		return u.State == history.StateInFlight
	}):
		return errors.New(prompts.Default().MustRender(refusalRestoreInFlight, map[string]string{
			prompts.VarObjective: strconv.Quote(objective),
			prompts.VarScope:     strings.Join(recovery.Scope, model.ListSeparator),
			prompts.VarInFlight:  strings.Join(inFlightDispatches(projection, session, recovery.Scope), model.ListSeparator),
		}))
	}
	var restored []string
	for _, claim := range fs.OwnershipClaims(session) {
		if claim.AuthorKey != model.Empty || claim.RootSessionID != session || !slices.Contains(recovery.Scope, claim.WorkUnitID) {
			continue
		}
		if claim.Staged {
			call := restoreCall(objective)
			// An unconfirmed rollback leaves the failure visible and the scope
			// unresolved; abandonment never claims restoration.
			result, e := fs.Apply(vfs.Operation{
				Key: claim.Key, CallID: call, Action: vfs.OpRollback, ExpectedRevision: fs.InspectDelta(claim.Key).Revision,
			})
			if e != nil {
				return wrappedRefusal{
					msg: prompts.Default().MustRender(refusalRestoreRollbackFailed, map[string]string{
						prompts.VarKey:       string(claim.Key),
						prompts.VarObjective: strconv.Quote(objective),
						prompts.VarError:     e.Error(),
					}),
					err: e,
				}
			}
			restored = append(restored, fmt.Sprintf(restoredRevisionFmt, claim.Key, result.Revision))
		}
		if e := fs.RevokeOwnership(claim.Key); e != nil {
			return wrappedRefusal{
				msg: prompts.Default().MustRender(refusalRestoreReleaseFailed, map[string]string{
					prompts.VarKey:       string(claim.Key),
					prompts.VarObjective: strconv.Quote(objective),
					prompts.VarError:     e.Error(),
				}),
				err: e,
			}
		}
	}
	return h.Append(causedByDeclaration(h, history.Entry{
		Author: history.AuthorHarness, Kind: history.KindRestored, SessionID: session,
		WorkUnitID: recovery.Unit, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: catalog.AdmissionPolicyRef, Objective: objective,
		Scope:    recovery.Scope,
		Evidence: restoredEvidencePrefix + strings.Join(restored, restoredEvidenceSeparator),
	}))
}

// causedByDeclaration records the objective's latest declaration as the cause
// of a closure or restoration of its recovery; entry is returned unchanged when
// none is recorded.
func causedByDeclaration(h *history.History, entry history.Entry) history.Entry {
	declared, found := lastEntry(h.Entries(), history.KindRecoveryDeclared, func(e history.Entry) bool {
		return e.SessionID == entry.SessionID && e.Objective == entry.Objective
	})
	if !found {
		return entry
	}
	return causedBy(entry, declared)
}

// inFlightDispatches names the dispatch of each unit still in flight, so a
// refused restoration can point at the exact delegations that must return
// first.
func inFlightDispatches(projection history.Projection, session string, units []string) []string {
	var dispatches []string
	for _, unit := range units {
		if u, _ := projection.Unit(session, unit); u.State == history.StateInFlight {
			dispatches = append(dispatches, unit+model.Space+u.Dispatch)
		}
	}
	return dispatches
}
