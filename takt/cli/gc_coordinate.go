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

	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// closeApplied is the reason a cycle closes with when its authorized changes were consolidated.
const closeApplied = "applied"

// actionNoChange names the coordination action/reason recorded when a cycle
// closes without proposing or refuting any findings.
const actionNoChange = "no-change"

// actionStatus is the one GC cycle action that answers before the cycle is
// observed and changes nothing.
const actionStatus = "status"

// closeProposalsOrRefuted is the reason a cycle closes with when it produced
// findings but none were applied.
const closeProposalsOrRefuted = "proposals-or-refuted"

// GC cycle actions the coordinator dispatches to a handler.
const (
	gcActionPrepare     = "prepare"
	gcActionRequest     = "request"
	gcActionTick        = "tick"
	gcActionAttach      = "attach"
	gcActionPrompt      = "prompt"
	gcActionRecover     = "recover"
	gcActionAbort       = "abort"
	gcActionBaseline    = "baseline"
	gcActionFindings    = "findings"
	gcActionInvestigate = "investigate"
	gcActionAuthorize   = "authorize"
	gcActionCollected   = "collected"
	gcActionDelta       = "delta"
	gcActionVerdict     = "verdict"
	gcActionAcceptance  = "acceptance"
)

// GC coordination refusals rendered from the prompts registry, and their template variable keys.
const (
	gcRefusalPrepareDuringCycle       = "refusal.gc.prepare_during_cycle"
	gcRefusalUnknownAction            = "refusal.gc.unknown_action"
	gcRefusalBaselinePhase            = "refusal.gc.baseline_phase_required"
	gcRefusalInvestigationPhase       = "refusal.gc.investigation_phase_required"
	gcRefusalBaselineProposalsOnly    = "refusal.gc.baseline_proposals_only"
	gcRefusalNoAuthorizedFindings     = "refusal.gc.no_authorized_findings"
	gcRefusalAuthorizationPreparation = "refusal.gc.authorization_preparation_refused"
	gcRefusalCollectPhase             = "refusal.gc.collect_phase_required"
	gcRefusalVerifyPhase              = "refusal.gc.verify_phase_required"
	gcRefusalVerdictEvidence          = "refusal.gc.verdict_evidence_required"
	gcRefusalAcceptancePhase          = "refusal.gc.acceptance_phase_required"
	gcRefusalNoChangeBeforeMutation   = "refusal.gc.no_change_before_mutation"
	gcRefusalRootSessionRequired      = "refusal.gc.root_session_required"
)

// gcVerdictRefPrefix prefixes the cycle ID in the verdict reference a GC verifier records.
const gcVerdictRefPrefix = "gc-verdict/"

// parseGCCoordinateFlags reads the gc coordinate flags.
func parseGCCoordinateFlags(args []string, stderr io.Writer) (workspace, state string, body []byte, err error) {
	flags := flag.NewFlagSet(gcFlagSetPrefix+gcVerbCoordinate, flag.ContinueOnError)
	flags.SetOutput(stderr)
	workspaceFlag := flags.String(model.FlagWorkspace, model.Empty, texts.FlagWorkspaceUsage)
	stateFlag := flags.String(model.IPCFlagState, model.Empty, texts.GCCoordinateStateHelp)
	raw := flags.String(model.IPCFlagRequest, model.Empty, texts.FlagRequestUsage)
	if err = flags.Parse(args); err != nil {
		return model.Empty, model.Empty, nil, err
	}
	if *workspaceFlag == model.Empty || *stateFlag == model.Empty || *raw == model.Empty || flags.NArg() != 0 {
		return model.Empty, model.Empty, nil, errors.New(texts.GCCoordinateRequiredFlags)
	}
	return *workspaceFlag, *stateFlag, []byte(*raw), nil
}

// readGCRequest decodes a GC cycle request's header and checks that it names
// a GC cycle action.
func readGCRequest(body []byte) (cycleHeader, error) {
	req, err := decodeRequest[cycleHeader](body)
	if err != nil {
		return req, err
	}
	if req.Action != actionStatus && gcHandlers[req.Action] == nil {
		return req, fmt.Errorf(texts.GCCoordinateNotCycleFmt, req.Action)
	}
	return req, nil
}

