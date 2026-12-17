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

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// scopeExit is how an abandoned recovery scope goes on: the user decides, and
// each decision is one call (PR-ORQ-13, PR-HAR-22). Naming each decision
// keeps the refusal actionable, so the orchestrator never improvises a way
// out.
func scopeExit(objective, bound string) string {
	return prompts.Default().MustRender("refusal.dispatch.recovery_scope_exit", map[string]string{
		"objective": strconv.Quote(objective),
		"bound":     bound,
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
// PR-HAR-22).
func DeclareRecovery(h *history.History, p AdmissionPolicy, journalRef, event, session string, d RecoveryDeclaration) error {
	budgets := h.Project().Budgets(session)
	if budgets.Recoveries[d.Objective].Open {
		return nil
	}
	entry := history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindRecoveryDeclared, SessionID: session,
		WorkUnitID: event, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: AdmissionPolicyRef, Objective: d.Objective,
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
	case d.Objective == "" || d.Result == "" || len(d.Scope) == 0 || d.Actions <= 0 || d.Attempts <= 0:
		deny(causeIncomplete, errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_incomplete", nil)))
	case d.Actions > p.Recovery.MaxActions:
		deny(history.BoundRecoveryActions, ceilingError(p))
	case d.Attempts > p.Recovery.MaxAttempts:
		deny(history.BoundRecoveryAttempts, ceilingError(p))
	case owner != "":
		deny(causeRecoveryOverlap, overlapError(owner, owned))
	case budgets.Recoveries[d.Objective].Failures >= allowed:
		deny(history.BoundRecovery, errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_escalation_required", map[string]string{
			"allowed":   strconv.Itoa(allowed),
			"bound":     history.BoundRecovery,
			"objective": strconv.Quote(d.Objective),
		})))
	}
	return errors.Join(h.Append(entry), e)
}

// ceilingError refuses declared budgets above the admissible ceiling.
func ceilingError(p AdmissionPolicy) error {
	return errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_budget_ceiling", map[string]string{
		"max_actions":  strconv.Itoa(p.Recovery.MaxActions),
		"max_attempts": strconv.Itoa(p.Recovery.MaxAttempts),
	}))
}

// scopeOwner names the unresolved recovery a declared scope's work already
// belongs to, which would make scope membership ambiguous; empty when none.
func scopeOwner(budgets history.Budgets, scope []string) (string, history.Recovery) {
	for _, unit := range scope {
		if objective, recovery := budgets.Scope(unit); objective != "" {
			return objective, recovery
		}
	}
	return "", history.Recovery{}
}

// overlapError says what resolves the recovery a declared scope collides
// with, so a refused declaration always names the exit instead of leaving
// scope membership ambiguous.
func overlapError(objective string, recovery history.Recovery) error {
	if recovery.Open {
		return errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_overlap_open", map[string]string{
			"objective": strconv.Quote(objective),
		}))
	}
	return errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_overlap_abandoned", map[string]string{
		"objective": strconv.Quote(objective),
		"cause":     recovery.Cause,
		"exit":      scopeExit(objective, recovery.Cause),
	}))
}

// CloseRecovery closes a declared recovery, recording whether its result was
// demonstrated and linking the evidence. Only a demonstrated recovery breaks the
// objective's streak, and a claimed result without evidence is not one.
func CloseRecovery(h *history.History, journalRef, event, session, objective, evidence string, demonstrated bool) error {
	if recovery := h.Project().Budgets(session).Recoveries[objective]; !recovery.Open {
		if recovery.Backtracked && !recovery.Restored {
			return errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_close_abandoned", map[string]string{
				"objective": strconv.Quote(objective),
				"exit":      scopeExit(objective, recovery.Cause),
			}))
		}
		return errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_not_open", map[string]string{
			"objective": strconv.Quote(objective),
		}))
	}
	if demonstrated && evidence == "" {
		return errors.New(prompts.Default().MustRender("refusal.dispatch.recovery_missing_evidence", nil))
	}
	budgets := h.Project().Budgets(session)
	recovery := budgets.Recoveries[objective]
	entry := history.Entry{
		Author: history.AuthorHarness, Kind: history.KindRecoveryClosed, SessionID: session,
		WorkUnitID: event, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: AdmissionPolicyRef, Objective: objective,
		Outcome: history.OutcomeFailed, Evidence: evidence,
	}
	switch {
	case demonstrated:
		entry.Outcome = history.OutcomeCompleted
	case len(recovery.Attempted) >= recovery.Attempts+budgets.Allowance[history.AllowanceKey(history.BoundRecoveryAttempts, objective)]:
		// The attempt allowance is spent without the demonstrated result: the scope is abandoned (PR-HAR-6).
		entry.WorkUnitID, entry.Cause, entry.Outcome, entry.Scope = recovery.Unit, history.BoundRecoveryAttempts, history.OutcomeBacktracked, recovery.Scope
	}
	return h.Append(entry)
}

