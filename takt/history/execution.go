package history

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

const (
	KindInputs         Kind = "inputs-declared"
	KindExecution      Kind = "execution-prepared"
	KindChild          Kind = "execution-child"
	KindDelivery       Kind = "execution-delivery"
	KindLaneStopped    Kind = "maintenance-lane-stopped"
	KindLane           Kind = "maintenance-lane"
	KindPrompt         Kind = "maintenance-prompt"
	KindPrepared       Kind = "execution-ready"
	KindExecutionEnded Kind = "execution-ended"
	// KindLease renews a harness instance's claim to the executions it owns.
	KindLease Kind = "harness-lease"
)

// LeaseTTL is how long a harness instance's last lease renewal keeps its
// executions owned: three renewal intervals of the plugin (30 s each), so one
// missed renewal never hands live work to another instance.
const LeaseTTL = 90 * time.Second

// Execution is the current linkage of one exact host dispatch. A unit retry
// creates a new record; no callback may move its predecessor to that attempt.
type Execution struct {
	Dispatch   string `json:"dispatch"`
	Root       string `json:"root"`
	Unit       string `json:"unit"`
	Attempt    string `json:"attempt"`
	Agent      string `json:"agent"`
	Caller     string `json:"caller"`
	Child      string `json:"child,omitempty"`
	AdmittedAt int64  `json:"admitted_at"`
	// Seq is the history position of the admitting entry: the order of
	// executions, which AdmittedAt cannot give when two values tie.
	Seq    int     `json:"-"`
	Inputs []int64 `json:"inputs"`
	// Undelivered names the producer units its inputs declared that had
	// delivered nothing when they were declared.
	Undelivered []string `json:"undelivered,omitempty"`
	Delivery    []int64  `json:"delivery,omitempty"`
	// Result is what its deliveries without a blocker mark delivered: what a
	// consuming unit receives from it (PR-HAR-37).
	Result []int64 `json:"-"`
	// Blocker is set when the latest delivery records a blocker: only then may
	// a later delegation continue this execution's session (PR-HAR-38).
	Blocker    bool   `json:"blocker,omitempty"`
	Cycle      string `json:"cycle,omitempty"`
	Role       string `json:"role,omitempty"`
	Prompted   string `json:"prompted,omitempty"`
	Ready      bool   `json:"ready,omitempty"`
	Terminated bool   `json:"terminated,omitempty"`
	Settled    bool   `json:"settled,omitempty"`
	// Model is the provider/model the execution runs.
	Model string `json:"model,omitempty"`
	// Substitute marks a Takt substitute filling the instance's seat.
	Substitute bool `json:"substitute,omitempty"`
	// Owner is the harness instance that prepared or attached this execution;
	// empty for one recorded before owners were.
	Owner string `json:"owner,omitempty"`
}