func runGCCoordinate(args []string, stdout, stderr io.Writer) (err error) {
	workspace, state, body, err := parseGCCoordinateFlags(args, stderr)
	if err != nil {
		return err
	}
	req, err := readGCRequest(body)
	if err != nil {
		return err
	}
	fs, h, closeStores, err := openStores(workspace, state)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeStores()) }()
	if req.Action != actionStatus {
		_, laneCaller := h.Project().ExecutionForChild(req.Session, model.Empty)
		if handled, err := admitRepair(stdout, fs, &req.Repair, !laneCaller); handled {
			return err
		}
	}
	c, err := gc.LoadCoordinator(fs)
	if err != nil {
		return err
	}
	result, e := coordinateGC(context.Background(), fs, h, workspace, state, c, req, body)
	return answerGC(stdout, fs, c, req.Action, result, e)
}

// answerGC persists the coordinator and answers the outcome e of a cycle action.
func answerGC(stdout io.Writer, fs *vfs.FS, c *gc.Coordinator, name action, result any, e error) error {
	if e != nil {
		if handled, err := refuseForRecovery(stdout, fs); handled {
			return err
		}
	}
	// Persist abort/escalation state even if the effect failed. The barrier stays held.
	if save := saveGCCoordinator(fs, c, name); save != nil {
		return errors.Join(e, save)
	}
	if e != nil {
		if out := repairRefusal(e); out != nil {
			return json.NewEncoder(stdout).Encode(out)
		}
		return e
	}
	return json.NewEncoder(stdout).Encode(result)
}

func coordinatePrepare(ctx context.Context, workspace, state string, c *gc.Coordinator, session string) (any, error) {
	if c.Held() {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalPrepareDuringCycle, nil))
	}
	return gc.Prepare(ctx, workspace, state, session)
}

// gcCall is what one GC cycle action runs against; raw is the request JSON the
// action decodes its own contract from.
type gcCall struct {
	ctx              context.Context
	fs               *vfs.FS
	h                *history.History
	workspace, state string
	coord            *gc.Coordinator
	header           cycleHeader
	entries          []vfs.JournalEntry
	raw              []byte
}

func (g gcCall) rawRequest() []byte { return g.raw }

// gcAbort serves abort and recover, which share one contract.
var gcAbort = handle(func(g gcCall, r cycleAbortRequest) (any, error) {
	return coordinateAbort(g.h, g.fs, g.workspace, g.coord, g.header.Repair, r)
})

// gcHandlers are the GC cycle actions but status, which answers before the
// cycle is observed. Each decodes its own request type, as dispatchHandlers do.
var gcHandlers = map[action]func(gcCall) (any, error){
	gcActionPrepare: func(g gcCall) (any, error) {
		return coordinatePrepare(g.ctx, g.workspace, g.state, g.coord, g.header.Session)
	},
	gcActionRequest: func(g gcCall) (any, error) {
		g.coord.Requested = true
		return coordinateAdvance(g.ctx, g.fs, g.h, g.workspace, g.coord, g.entries, g.header.Session)
	},
	gcActionTick: func(g gcCall) (any, error) {
		return coordinateAdvance(g.ctx, g.fs, g.h, g.workspace, g.coord, g.entries, g.header.Session)
	},
	gcActionAttach:  handle(func(g gcCall, r cycleLaneRequest) (any, error) { return attachGCLane(g.h, g.coord, r) }),
	gcActionPrompt:  handle(func(g gcCall, r cyclePromptRequest) (any, error) { return claimGCPrompt(g.h, g.coord, r) }),
	gcActionRecover: gcAbort,
	gcActionAbort:   gcAbort,
	gcActionBaseline: func(g gcCall) (any, error) {
		return coordinateBaseline(g.ctx, g.workspace, g.state, g.coord, g.header.Session)
	},
	gcActionFindings: func(g gcCall) (any, error) { return coordinateFindings(g.coord, g.header.Session) },
	gcActionInvestigate: handle(func(g gcCall, r cycleInvestigationRequest) (any, error) {
		return coordinateInvestigation(g.coord, g.header.Session, r)
	}),
	gcActionAuthorize: func(g gcCall) (any, error) {
		return coordinateAuthorization(g.fs, g.h, g.coord, g.header.Session)
	},
	gcActionCollected: func(g gcCall) (any, error) { return coordinateCollected(g.fs, g.coord, g.header.Session) },
	gcActionDelta:     func(g gcCall) (any, error) { return coordinateDelta(g.fs, g.coord, g.header.Session) },
	gcActionVerdict: handle(func(g gcCall, r cycleVerdictRequest) (any, error) {
		return coordinateVerdict(g.h, g.fs, g.workspace, g.state, g.coord, g.header.Session, r)
	}),
	gcActionAcceptance: func(g gcCall) (any, error) {
		return coordinateAcceptance(g.ctx, g.h, g.fs, g.workspace, g.state, g.coord, g.header.Session)
	},
	actionNoChange: func(g gcCall) (any, error) {
		return coordinateNoChange(g.h, g.fs, g.workspace, g.coord, g.header.Session)
	},
}