// Account attributes recorded bus actions to the recovery scope that declared
// them and forces backtracking at exhaustion of either budget (PR-OBS-PRG-2,
// PR-HAR-6).
func Account(h *history.History, entries []vfs.JournalEntry) error {
	head := -1
	if len(entries) > 0 {
		head = entries[len(entries)-1].Seq
	}
	projection := h.Project()
	for _, session := range slices.Sorted(maps.Keys(projection.Sessions)) {
		budgets := projection.Budgets(session)
		for _, objective := range slices.Sorted(maps.Keys(budgets.Recoveries)) {
			recovery := budgets.Recoveries[objective]
			if !recovery.Open || recovery.Unreconciled {
				continue
			}
			scope := recoveryScope{Session: session, Objective: objective, Recovery: recovery, Budgets: budgets, Projection: projection}
			if e := accountRecovery(h, entries, scope, head); e != nil {
				return e
			}
		}
	}
	return nil
}

// recoveryScope is one open, reconciled recovery scope being accounted: the
// session and objective it belongs to, its current recovery and budget
// state, and the session projection its exhaustion check reads.
type recoveryScope struct {
	Session    string
	Objective  string
	Recovery   history.Recovery
	Budgets    history.Budgets
	Projection history.Projection
}

// accountRecovery records the consumption of one open, reconciled recovery
// scope observed on the bus up to head, then forces backtracking if that
// exhausts its budget.
func accountRecovery(h *history.History, entries []vfs.JournalEntry, scope recoveryScope, head int) error {
	if head < scope.Recovery.Cursor {
		// The bus no longer accounts for consumption already observed.
		return recordActions(h, scope.Session, scope.Objective, scope.Recovery, history.KindActionsUncertain, 0, head)
	}
	if n := scopeActions(entries, scope.Session, scope.Recovery); n > 0 {
		scope.Recovery.Used += n
		if e := recordActions(h, scope.Session, scope.Objective, scope.Recovery, history.KindActions, n, head); e != nil {
			return e
		}
	}
	return forceBacktrackIfExhausted(h, scope.Session, scope.Objective, scope.Recovery, scope.Budgets, head)
}

// scopeActions counts the tool executions of session recorded past the
// established cursor whose work unit the recovery scope declares, whichever
// attempt performed them; a call ID counts once, so a repeated journal line
// never consumes budget twice.
func scopeActions(entries []vfs.JournalEntry, session string, recovery history.Recovery) int {
	calls := map[string]bool{}
	for _, entry := range entries {
		if entry.Seq > recovery.Cursor && entry.CallID != "" && entry.SessionID == session && slices.Contains(recovery.Scope, entry.WorkUnitID) {
			calls[entry.SessionID+"/"+entry.CallID] = true
		}
	}
	return len(calls)
}

// forceBacktrackIfExhausted abandons the recovery scope when the action budget is
// spent; it needs no renewed orchestrator approval (PR-DAG-TMP-5). A spent
// attempt allowance stops further admissions and leaves the close to the
// orchestrator, which states whether the result was demonstrated (PR-HAR-6).
func forceBacktrackIfExhausted(h *history.History, session, objective string, recovery history.Recovery, budgets history.Budgets, head int) error {
	actions := recovery.Actions + budgets.Allowance[history.AllowanceKey(history.BoundRecoveryActions, objective)]
	if recovery.Used < actions {
		return nil
	}
	cause := history.BoundRecoveryActions
	// At exhaustion missing evidence is not success: the scope is abandoned with
	// its result undemonstrated, and no evidence is linked.
	return h.Append(history.Entry{
		Author: history.AuthorHarness, Kind: history.KindRecoveryClosed, SessionID: session,
		WorkUnitID: recovery.Unit, AttemptID: history.FirstAttempt, Cause: cause,
		JournalRef: journalPosition(head), PolicyRef: AdmissionPolicyRef, Objective: objective,
		Outcome: history.OutcomeBacktracked, Scope: recovery.Scope,
	})
}

