package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/rou-cru/takt-ai/takt/catalog"
	protocol "github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// dispatchWait bounds every memory-service and host call of one dispatch
// command. The command holds the workspace lock while it makes them, so the
// bound stays below the wait other commands give that lock (STR-16).
const dispatchWait = 10 * time.Second

// Prompt registry IDs of the refusals and notices the dispatch command renders
// for the orchestrator.
const (
	dispatchNoticeAbortEvidenceSessionEnded              = "interlocutor.abort_evidence_session_ended"
	dispatchNoticeAbortFromSuffix                        = "interlocutor.abort_from_suffix"
	dispatchNoticeReturnNotice                           = "interlocutor.return_notice"
	dispatchRefusalAttachAmbiguousChild                  = "refusal.cli.dispatch.attach_ambiguous_child"
	dispatchRefusalAttachStaleAttempt                    = "refusal.cli.dispatch.attach_stale_attempt"
	dispatchRefusalCallDeadline                          = "refusal.cli.dispatch.call_deadline"
	dispatchRefusalExecutionIdentityMismatch             = "refusal.cli.dispatch.execution_identity_mismatch"
	dispatchRefusalExecutionSeatMismatch                 = "refusal.cli.dispatch.execution_seat_mismatch"
	dispatchRefusalExecutionStaleDispatch                = "refusal.cli.dispatch.execution_stale_dispatch"
	dispatchRefusalInputsChangedDuringPrepare            = "refusal.cli.dispatch.inputs_changed_during_prepare"
	dispatchRefusalInputsInvalid                         = "refusal.cli.dispatch.inputs_invalid"
	dispatchRefusalInputsMemoryRetry                     = "refusal.cli.dispatch.inputs_memory_retry"
	dispatchRefusalInputsMissingEntries                  = "refusal.cli.dispatch.inputs_missing_entries"
	dispatchRefusalInputsUnitRequired                    = "refusal.cli.dispatch.inputs_unit_required"
	dispatchRefusalLaunchUnresolved                      = "refusal.cli.dispatch.launch_unresolved"
	dispatchRefusalMissingHostIdentity                   = "refusal.cli.dispatch.missing_host_identity"
	dispatchRefusalNotRunningUnit                        = "refusal.cli.dispatch.not_running_unit"
	dispatchRefusalPrepareCompensatedContinuation        = "refusal.cli.dispatch.prepare_compensated_continuation"
	dispatchRefusalPrepareCompensationFailedContinuation = "refusal.cli.dispatch.prepare_compensation_failed_continuation"
	dispatchRefusalPrepareRefused                        = "refusal.cli.dispatch.prepare_refused"
	dispatchRefusalRecycledPm                            = "refusal.cli.dispatch.recycled_pm"
	dispatchRefusalSwitchBindFailed                      = "refusal.cli.dispatch.switch_bind_failed"
	dispatchRefusalSwitchMemoryUnavailable               = "refusal.cli.dispatch.switch_memory_unavailable"
	dispatchRefusalSwitchRequirementsInvalid             = "refusal.cli.dispatch.switch_requirements_invalid"
	dispatchRefusalSwitchRequirementsMissing             = "refusal.cli.dispatch.switch_requirements_missing"
	dispatchRefusalUnblockedContinuation                 = "refusal.cli.dispatch.unblocked_continuation"
	dispatchRefusalDeliverResultNoDelegation             = "refusal.vfs.deliver_result_no_delegation"
	dispatchRefusalDispatchAbandonChildChanged           = "refusal.vfs.dispatch_abandon_child_changed"
	dispatchRefusalDispatchAbandonUnknown                = "refusal.vfs.dispatch_abandon_unknown"
)

// JSON keys of the dispatch command's answers.
const (
	dispatchKeyAborted            = "aborted"
	dispatchKeySettled            = "settled"
	dispatchKeyHolder             = "holder"
	dispatchKeyRoot               = "root"
	dispatchKeyInputs             = "inputs"
	dispatchKeyUndelivered        = "undelivered"
	dispatchKeyExecution          = "execution"
	dispatchKeyLaunchable         = "launchable"
	dispatchKeyResultIDs          = "result_ids"
	dispatchKeyExecutions         = "executions"
	dispatchKeyOrphaned           = "orphaned"
	dispatchKeyActivities         = "activities"
	dispatchKeyOrphanedActivities = "orphaned_activities"
)

// boundedRefusal refuses a failed command whose calls outran dispatchWait with
// the call that continues it, so a stuck service never holds the workspace
// unbounded. The context decides, not the error: a client may report the
// expiry in its own words.
func boundedRefusal(ctx context.Context, e error) error {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return e
	}
	return wrappedRefusal{
		msg: prompts.Default().MustRender(dispatchRefusalCallDeadline, map[string]string{
			prompts.VarSeconds: strconv.Itoa(int(dispatchWait.Seconds())),
		}),
		err: e,
	}
}

