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
	"cmp"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
)

// SlotBudget reports specialist concurrency usage against the session ceiling.
type SlotBudget struct {
	InFlight  int `json:"in_flight"`
	Ceiling   int `json:"ceiling"`
	Available int `json:"available"`
}

// ReadyUnit describes a planned unit whose prerequisites have all completed.
type ReadyUnit struct {
	Unit            string `json:"unit"`
	Contract        string `json:"contract"`
	DownstreamDepth int    `json:"downstream_depth"`
}

// BlockedUnit describes a planned unit waiting on one or more prerequisites.
type BlockedUnit struct {
	Unit      string   `json:"unit"`
	WaitingOn []string `json:"waiting_on"`
}

// InFlightUnit describes a unit currently holding an execution slot.
type InFlightUnit struct {
	Unit   string         `json:"unit"`
	Agent  string         `json:"agent,omitempty"`
	Flight history.Flight `json:"flight,omitempty"`
}

// AttentionUnit describes a settled unit whose outcome was not completed.
type AttentionUnit struct {
	Unit    string          `json:"unit"`
	Outcome history.Outcome `json:"outcome"`
}

// PlanStatus is the dispatch-facing view of a session's standing plan, slot
// budget, ready queue, blocked work, in-flight units, and non-completed
// settlements.
type PlanStatus struct {
	PlanVersion string          `json:"plan_version,omitempty"`
	Revision    int             `json:"revision"`
	Slots       SlotBudget      `json:"slots"`
	Counts      history.Counts  `json:"counts"`
	Remaining   int             `json:"remaining"`
	Ready       []ReadyUnit     `json:"ready"`
	Blocked     []BlockedUnit   `json:"blocked,omitempty"`
	InFlight    []InFlightUnit  `json:"in_flight,omitempty"`
	Attention   []AttentionUnit `json:"attention,omitempty"`
}

// Status computes a deterministic PlanStatus snapshot for session from the
// current history projection and admission policy.
func Status(p history.Projection, revision int, policy catalog.AdmissionPolicy, session string) PlanStatus {
	budgets := p.Budgets(session)
	ceiling := policy.Concurrency.Specialists + budgets.Allowance[history.BoundConcurrency]
	inFlight := p.InFlight()
	status := PlanStatus{
		PlanVersion: budgets.PlanVersion,
		Revision:    revision,
		Slots: SlotBudget{
			InFlight:  inFlight,
			Ceiling:   ceiling,
			Available: max(0, ceiling-inFlight),
		},
		Ready: []ReadyUnit{},
	}

	byID := collectSessionUnits(p, session, &status)
	status.Remaining = status.Counts.Planned + status.Counts.InFlight
	depth := makeDepthFunc(buildPlannedDependents(byID))
	classifyPlannedUnits(byID, depth, &status)
	sortPlanStatus(&status)
	return status
}

func collectSessionUnits(p history.Projection, session string, status *PlanStatus) map[string]history.Unit {
	byID := map[string]history.Unit{}
	for _, u := range p.Units {
		if u.SessionID != session {
			continue
		}
		byID[u.WorkUnitID] = u
		tallySessionUnit(u, status)
	}
	return byID
}

func tallySessionUnit(u history.Unit, status *PlanStatus) {
	switch {
	case u.State == history.StatePlanned:
		status.Counts.Planned++
	case u.State == history.StateInFlight:
		status.Counts.InFlight++
		status.InFlight = append(status.InFlight, InFlightUnit{
			Unit:   u.WorkUnitID,
			Agent:  u.Agent,
			Flight: u.Flight,
		})
	case u.State == history.StateWithdrawn:
		status.Counts.Withdrawn++
	case u.Outcome == history.OutcomeCompleted:
		status.Counts.Completed++
	case u.Outcome == history.OutcomeFailed:
		status.Counts.Failed++
	case u.Outcome == history.OutcomeBacktracked:
		status.Counts.Backtracked++
	case u.Outcome == history.OutcomeInterrupted:
		status.Counts.Interrupted++
	}
	if u.State == history.StateSettled && u.Outcome != history.OutcomeCompleted {
		status.Attention = append(status.Attention, AttentionUnit{Unit: u.WorkUnitID, Outcome: u.Outcome})
	}
}

func buildPlannedDependents(byID map[string]history.Unit) map[string][]string {
	dependents := map[string][]string{}
	for _, u := range byID {
		if u.State != history.StatePlanned {
			continue
		}
		for _, req := range u.Prerequisites {
			if pre, ok := byID[req]; ok && pre.State == history.StatePlanned {
				dependents[req] = append(dependents[req], u.WorkUnitID)
			}
		}
	}
	return dependents
}

func makeDepthFunc(dependents map[string][]string) func(string) int {
	memo := map[string]int{}
	visiting := map[string]bool{}
	var downstreamDepth func(id string) int
	downstreamDepth = func(id string) int {
		if d, ok := memo[id]; ok {
			return d
		}
		if visiting[id] {
			return 0
		}
		visiting[id] = true
		best := 0
		for _, dep := range dependents[id] {
			if d := 1 + downstreamDepth(dep); d > best {
				best = d
			}
		}
		delete(visiting, id)
		memo[id] = best
		return best
	}
	return downstreamDepth
}

func classifyPlannedUnits(byID map[string]history.Unit, downstreamDepth func(string) int, status *PlanStatus) {
	for _, u := range byID {
		if u.State != history.StatePlanned {
			continue
		}
		var waitingOn []string
		for _, req := range u.Prerequisites {
			if pre, ok := byID[req]; !ok || pre.State != history.StateSettled || pre.Outcome != history.OutcomeCompleted {
				waitingOn = append(waitingOn, req)
			}
		}
		if len(waitingOn) == 0 {
			status.Ready = append(status.Ready, ReadyUnit{
				Unit:            u.WorkUnitID,
				Contract:        u.Contract,
				DownstreamDepth: downstreamDepth(u.WorkUnitID),
			})
			continue
		}
		slices.Sort(waitingOn)
		status.Blocked = append(status.Blocked, BlockedUnit{
			Unit:      u.WorkUnitID,
			WaitingOn: slices.Compact(waitingOn),
		})
	}
}

func sortPlanStatus(status *PlanStatus) {
	slices.SortFunc(status.Ready, func(a, b ReadyUnit) int {
		if c := cmp.Compare(b.DownstreamDepth, a.DownstreamDepth); c != 0 {
			return c
		}
		return strings.Compare(a.Unit, b.Unit)
	})
	slices.SortFunc(status.Blocked, func(a, b BlockedUnit) int {
		return strings.Compare(a.Unit, b.Unit)
	})
	slices.SortFunc(status.InFlight, func(a, b InFlightUnit) int {
		return strings.Compare(a.Unit, b.Unit)
	})
	slices.SortFunc(status.Attention, func(a, b AttentionUnit) int {
		return strings.Compare(a.Unit, b.Unit)
	})
}