// coordinateGC runs one GC cycle action.
func coordinateGC(ctx context.Context, fs *vfs.FS, h *history.History, workspace, state string, c *gc.Coordinator, r cycleHeader, raw []byte) (any, error) {
	if r.Action == actionStatus {
		c.ObserveExecutions(h)
		return c, nil
	}
	entries := observeCycle(fs, h, c, r.Session)
	run, ok := gcHandlers[r.Action]
	if !ok {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalUnknownAction, map[string]string{prompts.VarAction: strconv.Quote(string(r.Action))}))
	}
	return run(gcCall{ctx, fs, h, workspace, state, c, r, entries, raw})
}

func coordinateAbort(h *history.History, fs *vfs.FS, workspace string, c *gc.Coordinator, repair *vfs.RepairApproval, r cycleAbortRequest) (any, error) {
	if c.Cycle == nil || (r.Event != model.Empty && r.Event != c.Cycle.Plan.CycleID) {
		return c, nil
	}
	if err := recordLaneStops(h, c, r.Stopped); err != nil {
		return c, err
	}
	return c, abortGCCycle(h, fs, workspace, c, texts.GCAbortedReasonPrefix+r.Evidence, repair)
}

func coordinateBaseline(ctx context.Context, workspace, state string, c *gc.Coordinator, session string) (any, error) {
	if e := c.Require(session, model.LaneRoleVerifier); e != nil {
		return nil, e
	}
	if c.Cycle.Phase != gc.PhaseBaseline {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalBaselinePhase, nil))
	}
	p, e := gc.LoadPreparation(workspace, state)
	if e != nil {
		return nil, e
	}
	c.Cycle.Baseline = gc.RunChecks(ctx, workspace, p)
	c.Cycle.Phase = gc.PhaseInvestigate
	report, e := gc.AnalyzePrepared(ctx, workspace, c.Cycle.Plan, p)
	if e != nil {
		c.Cycle.Reason = e.Error()
		return c, e
	}
	c.Cycle.Report = report
	return c, nil
}

func coordinateFindings(c *gc.Coordinator, session string) (any, error) {
	if e := c.Require(session, model.LaneRoleCollector); e != nil {
		return nil, e
	}
	return c.Cycle, nil
}

func coordinateInvestigation(c *gc.Coordinator, session string, r cycleInvestigationRequest) (any, error) {
	if e := c.Require(session, model.LaneRoleCollector); e != nil {
		return nil, e
	}
	if c.Cycle.Phase != gc.PhaseInvestigate {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalInvestigationPhase, nil))
	}
	rs, e := gc.Investigate(c.Cycle.Plan, c.Cycle.Report, c.Cycle.Investigations, gc.Investigation{FindingID: r.Finding, Outcome: r.Outcome, Class: gc.EvidenceClass(r.Class), Evidence: r.Evidence, Instance: model.LaneAgentCollector, At: time.Now().UTC()})
	if e != nil {
		return nil, e
	}
	c.Cycle.Investigations = rs
	return c.Cycle, nil
}

