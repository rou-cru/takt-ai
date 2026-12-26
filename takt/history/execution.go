package history

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Prompt registry ids of the execution refusals the dispatch IPC returns to the orchestrator.
const (
	refusalChildExecutesAnother  = "refusal.history.child_executes_another"
	refusalExecutionStale        = "refusal.history.execution_stale"
	refusalInputsExclusive       = "refusal.history.inputs_exclusive"
	refusalNoActiveDelegation    = "refusal.history.no_active_delegation"
	refusalPreparationIncomplete = "refusal.history.preparation_incomplete"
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
	// Owner is the harness instance that prepared or attached this execution.
	Owner string `json:"owner,omitempty"`
}

// executionKind reports whether k is an execution fact, the kinds executionFolds folds.
func executionKind(k Kind) bool {
	_, ok := executionFolds[k]
	return ok
}

// validateExecution applies the rule of the execution fact's kind: a lease
// names its owner, a root-bound fact names its root, inputs declare their
// consumption, and every other fact names the exact dispatch and attempt.
func (e Entry) validateExecution() error {
	switch {
	case e.Kind == KindLease:
		return e.validateLease()
	case e.SessionID == model.Empty:
		return errors.New(texts.HistoryExecutionRootRequired)
	case e.Kind == KindInputs:
		return e.validateInputs()
	}
	return e.validateDispatchFact()
}

func (e Entry) validateLease() error {
	if e.Author != AuthorHarness || e.Owner == model.Empty || e.CreatedAt <= 0 {
		return errors.New(texts.HistoryLeaseIncomplete)
	}
	return nil
}

func (e Entry) validateInputs() error {
	if e.Author != AuthorOrchestrator || e.WorkUnitID == model.Empty || (len(e.ResultIDs) > 0 || len(e.Undelivered) > 0) == e.None {
		return errors.New(prompts.Default().MustRender(refusalInputsExclusive, nil))
	}
	return nil
}

func (e Entry) validateDispatchFact() error {
	if e.Author != AuthorHarness || e.Dispatch == model.Empty || e.AttemptID == model.Empty || e.WorkUnitID == model.Empty {
		return errors.New(texts.HistoryDispatchFactIncomplete)
	}
	return nil
}

// executionFolds maps each execution fact to its fold: the one table that says which kinds are
// execution facts and what each does to the projection.
var executionFolds = map[Kind]func(p *Projection, e Entry){
	KindLease:          foldLease,
	KindInputs:         foldInputs,
	KindExecution:      foldAdmission,
	KindLane:           foldAdmission,
	KindPrepared:       onExecution(func(d Execution, _ Entry) Execution { d.Ready = true; return d }),
	KindChild:          onExecution(func(d Execution, e Entry) Execution { d.Child = e.Child; return d }),
	KindDelivery:       onExecution(foldDelivery),
	KindPrompt:         onExecution(func(d Execution, e Entry) Execution { d.Prompted = e.Phase; return d }),
	KindLaneStopped:    onExecution(func(d Execution, _ Entry) Execution { d.Terminated = true; return d }),
	KindExecutionEnded: onExecution(func(d Execution, _ Entry) Execution { d.Settled = true; return d }),
}

func (p *Projection) foldExecution(e Entry) {
	executionFolds[e.Kind](p, e)
}

// onExecution folds a fact into the execution of its dispatch.
func onExecution(f func(d Execution, e Entry) Execution) func(p *Projection, e Entry) {
	return func(p *Projection, e Entry) {
		p.Executions[e.Dispatch] = f(p.Executions[e.Dispatch], e)
	}
}

func foldLease(p *Projection, e Entry) {
	p.Leases[e.Owner] = max(p.Leases[e.Owner], e.CreatedAt)
}

func foldInputs(p *Projection, e Entry) {
	key := UnitKey(e.SessionID, e.WorkUnitID)
	p.Inputs[key] = slices.Clone(e.ResultIDs)
	p.Undelivered[key] = slices.Clone(e.Undelivered)
}

// foldAdmission keeps the first execution of a dispatch.
func foldAdmission(p *Projection, e Entry) {
	if p.Executions[e.Dispatch].Dispatch != model.Empty {
		return
	}
	p.Executions[e.Dispatch] = Execution{Dispatch: e.Dispatch, Root: e.SessionID, Unit: e.WorkUnitID, Attempt: e.AttemptID, Agent: e.Agent, Caller: e.Caller, Child: e.Child, AdmittedAt: e.CreatedAt, Seq: e.Seq, Inputs: append([]int64{}, p.Inputs[UnitKey(e.SessionID, e.WorkUnitID)]...), Undelivered: slices.Clone(p.Undelivered[UnitKey(e.SessionID, e.WorkUnitID)]), Cycle: e.CycleID, Role: e.Role, Owner: e.Owner, Model: e.Model, Substitute: e.Substitute}
}

func foldDelivery(d Execution, e Entry) Execution {
	for _, id := range e.ResultIDs {
		if !slices.Contains(d.Delivery, id) {
			d.Delivery = append(d.Delivery, id)
		}
		if !e.Blocker && !slices.Contains(d.Result, id) {
			d.Result = append(d.Result, id)
		}
	}
	d.Blocker = e.Blocker
	return d
}

// Orphaned reports whether d's owner has stopped renewing its lease by now, so
// another harness instance may reconcile it.
func (p Projection) Orphaned(d Execution, now time.Time) bool {
	return p.LeaseLapsed(d.Owner, now)
}

// LeaseLapsed reports whether harness instance owner has stopped renewing its
// lease by now.
func (p Projection) LeaseLapsed(owner string, now time.Time) bool {
	renewed, ok := p.Leases[owner]
	return !ok || now.Sub(time.UnixMilli(renewed)) > LeaseTTL
}

