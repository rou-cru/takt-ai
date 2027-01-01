package main

import (
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// The requests below are the harness IPC of `takt-ai vfs <command>`. Every
// command reads the shared header from the request JSON, and the command's
// handler then decodes its own request type from the same raw JSON (handle):
// that type is the command's contract. A field the type does not declare is not
// part of the contract and is ignored.

// vfsHeader is what every request-driven vfs command carries: the caller block,
// delivered by the harness on every command, never by a model (the root
// session, the host session running the tool, the host-delivered agent and the
// unit that session executes; a claim command names its target unit in
// WorkUnitID instead), and the repair approval a mutating command consumes
// before it runs (admitRepair). CycleID and MandateClass are GC maintenance
// attribution, refused on this transport (validateVFSRequest).
type vfsHeader struct {
	Repair         *vfs.RepairApproval `json:"repair"`
	SessionID      string              `json:"session_id"`
	CallerSession  string              `json:"caller_session"`
	CallerAgent    string              `json:"caller_agent"`
	CallerDispatch string              `json:"caller_dispatch"`
	CallerAttempt  string              `json:"caller_attempt"`
	WorkUnitID     string              `json:"work_unit_id"`
	CycleID        string              `json:"cycle_id"`
	MandateClass   string              `json:"mandate_class"`
}

// fromOrchestrator reports that the request is the orchestrator's own call, on
// its own root session, not a specialist's.
func (h vfsHeader) fromOrchestrator() bool {
	return h.CallerAgent == vfs.OrchestratorInstance && h.CallerSession == h.SessionID
}

// caller is the caller block of the request.
func (h vfsHeader) caller() vfs.Caller {
	return vfs.Caller{Dispatch: h.CallerDispatch, AttemptID: h.CallerAttempt, SessionID: h.SessionID, HostSession: h.CallerSession, Agent: vfs.AgentID(h.CallerAgent), WorkUnitID: h.WorkUnitID}
}

// vfsCall is what one vfs command runs against; raw is the request JSON the
// command decodes its own contract from.
type vfsCall struct {
	fs     *vfs.FS
	state  string
	header vfsHeader
	caller vfs.Caller
	raw    []byte
}

func (c vfsCall) rawRequest() []byte { return c.raw }

// assignRequest names a claim's target: its agent and specialist, the scope it
// reserves, the selectors it may read beyond its own claim and, to hand
// existing work to the target, the author key of that work. The target unit is
// the header's WorkUnitID.
type assignRequest struct {
	AgentID    string         `json:"agent_id"`
	Specialist string         `json:"specialist"`
	Scope      []string       `json:"scope"`
	Reads      []string       `json:"reads"`
	AuthorKey  vfs.BindingKey `json:"author_key"`
}

// releaseRequest names the claim to release.
type releaseRequest struct {
	ClaimKey vfs.BindingKey `json:"key"`
}

// bindRequest declares the scope an author binds and the governing invariants,
// in precedence order: memory references (vfs.MemoryInvariant) and workspace
// paths. A bind that joins an open attempt inherits that attempt's set.
// AuthorKey, when given, is the binding the author expects to be answered with.
type bindRequest struct {
	Scope      []string         `json:"scope"`
	Invariants vfs.InvariantSet `json:"invariants"`
	AuthorKey  vfs.BindingKey   `json:"author_key"`
}

// operationRequest is one op. AuthorKey names the binding it acts through.
type operationRequest struct {
	CallID    string         `json:"call_id"`
	Action    string         `json:"action"`
	Path      string         `json:"path"`
	Content   string         `json:"content"`
	AuthorKey vfs.BindingKey `json:"author_key"`
}

// verifyRequest is a judge's verdict over the author's work named by AuthorKey.
type verifyRequest struct {
	CallID    string         `json:"call_id"`
	AuthorKey vfs.BindingKey `json:"author_key"`
	Pass      bool           `json:"pass"`
	Finding   string         `json:"finding"`
}

// discardRequest names the work to discard.
type discardRequest struct {
	AuthorKey vfs.BindingKey `json:"author_key"`
}

// consolidateRequest names the work to consolidate. AcceptFailing carries the
// user's explicit acceptance to consolidate work a current verdict failed, for
// exactly the staged state AcceptedRevision and AcceptedHash name: the one the
// failing-verdict refusal returned.
type consolidateRequest struct {
	AuthorKey        vfs.BindingKey `json:"author_key"`
	Checkpoint       string         `json:"checkpoint"`
	AcceptFailing    bool           `json:"accept_failing"`
	AcceptedRevision uint64         `json:"accepted_revision"`
	AcceptedHash     string         `json:"accepted_hash"`
}

// pathGuardRequest asks whether the caller may perform Action on Resources.
type pathGuardRequest struct {
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
}

// inspectionStartRequest reserves a native inspection call.
type inspectionStartRequest struct {
	CallID string `json:"call_id"`
	Tool   string `json:"tool"`
	Path   string `json:"path"`
}

// callRequest is the whole request of the commands that act on one call:
// native-inspection-end, shell-release and shell-complete.
type callRequest struct {
	CallID string `json:"call_id"`
}

// shellContinueRequest advances the call's shell plan to Phase.
type shellContinueRequest struct {
	callRequest
	Phase string `json:"phase"`
}

// shellPrepareRequest asks for the sandbox plan of the exact Command the plan
// and any approval identify; ToolCallID is the host's id of the call.
type shellPrepareRequest struct {
	callRequest
	Command    string `json:"command"`
	ToolCallID string `json:"tool_call_id"`
	Workdir    string `json:"workdir"`
}
