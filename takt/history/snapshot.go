// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package history

import (
	"encoding/json"
	"slices"

	"github.com/rou-cru/takt-ai/takt/model"
)

// Capture states the snapshot contract distinguishes (PRD_DAG_TUI.md §7.4,
// §11). CaptureUnavailable names a control-plane read failure and never appears
// on a Snapshot: a failed read never reaches Project. The command that opens
// the history builds that JSON itself and shares the constant only for the
// wire name.
const (
	// CaptureCurrent is a successful, non-empty read of the recorded history.
	CaptureCurrent = "current"
	// CaptureEmpty is a successful read of a history that has recorded
	// nothing yet: an explicit empty plan, distinguishable from a failed read.
	CaptureEmpty = "empty"
	// CaptureUncertain is a successful read in which at least one unit's
	// launch or capture could not be reconciled (FlightUncertain).
	CaptureUncertain = "uncertain"
	// CaptureUnavailable marks a control-plane query failure. Never set on a
	// Snapshot value; see the doc comment above.
	CaptureUnavailable = "unavailable"
)

// The wire names of PRD_DAG_TUI.md §8 are snake_case identifiers; the
// projection's own State and Flight values read as prose ("in flight"). Only
// the JSON form is renamed, so every in-memory comparison keeps the
// projection's values.
var (
	stateWire  = map[State]string{StateInFlight: "in_flight"}
	flightWire = map[Flight]string{
		FlightPendingLaunch: "pending_launch",
		FlightRunning:       "observed_running",
		FlightCancelling:    "cancellation_pending",
		FlightUncertain:     "uncertain",
		FlightUnmonitored:   "unmonitored",
	}
)

// WireNames returns, keyed by itself, every name the plugins compare in
// history answers: snapshot states, flights, outcomes and capture states as
// the JSON carries them, and the authors and authority a request's origin names.
func WireNames() map[string]string {
	names := []string{
		string(StatePlanned), string(StateSettled), string(StateWithdrawn), string(FlightSuspended),
		string(OutcomeCompleted), string(OutcomeFailed), string(OutcomeBacktracked), string(OutcomeInterrupted),
		CaptureCurrent, CaptureEmpty, CaptureUncertain, CaptureUnavailable,
		string(AuthorOrchestrator), string(AuthorHarness), string(AuthorityUser),
	}
	for _, w := range stateWire {
		names = append(names, w)
	}
	for _, w := range flightWire {
		names = append(names, w)
	}
	record := make(map[string]string, len(names))
	for _, n := range names {
		record[n] = n
	}
	return record
}

// MarshalJSON emits the state's snake_case wire name, so the JSON contract
// stays stable while in-memory comparisons keep the projection's prose
// values.
func (s State) MarshalJSON() ([]byte, error) {
	if w, ok := stateWire[s]; ok {
		return json.Marshal(w)
	}
	return json.Marshal(string(s))
}

// MarshalJSON emits the flight's snake_case wire name, so the JSON contract
// stays stable while in-memory comparisons keep the projection's prose
// values.
func (f Flight) MarshalJSON() ([]byte, error) {
	if w, ok := flightWire[f]; ok {
		return json.Marshal(w)
	}
	return json.Marshal(string(f))
}

// Node is one work unit's content-free projection. Temporal fields and declared
// prerequisites map Project's own state.
type Node struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id,omitempty"`
	AttemptID string `json:"attempt_id,omitempty"`
	State     State  `json:"state"`
	Flight    Flight `json:"flight,omitempty"`
	// Outcome is set only once the unit is settled.
	Outcome       Outcome  `json:"outcome,omitempty"`
	Launched      bool     `json:"launched"`
	Contract      string   `json:"contract,omitempty"`
	Prerequisites []string `json:"prerequisites,omitempty"`
	// Layer is the unit's depth: 0 without prerequisites, otherwise one more than
	// its deepest prerequisite (PR-DTUI-9). The view never recomputes it.
	Layer int `json:"layer"`
	// Agent identifies the specialist admitted for the current attempt; empty
	// until the unit is first admitted.
	Agent string `json:"agent,omitempty"`
}

// ActivityNode is a non-work-unit activity projected separately from Nodes.
// ActivityID retains the source identity (for GC, the exact CycleID) and is
// never used as a work-unit ID or edge endpoint.
type ActivityNode struct {
	ActivityID string  `json:"activity_id"`
	State      State   `json:"state"`
	Flight     Flight  `json:"flight,omitempty"`
	Outcome    Outcome `json:"outcome,omitempty"`
}

// Edge is one declared prerequisite, directed from the prerequisite to its
// dependent (PRD_DAG_TUI.md §5). It describes declared structure only; it
// grants no scheduling or blocking authority.
type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Snapshot is the read-only, content-free DAG projection PRD_DAG_TUI.md §8
// contracts: identities, states and structural references only, never
// prompts, responses, or other free-text content.
type Snapshot struct {
	ProjectionRevision int    `json:"projection_revision"`
	HistoryPosition    int    `json:"history_position"`
	SessionID          string `json:"session_id"`
	Capture            string `json:"capture"`
	// PlanVersion is the current committed plan's version identity, tracked
	// per session and carried through untouched by an invalid revision.
	PlanVersion string `json:"plan_version,omitempty"`
	// Stopped and Escalated mirror Budgets' own counters: distinguishable
	// from an enabling decision, never inferred from Nodes/Edges.
	Stopped   int `json:"stopped,omitempty"`
	Escalated int `json:"escalated,omitempty"`
	// Counts tallies the units by what the view shows; withdrawn units are
	// counted apart and are not work.
	Counts Counts `json:"counts"`
	Nodes  []Node `json:"nodes"`
	Edges  []Edge `json:"edges"`
	// Activities are direct orchestrator records. They are
	// rendered in a separate lane and never participate in graph edges.
	Activities []ActivityNode `json:"activities"`
}