// memoryAdmin connects to the admin path of the running memory service; it never
// starts the owner (PR-MSV-35), so an absent service surfaces as unreachable.
func memoryAdmin(ctx context.Context) (*memory.Admin, error) {
	dir, err := memory.ResolveDir()
	if err != nil {
		return nil, err
	}
	return memory.DialAdmin(ctx, dir)
}

// checkMemory is the harness's one entry validator over its own admin connection.
func checkMemory(ctx context.Context, ids []int64, rule memory.Rule) (_ memory.DescribeResult, err error) {
	admin, err := memoryAdmin(ctx)
	if err != nil {
		return memory.DescribeResult{}, err
	}
	defer func() { err = errors.Join(err, admin.Close()) }()
	return memory.Validate(ctx, admin, ids, rule)
}

// currentMemory carries entry IDs forward to their current versions over the harness's admin connection.
func currentMemory(ctx context.Context, ids []int64) (_ []int64, _ memory.DescribeResult, err error) {
	admin, err := memoryAdmin(ctx)
	if err != nil {
		return nil, memory.DescribeResult{}, err
	}
	defer func() { err = errors.Join(err, admin.Close()) }()
	return memory.Current(ctx, admin, ids)
}

// journalRef is the Action Journal position an execution-history entry is
// recorded against; empty while the journal is empty.
func journalRef(entries []vfs.JournalEntry) string {
	if len(entries) == 0 {
		return model.Empty
	}
	return entries[len(entries)-1].Ref()
}

// interlocutorReturn is what the harness delivers when the interface comes
// back: the four-field envelope, the lent session, and for an abort its root. Notice is the text the
// convening agent reads, so every host relays the same words.
type interlocutorReturn struct {
	Envelope protocol.Envelope `json:"envelope"`
	Child    string            `json:"child,omitempty"`
	Root     string            `json:"root,omitempty"`
	Notice   string            `json:"notice"`
}

// withNotice words the return for the convening agent.
func (r interlocutorReturn) withNotice(from string) (interlocutorReturn, error) {
	envelope, e := json.MarshalIndent(r.Envelope, model.Empty, model.JSONIndent)
	if e != nil {
		return r, e
	}
	r.Notice, e = prompts.Default().Render(dispatchNoticeReturnNotice, map[string]string{
		prompts.VarFrom:     from,
		prompts.VarEnvelope: string(envelope),
	})
	return r, e
}

// handoffOutcome is the negotiated result a handoff request carries.
func handoffOutcome(r validateHandoffRequest) protocol.HandoffOutcome {
	return protocol.HandoffOutcome{Result: r.Result, AdditionalContext: r.AdditionalContext, ExtraArtifacts: r.ExtraArtifacts, ResultIDs: r.ResultIDs}
}

// handoffReturn assembles the handoff envelope, whose memory entry IDs
// BuildHandoffEnvelope validates.
func handoffReturn(ctx context.Context, h *history.History, ref string, r handoffRequest) (any, error) {
	envelope, e := protocol.BuildHandoffEnvelope(ctx, h, ref, checkMemory, r.Session, r.Child, handoffOutcome(r.validateHandoffRequest))
	if e != nil {
		return nil, e
	}
	return interlocutorReturn{Envelope: envelope, Child: r.Child}.withNotice(r.Agent)
}

// abortReturn assembles the synthesized abort envelope. Without
// r.Session, r.Child names the session the user is in: a lent session aborts
// itself, a convening session its current holder.
func abortReturn(h *history.History, ref string, r abortRequest) (interlocutorReturn, error) {
	if r.Session == model.Empty {
		if root, held := h.Project().HeldRoot(r.Child); held {
			r.Session = root
		} else {
			r.Session, r.Child = r.Child, model.Empty
		}
	}
	holder := protocol.CurrentAgent(h, r.Session)
	envelope, child, e := protocol.BuildAbortEnvelope(h, ref, r.Session, r.Child, r.Evidence, r.Origin)
	if e != nil {
		return interlocutorReturn{}, e
	}
	from := prompts.Default().MustRender(dispatchNoticeAbortFromSuffix, map[string]string{prompts.VarHolder: holder})
	return interlocutorReturn{Envelope: envelope, Child: child, Root: r.Session}.withNotice(from)
}

// abortDeletedHolder aborts the root the deleted session currently holds, as a
// harness-origin abort_switch would, and reports whether it held one.
func abortDeletedHolder(h *history.History, ref string, r deletedSessionRequest) (any, error) {
	root, held := h.Project().HeldRoot(r.Child)
	if !held {
		return map[string]any{dispatchKeyAborted: false}, nil
	}
	abort := abortRequest{Session: root, Child: r.Child, Evidence: prompts.Default().MustRender(dispatchNoticeAbortEvidenceSessionEnded, nil), Origin: protocol.OriginHarness}
	out, e := abortReturn(h, ref, abort)
	if e != nil {
		return nil, e
	}
	return out, nil
}