// coordinateAuthorization turns a cycle's investigated findings into the
// collector's scoped binding and the verifier's gate over it; a retry reuses
// what an earlier try reserved.
func coordinateAuthorization(fs *vfs.FS, h *history.History, c *gc.Coordinator, session string) (any, error) {
	if e := c.Require(session, model.LaneRoleCollector); e != nil {
		return nil, e
	}
	if c.Cycle.Phase != gc.PhaseInvestigate {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalInvestigationPhase, nil))
	}
	if !gc.ChecksPass(c.Cycle.Baseline) {
		return c, errors.New(prompts.Default().MustRender(gcRefusalBaselineProposalsOnly, nil))
	}
	scope, e := gc.AuthorizedScope(c.Cycle.Plan, c.Cycle.Report.Findings, c.Cycle.Investigations, c.Demoted)
	if e != nil {
		return nil, e
	}
	if len(scope) == 0 {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalNoAuthorizedFindings, nil))
	}
	// The collector lane's session holds the binding, so its commands resolve it.
	collector := cycleIdentity(h, c.Cycle, model.LaneAgentCollector)
	collector.HostSession = session
	verifier := cycleIdentity(h, c.Cycle, model.LaneAgentVerifier)
	c.Cycle.AuthorKey, c.Cycle.VerifierKey, e = fs.PrepareMaintenance(collector, verifier, scope)
	if e != nil {
		return nil, wrappedRefusal{
			msg: prompts.Default().MustRender(gcRefusalAuthorizationPreparation, map[string]string{prompts.VarError: e.Error()}),
			err: e,
		}
	}
	c.Cycle.Scope, c.Cycle.Phase = scope, gc.PhaseCollect
	return c.Cycle, nil
}

func coordinateCollected(fs *vfs.FS, c *gc.Coordinator, session string) (any, error) {
	if e := c.Require(session, model.LaneRoleCollector); e != nil {
		return nil, e
	}
	if c.Cycle.Phase != gc.PhaseCollect {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalCollectPhase, nil))
	}
	c.Cycle.Phase = gc.PhaseVerify
	return fs.InspectDelta(c.Cycle.AuthorKey), nil
}

func coordinateDelta(fs *vfs.FS, c *gc.Coordinator, session string) (any, error) {
	if e := c.Require(session, model.LaneRoleVerifier); e != nil {
		return nil, e
	}
	return fs.JudgeDelta(c.Cycle.VerifierKey, c.Cycle.AuthorKey)
}

func coordinateVerdict(h *history.History, fs *vfs.FS, workspace, state string, c *gc.Coordinator, session string, r cycleVerdictRequest) (any, error) {
	if e := c.Require(session, model.LaneRoleVerifier); e != nil {
		return nil, e
	}
	if c.Cycle.Phase != gc.PhaseVerify {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalVerifyPhase, nil))
	}
	if r.Evidence == model.Empty {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalVerdictEvidence, nil))
	}
	delta := fs.InspectDelta(c.Cycle.AuthorKey)
	if e := fs.VerifyJudgedDelta(c.Cycle.VerifierKey, c.Cycle.AuthorKey, gcVerdictRefPrefix+c.Cycle.Plan.CycleID, r.Pass, r.Evidence); e != nil {
		return nil, e
	}
	if !r.Pass {
		return c, abortGCCycle(h, fs, workspace, c, texts.GCVerifierRejectedDelta, nil)
	}
	// Persist intent before the physical effect; restart always discards uncertain work.
	c.Cycle.Phase = gc.PhaseConsolidating
	if e := gc.SaveCoordinator(fs, c); e != nil {
		return nil, e
	}
	if e := fs.ConsolidateCheckpoint(c.Cycle.AuthorKey, c.Cycle.Plan.CycleID, delta.Revision, false); e != nil {
		return nil, e
	}
	c.Cycle.Phase = gc.PhaseAcceptance
	return c, nil
}

