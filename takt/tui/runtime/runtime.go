// Package runtime provides Bubble Tea lifecycle action boundaries.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// Action names a lifecycle operation.
type Action string

// Actions are the closed set of lifecycle operations the UI can request.
const (
	// ActionInstall deploys managed artifacts so a fresh root becomes usable.
	ActionInstall Action = lifecycle.ActionInstall
	// ActionSync redeploys changed artifacts while preserving local edits.
	ActionSync Action = lifecycle.ActionSync
	// ActionUninstall removes managed configuration so a root returns to user content.
	ActionUninstall Action = lifecycle.ActionUninstall
	// ActionCorrectDrift restores selected paths so drift correction stays scoped.
	ActionCorrectDrift Action = "correct-drift"
	// ActionReassignModels updates one target's overrides so unchanged agents stay untouched.
	ActionReassignModels Action = "reassign-models"
)

// ActionRequest carries a screen's operation to the runtime.
type ActionRequest struct {
	// ID matches a result to its request so stale results are ignored.
	ID                     uint64
	Action                 Action
	RootDir                string
	Components             []string
	OpenCodeModelOverrides map[string]model.ModelAssignment
	// PreservePaths excludes artifacts from deployment so a "keep mine" choice survives.
	PreservePaths []string
	// AcceptedRisks records conflicts the user kept so a later audit can explain them.
	AcceptedRisks []setup.RiskAcceptance
	// SelectedDriftPaths scopes drift correction so untouched paths stay untouched.
	SelectedDriftPaths []string
	// RetainPaths and RemovePaths carry uninstall decisions so kept files move aside instead of vanishing.
	RetainPaths []string
	RemovePaths []string
	// RetainMemory carries the memory decision so uninstall backs the memory up before deleting it (PR-INS-35).
	RetainMemory bool
	// ReassignOverrides names the reassignment the adapter diffs.
	ReassignOverrides map[string]model.ModelAssignment
}

// ActionResult reports affected paths from a lifecycle operation.
type ActionResult struct {
	lifecycle.LifecycleResult
	Action Action
	// Unresolved lists drift paths missing from the installed plan so review can explain them.
	Unresolved []string
	Verify     *verify.Report
	// CancelRequested describes cancellation so screens report honestly.
	CancelRequested bool
}

// ErrVersionMismatch blocks drift correction built from the wrong definitions.
var ErrVersionMismatch = errors.New(texts.DriftVersionUnavailable)

// lastID seeds request IDs so every action stays matchable to its result.
var lastID atomic.Uint64

// NextID allocates a process-unique request ID.
func NextID() uint64 { return lastID.Add(1) }

// CancelRequest asks a running action to stop.
type CancelRequest struct{ ID uint64 }

// ActionResultMsg delivers an action result to the event loop.
type ActionResultMsg struct {
	Request ActionRequest
	Result  ActionResult
	Err     error
}

// ActionProgressMsg carries one matching action's progress to its screen.
type ActionProgressMsg struct {
	Request  ActionRequest
	Progress setup.DeploymentProgress
}

// Adapter invokes setup's lifecycle APIs.
type Adapter struct {
	lifecycle lifecycle.Runtime
}

// NewAdapter wires the production lifecycle, including OpenCode V2 preflight
// and reload. Tests may use Adapter{}, or NewAdapterFor with their own
// lifecycle, to avoid external processes and the network.
func NewAdapter() Adapter {
	return NewAdapterFor(lifecycle.NewRuntime())
}

// NewAdapterFor runs requests through the given lifecycle runtime.
func NewAdapterFor(runtime lifecycle.Runtime) Adapter {
	return Adapter{lifecycle: runtime}
}

// Command defers a request to a Bubble Tea command.
func (adapter Adapter) Command(ctx context.Context, request ActionRequest, observers ...func(setup.DeploymentProgress)) tea.Cmd {
	return func() tea.Msg {
		var progress func(setup.DeploymentProgress)
		if len(observers) > 0 {
			progress = observers[0]
		}
		result, err := adapter.ExecuteContextProgress(ctx, request, progress)
		result.CancelRequested = ctx.Err() != nil
		return ActionResultMsg{Request: request, Result: result, Err: err}
	}
}