// cleanupError wraps a post-commit scratch cleanup failure so runDispatch
// reports it as a warning on stderr while returning the committed disposition.
type cleanupError struct{ err error }

func (e cleanupError) Error() string { return e.err.Error() }
func (e cleanupError) Unwrap() error { return e.err }

func wrapCleanup(err error) error {
	if err == nil {
		return nil
	}
	return cleanupError{err: err}
}

// acknowledged answers a dispatch action that has nothing to report beyond its success.
var acknowledged = struct {
	OK bool `json:"ok"`
}{true}

// admitUnit admits ordinary work.
func admitUnit(h *history.History, entries []vfs.JournalEntry, req protocol.AdmissionRequest) error {
	unit, _ := h.Project().Unit(req.Session, req.Event)
	// A repeated host call yields its recorded disposition; a new dispatch
	// of the same unit is a retry, not another copy of this admission.
	repeated := unit.State != model.Empty && unit.State != history.StatePlanned &&
		(req.Dispatch == model.Empty || unit.Dispatch == req.Dispatch)
	if repeated {
		return nil
	}
	p, e := catalog.LoadAdmissionPolicy()
	if e != nil {
		return e
	}
	return protocol.Admit(h, p, journalRef(entries), req)
}

// finishUnit finishes ordinary work.
func finishUnit(fs *vfs.FS, h *history.History, entries []vfs.JournalEntry, r controlRequest) (any, error) {
	p := h.Project()
	unit, _ := p.Unit(r.Session, r.Event)
	if unit.State != history.StateInFlight || (r.Dispatch != model.Empty && unit.Dispatch != r.Dispatch) || (r.Attempt != model.Empty && unit.AttemptID != r.Attempt) {
		return acknowledged, nil
	}
	// Settling follows an exact host observation of this dispatch and
	// attempt, whichever harness instance relays it; a repeat is a no-op.
	if err := fs.CancelPreparedDelegation(r.Session, r.Event, unit.AttemptID); err != nil {
		return nil, err
	}
	if err := protocol.Finish(h, journalRef(entries), r.Event, r.Session); err != nil {
		return nil, err
	}
	if d, ok := p.Executions[unit.Dispatch]; ok {
		return acknowledged, wrapCleanup(fs.DropSessionScratch(d.Child))
	}
	return acknowledged, nil
}

// unitExecution is the calling root's ordinary execution of unit
// (already normalized) that an abandonment names: the unsettled one first,
// else its latest. The host resolves it before stopping its child, so the
// abandonment then acts on that exact dispatch.
func unitExecution(p history.Projection, root, unit string) (history.Execution, error) {
	var target history.Execution
	found := false
	for _, d := range p.Executions {
		if d.Root != root || d.Unit != unit || d.Cycle != model.Empty {
			continue
		}
		switch {
		case !found, target.Settled && !d.Settled, target.Settled == d.Settled && d.Seq > target.Seq:
			target, found = d, true
		}
	}
	if !found {
		return target, errors.New(prompts.Default().MustRender(dispatchRefusalDispatchAbandonUnknown, map[string]string{
			prompts.VarUnit: unit,
		}))
	}
	return target, nil
}

// executionStatus exposes the unit's existing cancellation and launch facts
// only to its own attempt. No second persisted cancellation flag or queue.
type executionStatus struct {
	history.Execution
	Cancelling    bool     `json:"cancelling,omitempty"`
	PendingLaunch bool     `json:"pending_launch,omitempty"`
	Identity      []string `json:"identity,omitempty"`
}

func statusOf(p history.Projection, d history.Execution) executionStatus {
	status := executionStatus{Execution: d}
	u, _ := p.Unit(d.Root, d.Unit)
	if !d.Settled && u.State == history.StateInFlight && u.Dispatch == d.Dispatch && u.AttemptID == d.Attempt {
		_, recovery := p.Budgets(d.Root).Scope(d.Unit)
		status.Cancelling = u.CancelRequested || recovery.Backtracked
		status.PendingLaunch = !u.Launched
	}
	return status
}

func controlledExecution(p history.Projection, r controlRequest) (history.Execution, history.Unit, bool, error) {
	d, ok := p.Executions[r.Dispatch]
	if !ok || d.Cycle != model.Empty || d.Root != r.Session || d.Unit != r.Event || d.Attempt != r.Attempt {
		return history.Execution{}, history.Unit{}, false, errors.New(prompts.Default().MustRender(dispatchRefusalDispatchAbandonUnknown, map[string]string{prompts.VarUnit: r.Event}))
	}
	if d.Settled {
		return d, history.Unit{}, true, nil
	}
	u, _ := p.Unit(d.Root, d.Unit)
	if u.State != history.StateInFlight || u.Dispatch != d.Dispatch || u.AttemptID != d.Attempt {
		return history.Execution{}, history.Unit{}, false, errors.New(prompts.Default().MustRender(dispatchRefusalExecutionStaleDispatch, nil))
	}
	return d, u, false, nil
}

