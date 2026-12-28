package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/catalog"
	protocol "github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// declaredInput is one entry a unit consumes, at its current version; Unit names
// the producer unit it came from, empty for an entry named by ID.
type declaredInput struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Unit  string `json:"unit,omitempty"`
}

// declareInputs records what a unit consumes: the entries named by ID and what
// each named producer unit delivered, every one at its current version. A
// producer that has delivered nothing is recorded as such, never refused.
func declareInputs(ctx context.Context, h *history.History, r inputsRequest) (any, error) {
	if strings.TrimSpace(r.Event) == model.Empty {
		return nil, errors.New(prompts.Default().MustRender(dispatchRefusalInputsUnitRequired, nil))
	}
	p := h.Project()
	ids := slices.Clone(r.ResultIDs)
	from := make([]string, len(ids))
	undelivered := []string{}
	for _, unit := range r.Units {
		delivered, ok := p.Delivered(r.Session, unit)
		if !ok {
			undelivered = append(undelivered, unit)
			continue
		}
		for _, id := range delivered {
			ids, from = append(ids, id), append(from, unit)
		}
	}
	var current []int64
	inputs := []declaredInput{}
	if len(ids) > 0 {
		heads, described, err := currentMemory(ctx, ids)
		if errors.Is(err, memory.ErrMissingEntries) {
			return nil, wrappedRefusal{
				msg: prompts.Default().MustRender(dispatchRefusalInputsMissingEntries, map[string]string{
					prompts.VarError: err.Error(),
				}),
				err: err,
			}
		}
		if err != nil {
			return nil, wrappedRefusal{
				msg: prompts.Default().MustRender(dispatchRefusalInputsMemoryRetry, map[string]string{
					prompts.VarError: err.Error(),
				}),
				err: err,
			}
		}
		for _, d := range described.Entries {
			current = append(current, d.ID)
			inputs = append(inputs, declaredInput{ID: d.ID, Title: d.Title, Unit: from[slices.Index(heads, d.ID)]})
		}
	}
	err := h.Append(history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindInputs, SessionID: r.Session, WorkUnitID: r.Event, ResultIDs: current, Undelivered: undelivered, None: len(current) == 0 && len(undelivered) == 0, Cause: history.CauseNone})
	return map[string]any{dispatchKeyInputs: inputs, dispatchKeyUndelivered: undelivered}, err
}

// prepareExecution is one locked decision and effect. Inputs/claims/authors are
// read now, not accepted from a plugin preflight. Native execution is outside
// this command's lifetime and therefore outside the workspace lock.
func prepareExecution(ctx context.Context, fs *vfs.FS, h *history.History, entries []vfs.JournalEntry, r prepareRequest) (any, error) {
	if resp, done, err := checkPriorExecution(h.Project(), r); err != nil || done {
		return resp, err
	}
	seat := protocol.Seat{Agent: r.Agent, Model: r.Model, Previous: r.PreviousModel, Reason: r.SeatReason, Substitute: r.Substitute, UserConfirmed: r.UserConfirmed}
	consumed, err := validateExecutionInputs(ctx, h, r, seat)
	if err != nil {
		return nil, err
	}
	u, _ := h.Project().Unit(r.Session, r.Event)
	identity := vfs.Identity{SessionID: r.Session, WorkUnitID: r.Event, AgentID: vfs.AgentID(r.Agent), Specialist: r.Agent}
	for _, id := range consumed {
		identity.Invariants = append(identity.Invariants, vfs.MemoryInvariant(id))
	}
	needsClaim := vfs.RequireVFSCapability(r.Agent, model.VFSCapabilityWrite) == nil
	if prior, exists := h.Project().Executions[r.Dispatch]; exists {
		if !slices.Equal(prior.Inputs, consumed) {
			return nil, compensateExecutionPreparation(fs, h, entries, r, u.AttemptID, errors.New(prompts.Default().MustRender(dispatchRefusalInputsChangedDuringPrepare, map[string]string{
				prompts.VarUnit: r.Event,
			})))
		}
	}
	admit := func() (string, error) {
		return admitExecutionAttempt(h, entries, r, seat, &u)
	}
	if err := fs.PrepareDelegation(identity, r.AuthorKeys, needsClaim, admit); err != nil {
		// Invalid declarations never spend an attempt. Only compensate an
		// admission issued by this exact preparation, not an unrelated run.
		if u.Dispatch == r.Dispatch && u.State == history.StateInFlight {
			return nil, compensateExecutionPreparation(fs, h, entries, r, u.AttemptID, err)
		}
		return nil, err
	}
	if err := h.ExecutionFact(h.Project().Executions[r.Dispatch], history.KindPrepared, model.Empty, model.Empty, nil); err != nil {
		return nil, compensateExecutionPreparation(fs, h, entries, r, u.AttemptID, err)
	}
	if r.Child != model.Empty {
		if _, err := h.AttachChild(r.Dispatch, r.Child, r.Agent); err != nil {
			return nil, compensateExecutionPreparation(fs, h, entries, r, u.AttemptID, err)
		}
	}
	return launchableExecution{h.Project().Executions[r.Dispatch], true}, nil
}