// ExecutionForChild never uses a host title as authority. Titles only propose
// the initial association, recorded by AttachChild under the workspace lock.
func (p Projection) ExecutionForChild(child, agent string) (Execution, bool) {
	if child == model.Empty {
		return Execution{}, false
	}
	for _, d := range p.Executions {
		if !d.Settled && d.Child == child && (agent == model.Empty || d.Agent == agent) {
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
		if d.Settled && d.Cycle == model.Empty && child != model.Empty && d.Child == child && (!found || d.Seq > latest.Seq) {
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
		if d.Root == root && d.Unit == unit && d.Cycle == model.Empty && len(d.Result) > 0 && !d.Blocker && (!found || d.Seq > latest.Seq) {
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
		return errors.New(prompts.Default().MustRender(refusalExecutionStale, map[string]string{
			prompts.VarDispatch: d.Dispatch,
			prompts.VarAttempt:  d.Attempt,
		}))
	}
	e.Author, e.SessionID, e.WorkUnitID, e.AttemptID, e.Dispatch, e.Cause = AuthorHarness, d.Root, d.Unit, d.Attempt, d.Dispatch, CauseNone
	return h.Append(e)
}
func (h *History) AttachChild(dispatch, child, agent string) (Execution, error) {
	p := h.Project()
	d, ok := p.Executions[dispatch]
	if !ok || d.Settled || d.Agent != agent || child == model.Empty {
		return Execution{}, errors.New(prompts.Default().MustRender(refusalNoActiveDelegation, map[string]string{
			prompts.VarDispatch: dispatch,
			prompts.VarAgent:    agent,
		}))
	}
	if !d.Ready && d.Cycle == model.Empty {
		return Execution{}, errors.New(prompts.Default().MustRender(refusalPreparationIncomplete, map[string]string{
			prompts.VarDispatch: dispatch,
		}))
	}
	if d.Child != model.Empty {
		if d.Child == child {
			return d, nil
		}
		return Execution{}, errors.New(texts.HistoryDispatchChildHeld)
	}
	for _, old := range p.Executions {
		if old.Child == child && (old.Dispatch != dispatch && (!old.Settled || old.Cycle != model.Empty)) {
			return Execution{}, errors.New(prompts.Default().MustRender(refusalChildExecutesAnother, nil))
		}
	}
	if err := h.ExecutionFact(d, KindChild, child, model.Empty, nil); err != nil {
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
		return strconv.Itoa(attemptNumber(u.AttemptID) + 1)
	}
	n := 0
	for _, d := range p.Executions {
		if d.Root == root && d.Unit == unit {
			n = max(n, attemptNumber(d.Attempt))
		}
	}
	return strconv.Itoa(n + 1)
}

// parseAttempt reads an attempt identity: a canonical positive decimal. Append
// and replay refuse any other, so a recorded attempt is always a number.
func parseAttempt(a string) (int, error) {
	n, err := strconv.Atoi(a)
	if err != nil || n < 1 || strconv.Itoa(n) != a {
		return 0, fmt.Errorf(texts.HistoryAttemptInvalidFmt, a)
	}
	return n, nil
}

// attemptNumber is the number of an attempt that append or replay already
// accepted; one that was not is a broken record, not a value to default.
func attemptNumber(a string) int {
	n, err := parseAttempt(a)
	if err != nil {
		panic(err)
	}
	return n
}

// LaneUnit is the work unit and catalog agent of a maintenance cycle's lane
// for role: the collector runs as the cycle itself, the verifier as its own unit.
func LaneUnit(cycle, role string) (unit, agent string) {
	if role == model.LaneRoleVerifier {
		return cycle + model.Slash + model.LaneAgentVerifier, model.LaneAgentVerifier
	}
	return cycle, model.LaneAgentCollector
}

// AttachMaintenance records a native lane under the cycle the core authorized
// and holds each child to one role, so the collector and verifier never share
// a session and each lane stays resumable on its own.
func (h *History) AttachMaintenance(root, cycle, role, child, owner string) error {
	if cycle == model.Empty || root == model.Empty || child == model.Empty || (role != model.LaneRoleCollector && role != model.LaneRoleVerifier) {
		return errors.New(texts.GCNoActiveCycleOrRole)
	}
	for _, d := range h.Project().Executions {
		attached, err := checkLane(d, cycle, role, child)
		if err != nil {
			return err
		}
		if attached {
			return nil
		}
	}
	unit, agent := LaneUnit(cycle, role)
	return h.Append(Entry{Author: AuthorHarness, Kind: KindLane, SessionID: root, WorkUnitID: unit, AttemptID: h.Project().NextAttempt(root, unit), Dispatch: cycle + model.Slash + role, Agent: agent, Caller: root, Child: child, CycleID: cycle, Role: role, Owner: owner, CreatedAt: time.Now().UnixMilli(), Cause: CauseNone})
}

// checkLane compares one recorded execution with the lane being attached. It
// refuses a child that belongs to another dispatch or to the cycle's other
// lane, and a lane already held by another child; attached reports that the
// lane already holds this very child.
func checkLane(d Execution, cycle, role, child string) (attached bool, err error) {
	if d.Child == child && (d.Cycle != cycle || d.Role != role) && (!d.Settled || d.Cycle != model.Empty) {
		return false, errors.New(texts.HistoryLaneChildElsewhere)
	}
	if d.Settled || d.Cycle != cycle {
		return false, nil
	}
	if d.Role == role {
		if d.Child == child {
			return true, nil
		}
		return false, errors.New(texts.HistoryLaneAlreadyAttached)
	}
	if d.Child == child {
		return false, errors.New(texts.HistoryLaneSessionsDistinct)
	}
	return false, nil
}