// quiescentChild serializes native stop mutations and the final job check
// under the workspace lock without holding that lock across an idle wait.
func quiescentChild(ctx context.Context, workspace string, d history.Execution, outcome string, stop bool) (bool, error) {
	if d.Child == model.Empty {
		if !stop && (!d.Ready || outcome == model.IPCOutcomeNonstart) {
			return true, nil
		}
		return false, errors.New(prompts.Default().MustRender(dispatchRefusalLaunchUnresolved, nil))
	}
	if !stop && outcome != model.IPCOutcomeIdle && outcome != model.IPCOutcomeAbsent {
		return false, errors.New(texts.DispatchAwaitChildQuiescent)
	}
	ctx, cancel := context.WithTimeout(ctx, opencodeapi.DefaultTimeout)
	defer cancel()
	running, err := opencodeapi.New(opencodeapi.WithDir(workspace)).DelegationJobs(ctx, os.Getppid(), d.Caller, d.Child, outcome == model.IPCOutcomeAbsent, stop)
	if err != nil {
		return false, err
	}
	return !stop && !running, nil
}

// controlExecution pins all effects to the host invocation, even when the
// same unit (or a blocked child session) is reused while a wait is pending.
func controlExecution(ctx context.Context, fs *vfs.FS, h *history.History, entries []vfs.JournalEntry, workspace, action string, r controlRequest) (any, error) {
	p := h.Project()
	d, u, settled, err := controlledExecution(p, r)
	if err != nil {
		return nil, err
	}
	if settled {
		return map[string]bool{keyOK: true, dispatchKeySettled: true}, nil
	}
	if action == model.IPCActionCancel {
		if !u.CancelRequested {
			return acknowledged, protocol.Record(h, journalRef(entries), d.Unit, d.Root, history.KindCancelRequested)
		}
		return acknowledged, nil
	}
	if d.Child != r.Child {
		return nil, errors.New(prompts.Default().MustRender(dispatchRefusalDispatchAbandonChildChanged, map[string]string{prompts.VarUnit: d.Unit, prompts.VarSession: d.Child}))
	}
	stop := action == model.IPCActionInterrupt
	if (stop || action == model.IPCActionAbandon) && !statusOf(p, d).Cancelling {
		return nil, errors.New(texts.DispatchStopRequiresCancellation)
	}
	quiescent, err := quiescentChild(ctx, workspace, d, r.Outcome, stop)
	if err != nil {
		return nil, err
	}
	if !quiescent {
		return acknowledged, nil
	}
	return finishUnit(fs, h, entries, r)
}

// openStores opens the VFS and the execution history of one harness
// invocation; closing releases both, the history first.
func openStores(workspace, state string) (fs *vfs.FS, h *history.History, closeStores func() error, err error) {
	if fs, err = vfs.Open(workspace, state); err != nil {
		return nil, nil, nil, err
	}
	if h, err = history.Open(state); err != nil {
		return nil, nil, nil, errors.Join(err, fs.Close())
	}
	return fs, h, func() error { return errors.Join(h.Close(), fs.Close()) }, nil
}

// parseDispatchFlags reads the dispatch flags and resolves the private state.
func parseDispatchFlags(args []string, stderr io.Writer) (workspace, state string, body []byte, err error) {
	flags := flag.NewFlagSet(model.IPCCommandDispatch, flag.ContinueOnError)
	flags.SetOutput(stderr)
	workspaceFlag := flags.String(model.FlagWorkspace, model.Empty, texts.FlagWorkspaceUsage)
	stateFlag := flags.String(model.IPCFlagState, model.Empty, stateFlagUsage)
	raw := flags.String(model.IPCFlagRequest, model.Empty, texts.FlagRequestUsage)
	if err = flags.Parse(args); err != nil {
		return model.Empty, model.Empty, nil, err
	}
	if *workspaceFlag == model.Empty || *raw == model.Empty || flags.NArg() != 0 {
		return model.Empty, model.Empty, nil, errors.New(texts.DispatchFlagsRequired)
	}
	state, err = resolveStateDir(*workspaceFlag, *stateFlag)
	return *workspaceFlag, state, []byte(*raw), err
}