// launchableExecution answers a preparation: the prepared execution and
// whether the host may launch it.
type launchableExecution struct {
	history.Execution
	Launchable bool `json:"launchable"`
}

func checkPriorExecution(p history.Projection, r prepareRequest) (any, bool, error) {
	prior, ok := p.Executions[r.Dispatch]
	if !ok {
		return nil, false, nil
	}
	if err := priorExecutionMismatch(prior, r); err != nil {
		return nil, false, err
	}
	if prior.Ready || prior.Settled {
		return map[string]any{dispatchKeyExecution: prior, dispatchKeyLaunchable: false}, true, nil
	}
	return nil, false, nil
}

func priorExecutionMismatch(prior history.Execution, r prepareRequest) error {
	if prior.Root != r.Session || prior.Unit != r.Event || prior.Caller != r.Caller || prior.Agent != r.Agent {
		return errors.New(prompts.Default().MustRender(dispatchRefusalExecutionIdentityMismatch, map[string]string{
			prompts.VarDispatch: r.Dispatch,
			prompts.VarRoot:     prior.Root,
			prompts.VarUnit:     prior.Unit,
			prompts.VarAgent:    prior.Agent,
		}))
	}
	// The seat is part of what the execution record names: a retry may not
	// run another model or swap in a substitute under it.
	if prior.Model != r.Model || prior.Substitute != r.Substitute {
		return errors.New(prompts.Default().MustRender(dispatchRefusalExecutionSeatMismatch, map[string]string{
			prompts.VarDispatch:   r.Dispatch,
			prompts.VarModel:      strconv.Quote(prior.Model),
			prompts.VarSubstitute: strconv.FormatBool(prior.Substitute),
		}))
	}
	return nil
}

func validateExecutionInputs(ctx context.Context, h *history.History, r prepareRequest, seat protocol.Seat) ([]int64, error) {
	if r.Dispatch == model.Empty || r.Caller == model.Empty || r.Agent == model.Empty || r.Owner == model.Empty {
		return nil, errors.New(prompts.Default().MustRender(dispatchRefusalMissingHostIdentity, nil))
	}
	// A unit that declared no inputs consumes none: dispatch_inputs pins what
	// the unit decides against, and launch needs nothing pinned beyond that.
	consumed := h.Project().Inputs[history.UnitKey(r.Session, r.Event)]
	// The inputs launch at their current versions: an entry superseded since
	// the declaration is carried forward, and the declaration records it.
	var described memory.DescribeResult
	if len(consumed) > 0 {
		var err error
		if _, described, err = currentMemory(ctx, consumed); err != nil {
			return nil, wrappedRefusal{
				msg: prompts.Default().MustRender(dispatchRefusalInputsInvalid, map[string]string{
					prompts.VarError: err.Error(),
					prompts.VarUnit:  r.Event,
				}),
				err: err,
			}
		}
		current := make([]int64, 0, len(described.Entries))
		for _, d := range described.Entries {
			current = append(current, d.ID)
		}
		if !slices.Equal(current, consumed) {
			undelivered := h.Project().Undelivered[history.UnitKey(r.Session, r.Event)]
			if err := h.Append(history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindInputs, SessionID: r.Session, WorkUnitID: r.Event, ResultIDs: current, Undelivered: undelivered, Cause: history.CauseNone}); err != nil {
				return nil, err
			}
			consumed = current
		}
	}
	if err := refuseRecycledProductManager(r.Child, r.Agent, described); err != nil {
		return nil, err
	}
	if err := refuseUnblockedContinuation(h.Project(), r.Child, r.Event); err != nil {
		return nil, err
	}
	if err := protocol.ValidateSeat(h, r.Session, seat); err != nil {
		return nil, err
	}
	return consumed, nil
}

