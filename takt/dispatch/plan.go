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
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// PlanUnit is one unit of a plan commitment: its identity, its contract and its
// explicit prerequisite identities.
type PlanUnit struct {
	Unit          string   `json:"unit"`
	Contract      string   `json:"contract"`
	Prerequisites []string `json:"prerequisites"`
}

// Commit records a plan commitment: the units it covers become planned, so a
// later admission of one of them is covered delegation (PR-DAG-MUT-1,
// PR-HAR-19). An invalid one is rejected with its reason recorded and covers
// nothing (PR-DAG-MUT-6).
func Commit(h *history.History, journalRef, session, version string, units []PlanUnit, qaRound ...*history.QARound) error {
	if session == model.Empty || version == model.Empty || len(units) == 0 {
		return errors.New(texts.DispatchCommitIncomplete)
	}
	if e := checkUnitNames(units); e != nil {
		return invalidRevision(h, journalRef, session, model.Empty, version, e.Error())
	}
	if e := validPlan(h.Project(), session, units); e != nil {
		return invalidRevision(h, journalRef, session, model.Empty, version, e.Error())
	}
	entries, err := qaRoundEntries(h.Project(), journalRef, session, version, units, qaRound)
	if err != nil {
		return err
	}
	for _, u := range units {
		entries = append(entries, plannedEntry(journalRef, session, version, u))
	}
	return h.AppendBatch(entries)
}

// Declare is the orchestrator's one plan declaration: the first one commits
// the baseline; once a plan stands, a declaration revises it and must name
// the version it revises, so a stale or silent rewrite of the plan is refused
// instead of recorded as a fresh commitment (PR-DAG-MUT-6). A revision records
// the orchestrator's short rationale, which never changes its classification,
// and the user's authority when origin is "user" (PR-DAG-MUT-5).
func Declare(h *history.History, journalRef, session, version, baseVersion string, units []PlanUnit, withdrawals []string, rationale, origin string, qaRound ...*history.QARound) error {
	standing := h.Project().Budgets(session).PlanVersion
	if standing == model.Empty {
		if baseVersion != model.Empty || len(withdrawals) > 0 {
			return errors.New(prompts.Default().MustRender(refusalPlanNotCommitted, nil))
		}
		return Commit(h, journalRef, session, version, units, qaRound...)
	}
	if baseVersion == model.Empty {
		return errors.New(prompts.Default().MustRender(refusalPlanBaseVersionRequired, map[string]string{
			prompts.VarVersion: standing,
		}))
	}
	return Revise(h, journalRef, session, baseVersion, version, units, withdrawals, rationale, origin, qaRound...)
}

// checkUnitNames holds every newly declared unit to the name contract
// (PR-DAG-REP-8). A revision checks only its additions, so a standing plan is
// never blocked by names it already holds.
func checkUnitNames(units []PlanUnit) error {
	for _, u := range units {
		if err := history.ValidateUnitName(u.Unit); err != nil {
			return fmt.Errorf(texts.DispatchWrapFmt, err)
		}
	}
	return nil
}

// validPlan rejects the declarations PR-DAG-MUT-6 calls invalid: duplicate or
// unknown identities and cycles. An invalid commitment covers nothing.
func validPlan(p history.Projection, session string, units []PlanUnit) error {
	pending, dependents, err := planGraph(p, session, units)
	if err != nil {
		return err
	}
	if cycle := findCycle(pending, dependents); len(cycle) > 0 {
		return fmt.Errorf(texts.DispatchPrerequisiteCycleFmt, strings.Join(cycle, cycleArrow))
	}
	return nil
}

// planGraph validates unit identities and prerequisites and indexes the graph
// execution reads: how many in-plan prerequisites each unit waits on, and the
// units waiting on it; building it here means a declared plan is validated
// before any entry is persisted.
func planGraph(p history.Projection, session string, units []PlanUnit) (map[string]int, map[string][]string, error) {
	pending, err := indexPendingUnits(units)
	if err != nil {
		return nil, nil, err
	}
	dependents, err := linkPrerequisites(p, session, units, pending)
	if err != nil {
		return nil, nil, err
	}
	return pending, dependents, nil
}

// indexPendingUnits validates that every committed unit has an identity and
// a contract and appears once, seeding pending's in-plan-prerequisite count
// at zero for each.
func indexPendingUnits(units []PlanUnit) (map[string]int, error) {
	pending := make(map[string]int, len(units))
	for _, u := range units {
		if u.Unit == model.Empty || u.Contract == model.Empty {
			return nil, errors.New(texts.DispatchUnitIncomplete)
		}
		if _, dup := pending[u.Unit]; dup {
			return nil, fmt.Errorf(texts.DispatchDuplicateIdentityFmt, u.Unit)
		}
		pending[u.Unit] = 0
	}
	return pending, nil
}