// readDispatchRequest decodes a dispatch request's header and checks that it
// names a dispatch action. A lifecycle action also yields the unit it
// addresses, to report the state it leaves.
func readDispatchRequest(body []byte) (req requestHeader, unit unitRequest, err error) {
	if req, err = decodeRequest[requestHeader](body); err != nil {
		return req, unit, err
	}
	if _, ordinary := dispatchHandlers[req.Action]; !ordinary && !queryActions[req.Action] {
		return req, unit, fmt.Errorf(texts.DispatchNotDispatchActionFmt, req.Action)
	}
	if lifecycleActions[req.Action] {
		unit, err = decodeRequest[unitRequest](body)
	}
	return req, unit, err
}

// refuseDispatch answers a failed dispatch action: the repair the store still
// requires, a coded refusal, or the error itself.
func refuseDispatch(ctx context.Context, stdout io.Writer, fs *vfs.FS, e error) error {
	if handled, err := refuseForRecovery(stdout, fs); handled {
		return err
	}
	if code := dispatchErrorCode(e); code != model.Empty {
		return json.NewEncoder(stdout).Encode(refusal{Error: e.Error(), ErrorCode: code})
	}
	return boundedRefusal(ctx, e)
}

// runDispatch admits and drives ordinary crew work through the execution
// history.
func runDispatch(args []string, stdout, stderr io.Writer) (err error) {
	workspace, state, body, err := parseDispatchFlags(args, stderr)
	if err != nil {
		return err
	}
	req, unit, err := readDispatchRequest(body)
	if err != nil {
		return err
	}
	fs, h, closeStores, err := openStores(workspace, state)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeStores()) }()
	if !queryActions[req.Action] {
		if handled, err := admitRepair(stdout, fs, &req.Repair, true); handled {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), dispatchWait)
	defer cancel()
	if out, query, queryErr := executionQuery(ctx, h, req.Action, body); query {
		if queryErr != nil {
			return boundedRefusal(ctx, queryErr)
		}
		return json.NewEncoder(stdout).Encode(out)
	}
	before, _ := h.Project().Unit(unit.Session, unit.Event)
	from := before.State
	result, e := coordinate(ctx, fs, h, workspace, req.Action, body)
	var cleanErr cleanupError
	if e != nil {
		if !errors.As(e, &cleanErr) {
			return refuseDispatch(ctx, stdout, fs, e)
		}
		_, _ = fmt.Fprintln(stderr, cleanErr)
	}
	// A unit transition reports the states it moved between and the slots now
	// held, which only the history knows, so the plugin's telemetry invents neither.
	if lifecycleActions[req.Action] {
		after := h.Project()
		now, _ := after.Unit(unit.Session, unit.Event)
		result = lifecycleResponse{true, after.InFlight(), from, now.State}
	}
	return json.NewEncoder(stdout).Encode(result)
}

// staleDispatch reports whether dispatch names a host delegation that no longer
// holds its unit: a later attempt admitted under another dispatch is not that
// delegation's to mark uncertain or reconcile.
func staleDispatch(h *history.History, session, unit, dispatch string) bool {
	if dispatch == model.Empty {
		return false
	}
	u, _ := h.Project().Unit(session, unit)
	return u.State != history.StateInFlight || u.Dispatch != dispatch
}

// lifecycleActions are the dispatch actions that move a work unit between states.
var lifecycleActions = map[action]bool{model.IPCActionLaunch: true, model.IPCActionFinish: true}

// lifecycleResponse is the transition a lifecycle action recorded.
type lifecycleResponse struct {
	OK        bool          `json:"ok"`
	InFlight  int           `json:"in_flight"`
	FromState history.State `json:"from_state"`
	ToState   history.State `json:"to_state"`
}

// commitResponse acknowledges a plan commitment with the resulting DAG status.
type commitResponse struct {
	OK bool `json:"ok"`
	protocol.PlanStatus
}

// dispatchErrorCode maps typed dispatch refusals to IPC error codes.
func dispatchErrorCode(err error) string {
	switch {
	case errors.Is(err, protocol.ErrUnprovenModel):
		return model.IPCErrorSeatUnprovenModel
	case errors.Is(err, vfs.ErrMissingClaim):
		return model.IPCErrorMissingClaim
	default:
		return model.Empty
	}
}

// queryActions only read the history, so no pending repair stands before them.
var queryActions = map[action]bool{model.IPCActionResolve: true, model.IPCActionExecution: true, model.IPCActionExecutions: true, model.IPCActionPlanStatus: true, model.IPCActionInterlocutor: true, model.IPCActionValidateHandoff: true, model.IPCActionValidateSwitch: true, model.IPCActionValidateException: true}