func executionKind(k Kind) bool {
	switch k {
	case KindInputs, KindExecution, KindChild, KindDelivery, KindLane, KindPrompt, KindExecutionEnded, KindPrepared, KindLease, KindLaneStopped:
		return true
	}
	return false
}
func (e Entry) validateExecution() error {
	if e.SessionID == "" && e.Kind != KindLease {
		return errors.New("history: execution root required")
	}
	if e.Kind == KindLease {
		if e.Author != AuthorHarness || e.Owner == "" || e.CreatedAt <= 0 {
			return errors.New("history: a lease names its harness instance and renewal time")
		}
		return nil
	}
	if e.Kind == KindInputs {
		if e.Author != AuthorOrchestrator || e.WorkUnitID == "" || (len(e.ResultIDs) > 0 || len(e.Undelivered) > 0) == e.None {
			return errors.New("history: declare either consumed result_ids or units, or none: true, exactly one")
		}
		return nil
	}
	if e.Author != AuthorHarness || e.Dispatch == "" || e.AttemptID == "" || e.WorkUnitID == "" {
		return errors.New("history: exact dispatch and attempt required")
	}
	return nil
}
func (p *Projection) foldExecution(e Entry) {
	if e.Kind == KindLease {
		p.Leases[e.Owner] = max(p.Leases[e.Owner], e.CreatedAt)
		return
	}
	if e.Kind == KindInputs {
		key := UnitKey(e.SessionID, e.WorkUnitID)
		p.Inputs[key] = slices.Clone(e.ResultIDs)
		p.Undelivered[key] = slices.Clone(e.Undelivered)
		return
	}
	d := p.Executions[e.Dispatch]
	switch e.Kind {
	case KindExecution, KindLane:
		if d.Dispatch != "" {
			return
		}
		d = Execution{Dispatch: e.Dispatch, Root: e.SessionID, Unit: e.WorkUnitID, Attempt: e.AttemptID, Agent: e.Agent, Caller: e.Caller, Child: e.Child, AdmittedAt: e.CreatedAt, Seq: e.Seq, Inputs: append([]int64{}, p.Inputs[UnitKey(e.SessionID, e.WorkUnitID)]...), Undelivered: slices.Clone(p.Undelivered[UnitKey(e.SessionID, e.WorkUnitID)]), Cycle: e.CycleID, Role: e.Role, Owner: e.Owner, Model: e.Model, Substitute: e.Substitute}
	case KindPrepared:
		d.Ready = true
	case KindChild:
		d.Child = e.Child
	case KindDelivery:
		for _, id := range e.ResultIDs {
			if !slices.Contains(d.Delivery, id) {
				d.Delivery = append(d.Delivery, id)
			}
			if !e.Blocker && !slices.Contains(d.Result, id) {
				d.Result = append(d.Result, id)
			}
		}
		d.Blocker = e.Blocker
	case KindPrompt:
		d.Prompted = e.Phase
	case KindLaneStopped:
		d.Terminated = true
	case KindExecutionEnded:
		d.Settled = true
	}
	p.Executions[e.Dispatch] = d
}

// Orphaned reports whether d's owner has stopped renewing its lease by now, so
// another harness instance may reconcile it.
func (p Projection) Orphaned(d Execution, now time.Time) bool {
	return p.LeaseLapsed(d.Owner, now)
}

// LeaseLapsed reports whether harness instance owner has stopped renewing its
// lease by now. Work recorded without an owner has none to wait for.
func (p Projection) LeaseLapsed(owner string, now time.Time) bool {
	renewed, ok := p.Leases[owner]
	return owner == "" || !ok || now.Sub(time.UnixMilli(renewed)) > LeaseTTL
}

// ExecutionForChild never uses a host title as authority. Titles only propose
// the initial association, recorded by AttachChild under the workspace lock.
func (p Projection) ExecutionForChild(child, agent string) (Execution, bool) {
	if child == "" {
		return Execution{}, false
	}
	for _, d := range p.Executions {
		if !d.Settled && d.Child == child && (agent == "" || d.Agent == agent) {
			return d, true
		}
	}
	return Execution{}, false
}

// ReturnedExecution is the latest settled ordinary execution that ran in
// child, so a continuation of that session resumes the delegation that last
// ran in it.
func (p Projection) ReturnedExecution(child string) (Execution, bool) {
	var latest Execution
	found := false
	for _, d := range p.Executions {
		if d.Settled && d.Cycle == "" && child != "" && d.Child == child && (!found || d.Seq > latest.Seq) {
			latest, found = d, true
		}
	}
	return latest, found
}

// Delivered is what unit last delivered in root: what its latest ordinary
// execution not ending on a blocker delivered without a blocker mark.
func (p Projection) Delivered(root, unit string) ([]int64, bool) {
	var latest Execution
	found := false
	for _, d := range p.Executions {
		if d.Root == root && d.Unit == unit && d.Cycle == "" && len(d.Result) > 0 && !d.Blocker && (!found || d.Seq > latest.Seq) {
			latest, found = d, true
		}
	}
	return slices.Clone(latest.Result), found
}

func (h *History) ExecutionFact(d Execution, kind Kind, child, phase string, ids []int64) error {
	return h.appendExecutionFact(d, Entry{Kind: kind, Child: child, Phase: phase, ResultIDs: ids})
}

// Deliver records the result IDs a running execution delivers and whether
// they record a blocker, so only a blocked delivery can later justify
// continuing the same session (PR-HAR-38).
func (h *History) Deliver(d Execution, ids []int64, blocker bool) error {
	return h.appendExecutionFact(d, Entry{Kind: KindDelivery, ResultIDs: ids, Blocker: blocker})
}