// linkPrerequisites rejects a prerequisite naming neither an in-plan nor an
// already-executed unit of session, then counts it against pending and records
// the reverse edge. Executed units keep their recorded prerequisites, so a cycle
// closed through executed work is still a cycle.
func linkPrerequisites(p history.Projection, session string, units []PlanUnit, pending map[string]int) (map[string][]string, error) {
	dependents := map[string][]string{}
	for _, u := range units {
		for _, need := range u.Prerequisites {
			if _, inPlan := pending[need]; !inPlan {
				if _, executed := p.Unit(session, need); !executed {
					return nil, fmt.Errorf(texts.DispatchUnknownPrerequisiteFmt, need)
				}
				for _, reached := range planUnitsBehind(p, session, need, pending, map[string]bool{}) {
					pending[u.Unit]++
					dependents[reached] = append(dependents[reached], u.Unit)
				}
				continue
			}
			pending[u.Unit]++
			dependents[need] = append(dependents[need], u.Unit)
		}
	}
	return dependents, nil
}

// planUnitsBehind lists the plan units that executed unit's recorded
// prerequisites lead to, directly or through other executed units.
func planUnitsBehind(p history.Projection, session, executed string, inPlan map[string]int, seen map[string]bool) []string {
	if seen[executed] {
		return nil
	}
	seen[executed] = true
	var reached []string
	u, _ := p.Unit(session, executed)
	for _, need := range u.Prerequisites {
		if _, ok := inPlan[need]; ok {
			reached = append(reached, need)
			continue
		}
		reached = append(reached, planUnitsBehind(p, session, need, inPlan, seen)...)
	}
	return reached
}

// findCycle runs Kahn's algorithm on pending/dependents and returns nil when
// every unit settles. Otherwise it extracts a deterministic cycle in causal
// order (each unit is a prerequisite of the next, closing back on the first).
// It consumes pending.
func findCycle(pending map[string]int, dependents map[string][]string) []string {
	ready := make([]string, 0, len(pending))
	for unit, blocked := range pending {
		if blocked == 0 {
			ready = append(ready, unit)
		}
	}
	settled := 0
	for len(ready) > 0 {
		unit := ready[len(ready)-1]
		ready = ready[:len(ready)-1]
		settled++
		for _, next := range dependents[unit] {
			pending[next]--
			if pending[next] == 0 {
				ready = append(ready, next)
			}
		}
	}
	if settled == len(pending) {
		return nil
	}
	remaining := make([]string, 0, len(pending)-settled)
	for unit, blocked := range pending {
		if blocked > 0 {
			remaining = append(remaining, unit)
		}
	}
	slices.Sort(remaining)
	prereqsInR := make(map[string][]string, len(remaining))
	for _, need := range remaining {
		for _, next := range dependents[need] {
			if pending[next] > 0 {
				prereqsInR[next] = append(prereqsInR[next], need)
			}
		}
	}
	for unit, prereqs := range prereqsInR {
		slices.Sort(prereqs)
		prereqsInR[unit] = slices.Compact(prereqs)
	}
	pos := make(map[string]int, len(remaining))
	path := make([]string, 0, len(remaining))
	cur := remaining[0]
	for {
		if idx, seen := pos[cur]; seen {
			loop := append(slices.Clone(path[idx:]), cur)
			slices.Reverse(loop)
			return loop
		}
		pos[cur] = len(path)
		path = append(path, cur)
		cur = prereqsInR[cur][0]
	}
}