// Execution queries observe history only, and answer about ordinary
// executions alone: a maintenance lane is never the crew's.
func executionQuery(ctx context.Context, h *history.History, name action, raw []byte) (any, bool, error) {
	switch name {
	case model.IPCActionResolve:
		r, err := decodeRequest[resolveRequest](raw)
		if err != nil {
			return nil, true, err
		}
		out, err := resolveExecution(h, r.Child, r.Agent)
		return out, true, err
	case model.IPCActionExecution:
		r, err := decodeRequest[executionRequest](raw)
		if err != nil {
			return nil, true, err
		}
		p := h.Project()
		if r.Dispatch == model.Empty {
			d, err := unitExecution(p, r.Session, r.Event)
			return statusOf(p, d), true, err
		}
		d, ok := p.Executions[r.Dispatch]
		if !ok || d.Cycle != model.Empty {
			return nil, true, nil
		}
		return statusOf(p, d), true, nil
	case model.IPCActionExecutions:
		return listExecutions(h, time.Now()), true, nil
	case model.IPCActionPlanStatus:
		r, err := decodeRequest[interlocutorRequest](raw)
		if err != nil {
			return nil, true, err
		}
		p, err := catalog.LoadAdmissionPolicy()
		if err != nil {
			return nil, true, err
		}
		return protocol.Status(h.Project(), len(h.Entries()), p, r.Session), true, nil
	case model.IPCActionInterlocutor:
		r, err := decodeRequest[interlocutorRequest](raw)
		if err != nil {
			return nil, true, err
		}
		// The holder fact for the root session, from its owner.
		return map[string]string{dispatchKeyHolder: protocol.CurrentHolder(h, r.Session)}, true, nil
	}
	if validate, ok := validations[name]; ok {
		return nil, true, validate(ctx, h, raw)
	}
	return nil, false, nil
}

// validations are the validation-only actions: each runs the checks its committing
// action runs and records nothing, so the user is asked only about a request that
// will be accepted (PR-HAR-23).
var validations = map[action]func(context.Context, *history.History, []byte) error{
	model.IPCActionValidateHandoff: func(ctx context.Context, h *history.History, raw []byte) error {
		r, err := decodeRequest[validateHandoffRequest](raw)
		if err != nil {
			return err
		}
		return protocol.ValidateHandoff(ctx, h, checkMemory, r.Session, r.Child, handoffOutcome(r))
	},
	model.IPCActionValidateSwitch: func(ctx context.Context, h *history.History, raw []byte) error {
		r, err := decodeRequest[validateSwitchRequest](raw)
		if err != nil {
			return err
		}
		return errors.Join(validateRequirements(ctx, r.Requirements), protocol.ValidateSwitch(h, r.Session, r.Agent))
	},
	model.IPCActionValidateException: func(_ context.Context, h *history.History, raw []byte) error {
		r, err := decodeRequest[validateExceptionRequest](raw)
		if err != nil {
			return err
		}
		return protocol.ValidateExcept(h, r.Session, r.Bound, r.Objective)
	},
}

// dispatchCall is what one dispatch action runs against; raw is the request
// JSON the action decodes its own contract from.
type dispatchCall struct {
	ctx       context.Context
	fs        *vfs.FS
	h         *history.History
	entries   []vfs.JournalEntry
	ref       string
	workspace string
	raw       []byte
}

// rawCall is a call of a dispatch or GC cycle action, which decodes its own
// request type from the call's raw request JSON.
type rawCall interface{ rawRequest() []byte }

func (c dispatchCall) rawRequest() []byte { return c.raw }

// handle adapts the handler of one action to its request type R, which it
// decodes from the call's raw request.
func handle[C rawCall, R any](run func(C, R) (any, error)) func(C) (any, error) {
	return func(c C) (any, error) {
		r, err := decodeRequest[R](c.rawRequest())
		if err != nil {
			return nil, err
		}
		return run(c, r)
	}
}

// record wires the observed facts and declarations that consume no budget.
func (c dispatchCall) record(kind history.Kind, r unitRequest) (any, error) {
	return acknowledged, protocol.Record(c.h, c.ref, r.Event, r.Session, kind)
}

// unestablished records launch or capture that could not be established, unless
// a later attempt under another dispatch already holds the unit. A repeated
// report of lost capture records nothing new.
func (c dispatchCall) unestablished(kind history.Kind, r dispatchedUnitRequest) (any, error) {
	if staleDispatch(c.h, r.Session, r.Event, r.Dispatch) {
		return acknowledged, nil
	}
	if u, _ := c.h.Project().Unit(r.Session, r.Event); kind == history.KindUnmonitored && u.State == history.StateInFlight && u.Flight == history.FlightUnmonitored {
		return acknowledged, nil
	}
	return c.record(kind, r.unitRequest)
}