// Counts is the number of units in each state the view tells apart; withdrawn
// units are counted apart from settled ones, so revoked work never reads as
// completed.
type Counts struct {
	Planned     int `json:"planned"`
	InFlight    int `json:"in_flight"`
	Completed   int `json:"completed"`
	Failed      int `json:"failed"`
	Backtracked int `json:"backtracked"`
	Interrupted int `json:"interrupted"`
	Withdrawn   int `json:"withdrawn"`
}

// BuildSnapshot projects recorded entries into the content-free DAG snapshot
// every view reads (PR-DTUI-3), scoped to one root: the earliest recorded, or,
// with continued, the newest root in that chain (PR-DAG-USE-1). The entry count
// is a monotonic projection_revision because Project is a pure fold
// (PR-DAG-REP-1). Delegated work without a committed plan stays a node with no
// edges, since the projection records observed work and never invents
// prerequisites (PR-DAG-REP-3). Units are scoped to one root because a name is
// unique only within it.
func BuildSnapshot(entries []Entry, continued ...string) Snapshot {
	p := Project(entries)
	session := rootSession(entries)
	scope := []string{session}
	if len(continued) > 0 {
		session = continued[len(continued)-1]
		scope = continued
	}
	s := Snapshot{
		ProjectionRevision: len(entries),
		HistoryPosition:    len(entries),
		SessionID:          session,
		Capture:            CaptureCurrent,
		PlanVersion:        p.Budgets(session).PlanVersion,
		Stopped:            p.Budgets(session).Stopped,
		Escalated:          p.Budgets(session).Escalated,
		Nodes:              make([]Node, 0, len(p.Units)),
		Edges:              []Edge{},
		Activities:         make([]ActivityNode, 0, len(p.Activities)),
	}
	if len(entries) == 0 {
		s.Capture = CaptureEmpty
	}
	// Units is a map; iterating it directly would make node and edge order
	// vary run to run even though the projection itself is deterministic. IDs
	// are sorted so two Snapshot calls over the same prefix agree byte for
	// byte (PRD_DAG_TUI.md §8's "same prefix yields same snapshot"). A name in
	// several scoped sessions is drawn once, from the latest.
	drawn := map[string]Unit{}
	for _, u := range p.Units {
		at := slices.Index(scope, u.SessionID)
		if at < 0 {
			continue
		}
		if known, seen := drawn[u.WorkUnitID]; !seen || slices.Index(scope, known.SessionID) < at {
			drawn[u.WorkUnitID] = u
		}
	}
	names := make([]string, 0, len(drawn))
	for name := range drawn {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		u := drawn[name]
		id := u.WorkUnitID
		if u.Flight == FlightUncertain {
			s.Capture = CaptureUncertain
		}
		s.Nodes = append(s.Nodes, Node{
			ID: id, SessionID: u.SessionID, AttemptID: u.AttemptID,
			State: u.State, Flight: u.Flight, Outcome: u.Outcome,
			Launched: u.Launched, Contract: u.Contract, Prerequisites: u.Prerequisites, Agent: u.Agent,
		})
		for _, from := range u.Prerequisites {
			s.Edges = append(s.Edges, Edge{From: from, To: id})
		}
	}
	s.assignLayers()
	s.countUnits()
	activityIDs := make([]string, 0, len(p.Activities))
	for id := range p.Activities {
		activityIDs = append(activityIDs, id)
	}
	slices.Sort(activityIDs)
	for _, id := range activityIDs {
		a := p.Activities[id]
		if !slices.Contains(scope, a.SessionID) {
			continue
		}
		s.Activities = append(s.Activities, ActivityNode{
			ActivityID: a.ActivityID, State: a.State,
			Flight: a.Flight, Outcome: a.Outcome,
		})
	}
	return s
}

// rootSession names the Snapshot's plan owner as the first recorded session,
// because a plan is scoped to the root that declared it.
func rootSession(entries []Entry) string {
	if len(entries) == 0 {
		return model.Empty
	}
	return entries[0].SessionID
}

// assignLayers sets every node's Layer from the edges it carries. The plan is
// acyclic by its validation (PR-DAG-MUT-6), so the recursion ends.
func (s *Snapshot) assignLayers() {
	index := make(map[string]int, len(s.Nodes))
	for i, n := range s.Nodes {
		index[n.ID] = i
	}
	done := make([]bool, len(s.Nodes))
	var layerOf func(i int) int
	layerOf = func(i int) int {
		if done[i] {
			return s.Nodes[i].Layer
		}
		layer := 0
		for _, prerequisite := range s.Nodes[i].Prerequisites {
			if j, ok := index[prerequisite]; ok {
				layer = max(layer, layerOf(j)+1)
			}
		}
		s.Nodes[i].Layer, done[i] = layer, true
		return layer
	}
	for i := range s.Nodes {
		layerOf(i)
	}
}

// countUnits tallies Nodes into Counts, so the view can show totals without
// recounting nodes itself.
func (s *Snapshot) countUnits() {
	for _, n := range s.Nodes {
		switch {
		case n.State == StatePlanned:
			s.Counts.Planned++
		case n.State == StateInFlight:
			s.Counts.InFlight++
		case n.State == StateWithdrawn:
			s.Counts.Withdrawn++
		case n.Outcome == OutcomeCompleted:
			s.Counts.Completed++
		case n.Outcome == OutcomeFailed:
			s.Counts.Failed++
		case n.Outcome == OutcomeBacktracked:
			s.Counts.Backtracked++
		case n.Outcome == OutcomeInterrupted:
			s.Counts.Interrupted++
		}
	}
}