// ExecuteContextProgress executes a request while reporting lifecycle progress.
func (adapter Adapter) ExecuteContextProgress(ctx context.Context, request ActionRequest, progress func(setup.DeploymentProgress)) (ActionResult, error) {
	started := time.Now()
	result, err := adapter.execute(ctx, request, progress)
	if result.Outcome == model.Empty && err == nil {
		result.Outcome = lifecycle.OutcomeCompleted
	}
	if result.Outcome == lifecycle.OutcomeCancelledPartial && result.BackupDir == model.Empty {
		result.BackupDir = setup.BackupsSince(request.RootDir, started)
	}
	return result, err
}

// execute routes a request to its handler so each action keeps one code path.
func (adapter Adapter) execute(ctx context.Context, request ActionRequest, progress func(setup.DeploymentProgress)) (ActionResult, error) {
	if request.Action == ActionCorrectDrift {
		return executeCorrectDrift(ctx, request)
	}
	if request.Action == ActionReassignModels {
		return executeReassignModels(ctx, request)
	}
	planRequest, err := planRequest(request)
	if err != nil {
		return ActionResult{}, err
	}
	// The choice travels on the adapter copy so Run's signature
	// stays shared with the CLI, whose zero value discards the memory.
	adapter.lifecycle.RetainMemory = request.RetainMemory
	adapter.lifecycle.Retention = setup.RetentionChoices{Keep: request.RetainPaths, Remove: request.RemovePaths}
	adapter.lifecycle.Progress = progress
	result, err := adapter.lifecycle.Run(ctx, string(request.Action), request.RootDir, planRequest, request.PreservePaths...)
	out := ActionResult{LifecycleResult: result, Action: request.Action}
	if err == nil && out.Outcome == lifecycle.OutcomeCompleted && progress != nil && (request.Action == ActionInstall || request.Action == ActionSync) {
		progress(setup.DeploymentProgress{Message: texts.PhaseVerifyingInstallation})
	}
	return finishExecution(ctx, request, out, err)
}

func finishExecution(ctx context.Context, request ActionRequest, out ActionResult, err error) (ActionResult, error) {
	if err != nil {
		// Work done before the failure is still reported: a failed operation
		// must not hide what it already changed on disk.
		return out, err
	}
	if out.Outcome != lifecycle.OutcomeCompleted {
		// Stopped at a stable point: risk records and verification belong to
		// a completed operation only.
		return out, nil
	}

	// Run post-deployment verification for install and sync.
	if request.Action == ActionInstall || request.Action == ActionSync {
		// A failed record only means the same question is asked again; it must not turn a completed operation into a failure.
		_ = setup.RecordRiskAcceptances(request.RootDir, request.AcceptedRisks)
		report := lifecycle.VerifyDeployment(ctx, request.RootDir, out.LifecycleResult)
		out.Verify = &report
	}

	return out, nil
}

func planRequest(request ActionRequest) (setup.PlanRequest, error) {
	if request.Action != ActionInstall && request.Action != ActionSync {
		return setup.PlanRequest{}, nil
	}
	built, err := buildPlanRequest(request.Components, request.OpenCodeModelOverrides)
	if err != nil {
		return setup.PlanRequest{}, err
	}
	preserveModelChoices(request.RootDir, &built)
	return built, nil
}

// executeCorrectDrift restores selected paths from the installed record so other paths survive.
func executeCorrectDrift(ctx context.Context, request ActionRequest) (ActionResult, error) {
	if !SameInstalledVersion(request.RootDir) {
		return ActionResult{}, fmt.Errorf(texts.CorrectDriftErrFmt, ErrVersionMismatch)
	}
	preview, err := lifecycle.InstalledPreview(request.RootDir)
	if err != nil {
		return ActionResult{}, err
	}
	end, err := setup.BeginOperation(request.RootDir, string(request.Action))
	if err != nil {
		return ActionResult{}, err
	}
	defer end()
	result, err := setup.CorrectDriftContext(ctx, request.RootDir, preview.Plans, request.SelectedDriftPaths)
	out := ActionResult{
		LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{
			Changed:    result.Changed,
			Unchanged:  result.Unchanged,
			NotApplied: result.NotApplied,
		}},
		Action:     ActionCorrectDrift,
		Unresolved: result.Unresolved,
	}
	if lifecycle.Cancelled(ctx, err) {
		reinjectErr := reinjectDrift(ctx, request.RootDir, request.SelectedDriftPaths, &out)
		if lifecycle.Cancelled(ctx, reinjectErr) {
			reinjectErr = nil
		}
		out.Outcome = lifecycle.CancelledOutcome(len(out.Changed))
		return out, reinjectErr
	}
	if err != nil {
		return ActionResult{}, err
	}
	return out, reinjectDrift(ctx, request.RootDir, request.SelectedDriftPaths, &out)
}