// dispatchHandlers are the crew actions any orchestrator may take through
// `takt-ai dispatch`: preparation (the only admission: it records the
// execution with it), lifecycle, plan commitment, contests, recovery, user
// exceptions, and tick (which re-runs the accounting pass every
// request begins with). Direct activity uses its own activity_id and never
// enters the work-unit path. Each action decodes its own request type, which
// is its contract.
var dispatchHandlers = map[action]func(dispatchCall) (any, error){
	model.IPCActionTick: func(dispatchCall) (any, error) { return acknowledged, nil },
	model.IPCActionFinish: handle(func(c dispatchCall, r controlRequest) (any, error) {
		if r.Outcome != model.Empty {
			return controlExecution(c.ctx, c.fs, c.h, c.entries, c.workspace, model.IPCActionFinish, r)
		}
		return finishUnit(c.fs, c.h, c.entries, r)
	}),
	model.IPCActionPrepare: handle(func(c dispatchCall, r prepareRequest) (any, error) {
		return prepareExecution(c.ctx, c.fs, c.h, c.entries, r)
	}),
	model.IPCActionInputs: handle(func(c dispatchCall, r inputsRequest) (any, error) { return declareInputs(c.ctx, c.h, r) }),
	model.IPCActionLease: handle(func(c dispatchCall, r leaseRequest) (any, error) {
		return nil, renewLease(c.h, r.Owner, time.Now())
	}),
	model.IPCActionAttachChild: handle(func(c dispatchCall, r attachChildRequest) (any, error) { return attachExecutionChild(c.h, r) }),
	model.IPCActionDeliver:     handle(func(c dispatchCall, r deliverRequest) (any, error) { return deliverExecution(c.ctx, c.h, r) }),
	model.IPCActionLaunch: handle(func(c dispatchCall, r dispatchedUnitRequest) (any, error) {
		if staleDispatch(c.h, r.Session, r.Event, r.Dispatch) {
			return acknowledged, nil
		}
		return acknowledged, protocol.Launch(c.h, c.ref, r.Event, r.Session)
	}),
	model.IPCActionUncertain: handle(func(c dispatchCall, r dispatchedUnitRequest) (any, error) {
		return c.unestablished(history.KindUncertain, r)
	}),
	model.IPCActionUnmonitored: handle(func(c dispatchCall, r dispatchedUnitRequest) (any, error) {
		return c.unestablished(history.KindUnmonitored, r)
	}),
	model.IPCActionReconcile: handle(func(c dispatchCall, r reconcileRequest) (any, error) {
		if staleDispatch(c.h, r.Session, r.Event, r.Dispatch) {
			return acknowledged, nil
		}
		// A non-start is the effective termination: release the gates prepared
		// for this attempt first, as finish does, because the unit stops being
		// in flight once reconciled and a retry could no longer reach them.
		if u, _ := c.h.Project().Unit(r.Session, r.Event); !r.Pass && u.State == history.StateInFlight && protocol.UncertainFlight(u.Flight) {
			if err := c.fs.CancelPreparedDelegation(r.Session, r.Event, u.AttemptID); err != nil {
				return nil, err
			}
		}
		return acknowledged, protocol.Reconcile(c.h, c.ref, r.Event, r.Session, r.Pass)
	}),
	model.IPCActionSuspend: handle(func(c dispatchCall, r unitRequest) (any, error) { return c.record(history.KindSuspended, r) }),
	model.IPCActionCancel: handle(func(c dispatchCall, r controlRequest) (any, error) {
		if r.Dispatch != model.Empty {
			return controlExecution(c.ctx, c.fs, c.h, c.entries, c.workspace, model.IPCActionCancel, r)
		}
		return c.record(history.KindCancelRequested, r.unitRequest)
	}),
	model.IPCActionInterrupt: handle(func(c dispatchCall, r controlRequest) (any, error) {
		return controlExecution(c.ctx, c.fs, c.h, c.entries, c.workspace, model.IPCActionInterrupt, r)
	}),
	model.IPCActionStop:     handle(func(c dispatchCall, r unitRequest) (any, error) { return c.record(history.KindStopped, r) }),
	model.IPCActionEscalate: handle(func(c dispatchCall, r unitRequest) (any, error) { return c.record(history.KindEscalated, r) }),
	model.IPCActionAbandon: handle(func(c dispatchCall, r controlRequest) (any, error) {
		return controlExecution(c.ctx, c.fs, c.h, c.entries, c.workspace, model.IPCActionAbandon, r)
	}),
	model.IPCActionCommit: handle(func(c dispatchCall, r commitRequest) (any, error) {
		if err := protocol.Declare(c.h, c.ref, r.Session, r.Version, r.BaseVersion, r.Plan, r.Withdrawals, r.Rationale, r.Origin, r.QARound); err != nil {
			return nil, err
		}
		p, err := catalog.LoadAdmissionPolicy()
		if err != nil {
			return nil, err
		}
		return commitResponse{OK: true, PlanStatus: protocol.Status(c.h.Project(), len(c.h.Entries()), p, r.Session)}, nil
	}),
	model.IPCActionSwitch: handle(func(c dispatchCall, r switchRequest) (any, error) {
		return nil, switchInterface(c.ctx, c.h, c.ref, c.workspace, r)
	}),
	model.IPCActionValidateResults: handle(func(c dispatchCall, r resultsRequest) (any, error) {
		return nil, validateTopLevelDelivery(c.ctx, r.Session, r.ResultIDs)
	}),
	model.IPCActionHandoff: handle(func(c dispatchCall, r handoffRequest) (any, error) { return handoffReturn(c.ctx, c.h, c.ref, r) }),
	model.IPCActionAbortSwitch: handle(func(c dispatchCall, r abortRequest) (any, error) {
		return abortReturn(c.h, c.ref, r)
	}),
	// A deleted session that holds a root is aborted in this same locked
	// unit; one that holds nothing writes nothing.
	model.IPCActionSessionDeleted: handle(func(c dispatchCall, r deletedSessionRequest) (any, error) {
		out, err := abortDeletedHolder(c.h, c.ref, r)
		if _, active := c.h.Project().ExecutionForChild(r.Child, model.Empty); err == nil && !active {
			err = wrapCleanup(c.fs.DropSessionScratch(r.Child))
		}
		return out, err
	}),
	model.IPCActionContest: handle(func(c dispatchCall, r contestRequest) (any, error) {
		p, e := catalog.LoadAdmissionPolicy()
		if e != nil {
			return nil, e
		}
		attempt := r.Attempt
		if attempt == model.Empty {
			attempt = protocol.CurrentAttempt(c.h.Project(), r.Session, r.Event)
		}
		return acknowledged, protocol.Contest(c.h, p, c.ref, r.Event, r.Session, attempt)
	}),
	model.IPCActionRecovery: handle(func(c dispatchCall, r recoveryRequest) (any, error) {
		p, e := catalog.LoadAdmissionPolicy()
		if e != nil {
			return nil, e
		}
		bus, e := busHead(c.workspace)
		if e != nil {
			return nil, e
		}
		return acknowledged, protocol.DeclareRecovery(c.h, p, c.ref, bus, r.Event, r.Session, protocol.RecoveryDeclaration{
			Objective: r.Objective, Result: r.Result,
			Scope: r.Scope, Actions: r.Actions, Attempts: r.Attempts,
		})
	}),
	model.IPCActionRecovered: handle(func(c dispatchCall, r recoveredRequest) (any, error) {
		return acknowledged, protocol.CloseRecovery(c.h, c.ref, r.Event, r.Session, r.Objective, r.Evidence, r.Pass)
	}),
	model.IPCActionRestore: handle(func(c dispatchCall, r restoreRequest) (any, error) {
		return acknowledged, protocol.Restore(c.h, c.fs, c.ref, r.Session, r.Objective)
	}),
	model.IPCActionException: handle(func(c dispatchCall, r exceptionRequest) (any, error) {
		return acknowledged, protocol.Except(c.h, c.ref, r.Session, r.Bound, r.Objective, r.Allowance)
	}),
	model.IPCActionActivityStart: handle(func(c dispatchCall, r activityStartRequest) (any, error) {
		// The capturing instance is alive as it starts the activity: its lease
		// is renewed first, so no other instance reads the activity orphaned.
		if err := renewLease(c.h, r.Owner, time.Now()); err != nil {
			return nil, err
		}
		return acknowledged, protocol.StartActivity(c.h, r.Session, r.ActivityID, r.Owner)
	}),
	model.IPCActionActivityFinish: handle(func(c dispatchCall, r activityFinishRequest) (any, error) {
		return acknowledged, protocol.FinishActivity(c.h, r.Session, r.ActivityID, history.Outcome(r.Outcome))
	}),
	// Capture of a non-unit activity was lost: it stays in flight, neither
	// failed nor finished (PR-OBS-BUS-5).
	model.IPCActionActivityUnmonitored: handle(func(c dispatchCall, r activityRequest) (any, error) {
		return acknowledged, protocol.MarkActivityUnmonitored(c.h, r.Session, r.ActivityID)
	}),
}

// busHead is where the control bus stands: the position a recovery declared
// now counts its tool executions from.
func busHead(workspace string) (head int64, err error) {
	store, err := obs.OpenStore(workspace)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	return store.Head()
}

// coordinate runs one dispatch action against the history and the VFS, after
// accounting what the journal recorded since the last call. Execution queries
// are answered before it is called.
func coordinate(ctx context.Context, fs *vfs.FS, h *history.History, workspace string, name action, raw []byte) (any, error) {
	entries := journalEntries(fs, model.Empty)
	if e := protocol.Account(h, journalRef(entries), func() (*obs.Store, error) { return obs.OpenStore(workspace) }); e != nil {
		return nil, e
	}
	if handler, ok := dispatchHandlers[name]; ok {
		return handler(dispatchCall{ctx, fs, h, entries, journalRef(entries), workspace, raw})
	}
	return nil, fmt.Errorf(texts.DispatchUnknownActionFmt, name)
}