// recordActions appends one action-accounting observation. Its JournalRef is the bus
// position through which consumption is established, so replay reads these
// records and never the consumer's current state.
func recordActions(h *history.History, session, objective string, recovery history.Recovery, kind history.Kind, actions, head int) error {
	return h.Append(history.Entry{
		Author: history.AuthorHarness, Kind: kind, SessionID: session,
		WorkUnitID: recovery.Unit, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalPosition(head), PolicyRef: AdmissionPolicyRef,
		Objective: objective, Actions: actions,
	})
}

// journalPosition names a bus position the way vfs.JournalEntry.Ref does, so
// a record's reference resolves with the same parser replay uses; a negative
// position reads as before every recorded action.
func journalPosition(seq int) string {
	if seq < 0 {
		return ""
	}
	return "journal/" + strconv.Itoa(seq)
}

// restoreCallBytes is the entropy of a rollback's call identity: every attempt
// gets a fresh one, so a rollback that failed after consuming its call can be
// repeated.
const restoreCallBytes = 8

// restoreCall names one rollback of a recovery's staged work; the random
// suffix gives each attempt a fresh identity, so a rollback that failed after
// consuming its call can be retried.
func restoreCall(objective string) (string, error) {
	random := make([]byte, restoreCallBytes)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return "recovery-restore/" + objective + "/" + hex.EncodeToString(random), nil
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
		return errors.New(prompts.Default().MustRender("refusal.dispatch.restore_still_open", map[string]string{
			"objective": strconv.Quote(objective),
		}))
	case recovery.Restored:
		return errors.New(prompts.Default().MustRender("refusal.dispatch.restore_already_restored", map[string]string{
			"objective": strconv.Quote(objective),
		}))
	case !recovery.Backtracked:
		return errors.New(prompts.Default().MustRender("refusal.dispatch.restore_not_abandoned", map[string]string{
			"objective": strconv.Quote(objective),
		}))
	case slices.ContainsFunc(recovery.Scope, func(unit string) bool {
		u, _ := projection.Unit(session, unit)
		return u.State == history.StateInFlight
	}):
		return errors.New(prompts.Default().MustRender("refusal.dispatch.restore_in_flight", map[string]string{
			"objective": strconv.Quote(objective),
			"scope":     strings.Join(recovery.Scope, ", "),
			"in_flight": strings.Join(inFlightDispatches(projection, session, recovery.Scope), ", "),
		}))
	}
	var restored []string
	for _, claim := range fs.OwnershipClaims(session) {
		if claim.AuthorKey != "" || claim.RootSessionID != session || !slices.Contains(recovery.Scope, claim.WorkUnitID) {
			continue
		}
		if claim.Staged {
			call, e := restoreCall(objective)
			if e != nil {
				return e
			}
			// An unconfirmed rollback leaves the failure visible and the scope
			// unresolved; abandonment never claims restoration.
			result, e := fs.Apply(vfs.Operation{
				Key: claim.Key, CallID: call, Action: vfs.OpRollback, ExpectedRevision: fs.InspectDelta(claim.Key).Revision,
			})
			if e != nil {
				return wrappedRefusal{
					msg: prompts.Default().MustRender("refusal.dispatch.restore_rollback_failed", map[string]string{
						"key":       string(claim.Key),
						"objective": strconv.Quote(objective),
						"error":     e.Error(),
					}),
					err: e,
				}
			}
			restored = append(restored, fmt.Sprintf("%s@%d", claim.Key, result.Revision))
		}
		if e := fs.RevokeOwnership(claim.Key); e != nil {
			return wrappedRefusal{
				msg: prompts.Default().MustRender("refusal.dispatch.restore_release_failed", map[string]string{
					"key":       string(claim.Key),
					"objective": strconv.Quote(objective),
					"error":     e.Error(),
				}),
				err: e,
			}
		}
	}
	return h.Append(history.Entry{
		Author: history.AuthorHarness, Kind: history.KindRestored, SessionID: session,
		WorkUnitID: recovery.Unit, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: AdmissionPolicyRef, Objective: objective,
		Scope:    recovery.Scope,
		Evidence: "restored/" + strings.Join(restored, ","),
	})
}

// inFlightDispatches names the dispatch of each unit still in flight, so a
// refused restoration can point at the exact delegations that must return
// first.
func inFlightDispatches(projection history.Projection, session string, units []string) []string {
	var dispatches []string
	for _, unit := range units {
		if u, _ := projection.Unit(session, unit); u.State == history.StateInFlight {
			dispatches = append(dispatches, unit+" "+u.Dispatch)
		}
	}
	return dispatches
}