// reinjectDrift restores the installed integrations whenever the OpenCode configuration was
// explicitly selected for drift correction and processed (neither unresolved nor left in
// NotApplied), even if DeployWriter saw no changes in its own fields. A correction of any other
// file leaves opencode.json, and the user's own settings in it, untouched. CodeGraph and the
// memory service are required harness capabilities.
func reinjectDrift(ctx context.Context, root string, selected []string, out *ActionResult) error {
	if !slices.Contains(selected, model.OpenCodeConfigRelativePath) ||
		slices.Contains(out.NotApplied, model.OpenCodeConfigRelativePath) ||
		slices.Contains(out.Unresolved, model.OpenCodeConfigRelativePath) {
		return nil
	}
	memChanged, err := lifecycle.RestoreMemory(root)
	if memChanged {
		markOpenCodeConfigChanged(out)
	}
	if err != nil {
		return err
	}
	cgChanged, err := lifecycle.RestoreCodegraph(ctx, root)
	if cgChanged {
		markOpenCodeConfigChanged(out)
	}
	return err
}

func markOpenCodeConfigChanged(out *ActionResult) {
	if !slices.Contains(out.Changed, model.OpenCodeConfigRelativePath) {
		out.Changed = append(out.Changed, model.OpenCodeConfigRelativePath)
		slices.Sort(out.Changed)
	}
	out.Unchanged = slices.DeleteFunc(out.Unchanged, func(path string) bool {
		return path == model.OpenCodeConfigRelativePath
	})
}

// SameInstalledVersion checks whether the installed version matches this build.
func SameInstalledVersion(rootDir string) bool {
	return setup.IsCurrentVersion(setup.InstalledVersion(rootDir))
}

// executeReassignModels applies every changed assignment in one redeploy so untouched agents keep running.
func executeReassignModels(ctx context.Context, request ActionRequest) (ActionResult, error) {
	if _, err := setup.LoadInstalledConfig(request.RootDir); err != nil {
		return ActionResult{}, err
	}
	end, err := setup.BeginOperation(request.RootDir, string(request.Action))
	if err != nil {
		return ActionResult{}, err
	}
	defer end()
	before, err := setup.LoadDeployedModels(request.RootDir)
	if err != nil {
		return ActionResult{}, err
	}

	out := ActionResult{Action: ActionReassignModels}
	ids := changedOverrideIDs(before, request.ReassignOverrides)
	if len(ids) == 0 {
		return out, nil
	}
	changes := make(map[string]model.ModelAssignment, len(ids))
	for _, id := range ids {
		// A missing entry reads as the zero assignment, which clears the override.
		changes[id] = request.ReassignOverrides[id]
	}
	cancelled := func() (ActionResult, error) {
		// A cancelled batch never records the new assignments, so every one is pending.
		out.NotApplied = ids
		out.Outcome = lifecycle.CancelledOutcome(len(out.Changed))
		return out, nil
	}
	if ctx.Err() != nil {
		return cancelled()
	}
	result, err := setup.ApplyModelOverrideChanges(ctx, request.RootDir, changes)
	out.Changed, out.Unchanged = result.Changed, result.Unchanged
	if lifecycle.Cancelled(ctx, err) {
		return cancelled()
	}
	if err != nil {
		return ActionResult{}, err
	}
	return out, nil
}