func compensateExecutionPreparation(fs *vfs.FS, h *history.History, entries []vfs.JournalEntry, r prepareRequest, attemptID string, cause error) error {
	cleanup := fs.CancelPreparedDelegation(r.Session, r.Event, attemptID)
	finish := protocol.Finish(h, journalRef(entries), r.Event, r.Session)
	reg := prompts.Default()
	continuation := reg.MustRender(dispatchRefusalPrepareCompensatedContinuation, nil)
	if cleanup != nil || finish != nil {
		continuation = reg.MustRender(dispatchRefusalPrepareCompensationFailedContinuation, nil)
	}
	joined := errors.Join(cause, cleanup, finish)
	return wrappedRefusal{
		msg: reg.MustRender(dispatchRefusalPrepareRefused, map[string]string{
			prompts.VarRoot:         r.Session,
			prompts.VarUnit:         r.Event,
			prompts.VarDispatch:     r.Dispatch,
			prompts.VarError:        joined.Error(),
			prompts.VarContinuation: continuation,
		}),
		err: joined,
	}
}

func admitExecutionAttempt(h *history.History, entries []vfs.JournalEntry, r prepareRequest, seat protocol.Seat, u *history.Unit) (string, error) {
	var accompany func(attempt string) []history.Entry
	if _, exists := h.Project().Executions[r.Dispatch]; !exists {
		if r.CreatedAt == 0 {
			r.CreatedAt = time.Now().UnixMilli()
		}
		accompany = func(attempt string) []history.Entry {
			batch := []history.Entry{{Author: history.AuthorHarness, Kind: history.KindExecution, SessionID: r.Session, WorkUnitID: r.Event, AttemptID: attempt, Dispatch: r.Dispatch, Agent: r.Agent, Caller: r.Caller, CreatedAt: r.CreatedAt, Owner: r.Owner, Model: r.Model, Substitute: r.Substitute, Rationale: r.Rationale, Cause: history.CauseNone}}
			if seat.Restores() {
				batch = append(batch, protocol.SeatEntry(r.Session, r.Event, attempt, seat))
			}
			return batch
		}
	}
	req := protocol.AdmissionRequest{Event: r.Event, Session: r.Session, Agent: r.Agent, Dispatch: r.Dispatch, Rationale: r.Rationale, Accompany: accompany}
	if err := admitUnit(h, entries, req); err != nil {
		return model.Empty, err
	}
	*u, _ = h.Project().Unit(r.Session, r.Event)
	if u.State != history.StateInFlight || u.Dispatch != r.Dispatch || u.Agent != r.Agent {
		return model.Empty, errors.New(prompts.Default().MustRender(dispatchRefusalNotRunningUnit, map[string]string{
			prompts.VarDispatch: r.Dispatch,
			prompts.VarUnit:     r.Event,
		}))
	}
	return u.AttemptID, nil
}

// attachChild links r's child to the dispatch's execution and observes it running.
func attachChild(h *history.History, dispatch string, r attachChildRequest) (any, error) {
	d, err := h.AttachChild(dispatch, r.Child, r.Agent)
	if err == nil {
		err = observeExecutionRunning(h, d)
	}
	return attached(h, d, err)
}

// proposedExecution is the one unlinked execution the host's proposed link
// names, or nil when there is none; several are ambiguous.
func proposedExecution(p history.Projection, r attachChildRequest) (*history.Execution, error) {
	var candidate *history.Execution
	for _, d := range p.Executions {
		if d.Settled || d.Child != model.Empty || d.Root != r.Session || d.Unit != r.Event || d.Agent != r.Agent || d.Caller != r.Caller || (r.CreatedAt > 0 && r.CreatedAt < d.AdmittedAt-1000) {
			continue
		}
		if candidate != nil {
			return nil, errors.New(prompts.Default().MustRender(dispatchRefusalAttachAmbiguousChild, nil))
		}
		copy := d
		candidate = &copy
	}
	return candidate, nil
}