// Revise records a plan revision against its expected prior valid version
// (PR-DAG-MUT-6). A valid one is classified strategic or tactical by
// comparing the old and new plans (PR-DAG-MUT-4) and applies whole; an
// invalid one records its reason and touches no per-unit state. A revision
// the user directed (origin "user") records user authority (PR-DAG-MUT-5).
func Revise(h *history.History, journalRef, session, baseVersion, newVersion string, adds []PlanUnit, withdrawals []string, rationale, origin string, qaRound ...*history.QARound) error {
	if session == model.Empty || baseVersion == model.Empty || newVersion == model.Empty {
		return errors.New(texts.DispatchRevisionIncomplete)
	}
	projection := h.Project()
	if projection.Budgets(session).PlanVersion != baseVersion {
		return invalidRevision(h, journalRef, session, baseVersion, newVersion,
			texts.DispatchStaleBaseVersion)
	}
	for _, u := range adds {
		if slices.Contains(withdrawals, u.Unit) {
			return invalidRevision(h, journalRef, session, baseVersion, newVersion,
				fmt.Sprintf(texts.DispatchAddedAndWithdrawnFmt, u.Unit))
		}
	}
	if e := checkUnitNames(adds); e != nil {
		return invalidRevision(h, journalRef, session, baseVersion, newVersion, e.Error())
	}
	current := currentPlan(projection, session)
	resulting := reviseUnits(current, adds, withdrawals)
	if e := validPlan(projection, session, resulting); e != nil {
		return invalidRevision(h, journalRef, session, baseVersion, newVersion, e.Error())
	}
	if e := checkWithdrawalsPlanned(projection, session, withdrawals); e != nil {
		return invalidRevision(h, journalRef, session, baseVersion, newVersion, e.Error())
	}
	if e := checkAdmittedUnchanged(projection, session, adds); e != nil {
		return invalidRevision(h, journalRef, session, baseVersion, newVersion, e.Error())
	}
	if e := checkAddedPrerequisitesSettled(projection, session, resulting, adds); e != nil {
		return invalidRevision(h, journalRef, session, baseVersion, newVersion, e.Error())
	}
	entries, err := qaRoundEntries(projection, journalRef, session, newVersion, resulting, qaRound)
	if err != nil {
		return invalidRevision(h, journalRef, session, baseVersion, newVersion, err.Error())
	}
	revised := history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindRevised, SessionID: session,
		Cause:      history.CauseNone,
		JournalRef: journalRef, BaseVersion: baseVersion, PlanVersion: newVersion, Classification: classify(current, resulting),
		Rationale: rationale, Authority: authorityOf(origin),
	}
	entries = append(entries, revised)
	for _, u := range adds {
		entries = append(entries, plannedEntry(journalRef, session, newVersion, u))
	}
	for _, w := range withdrawals {
		entries = append(entries, history.Entry{
			Author: history.AuthorOrchestrator, Kind: history.KindWithdrawn, SessionID: session,
			WorkUnitID: w, AttemptID: history.FirstAttempt, Cause: history.CauseUncaptured, JournalRef: journalRef,
		})
	}
	return h.AppendBatch(entries)
}

// invalidRevision records a rejected baseline or revision and its reason as a
// single declaration, never a per-unit entry, so the last valid plan and its
// tracked version are untouched by construction (PR-DAG-MUT-6).
func invalidRevision(h *history.History, journalRef, session, baseVersion, newVersion, reason string) error {
	entry := history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindInvalidRevision, SessionID: session,
		Cause:      history.CauseUncaptured,
		JournalRef: journalRef, BaseVersion: baseVersion, PlanVersion: newVersion, Reason: reason,
	}
	return errors.Join(h.Append(entry), errors.New(reason))
}

// currentPlan reconstructs the last valid plan standing: every committed unit
// still planned or admitted, in deterministic order, so a later
// classification diff compares identical inputs.
func currentPlan(p history.Projection, session string) []PlanUnit {
	var units []PlanUnit
	for _, u := range p.Units {
		if u.SessionID == session && u.Contract != model.Empty && (u.State == history.StatePlanned || u.State == history.StateInFlight) {
			units = append(units, PlanUnit{Unit: u.WorkUnitID, Contract: u.Contract, Prerequisites: u.Prerequisites})
		}
	}
	slices.SortFunc(units, func(a, b PlanUnit) int { return strings.Compare(a.Unit, b.Unit) })
	return units
}

// reviseUnits applies a revision's declared changes to the current plan as a
// whole: withdrawals remove, adds insert or replace (PR-DAG-MUT-6).
func reviseUnits(current, adds []PlanUnit, withdrawals []string) []PlanUnit {
	withdrawn := make(map[string]bool, len(withdrawals))
	for _, w := range withdrawals {
		withdrawn[w] = true
	}
	byID := make(map[string]PlanUnit, len(current)+len(adds))
	order := make([]string, 0, len(current)+len(adds))
	for _, u := range current {
		if withdrawn[u.Unit] {
			continue
		}
		byID[u.Unit] = u
		order = append(order, u.Unit)
	}
	for _, u := range adds {
		if _, exists := byID[u.Unit]; !exists {
			order = append(order, u.Unit)
		}
		byID[u.Unit] = u
	}
	result := make([]PlanUnit, len(order))
	for i, id := range order {
		result[i] = byID[id]
	}
	return result
}

// checkWithdrawalsPlanned rejects withdrawing work that is no longer planned:
// a revision may only revoke still-planned work (PR-DAG-MUT-6, PR-DAG-TMP-3).
func checkWithdrawalsPlanned(p history.Projection, session string, withdrawals []string) error {
	for _, w := range withdrawals {
		if u, _ := p.Unit(session, w); u.State != history.StatePlanned {
			return fmt.Errorf(texts.DispatchWithdrawNotPlannedFmt, w)
		}
	}
	return nil
}