func (h *History) appendExecutionFact(d Execution, e Entry) error {
	current, ok := h.Project().Executions[d.Dispatch]
	if !ok || current.Root != d.Root || current.Unit != d.Unit || current.Attempt != d.Attempt || current.Settled {
		return fmt.Errorf("dispatch: %s attempt %s no longer runs; resume the current delegation", d.Dispatch, d.Attempt)
	}
	e.Author, e.SessionID, e.WorkUnitID, e.AttemptID, e.Dispatch, e.Cause = AuthorHarness, d.Root, d.Unit, d.Attempt, d.Dispatch, CauseNone
	return h.Append(e)
}
func (h *History) AttachChild(dispatch, child, agent string) (Execution, error) {
	p := h.Project()
	d, ok := p.Executions[dispatch]
	if !ok || d.Settled || d.Agent != agent || child == "" {
		return Execution{}, fmt.Errorf("dispatch: %s has no active %s delegation; retry the same subagent call", dispatch, agent)
	}
	if !d.Ready && d.Cycle == "" {
		return Execution{}, fmt.Errorf("dispatch: %s preparation incomplete; retry the same subagent call before launching", dispatch)
	}
	if d.Child != "" {
		if d.Child == child {
			return d, nil
		}
		return Execution{}, errors.New("dispatch: another child already holds this dispatch")
	}
	for _, old := range p.Executions {
		if old.Child == child && (old.Dispatch != dispatch && (!old.Settled || old.Cycle != "")) {
			return Execution{}, errors.New("dispatch: child already executes another dispatch; resume its exact delegation")
		}
	}
	if err := h.ExecutionFact(d, KindChild, child, "", nil); err != nil {
		return Execution{}, err
	}
	d.Child = child
	return d, nil
}

// NextAttempt is issued from execution history for ordinary and maintenance
// work alike. A denied ordinary admission does not spend an attempt.
func (p Projection) NextAttempt(root, unit string) string {
	if u, known := p.Unit(root, unit); known {
		if u.State != StateSettled {
			return FirstAttempt
		}
		n, err := strconv.Atoi(u.AttemptID)
		if err != nil {
			return FirstAttempt
		}
		return strconv.Itoa(n + 1)
	}
	n := 0
	for _, d := range p.Executions {
		if d.Root == root && d.Unit == unit {
			a, _ := strconv.Atoi(d.Attempt)
			n = max(n, a)
		}
	}
	return strconv.Itoa(n + 1)
}

// LaneUnit is the work unit and catalog agent of a maintenance cycle's lane
// for role: the collector runs as the cycle itself, the verifier as its own unit.
func LaneUnit(cycle, role string) (unit, agent string) {
	if role == "verifier" {
		return cycle + "/verify", "verify"
	}
	return cycle, "simplify"
}

// AttachMaintenance records a native lane under the cycle the core authorized
// and holds each child to one role, so the collector and verifier never share
// a session and each lane stays resumable on its own.
func (h *History) AttachMaintenance(root, cycle, role, child, owner string) error {
	if cycle == "" || root == "" || child == "" || (role != "collector" && role != "verifier") {
		return errors.New("gc: no active cycle or valid child role")
	}
	for _, d := range h.Project().Executions {
		if d.Child == child && (d.Cycle != cycle || d.Role != role) && (!d.Settled || d.Cycle != "") {
			return errors.New("gc: child already belongs to another dispatch; use the current lane session")
		}
		if d.Settled || d.Cycle != cycle {
			continue
		}
		if d.Role == role {
			if d.Child == child {
				return nil
			}
			return errors.New("gc: child already attached; resume the existing session")
		}
		if d.Child == child {
			return errors.New("gc: independent child sessions required")
		}
	}
	unit, agent := LaneUnit(cycle, role)
	return h.Append(Entry{Author: AuthorHarness, Kind: KindLane, SessionID: root, WorkUnitID: unit, AttemptID: h.Project().NextAttempt(root, unit), Dispatch: cycle + "/" + role, Agent: agent, Caller: root, Child: child, CycleID: cycle, Role: role, Owner: owner, CreatedAt: time.Now().UnixMilli(), Cause: CauseNone})
}