func coordinateAcceptance(ctx context.Context, h *history.History, fs *vfs.FS, workspace, state string, c *gc.Coordinator, session string) (any, error) {
	if e := c.Require(session, model.LaneRoleVerifier); e != nil {
		return nil, e
	}
	if c.Cycle.Phase != gc.PhaseAcceptance {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalAcceptancePhase, nil))
	}
	p, e := gc.LoadPreparation(workspace, state)
	if e != nil {
		return c, errors.Join(e, abortGCCycle(h, fs, workspace, c, texts.GCPreparationChanged, nil))
	}
	c.Cycle.Acceptance = gc.RunChecks(ctx, workspace, p)
	if !gc.ChecksPass(c.Cycle.Acceptance) {
		return c, abortGCCycle(h, fs, workspace, c, texts.GCAcceptanceRegression, nil)
	}
	cycleRecord(workspace, c.Cycle, closeApplied)
	if e = settleGCCycleLanes(h, fs, c.Cycle); e != nil {
		return nil, e
	}
	// Closure is durably recorded before releasing retained rollback state.
	id := c.Cycle.Plan.CycleID
	closed := c.Cycle
	c.Close(closeApplied)
	reportGCTelemetry(evaluateMandateReversionRate(workspace, fs, c, closed))
	if e = gc.SaveCoordinator(fs, c); e != nil {
		return nil, e
	}
	return c, fs.CompleteCycle(id)
}

func coordinateNoChange(h *history.History, fs *vfs.FS, workspace string, c *gc.Coordinator, session string) (any, error) {
	if e := c.Require(session, model.LaneRoleCollector); e != nil {
		return nil, e
	}
	if c.Cycle.Phase != gc.PhaseInvestigate {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalNoChangeBeforeMutation, nil))
	}
	reason := actionNoChange
	if len(c.Cycle.Report.Findings) > 0 {
		reason = closeProposalsOrRefuted
	}
	cycleRecord(workspace, c.Cycle, reason)
	if e := settleGCCycleLanes(h, fs, c.Cycle); e != nil {
		return nil, e
	}
	closed := c.Cycle
	c.Close(reason)
	reportGCTelemetry(evaluateMandateReversionRate(workspace, fs, c, closed))
	return c, nil
}

func coordinateAdvance(ctx context.Context, fs *vfs.FS, h *history.History, workspace string, c *gc.Coordinator, entries []vfs.JournalEntry, session string) (any, error) {
	if session == model.Empty {
		return nil, errors.New(prompts.Default().MustRender(gcRefusalRootSessionRequired, nil))
	}
	d, b, e := c.Advance(ctx, fs, h, entries, session, nil)
	if e != nil {
		return nil, e
	}
	if rec, ok := d.ControlRecord(obs.HarnessAuthority); ok {
		rec.Correlations = obs.CorrelationIDs{SessionID: session}
		reportGCTelemetry(recordControlAction(workspace, rec))
	}
	if rec, ok := b.ControlRecord(obs.HarnessAuthority); ok {
		rec.Correlations = obs.CorrelationIDs{SessionID: session}
		reportGCTelemetry(recordControlAction(workspace, rec))
	}
	return c, nil
}
func cycleIdentity(h *history.History, c *gc.Cycle, agent string) vfs.Identity {
	// The invariant a maintenance delta is judged against is the reviewed project
	// configuration the cycle already froze: it declares the acceptance checks and
	// each analyzer with its tool and exact version, which is the declared norm a
	// tool can check conformance against (PR-MNT-15, PR-MNT-17, PR-VFS-CSL-3).
	// The attempt is the one history issued when this lane attached; a lane
	// that is not attached carries none, which the core refuses.
	role := model.LaneRoleCollector
	if agent == model.LaneAgentVerifier {
		role = model.LaneRoleVerifier
	}
	unit, _ := history.LaneUnit(c.Plan.CycleID, role)
	var attempt string
	if d, ok := h.Project().ExecutionForChild(c.Sessions[role], agent); ok && d.Cycle == c.Plan.CycleID && d.Role == role {
		attempt = d.Attempt
	}
	return vfs.Identity{AttemptID: attempt, SessionID: c.Plan.SessionID, WorkUnitID: unit, AgentID: vfs.AgentID(agent), Specialist: agent, Invariants: vfs.InvariantSet{gc.ProjectConfigPath}, CycleID: c.Plan.CycleID, MandateClass: string(c.Plan.Mandate)}
}
func reportGCTelemetry(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, texts.GCTelemetryUnavailableFmt, err)
	}
}