// changedOverrideIDs lists sub-agents whose assignment differs so redeploys stay minimal.
func changedOverrideIDs(before, after map[string]model.ModelAssignment) []string {
	var ids []string
	for id, assignment := range after {
		if before[id] != assignment {
			ids = append(ids, id)
		}
	}
	for id := range before {
		if _, present := after[id]; !present {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// buildPlanRequest assembles one plan so preview and execution cannot diverge.
func buildPlanRequest(components []string, opencodeOverrides map[string]model.ModelAssignment) (setup.PlanRequest, error) {
	planRequest, err := setup.DefaultPlanRequest()
	if err != nil {
		return setup.PlanRequest{}, err
	}
	planRequest.Components = components
	planRequest.OpenCodeModelOverrides = opencodeOverrides
	return planRequest, nil
}

// PreviewRequest asks what install/sync would face so review shows real conflicts.
type PreviewRequest struct {
	Action                 Action
	RootDir                string
	Components             []string
	OpenCodeModelOverrides map[string]model.ModelAssignment
}

// InstallPlan is the resolved install/sync plan a review screen shows before
// commitment: the lifecycle preview plus how each planned file relates to
// what is on disk now.
type InstallPlan struct {
	lifecycle.InstallPreview
	// Add lists planned paths absent on disk; Modify lists present paths the
	// operation changes. Files already identical appear in neither.
	Add, Modify []string
	// KeptModify lists the JSON configs that still change when the user keeps
	// their conflicting fields, as the rest of Takt's fields apply.
	KeptModify []string
	// Summary states what the plan sets up in the user's terms.
	Summary lifecycle.InstallSummary
}

// PreviewPlan resolves request's plan and classifies every planned file
// against disk, without writing anything: previewing stays read-only. A
// cancelled ctx stops it between stages; the lifecycle preview itself runs to
// its end.
func PreviewPlan(ctx context.Context, request PreviewRequest) (InstallPlan, error) {
	if err := ctx.Err(); err != nil {
		return InstallPlan{}, err
	}
	planRequest, err := buildPlanRequest(request.Components, request.OpenCodeModelOverrides)
	if err != nil {
		return InstallPlan{}, err
	}
	preserveModelChoices(request.RootDir, &planRequest)
	preview, err := lifecycle.PreviewLifecycle(string(request.Action), request.RootDir, planRequest)
	if err != nil {
		return InstallPlan{}, err
	}
	if err := ctx.Err(); err != nil {
		return InstallPlan{}, err
	}
	installPreview, ok := preview.(lifecycle.InstallPreview)
	if !ok {
		return InstallPlan{}, fmt.Errorf(texts.LifecyclePreviewNotInstallFmt, preview)
	}
	plan := InstallPlan{InstallPreview: installPreview}
	if plan.Add, plan.Modify, plan.KeptModify, err = setup.PlannedChanges(request.RootDir, installPreview.Plans, request.Action == ActionSync); err != nil {
		return InstallPlan{}, err
	}
	if plan.Summary, err = lifecycle.Summarize(planRequest, installPreview); err != nil {
		return InstallPlan{}, err
	}
	if plan.Summary.Configs, err = lifecycle.ConfigChanges(request.RootDir, plan.Modify, plan.KeptModify); err != nil {
		return InstallPlan{}, err
	}
	return plan, nil
}

// OpenCodeModels reports the models the local OpenCode installation offers;
// asking the binary is execution, so it stays at the runtime boundary.
func OpenCodeModels(ctx context.Context) ([]opencodeapi.Model, error) {
	return opencode.AvailableModels(ctx)
}

// OpenCodeProviderNames reports the display name of each OpenCode provider.
func OpenCodeProviderNames(ctx context.Context) (map[string]string, error) {
	return opencode.ProviderNames(ctx)
}

// preserveModelChoices keeps preview and execution on the same installed baseline.
func preserveModelChoices(root string, built *setup.PlanRequest) {
	if installed, err := setup.LoadInstalledConfig(root); err == nil {
		built.OpenCode.Model = installed.OpenCode.Model
		if built.OpenCodeModelOverrides == nil {
			built.OpenCodeModelOverrides = installed.OpenCodeModelOverrides
		}
	}
}