func attachExecutionChild(h *history.History, r attachChildRequest) (any, error) {
	if r.Dispatch != model.Empty {
		prepared, ok := h.Project().Executions[r.Dispatch]
		if !ok || (r.Attempt != model.Empty && r.Attempt != prepared.Attempt) {
			return nil, errors.New(prompts.Default().MustRender(dispatchRefusalAttachStaleAttempt, nil))
		}
		// A dispatch prepared without a child meets the continuation gate here.
		r.Event = prepared.Unit
		if err := refuseUnblockedContinuation(h.Project(), r.Child, r.Event); err != nil {
			return nil, err
		}
		return attachChild(h, r.Dispatch, r)
	}
	p := h.Project()
	if d, ok := p.ExecutionForChild(r.Child, r.Agent); ok {
		return attached(h, d, observeExecutionRunning(h, d))
	}
	// The host proposes the first link using native parent/title/time. Neither
	// titles nor timestamps authorize any operation after this association.
	for _, old := range p.Executions {
		if old.Child == r.Child {
			return nil, nil
		}
	}
	candidate, err := proposedExecution(p, r)
	if err != nil || candidate == nil {
		return nil, err
	}
	return attachChild(h, candidate.Dispatch, r)
}

func attached(h *history.History, d history.Execution, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	out := statusOf(h.Project(), d)
	if d.Substitute {
		if out.Identity, err = protocol.SubstituteIdentity(d.Agent); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// A native context/event is evidence of this linked execution, even when a
// prior transport interruption left launch uncertain. It never repeats launch.
func observeExecutionRunning(h *history.History, d history.Execution) error {
	if d.Cycle != model.Empty {
		return nil
	}
	u, _ := h.Project().Unit(d.Root, d.Unit)
	if u.AttemptID != d.Attempt || u.Dispatch != d.Dispatch || u.State != history.StateInFlight {
		return errors.New(prompts.Default().MustRender(dispatchRefusalExecutionStaleDispatch, nil))
	}
	if protocol.UncertainFlight(u.Flight) {
		return protocol.Reconcile(h, model.Empty, d.Unit, d.Root, true)
	}
	return protocol.Launch(h, model.Empty, d.Unit, d.Root)
}

func resolveExecution(h *history.History, child, agent string) (any, error) {
	p := h.Project()
	if d, ok := p.ExecutionForChild(child, agent); ok && d.Cycle == model.Empty {
		return statusOf(p, d), nil
	}
	if root, held := p.HeldRoot(child); held {
		return map[string]any{dispatchKeyRoot: root}, nil
	}
	return nil, nil
}

func deliverExecution(ctx context.Context, h *history.History, r deliverRequest) (any, error) {
	d, ok := h.Project().ExecutionForChild(r.Child, r.Agent)
	if !ok || d.Cycle != model.Empty || (r.Dispatch != model.Empty && r.Dispatch != d.Dispatch) || (r.Attempt != model.Empty && r.Attempt != d.Attempt) {
		return nil, errors.New(prompts.Default().MustRender(dispatchRefusalDeliverResultNoDelegation, nil))
	}
	if err := protocol.ValidateDelivery(ctx, checkMemory, r.Child, r.ResultIDs); err != nil {
		return nil, protocol.DeliveryRefusal(err, model.ToolDeliverResult)
	}
	if err := h.Deliver(d, r.ResultIDs, r.Blocker); err != nil {
		return nil, err
	}
	return map[string]any{dispatchKeyResultIDs: h.Project().Executions[d.Dispatch].Delivery}, nil
}

// renewLease records that harness instance owner is alive at now.
func renewLease(h *history.History, owner string, now time.Time) error {
	if owner == model.Empty {
		return errors.New(texts.DispatchLeaseOwnerRequired)
	}
	return h.Append(history.Entry{Author: history.AuthorHarness, Kind: history.KindLease, Owner: owner, CreatedAt: now.UnixMilli(), Cause: history.CauseNone})
}

// listExecutions answers every execution with the dispatches whose owner's
// lease lapsed, which any harness instance may reconcile, and likewise the
// in-flight activities whose capturing instance's lease lapsed: their capture
// is lost (PR-OBS-BUS-6).
func listExecutions(h *history.History, now time.Time) map[string]any {
	p := h.Project()
	executions := map[string]executionStatus{}
	orphaned := []string{}
	for dispatch, d := range p.Executions {
		if d.Cycle != model.Empty {
			continue
		}
		executions[dispatch] = statusOf(p, d)
		if !d.Settled && p.Orphaned(d, now) {
			orphaned = append(orphaned, dispatch)
		}
	}
	slices.Sort(orphaned)
	activities, orphanedActivities := map[string]history.Activity{}, []string{}
	for id, a := range p.Activities {
		if a.State != history.StateInFlight {
			continue
		}
		activities[id] = a
		if p.LeaseLapsed(a.Owner, now) {
			orphanedActivities = append(orphanedActivities, id)
		}
	}
	slices.Sort(orphanedActivities)
	return map[string]any{dispatchKeyExecutions: executions, dispatchKeyOrphaned: orphaned, dispatchKeyActivities: activities, dispatchKeyOrphanedActivities: orphanedActivities}
}

// productManagerID names the catalog definition whose sessions author user
// stories; another session of it formalizes them (PR-CRW-20).
const productManagerID = "takt-pm"

// refuseRecycledProductManager refuses resuming a pm session to consume an
// invariant that same session recorded. A fresh delegation is always admitted.
func refuseRecycledProductManager(child, agent string, consumed memory.DescribeResult) error {
	if child == model.Empty || !isProductManager(agent) {
		return nil
	}
	for _, e := range consumed.Entries {
		if e.WriterHostSession == child {
			return errors.New(prompts.Default().MustRender(dispatchRefusalRecycledPm, map[string]string{
				prompts.VarSession: child,
				prompts.VarID:      strconv.FormatInt(e.ID, 10),
			}))
		}
	}
	return nil
}

// refuseUnblockedContinuation refuses continuing a returned session unless its
// delivery recorded a blocker: every other retry runs in a new session
// (PR-ORQ-39, PR-HAR-38).
func refuseUnblockedContinuation(p history.Projection, child, unit string) error {
	d, returned := p.ReturnedExecution(child)
	if !returned || d.Blocker {
		return nil
	}
	return errors.New(prompts.Default().MustRender(dispatchRefusalUnblockedContinuation, map[string]string{
		prompts.VarSession:      child,
		prompts.VarReturnedUnit: d.Unit,
		prompts.VarUnit:         unit,
	}))
}

func isProductManager(agent string) bool {
	packages, err := catalog.LoadPackages()
	if err != nil {
		return false
	}
	for _, def := range packages.Agents {
		if def.ID == productManagerID {
			return slices.Contains(def.Instances, agent)
		}
	}
	return false
}

// validateTopLevelDelivery checks the entries a top-level agent delivers: each written by the
// calling host session, and current.
func validateTopLevelDelivery(ctx context.Context, session string, resultIDs []int64) error {
	if err := protocol.ValidateDelivery(ctx, checkMemory, session, resultIDs); err != nil {
		return protocol.DeliveryRefusal(err, model.ToolDeliverResult)
	}
	return nil
}

// validateRequirements checks the requirements of a switch: every ID is current, and an
// empty list is the explicit statement that nothing useful exists (CTX-6). An absent list is refused.
func validateRequirements(ctx context.Context, requirements []int64) error {
	if requirements == nil {
		return errors.New(prompts.Default().MustRender(dispatchRefusalSwitchRequirementsMissing, nil))
	}
	if len(requirements) == 0 {
		return nil
	}
	if _, err := checkMemory(ctx, requirements, memory.Rule{}); err != nil {
		return wrappedRefusal{
			msg: prompts.Default().MustRender(dispatchRefusalSwitchRequirementsInvalid, map[string]string{
				prompts.VarError: err.Error(),
			}),
			err: err,
		}
	}
	return nil
}

// switchInterface lends the interface to a specialist session: it validates the requirements, binds the
// lent session to the convening root before it is prompted (only once the harness would accept the switch), and records the switch.
// A failed bind fails the switch and records nothing.
func switchInterface(ctx context.Context, h *history.History, ref, workspace string, r switchRequest) (err error) {
	if err := validateRequirements(ctx, r.Requirements); err != nil {
		return err
	}
	admin, err := memoryAdmin(ctx)
	if err != nil {
		return wrappedRefusal{
			msg: prompts.Default().MustRender(dispatchRefusalSwitchMemoryUnavailable, map[string]string{
				prompts.VarError: err.Error(),
			}),
			err: err,
		}
	}
	defer func() { err = errors.Join(err, admin.Close()) }()
	return protocol.Switch(h, ref, r.Session, r.Child, r.Agent, func() error {
		if err := admin.Bind(ctx, memory.BindArgs{HostSession: r.Child, Agent: r.Agent, ClaimedRoot: r.Session, Workspace: memory.WorkspaceKey(ctx, workspace)}); err != nil {
			return wrappedRefusal{
				msg: prompts.Default().MustRender(dispatchRefusalSwitchBindFailed, map[string]string{
					prompts.VarError: err.Error(),
				}),
				err: err,
			}
		}
		return nil
	})
}
