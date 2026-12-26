package main

import (
	"encoding/json"

	protocol "github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// The requests below are harness IPC, not a model-selected identity or mandate.
// `takt-ai dispatch` and `takt-ai gc coordinate` read the action from the shared
// header, and the action's handler then decodes its own request type from the
// same raw JSON: that type is the action's contract. A field the type does not
// declare is not part of the contract and is ignored.

// action names what an IPC request asks the harness to do: a dispatch or GC
// cycle action in a request's header, or a vfs command on the command line. The
// command that receives it refuses a name it does not serve where the request
// is read (readDispatchRequest, readGCRequest, parseVFSOperation).
type action string

// JSON keys shared by the answers of the takt-ai commands.
const keyOK = "ok"

// requestHeader is what every dispatch and GC cycle request carries: the
// action that selects the handler, and the repair approval a mutating action
// consumes before it runs (admitRepair).
type requestHeader struct {
	Action action              `json:"action"`
	Repair *vfs.RepairApproval `json:"repair"`
}

// decodeRequest reads one action's request from the raw request JSON. A request
// type that declares normalizeUnits has its unit names spelled the one way the
// history keys them as it is acquired.
func decodeRequest[R any](raw []byte) (r R, err error) {
	if err = json.Unmarshal(raw, &r); err != nil {
		return r, err
	}
	if n, ok := any(&r).(interface{ normalizeUnits() }); ok {
		n.normalizeUnits()
	}
	return r, nil
}

// normalizeNames spells every unit name in list the way the history keys it.
func normalizeNames(list []string) {
	for i := range list {
		list[i] = history.NormalizeUnitName(list[i])
	}
}

// Dispatch requests.

// unitRequest addresses one work unit of a root session. It is the whole
// request of suspend, stop and escalate, and the base of every other
// unit-addressed request.
type unitRequest struct {
	Session string `json:"session"`
	// Event is the unit name.
	Event string `json:"event"`
}

func (r *unitRequest) normalizeUnits() { r.Event = history.NormalizeUnitName(r.Event) }

// dispatchedUnitRequest names the host dispatch a unit observation refers to:
// launch, uncertain and unmonitored.
type dispatchedUnitRequest struct {
	unitRequest
	Dispatch string `json:"dispatch"`
}

// reconcileRequest reports whether an uncertain launch turned out to start.
type reconcileRequest struct {
	dispatchedUnitRequest
	Pass bool `json:"pass"`
}

// controlRequest is the contract of finish, cancel, interrupt and abandon: they
// act on one exact execution attempt. Outcome is the native child's observed
// state (idle, absent, nonstart); Child is the session the host observed.
type controlRequest struct {
	dispatchedUnitRequest
	Attempt string `json:"attempt"`
	Child   string `json:"child"`
	Outcome string `json:"outcome"`
}

// prepareRequest is the `prepare` admission of one subagent call as an
// execution. Owner is the harness instance issuing it, for execution ownership
// and lease renewal. Model is the provider/model the delegation runs;
// PreviousModel is the effective native model before an override; SeatReason and
// Substitute declare a seat restoration (PR-CRW-13); UserConfirmed carries the
// user's approval. AuthorKeys distinguishes an absent list (no gates) from an
// empty one, which a verifier preparation refuses.
type prepareRequest struct {
	unitRequest
	Dispatch      string           `json:"dispatch"`
	Agent         string           `json:"agent"`
	Caller        string           `json:"caller"`
	Owner         string           `json:"owner"`
	Child         string           `json:"child"`
	CreatedAt     int64            `json:"created_at"`
	AuthorKeys    []vfs.BindingKey `json:"author_keys"`
	Model         string           `json:"model"`
	PreviousModel string           `json:"previous_model"`
	SeatReason    string           `json:"seat_reason"`
	Substitute    bool             `json:"substitute"`
	UserConfirmed bool             `json:"user_confirmed"`
	// Rationale is the orchestrator's short reason for the dispatch (PR-DAG-MUT-5).
	Rationale string `json:"rationale"`
}

// inputsRequest declares what a unit consumes. Units are the producer units an
// inputs declaration consumes.
type inputsRequest struct {
	unitRequest
	ResultIDs []int64  `json:"result_ids"`
	Units     []string `json:"units"`
}

func (r *inputsRequest) normalizeUnits() {
	r.unitRequest.normalizeUnits()
	normalizeNames(r.Units)
}

// attachChildRequest links a native child session to its execution: by dispatch
// when the host knows it, else by the unit, agent and caller it proposes.
type attachChildRequest struct {
	unitRequest
	Dispatch  string `json:"dispatch"`
	Attempt   string `json:"attempt"`
	Child     string `json:"child"`
	Agent     string `json:"agent"`
	Caller    string `json:"caller"`
	CreatedAt int64  `json:"created_at"`
}

// deliverRequest is a child's delivery of result entries. Blocker marks a
// delivery whose entries record a blocker (PR-HAR-38).
type deliverRequest struct {
	Child     string  `json:"child"`
	Agent     string  `json:"agent"`
	Dispatch  string  `json:"dispatch"`
	Attempt   string  `json:"attempt"`
	ResultIDs []int64 `json:"result_ids"`
	Blocker   bool    `json:"blocker"`
}

// leaseRequest renews the lease of the harness instance Owner.
type leaseRequest struct {
	Owner string `json:"owner"`
}

// commitRequest declares a plan version.
type commitRequest struct {
	Session     string              `json:"session"`
	Version     string              `json:"version"`
	BaseVersion string              `json:"base_version"`
	Plan        []protocol.PlanUnit `json:"plan"`
	Withdrawals []string            `json:"withdrawals"`
	QARound     *history.QARound    `json:"qa_round"`
	// Rationale is the orchestrator's short reason for a revision (PR-DAG-MUT-5);
	// a baseline commitment records none.
	Rationale string `json:"rationale"`
	// Origin "user" marks a revision the user directed (PR-DAG-MUT-5).
	Origin string `json:"origin"`
}

// normalizeUnits spells a plan's units and prerequisites, a QA round's members
// and the withdrawals.
func (r *commitRequest) normalizeUnits() {
	normalizeNames(r.Withdrawals)
	for i := range r.Plan {
		r.Plan[i].Unit = history.NormalizeUnitName(r.Plan[i].Unit)
		normalizeNames(r.Plan[i].Prerequisites)
	}
	if r.QARound != nil {
		normalizeNames(r.QARound.Units)
	}
}

// validateSwitchRequest is what the check before a switch reads. Requirements
// are the entry IDs a switch declares for the lent session; an empty list states
// that nothing useful exists (CTX-6), an absent one is refused.
type validateSwitchRequest struct {
	Session      string  `json:"session"`
	Agent        string  `json:"agent"`
	Requirements []int64 `json:"requirements"`
}

// switchRequest lends the interface to the Child session.
type switchRequest struct {
	validateSwitchRequest
	Child string `json:"child"`
}

// validateHandoffRequest is the negotiated result a handoff carries; the check
// before a handoff reads exactly this.
type validateHandoffRequest struct {
	Session           string   `json:"session"`
	Child             string   `json:"child"`
	Result            string   `json:"result"`
	AdditionalContext string   `json:"additional_context"`
	ExtraArtifacts    []string `json:"extra_artifacts"`
	ResultIDs         []int64  `json:"result_ids"`
}

// handoffRequest returns the interface from Child; Agent is the specialist
// the notice names as the one returning it.
type handoffRequest struct {
	validateHandoffRequest
	Agent string `json:"agent"`
}

// abortRequest aborts a switch. Without Session, Child names the session the
// user is in: a lent session aborts itself, a convening session its current
// holder. Origin tells who aborts (user or harness).
type abortRequest struct {
	Session  string `json:"session"`
	Child    string `json:"child"`
	Evidence string `json:"evidence"`
	Origin   string `json:"origin"`
}

// deletedSessionRequest reports a native session that was deleted.
type deletedSessionRequest struct {
	Child string `json:"child"`
}

// resultsRequest checks the entries a top-level agent delivers.
type resultsRequest struct {
	Session   string  `json:"session"`
	ResultIDs []int64 `json:"result_ids"`
}

// contestRequest contests a unit attempt; an empty Attempt names the current one.
type contestRequest struct {
	unitRequest
	Attempt string `json:"attempt"`
}

// recoveryRequest declares a recovery scope for a unit.
type recoveryRequest struct {
	unitRequest
	Objective string   `json:"objective"`
	Result    string   `json:"result"`
	Scope     []string `json:"scope"`
	Actions   int      `json:"actions"`
	Attempts  int      `json:"attempts"`
}

func (r *recoveryRequest) normalizeUnits() {
	r.unitRequest.normalizeUnits()
	normalizeNames(r.Scope)
}

// recoveredRequest closes a recovery with its evidence.
type recoveredRequest struct {
	unitRequest
	Objective string `json:"objective"`
	Evidence  string `json:"evidence"`
	Pass      bool   `json:"pass"`
}

// restoreRequest restores the objective's pre-recovery state.
type restoreRequest struct {
	Session   string `json:"session"`
	Objective string `json:"objective"`
}

// validateExceptionRequest is what the check before an exception reads: the
// session whose bound it raises, the bound, and the objective it applies to. An
// exception belongs to the session, never to a work unit.
type validateExceptionRequest struct {
	Session   string `json:"session"`
	Bound     string `json:"bound"`
	Objective string `json:"objective"`
}

// exceptionRequest is a user exception to a budget bound, with its finite
// allowance.
type exceptionRequest struct {
	validateExceptionRequest
	Allowance int `json:"allowance"`
}

// activityRequest names a direct activity of a root session; it is the whole
// request of activity_unmonitored.
type activityRequest struct {
	Session    string `json:"session"`
	ActivityID string `json:"activity_id"`
}

// activityStartRequest starts an activity captured by the harness instance Owner.
type activityStartRequest struct {
	activityRequest
	Owner string `json:"owner"`
}

// activityFinishRequest finishes an activity with its Outcome.
type activityFinishRequest struct {
	activityRequest
	Outcome string `json:"outcome"`
}

// Dispatch queries.

// resolveRequest asks which execution or held root a native session belongs to.
type resolveRequest struct {
	Child string `json:"child"`
	Agent string `json:"agent"`
}

// executionRequest asks for one execution: by Dispatch, else the unit's own.
type executionRequest struct {
	unitRequest
	Dispatch string `json:"dispatch"`
}

// interlocutorRequest asks who holds the interface of a root session.
type interlocutorRequest struct {
	Session string `json:"session"`
}

// GC cycle requests.

// cycleHeader is a GC cycle request's header: the calling session, which every
// action but status reads, joins the shared header.
type cycleHeader struct {
	requestHeader
	Session string `json:"session"`
}

// cycleLaneRequest attaches a lane child to the cycle Event (empty: the current one).
type cycleLaneRequest struct {
	Event string `json:"event"`
	Child string `json:"child"`
	Role  string `json:"role"`
	Owner string `json:"owner"`
}

// cyclePromptRequest claims the prompt of a lane child for the cycle's Phase.
type cyclePromptRequest struct {
	Event string   `json:"event"`
	Phase gc.Phase `json:"phase"`
	Child string   `json:"child"`
	Owner string   `json:"owner"`
}

// cycleAbortRequest is the contract of abort and recover. Stopped are the exact
// lane sessions the host terminated.
type cycleAbortRequest struct {
	Event    string     `json:"event"`
	Evidence string     `json:"evidence"`
	Stopped  []laneStop `json:"stopped"`
}

// cycleInvestigationRequest records the collector's finding outcome.
type cycleInvestigationRequest struct {
	Finding  string                  `json:"finding"`
	Outcome  gc.InvestigationOutcome `json:"outcome"`
	Class    string                  `json:"class"`
	Evidence string                  `json:"evidence"`
}

// cycleVerdictRequest is the verifier's verdict over the delta.
type cycleVerdictRequest struct {
	Evidence string `json:"evidence"`
	Pass     bool   `json:"pass"`
}