// cycleRecord reports the cycle's outcome as telemetry; closure never depends on it.
func cycleRecord(workspace string, c *gc.Cycle, outcome string) {
	reportGCTelemetry(recordControlAction(workspace, obs.ControlRecord{ActionClass: obs.ActionObserve, TriggeringCondition: fmt.Sprintf(texts.GCCycleRecordFmt, outcome, c.Plan.CycleID, c.Plan.Mandate), PolicyRef: gc.AcceptancePolicyRef, ActingAgent: obs.HarnessAuthority, Correlations: obs.CorrelationIDs{SessionID: c.Plan.SessionID}}))
}

// evaluateMandateReversionRate runs PR-MNT-32's demotion check for the
// closing cycle's mandate class over that mandate's whole session history
// (PR-MNT-9, PR-MNT-11: registered work, never a wall-clock window). Every
// close re-checks whether its consolidated work keeps coming back.
func evaluateMandateReversionRate(workspace string, fs *vfs.FS, coord *gc.Coordinator, c *gc.Cycle) (err error) {
	store, err := obs.OpenStore(workspace)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	bus := obs.NewBus(c.Plan.SessionID)
	bus.AttachStore(store)
	d, err := gc.EvaluateMandateReversionRate(journalEntries(fs, c.Plan.SessionID), bus, gc.MandateReversionRateInput{
		Agent: obs.HarnessAuthority, SessionID: c.Plan.SessionID, Mandate: c.Plan.Mandate,
		WorkUnitID: c.Plan.CycleID,
	})
	// The decision stands even if publishing its CONTAIN event failed; the
	// caller persists the coordinator with it.
	if d.Demoted {
		coord.Demote(d.Mandate)
	}
	return err
}
func saveGCCoordinator(fs *vfs.FS, c *gc.Coordinator, name action) error {
	if name == actionStatus {
		return nil
	}
	return gc.SaveCoordinator(fs, c)
}

type laneStop struct {
	Dispatch string `json:"dispatch"`
	Attempt  string `json:"attempt"`
	Child    string `json:"child"`
}

// recordLaneStops records exact host termination without releasing lane resources.
// All supplied correlations are checked before the first fact is appended.
func recordLaneStops(h *history.History, c *gc.Coordinator, stops []laneStop) error {
	for _, stop := range stops {
		d, ok := h.Project().Executions[stop.Dispatch]
		if !ok || d.Cycle != c.Cycle.Plan.CycleID || d.Attempt != stop.Attempt || d.Child != stop.Child {
			return errors.New(texts.GCStaleLaneTermination)
		}
	}
	for _, stop := range stops {
		d := h.Project().Executions[stop.Dispatch]
		if d.Settled || d.Terminated {
			continue
		}
		if err := h.ExecutionFact(d, history.KindLaneStopped, model.Empty, model.Empty, nil); err != nil {
			return err
		}
	}
	return nil
}

type requiredLanes struct {
	Cycle string
	Lanes []laneStop
}

func (e *requiredLanes) Error() string {
	return fmt.Sprintf(texts.GCActiveLanesFmt, e.Cycle, e.Lanes)
}

type wrappedRefusal struct {
	msg string
	err error
}

func (e wrappedRefusal) Error() string { return e.msg }
func (e wrappedRefusal) Unwrap() error { return e.err }

type requiredRepair struct {
	Repair *vfs.Repair
	err    error
}