// checkAdmittedUnchanged rejects a revision that would alter the contract or
// prerequisites of a unit no longer planned: a genuinely unchanged
// redeclaration of already-admitted work is tolerated, a change is not
// (PR-DAG-MUT-6).
func checkAdmittedUnchanged(p history.Projection, session string, adds []PlanUnit) error {
	for _, u := range adds {
		existing, known := p.Unit(session, u.Unit)
		if !known || existing.State == history.StatePlanned {
			continue
		}
		if existing.Contract != u.Contract || !slices.Equal(existing.Prerequisites, u.Prerequisites) {
			return errors.New(prompts.Default().MustRender(refusalPlanAdmittedUnitChanged, map[string]string{
				prompts.VarUnit: u.Unit,
			}))
		}
	}
	return nil
}

// checkAddedPrerequisitesSettled lets new declarations depend only on
// executed history, while a retained unit visibly keeps a reference to
// withdrawn work unsatisfied (PR-DAG-MUT-6).
func checkAddedPrerequisitesSettled(p history.Projection, session string, resulting []PlanUnit, adds []PlanUnit) error {
	inPlan := make(map[string]bool, len(resulting))
	for _, u := range resulting {
		inPlan[u.Unit] = true
	}
	for _, u := range adds {
		for _, need := range u.Prerequisites {
			if existing, _ := p.Unit(session, need); !inPlan[need] && existing.State != history.StateSettled {
				return fmt.Errorf(texts.DispatchPrerequisiteNotSettledFmt, u.Unit, need)
			}
		}
	}
	return nil
}

// classify derives strategic or tactical by diffing retained units' declared
// prerequisites between the old and new plan; only that comparison decides
// the label, so grouping, a focal unit or a rationale never changes it
// (PR-DAG-MUT-4).
func classify(current, resulting []PlanUnit) string {
	old := make(map[string][]string, len(current))
	for _, u := range current {
		old[u.Unit] = u.Prerequisites
	}
	for _, u := range resulting {
		if prev, retained := old[u.Unit]; retained && !slices.Equal(prev, u.Prerequisites) {
			return history.ClassificationStrategic
		}
	}
	return history.ClassificationTactical
}

// plannedEntry is the sole plan-effect shape for both commitment and revision.
func plannedEntry(ref, session, version string, u PlanUnit) history.Entry {
	return history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindPlanned, SessionID: session,
		WorkUnitID: u.Unit, AttemptID: history.FirstAttempt, Cause: history.CauseNone,
		JournalRef: ref, PlanVersion: version, Contract: u.Contract, Prerequisites: u.Prerequisites}
}

// qaRoundEntries validates membership before any plan effect is persisted. A
// unit never migrates to a new round; retries retain its original membership.
func qaRoundEntries(p history.Projection, ref, session, version string, plan []PlanUnit, rounds []*history.QARound) ([]history.Entry, error) {
	if len(rounds) > 1 {
		return nil, errors.New(prompts.Default().MustRender(refusalQaRoundMultiple, nil))
	}
	if len(rounds) == 0 || rounds[0] == nil {
		return nil, nil
	}
	r := rounds[0]
	if strings.TrimSpace(r.Objective) == model.Empty || len(r.Units) == 0 {
		return nil, errors.New(texts.DispatchQARoundIncomplete)
	}
	budgets := p.Budgets(session)
	if _, exists := budgets.QARounds[version]; exists {
		return nil, errors.New(prompts.Default().MustRender(refusalQaRoundAlreadyDeclared, nil))
	}
	seen := map[string]bool{}
	for _, id := range r.Units {
		if strings.TrimSpace(id) == model.Empty || seen[id] {
			return nil, errors.New(texts.DispatchQARoundUnitsInvalid)
		}
		seen[id] = true
		if !slices.ContainsFunc(plan, func(u PlanUnit) bool { return u.Unit == id }) {
			return nil, errors.New(prompts.Default().MustRender(refusalQaRoundUnitAbsent, map[string]string{
				prompts.VarUnit: strconv.Quote(id),
			}))
		}
		if u, known := p.Unit(session, id); known && u.State != history.StatePlanned {
			return nil, errors.New(prompts.Default().MustRender(refusalQaRoundUnitStarted, map[string]string{
				prompts.VarUnit: strconv.Quote(id),
			}))
		}
		if prior, _ := budgets.QARoundFor(id); prior != model.Empty {
			return nil, fmt.Errorf(texts.DispatchQARoundUnitMemberFmt, id, prior)
		}
	}
	round := &history.QARound{Objective: r.Objective, Units: slices.Clone(r.Units)}
	return []history.Entry{{Author: history.AuthorOrchestrator, Kind: history.KindQARound, SessionID: session,
		Cause: history.CauseNone, JournalRef: ref, PlanVersion: version, QARound: round}}, nil
}