func (e *requiredRepair) Error() string {
	return e.Repair.Reason + texts.DetailSep + e.err.Error()
}
func (e *requiredRepair) Unwrap() error { return e.err }
func repairRefusal(err error) *refusal {
	var r *requiredRepair
	if errors.As(err, &r) {
		return &refusal{Error: r.Error(), Repair: r.Repair}
	}
	var lanes *requiredLanes
	if errors.As(err, &lanes) {
		return &refusal{Error: lanes.Error(), StopCycle: &laneTermination{Cycle: lanes.Cycle, Lanes: lanes.Lanes}}
	}
	return nil
}

// activeLanes are the lanes of cycle that are neither settled nor terminated.
func activeLanes(h *history.History, cycle string) []laneStop {
	var active []laneStop
	for _, d := range h.Project().Executions {
		if d.Cycle == cycle && !d.Settled && !d.Terminated {
			active = append(active, laneStop{d.Dispatch, d.Attempt, d.Child})
		}
	}
	return active
}

// releaseCycleWork preserves the interrupted cycle's files under the user's
// approval, or discards them; a diverged cycle blocks on the repair it needs.
func releaseCycleWork(fs *vfs.FS, c *gc.Coordinator, approval *vfs.RepairApproval) error {
	cycle := c.Cycle.Plan.CycleID
	if fs.CycleInterrupted(cycle) {
		return nil
	}
	if approval != nil {
		return fs.PreserveInterruptedCycle(cycle, vfs.StateHash(c.Cycle), *approval)
	}
	_, e := fs.DiscardCycle(cycle)
	if e == nil || errors.Is(e, vfs.ErrUnknownCycle) {
		return nil
	}
	if !errors.Is(e, vfs.ErrCycleDiverged) {
		return e
	}
	c.Cycle.Phase = gc.PhaseBlocked
	repair, err := fs.CycleRepair(cycle, vfs.StateHash(c.Cycle))
	if err != nil {
		return errors.Join(e, err)
	}
	return &requiredRepair{repair, e}
}

func abortGCCycle(h *history.History, fs *vfs.FS, workspace string, c *gc.Coordinator, reason string, approval *vfs.RepairApproval) error {
	if c.Cycle.Phase != gc.PhaseAborting && c.Cycle.Phase != gc.PhaseBlocked {
		c.Cycle.Phase = gc.PhaseAborting
		c.Cycle.Reason = reason
	}
	cycle := c.Cycle.Plan.CycleID
	if active := activeLanes(h, cycle); len(active) > 0 {
		return &requiredLanes{cycle, active}
	}
	if e := releaseCycleWork(fs, c, approval); e != nil {
		return e
	}
	if e := fs.DropCycleStaging(cycle); e != nil {
		return e
	}
	if e := settleGCCycleLanes(h, fs, c.Cycle); e != nil {
		return e
	}
	closed := c.Cycle
	reason = closed.Reason
	if fs.CycleInterrupted(cycle) {
		reason = texts.GCInterruptedPreserved
	}
	c.Close(reason)
	cycleRecord(workspace, closed, reason)
	reportGCTelemetry(evaluateMandateReversionRate(workspace, fs, c, closed))
	return nil
}

// settleGCCycleLanes ends the cycle's lanes and releases what they prepared.
func settleGCCycleLanes(h *history.History, fs *vfs.FS, c *gc.Cycle) error {
	for _, d := range h.Project().Executions {
		if !d.Settled && d.Cycle == c.Plan.CycleID {
			if err := fs.CancelPreparedDelegation(d.Root, d.Unit, d.Attempt); err != nil {
				return err
			}
			if err := h.ExecutionFact(d, history.KindExecutionEnded, model.Empty, model.Empty, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// observeCycle reads the journal and the execution history the coordinator's
// counters and lanes derive from. While a cycle is held, its lanes call with
// their own sessions but act for the root the cycle covers.
func observeCycle(fs *vfs.FS, h *history.History, c *gc.Coordinator, session string) []vfs.JournalEntry {
	if c.Cycle != nil {
		session = c.Cycle.Plan.SessionID
	}
	c.Bind(session)
	entries := journalEntries(fs, model.Empty)
	c.Observe(entries)
	c.ObserveExecutions(h)
	return entries
}
