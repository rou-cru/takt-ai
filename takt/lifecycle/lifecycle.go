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

// Package lifecycle dispatches the install, sync and uninstall orchestration
// shared by the CLI (takt/cli) and the TUI runtime, composing setup, skills and
// the memory service. It sits above them because hosting this dispatch in setup would
// create an import cycle through skills.
package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/archify"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/codegraph"
	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/memory/embed"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/skills"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// LifecycleResult is the union of deploy and uninstall outcomes.
type LifecycleResult struct {
	setup.DeploymentResult
	Uninstall setup.UninstallResult
	Actions   []string
	// Outcome says whether the operation completed or a cancellation stopped
	// it at a stable point.
	Outcome Outcome
	// RetainedDir is the retained directory reserved for the memory backup, and RetainedMemory the
	// backup file inside it; both are empty when no memory was retained.
	RetainedDir    string
	RetainedMemory string
	// BackupDir is set when a cancelled operation replaced files whose
	// copies were written to setup.BackupDir during this run.
	BackupDir string
	// ReloadAttempted and ReloadError describe the post-deployment OpenCode
	// handoff separately from file deployment. A reload failure is functional
	// evidence, not a rollback trigger: the files are already valid on disk.
	ReloadAttempted bool
	ReloadError     error
}

// HasIncomplete reports committed work left unfinished, whether the operation
// deployed or uninstalled.
func (result LifecycleResult) HasIncomplete() bool {
	return len(result.Incomplete)+len(result.Uninstall.Incomplete) > 0
}

// NotAppliedPaths lists the planned work a cancellation left undone, whether
// the operation deployed or uninstalled.
func (result LifecycleResult) NotAppliedPaths() []string {
	return slices.Concat(result.NotApplied, result.Uninstall.NotApplied)
}

// Outcome is the typed end state of a mutating operation.
type Outcome string

// Outcomes are the closed set of end states a mutating operation can report.
const (
	// OutcomeCompleted means every planned change was applied, even if a
	// cancellation arrived too late to take effect.
	OutcomeCompleted Outcome = "completed"
	// OutcomeCancelledPartial means a cancellation stopped the operation at a
	// stable point after some changes were applied; they stay in place.
	OutcomeCancelledPartial Outcome = "cancelled-partial"
	// OutcomeCancelledNothingApplied means a cancellation stopped the
	// operation before any change was applied.
	OutcomeCancelledNothingApplied Outcome = "cancelled-nothing-applied"
)

// Cancelled reports whether err is ctx's own cancellation, i.e. the
// operation stopped cooperatively rather than failed.
func Cancelled(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err())
}

// CancelledOutcome types a cancelled operation by whether it applied anything.
func CancelledOutcome(applied int) Outcome {
	if applied == 0 {
		return OutcomeCancelledNothingApplied
	}
	return OutcomeCancelledPartial
}

// nativeArtifactPending reports whether any OpenCode artifact stayed
// unapplied, mirroring the renderer's directory (takt/agents/opencode).
func nativeArtifactPending(notApplied []string) bool {
	prefix := opencode.ConfigDir() + model.Slash
	return slices.ContainsFunc(notApplied, func(path string) bool { return strings.HasPrefix(path, prefix) })
}

// Action names a lifecycle operation PreviewLifecycle and Run dispatch.
const (
	// ActionInstall deploys managed artifacts into a fresh root.
	ActionInstall = "install"
	// ActionSync redeploys changed artifacts while preserving local edits.
	ActionSync = "sync"
	// ActionUninstall removes managed configuration.
	ActionUninstall = "uninstall"
)

// Post-deployment steps recorded in LifecycleResult.Actions.
const (
	stepCodegraphInstall = "codegraph-install"
	stepArchifyInstall   = "archify-install"
)

const (
	// setAsidePathFmt joins the memory directory, removedMemorySuffix and a nanosecond stamp.
	setAsidePathFmt = "%s%s%d"

	// removedMemorySuffix names the directory uninstall sets the memory directory aside into, so no
	// ensure finds it at its configured path and no adapter can relaunch an owner.
	removedMemorySuffix = ".removed-"

	// managedFileMode makes Takt-acquired executable files usable by their owner
	// and group while keeping other users from writing them.
	managedFileMode os.FileMode = 0o755
)

// Runtime carries the lifecycle's external seams.
type Runtime struct {
	// OpenCodeHandshake is an install preflight. Production constructors set it
	// to the native V2 API; nil keeps low-level lifecycle tests deterministic.
	OpenCodeHandshake func(context.Context) error
	// Reload is the final handoff after a completed OpenCode deployment.
	Reload func(context.Context) error
	// RetainMemory makes uninstall back the memory up into the retained directory before deleting
	// it (PR-INS-35). The zero value discards it.
	RetainMemory bool
	// Retention is the user's keep/remove choices a completed uninstall carries out before it
	// releases the operation lock. The zero value leaves every preserved file in place.
	Retention setup.RetentionChoices
	// Progress reports phase and artifact events to an interactive caller.
	Progress func(setup.DeploymentProgress)
	// StartMemory makes install and sync run the memory service and confirm it ready (PR-SET-37).
	// Production constructors set it; image assembly leaves it false, because the volume that holds
	// the store does not exist while the image is built.
	StartMemory bool
	// Model is the manifest install acquires; nil means the pinned model.
	Model *embed.Manifest
	// Archify is the manifest install acquires when ComponentArchify is selected; nil means the pinned release.
	Archify *archify.Manifest
}

// NewRuntime wires the production OpenCode V2 preflight and handoff while
// keeping Runtime's zero value useful for isolated lifecycle tests.
func NewRuntime() Runtime {
	return Runtime{
		OpenCodeHandshake: func(ctx context.Context) error {
			_, err := opencode.Handshake(ctx)
			return err
		},
		Reload:      opencode.Reload,
		StartMemory: true,
	}
}

// InstallPreview is the install/sync preview payload: the target plans
// BuildTargetPlans would apply, plus any conflicts DetectConflicts finds
// between those plans and what is already on disk.
type InstallPreview struct {
	Plans     []setup.TargetPlan
	Conflicts []setup.ConflictEntry
	// Removals lists manifest dependencies dropped from the selection, with
	// the reason each was removed.
	Removals []catalog.Removal
}

// PreviewLifecycle computes what one lifecycle action would do without
// changing the environment.
func PreviewLifecycle(action string, rootDir string, request setup.PlanRequest) (any, error) {
	switch action {
	case ActionInstall, ActionSync:
		plans, removals, _, err := installPlans(request)
		if err != nil {
			return nil, err
		}
		conflicts, err := setup.DetectConflicts(rootDir, plans)
		if err != nil {
			return nil, err
		}
		return InstallPreview{Plans: plans, Conflicts: conflicts, Removals: removals}, nil
	case ActionUninstall:
		return setup.PreviewUninstall(rootDir)
	default:
		return nil, fmt.Errorf(texts.LifecycleUnsupportedActionFmt, action)
	}
}

// installPlans is every plan install and sync deploy: the OpenCode plan plus
// the active skills, with the removals dropped from the selection, and the
// components they were built for.
func installPlans(request setup.PlanRequest) ([]setup.TargetPlan, []catalog.Removal, []model.ComponentID, error) {
	components, removals, err := setup.ResolveComponents(request.Components)
	if err != nil {
		return nil, nil, nil, err
	}
	plans, err := setup.BuildTargetPlans(request, components)
	if err != nil {
		return nil, nil, nil, err
	}
	skillPlan, err := skills.BuildSkillPlan(components...)
	if err != nil {
		return nil, nil, nil, err
	}
	return append(plans, skillPlan), removals, components, nil
}

// Run executes one lifecycle operation with this runtime's seams. preserve
// names paths to exclude from deployment. A cancellation is a typed Outcome
// with a nil error, never a failure.
func (runtime Runtime) Run(ctx context.Context, action string, rootDir string, request setup.PlanRequest, preserve ...string) (LifecycleResult, error) {
	switch action {
	case ActionInstall, ActionSync:
		return runtime.install(ctx, action, rootDir, request, preserve)
	case ActionUninstall:
		return runtime.uninstall(ctx, rootDir, request)
	default:
		return LifecycleResult{}, fmt.Errorf(texts.LifecycleUnsupportedActionFmt, action)
	}
}

func (runtime Runtime) install(ctx context.Context, action, rootDir string, request setup.PlanRequest, preserve []string) (LifecycleResult, error) {
	started := time.Now()
	runtime.report(setup.DeploymentProgress{Message: texts.PhasePreparingPlan})
	// Removals were already surfaced to the user by PreviewLifecycle before
	// this request was authorized; applying does not need to see them again.
	plans, _, components, err := installPlans(request)
	if err != nil {
		return LifecycleResult{}, err
	}
	runtime.report(setup.DeploymentProgress{Message: texts.PhaseCheckingOpenCode})
	if err := runtime.handshake(ctx); err != nil {
		return LifecycleResult{}, err
	}
	end, err := setup.BeginOperation(rootDir, action)
	if err != nil {
		return LifecycleResult{}, err
	}
	defer end()
	// Decided under the operation lock, before any prerequisite or file is written.
	if err := setup.RejectKeptIncompatible(rootDir, plans, action == ActionSync, preserve...); err != nil {
		return LifecycleResult{}, err
	}
	archifySelected := slices.Contains(components, model.ComponentArchify)
	prerequisites := &installedPrerequisites{rootDir: rootDir}
	if err := runtime.acquirePrerequisites(ctx, prerequisites, archifySelected); err != nil {
		if Cancelled(ctx, err) {
			return prerequisites.undo(LifecycleResult{DeploymentResult: setup.DeploymentResult{NotApplied: plannedPaths(plans)}, Outcome: OutcomeCancelledNothingApplied}, nil)
		}
		return prerequisites.undo(LifecycleResult{}, err)
	}
	runtime.report(setup.DeploymentProgress{Message: texts.PhasePreparingManagedFiles, Total: len(plannedPaths(plans))})
	result, err := deploy(ctx, action, rootDir, plans, runtime.Progress, preserve...)
	// Files are written from here on: a later failure still reports them
	// alongside the error, so callers can show partial work honestly.
	deployed := LifecycleResult{DeploymentResult: result, Outcome: OutcomeCompleted}
	cancelled := Cancelled(ctx, err)
	if len(result.Changed) == 0 && (err != nil || cancelled) {
		if cancelled {
			return prerequisites.undo(recordCancelled(rootDir, request, deployed, started))
		}
		return prerequisites.undo(deployed, err)
	}
	for _, entry := range prerequisites.aside {
		deployed.BackedUp = append(deployed.BackedUp, entry.Backup())
	}
	if cancelled {
		return recordCancelled(rootDir, request, deployed, started)
	}
	if err != nil {
		return deployed, err
	}
	return runtime.finishInstall(ctx, action, rootDir, request, preserve, prerequisites.codegraphCommand, archifySelected, prerequisites.archifyInstalled, deployed)
}

// installedPrerequisites records what acquiring the install prerequisites
// changed under rootDir, so a run that applies nothing can undo it.
type installedPrerequisites struct {
	rootDir          string
	aside            []setup.SetAsideEntry
	archifyInstalled bool
	codegraphCommand string
}

// undo finishes a run that applied nothing. An Archify tree this run extracted
// is discarded; a reused copy stays, and a replaced one returns through its
// set-aside entry.
func (p *installedPrerequisites) undo(result LifecycleResult, err error) (LifecycleResult, error) {
	if p.archifyInstalled {
		err = errors.Join(err, removeManagedTree(p.rootDir, model.ArchifySkillRelDir, model.ArchifySkillID))
	}
	return result, errors.Join(err, restoreSetAside(p.aside))
}

// acquirePrerequisites acquires the memory model, CodeGraph and, when selected,
// Archify into p. Acquiring one replaces a stale managed copy, so that copy is
// set aside into the backups first. A cancellation is returned as ctx's own
// error, any other failure wrapped with the prerequisite's message.
func (runtime Runtime) acquirePrerequisites(ctx context.Context, p *installedPrerequisites, archifySelected bool) error {
	runtime.report(setup.DeploymentProgress{Message: texts.PhaseAcquiringMemoryModel})
	if err := runtime.acquireModel(ctx, p.rootDir); err != nil {
		if Cancelled(ctx, err) {
			return err
		}
		return fmt.Errorf(texts.MemoryModelUnavailableFmt, err)
	}
	if err := runtime.acquireCodegraph(ctx, p); err != nil {
		return err
	}
	if !archifySelected {
		return nil
	}
	return runtime.acquireArchify(ctx, p)
}

// acquireCodegraph acquires the CodeGraph binary Takt registers as an MCP server.
func (runtime Runtime) acquireCodegraph(ctx context.Context, p *installedPrerequisites) error {
	runtime.report(setup.DeploymentProgress{Message: texts.PhaseCheckingCodeGraph})
	var err error
	if p.aside, err = setAsideStale(p.rootDir, codegraph.ManagedPrefixKey, codegraph.Resolve, p.aside); err != nil {
		return err
	}
	p.codegraphCommand, err = acquireCodegraph(ctx, p.rootDir)
	if err == nil || Cancelled(ctx, err) {
		return err
	}
	return fmt.Errorf(texts.CodeGraphUnavailableFmt, codegraph.CodegraphVersion, err)
}

// acquireArchify acquires the Archify tree, first setting a stale managed copy aside.
func (runtime Runtime) acquireArchify(ctx context.Context, p *installedPrerequisites) error {
	runtime.report(setup.DeploymentProgress{Message: texts.PhaseCheckingArchify})
	manifest := runtime.archifyManifest()
	if archifyMarkerOwned(p.rootDir) {
		// A managed copy that no longer matches the tree Takt extracted, such
		// as one missing an asset, is replaced like an incompatible one.
		usable := func(root string) (string, bool) {
			binPath, found := manifest.Resolve(root)
			return binPath, found && archify.Intact(root)
		}
		var err error
		if p.aside, err = setAsideStale(p.rootDir, model.ArchifySkillRelDir, usable, p.aside); err != nil {
			return err
		}
	}
	var err error
	_, p.archifyInstalled, err = manifest.Acquire(ctx, http.DefaultClient, p.rootDir)
	if err == nil || Cancelled(ctx, err) {
		return err
	}
	return fmt.Errorf(texts.ArchifyUnavailableFmt, err)
}

// acquireModel downloads and verifies the semantic model the memory service loads at start.
func (runtime Runtime) acquireModel(ctx context.Context, rootDir string) error {
	manifest := embed.Pinned()
	if runtime.Model != nil {
		manifest = *runtime.Model
	}
	return manifest.Acquire(ctx, http.DefaultClient, embed.ModelDir(rootDir))
}

// archifyManifest is the Archify release this runtime acquires, the one both
// the stale-copy decision and the acquisition measure an installed copy against.
func (runtime Runtime) archifyManifest() archify.Manifest {
	if runtime.Archify != nil {
		return *runtime.Archify
	}
	return archify.Pinned()
}

func archifyMarkerOwned(rootDir string) bool {
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if err != nil {
		return false
	}
	_, owned := manifest.Entries[model.ArchifyManagedMarkerKey]
	return owned
}

// startMemory runs the memory service and returns only once it reports ready. Install creates the
// store; sync only ensures the owner. A running owner that reports another version than this build, or
// an embedding error, is replaced, here only (PR-SET-37).
func startMemory(ctx context.Context, action string) error {
	dir, err := memory.ResolveDir()
	if err != nil {
		return err
	}
	status, err := memory.Start(ctx, dir, action == ActionInstall)
	if err != nil || status.Version == setup.BuildVersion && status.EmbeddingError == model.Empty {
		return err
	}
	if err := memory.StopOwner(ctx, dir); err != nil {
		return err
	}
	_, err = memory.Start(ctx, dir, false)
	return err
}

// setAsideStale moves the managed prerequisite at rel into the backups when
// its acquisition is about to replace it: the managed copy exists and no
// compatible binary resolves. It returns aside with the new entry appended.
func setAsideStale(rootDir, rel string, resolve func(string) (string, bool), aside []setup.SetAsideEntry) ([]setup.SetAsideEntry, error) {
	if _, err := os.Lstat(filepath.Join(rootDir, filepath.FromSlash(rel))); err != nil {
		return aside, nil
	}
	if _, found := resolve(rootDir); found {
		return aside, nil
	}
	// SetAside can move the copy and then fail to sync the directories: the
	// moved entry is kept with the error, so the caller can still restore it.
	entry, err := setup.SetAside(rootDir, rel)
	if entry != (setup.SetAsideEntry{}) {
		aside = append(aside, entry)
	}
	return aside, err
}

// restoreSetAside puts every set-aside prerequisite back, latest first.
func restoreSetAside(aside []setup.SetAsideEntry) error {
	var errs []error
	for _, entry := range slices.Backward(aside) {
		errs = append(errs, entry.Restore())
	}
	return errors.Join(errs...)
}

func (runtime Runtime) handshake(ctx context.Context) error {
	if runtime.OpenCodeHandshake == nil {
		return nil
	}
	if err := runtime.OpenCodeHandshake(ctx); err != nil {
		return fmt.Errorf(texts.OpenCodePreflightFailedFmt, err)
	}
	return nil
}

func deploy(ctx context.Context, action, rootDir string, plans []setup.TargetPlan, progress func(setup.DeploymentProgress), preserve ...string) (setup.DeploymentResult, error) {
	if action == ActionInstall {
		return setup.ApplyContextProgress(ctx, rootDir, plans, progress, preserve...)
	}
	return setup.SyncContextProgress(ctx, rootDir, plans, progress, preserve...)
}

// finishInstall runs the post-deployment steps that need the files in place,
// then records the installation and reloads OpenCode. A failing step is
// surfaced to the caller, never a reason to roll the committed deployment
// back.
func (runtime Runtime) finishInstall(ctx context.Context, action, rootDir string, request setup.PlanRequest, preserve []string, codegraphCommand string, archifySelected, archifyInstalled bool, deployed LifecycleResult) (LifecycleResult, error) {
	kept, err := keptServers(action, rootDir, preserve)
	if err != nil {
		return deployed, err
	}
	runtime.report(setup.DeploymentProgress{Message: texts.PhaseInstallingMemory})
	if !slices.Contains(kept, memory.ServerKey) {
		if err := InjectMemory(rootDir); err != nil {
			return deployed, err
		}
	}
	if runtime.StartMemory {
		runtime.report(setup.DeploymentProgress{Message: texts.PhaseStartingMemory})
		if err := startMemory(ctx, action); err != nil {
			return deployed, fmt.Errorf(texts.MemoryServiceStartFailedFmt, err)
		}
	}
	runtime.report(setup.DeploymentProgress{Message: texts.PhaseInstallingCodeGraph})
	installCodegraph := InjectCodegraph
	if slices.Contains(kept, codegraph.ServerKey) {
		installCodegraph = registerManagedCodegraph
	}
	if err := installCodegraph(rootDir, codegraphCommand); err != nil {
		return deployed, fmt.Errorf(texts.LifecycleInjectCodeGraphFmt, err)
	}
	deployed.Actions = append(deployed.Actions, stepCodegraphInstall)
	if archifySelected {
		// The receipt, not this run's acquisition, proves Takt wrote the tree:
		// a retry after a later step failed still records the copy it wrote,
		// and a copy installed outside Takt carries no receipt to claim.
		if archify.Intact(rootDir) {
			marker := filepath.Join(rootDir, filepath.FromSlash(model.ArchifyManagedMarkerKey))
			if err := registerOwnedFile(rootDir, marker, managedFileMode); err != nil {
				return deployed, err
			}
		}
		if archifyInstalled {
			deployed.Actions = append(deployed.Actions, stepArchifyInstall)
		}
	} else {
		retained, restored, err := cleanupDeselectedArchify(ctx, rootDir)
		if err != nil {
			return deployed, err
		}
		deployed.Retained = append(deployed.Retained, retained...)
		deployed.Uninstall.Restored = append(deployed.Uninstall.Restored, restored...)
	}
	runtime.report(setup.DeploymentProgress{Message: texts.PhaseRecordingInstallation})
	if err := setup.RecordInstallation(rootDir, request); err != nil {
		return deployed, err
	}
	if runtime.Reload != nil {
		runtime.report(setup.DeploymentProgress{Message: texts.PhaseReloadingOpenCode})
		deployed.ReloadAttempted = true
		deployed.ReloadError = runtime.Reload(ctx)
	}
	return deployed, nil
}

// keptServers names the injected servers a deployment leaves as the user holds
// them: keeping the config's conflict, like a sync, keeps the user's own
// servers under Takt's names unadopted. Every other server is injected, which
// keeps the user's values in one Takt wrote before.
func keptServers(action, rootDir string, preserve []string) ([]string, error) {
	config, err := configRel(rootDir)
	if err != nil || action != ActionSync && !slices.Contains(preserve, config) {
		return nil, err
	}
	return setup.AdoptedServers(rootDir)
}

func (runtime Runtime) report(progress setup.DeploymentProgress) {
	if runtime.Progress != nil {
		runtime.Progress(progress)
	}
}

// recordCancelled finishes a cancelled deployment, recording it as installed
// only when it was applied in full.
func recordCancelled(rootDir string, request setup.PlanRequest, deployed LifecycleResult, started time.Time) (LifecycleResult, error) {
	deployed.Outcome = CancelledOutcome(len(deployed.Changed))
	if len(deployed.Changed) == 0 {
		return deployed, nil
	}
	// A deployment with leftover NotApplied artifacts is not recorded as
	// installed: the record would claim .takt-installed-config.json matches
	// while those files are absent from the ownership manifest (never-applied
	// paths are excluded there too, applyPlans above), so drift could never
	// catch the gap and a later reassign/drift flow would treat the
	// installation as complete. A run recorded here reapplies cleanly if it
	// happens again; a run not recorded is retried in full next time.
	deployed.BackupDir = setup.BackupsSince(rootDir, started)
	if nativeArtifactPending(deployed.NotApplied) {
		return deployed, nil
	}
	return deployed, setup.RecordInstallation(rootDir, request)
}

// uninstall removes the deployed files and the MCP servers Takt registered, then retires the memory.
// The installation is forgotten only once the memory retirement finished.
func (runtime Runtime) uninstall(ctx context.Context, rootDir string, request setup.PlanRequest) (LifecycleResult, error) {
	end, err := setup.BeginOperation(rootDir, ActionUninstall)
	if err != nil {
		return LifecycleResult{}, err
	}
	defer end()
	// The managed Archify tree goes first, while the manifest still records
	// its receipt: a removal that fails stops here with the record intact, so
	// the next uninstall resumes it. A cancellation that already arrived
	// leaves it in place, like every target the loop below does not reach.
	archifyRelease := archifyUntouched
	if ctx.Err() == nil {
		if archifyRelease, err = removeOwnedArchify(rootDir); err != nil {
			return LifecycleResult{}, err
		}
	}
	result, err := setup.UninstallContext(ctx, rootDir)
	removed := LifecycleResult{Uninstall: result, Outcome: OutcomeCompleted}
	switch archifyRelease {
	case archifyUntouched:
		// Nothing of the managed tree to report.
	case archifyRemoved:
		removed.Uninstall.Removed = append(removed.Uninstall.Removed, model.ArchifySkillRelDir)
	case archifyKept:
		removed.Uninstall.Preserved = append(removed.Uninstall.Preserved, model.ArchifySkillRelDir)
	}
	if Cancelled(ctx, err) {
		// Targets stay recorded as installed: part of them remains. A removed
		// Archify tree counts as applied work.
		removed.Outcome = CancelledOutcome(len(removed.Uninstall.Released) + len(removed.Uninstall.Removed) + len(removed.Uninstall.Restored))
		// The retention choices belong to a completed uninstall: none ran.
		removed.Uninstall.NotApplied = slices.Concat(removed.Uninstall.NotApplied, runtime.Retention.Remove, runtime.Retention.Keep)
		return removed, nil
	}
	if err != nil {
		return removed, err
	}
	if err := removeCodegraphTree(rootDir); err != nil {
		return removed, err
	}
	if !runtime.removeMemory(ctx, rootDir, &removed) {
		// The memory may be kept set aside: the installation stays recorded, so the next uninstall
		// resumes its retirement instead of losing track of the user's data.
		return runtime.applyRetention(ctx, rootDir, removed)
	}
	if err := setup.ForgetInstallation(rootDir); err != nil {
		return removed, err
	}
	return runtime.applyRetention(ctx, rootDir, removed)
}

// acquireCodegraph is the CodeGraph prerequisite seam; tests replace it to avoid PATH and network.
var acquireCodegraph = codegraph.Acquire

// plannedPaths lists every artifact a plan set would write, for a run stopped before writing any.
func plannedPaths(plans []setup.TargetPlan) []string {
	var paths []string
	for _, plan := range plans {
		for _, artifact := range plan.Artifacts {
			paths = append(paths, artifact.Path)
		}
	}
	return paths
}

// memoryCrewArgs follow the takt-ai executable in the command of the crew's memory MCP server.
var memoryCrewArgs = []string{"memory", "mcp", "--crew"}

// InjectMemory registers the crew's memory MCP server in OpenCode under memory.ServerKey. Its command
// is this takt-ai executable.
func InjectMemory(rootDir string) error {
	_, err := injectMemoryWith(rootDir, filemerge.InjectMCPServer)
	return err
}

// RestoreMemory restores Takt's memory MCP server fields in OpenCode under
// memory.ServerKey even where the user changed them, keeping user-added keys,
// and reports whether opencode.json changed.
func RestoreMemory(rootDir string) (bool, error) {
	return injectMemoryWith(rootDir, filemerge.RestoreMCPServer)
}

func injectMemoryWith(rootDir string, apply func(string, string, []string, []byte) (model.InjectionResult, error)) (bool, error) {
	binary, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf(texts.LifecycleResolveExecutableFmt, err)
	}
	last, err := serverFields(rootDir, memory.ServerKey)
	if err != nil {
		return false, err
	}
	injected, err := apply(model.OpenCodeConfigPath(rootDir), memory.ServerKey, append([]string{binary}, memoryCrewArgs...), last)
	if err != nil {
		return false, fmt.Errorf(texts.LifecycleInjectServerFmt, memory.ServerKey, err)
	}
	if err := refreshManagedOwnership(rootDir, memory.ServerKey, injected); err != nil {
		return false, err
	}
	return injected.Changed, nil
}

// injectServer runs one MCP server's injection plus its ownership bookkeeping.
func injectServer(name, rootDir, command string,
	inject func(string, string, []byte) (model.InjectionResult, error),
	register func(string, string) error) (bool, error) {
	last, err := serverFields(rootDir, name)
	if err != nil {
		return false, err
	}
	injected, err := inject(rootDir, command, last)
	if err != nil {
		return false, fmt.Errorf(texts.LifecycleInjectServerFmt, name, err)
	}
	if err := refreshManagedOwnership(rootDir, name, injected); err != nil {
		return false, err
	}
	if err := register(rootDir, command); err != nil {
		return false, err
	}
	return injected.Changed, nil
}

// registerManagedCodegraph records the Takt-acquired codegraph install in the
// ownership manifest so the manifest-driven uninstall removes it, through one marker file of the npm package: the manifest tracks
// files, and uninstall clears the rest of the managed tree with it. A reused
// user binary is never recorded.
func registerManagedCodegraph(rootDir, codegraphCommand string) error {
	managed, err := filepath.Abs(codegraph.ManagedBinaryPath(rootDir))
	if err != nil {
		return nil
	}
	return registerManagedPath(rootDir, codegraphCommand, managed,
		filepath.Join(rootDir, filepath.FromSlash(codegraph.ManagedMarkerKey)))
}

// registerManagedPath records recorded in the ownership manifest when command
// is the Takt-managed binary, not a reused user binary.
func registerManagedPath(rootDir, command, managed, recorded string) error {
	if command != managed {
		return nil
	}
	return registerOwnedFile(rootDir, recorded, managedFileMode)
}

// registerOwnedFile adds file to the ownership manifest, owned by OpenCode.
func registerOwnedFile(rootDir, file string, mode os.FileMode) error {
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		manifest, err = setup.NewOwnershipManifest(), nil
	}
	if err != nil {
		return fmt.Errorf(texts.SetupOwnershipManifestLoadFmt, err)
	}
	relative, err := filepath.Rel(rootDir, file)
	if err != nil {
		return err
	}
	relative = filepath.ToSlash(relative)
	owners := manifest.Entries[relative].Targets
	if !slices.Contains(owners, setup.TargetOpenCode) {
		owners = append(owners, setup.TargetOpenCode)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf(texts.LifecycleRecordOwnershipFmt, relative, err)
	}
	entry, err := setup.NewOwnershipEntry(relative, content, mode, false, model.Empty, model.Empty, owners...)
	if err != nil {
		return err
	}
	manifest.Add(entry)
	return manifest.Save(rootDir)
}

// refreshManagedOwnership keeps the ownership manifest's SHA-256 baseline in
// step with the post-injection bytes and records the fields the injection
// wrote under writer. Servers inject after the deploy records ownership, so
// without this refresh a later uninstall would see the modified managed file
// as user-edited content, and would leave the injected fields behind.
// Files without a manifest entry (server-only files) are not Takt-owned and are skipped.
func refreshManagedOwnership(rootDir, writer string, injected model.InjectionResult) error {
	files := injected.Files
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf(texts.SetupOwnershipManifestLoadFmt, err)
	}
	changed := false
	for _, file := range files {
		relative, relErr := filepath.Rel(rootDir, file)
		if relErr != nil || strings.HasPrefix(relative, model.ParentDir) {
			continue
		}
		entry, managed := manifest.Entries[relative]
		if !managed {
			continue
		}
		current, readErr := os.ReadFile(file)
		if readErr != nil {
			return fmt.Errorf(texts.LifecycleRefreshOwnershipFmt, relative, readErr)
		}
		digest := sha256.Sum256(current)
		entry.SHA256 = hex.EncodeToString(digest[:])
		if len(injected.Fields) > 0 {
			entry.Applied = maps.Clone(entry.Applied)
			entry.Applied[writer] = injected.Fields
		}
		manifest.Entries[relative] = entry
		changed = true
	}
	if !changed {
		return nil
	}
	return manifest.Save(rootDir)
}

// serverFields returns the fields the ownership manifest records for the
// server name in the OpenCode config, nil when it records none.
func serverFields(rootDir, name string) ([]byte, error) {
	_, entry, _, err := configEntry(rootDir)
	return entry.Applied[name], err
}

// configRel is the OpenCode config's slash-relative path under rootDir, the
// form the ownership manifest and the preserve list name it by.
func configRel(rootDir string) (string, error) {
	config, err := filepath.Rel(rootDir, model.OpenCodeConfigPath(rootDir))
	return filepath.ToSlash(config), err
}

// configEntry reads the ownership manifest's entry for the OpenCode config,
// root-relative at config, and whether the manifest manages that config.
func configEntry(rootDir string) (string, setup.OwnershipEntry, bool, error) {
	config, err := configRel(rootDir)
	if err != nil {
		return model.Empty, setup.OwnershipEntry{}, false, err
	}
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return config, setup.OwnershipEntry{}, false, nil
	}
	if err != nil {
		return model.Empty, setup.OwnershipEntry{}, false, fmt.Errorf(texts.SetupOwnershipManifestLoadFmt, err)
	}
	entry, managed := manifest.Entries[config]
	return config, entry, managed, nil
}

// removeMemory deletes the memory and its model. A failure of either is reported as incomplete work,
// never as success. It reports whether the memory retirement finished; when it did not, the store may be
// kept set aside and a later uninstall resumes it.
func (runtime Runtime) removeMemory(ctx context.Context, rootDir string, result *LifecycleResult) bool {
	retired := true
	if err := runtime.retireMemory(ctx, rootDir, result); err != nil {
		result.Uninstall.Incomplete = append(result.Uninstall.Incomplete, setup.IncompleteItem{Subject: texts.IncompleteMemorySubject, Cause: err.Error()})
		retired = false
	}
	if err := os.RemoveAll(embed.ModelDir(rootDir)); err != nil {
		result.Uninstall.Incomplete = append(result.Uninstall.Incomplete, setup.IncompleteItem{Subject: texts.IncompleteMemoryModelSubject, Cause: err.Error()})
	}
	return retired
}

// retireMemory sets the memory directory aside and finishes every set-aside directory, including any an
// earlier uninstall left behind: it stops the owner, backs the store up when asked, and deletes it. A
// set-aside directory is never deleted unless every earlier step for it succeeded.
func (runtime Runtime) retireMemory(ctx context.Context, rootDir string, result *LifecycleResult) error {
	dir, err := memory.ResolveDir()
	if err != nil {
		return err
	}
	pending, err := SetAsideMemoryDirs(dir)
	if err != nil {
		return err
	}
	now := time.Now()
	if _, err := os.Stat(dir); err == nil {
		setAside := fmt.Sprintf(setAsidePathFmt, dir, removedMemorySuffix, now.UnixNano())
		if _, err := memory.SocketPath(setAside); err != nil {
			return fmt.Errorf(texts.MemoryNotSetAsideSocketFmt, dir, err)
		}
		if err := os.Rename(dir, setAside); err != nil {
			return fmt.Errorf(texts.MemoryNotSetAsideFmt, dir, err)
		}
		pending = append(pending, setAside)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var errs []error
	for _, setAside := range pending {
		if err := runtime.finishRetirement(ctx, rootDir, setAside, now, result); err != nil {
			errs = append(errs, fmt.Errorf(texts.MemoryKeptAtFmt, setAside, err))
		}
	}
	return errors.Join(errs...)
}

// finishRetirement stops the owner of one set-aside memory directory, backs its store up when the user
// retains the memory, and deletes the directory.
func (runtime Runtime) finishRetirement(ctx context.Context, rootDir, setAside string, now time.Time, result *LifecycleResult) error {
	if err := stopMemoryOwner(ctx, setAside); err != nil {
		return err
	}
	if runtime.RetainMemory {
		if err := backupMemory(ctx, rootDir, setAside, now, result); err != nil {
			return err
		}
	}
	return os.RemoveAll(setAside)
}

// stopMemoryOwner stops the owner serving dir, if any, and returns once it has released the directory.
// It never queries the owner first: dir may already be set aside, and a query that reads the store
// opens it at the owner's old path. An owner takes the lock file before anything else, so no lock file
// means no owner; StopOwner treats a lock nobody holds as an owner already gone.
func stopMemoryOwner(ctx context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, memory.LockFile)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return memory.StopOwner(ctx, dir)
}

// SetAsideMemoryDirs lists the directories earlier uninstalls set dir aside into, each still holding a
// memory that needs a retain-or-discard decision. The configured path is matched literally, never as a
// glob pattern, so no unrelated directory is ever selected.
func SetAsideMemoryDirs(dir string) ([]string, error) {
	parent := filepath.Dir(dir)
	entries, err := os.ReadDir(parent)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix := filepath.Base(dir) + removedMemorySuffix
	var found []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) {
			found = append(found, filepath.Join(parent, entry.Name()))
		}
	}
	return found, nil
}

// backupMemory starts an owner reachable only at setAside, writes the backup into the retained
// directory, and stops that owner. A directory without a store has nothing to back up.
func backupMemory(ctx context.Context, rootDir, setAside string, now time.Time, result *LifecycleResult) (err error) {
	status, err := memory.Ensure(ctx, setAside)
	if err != nil {
		return err
	}
	defer func() {
		if stopErr := stopMemoryOwner(ctx, setAside); stopErr != nil {
			err = errors.Join(err, stopErr)
		}
	}()
	if status.State == memory.StateNoStore {
		return nil
	}
	retained, err := setup.ReserveRetentionDir(rootDir, now)
	if err != nil {
		return err
	}
	memoryDir := filepath.Join(retained, setup.RetainedMemoryDirName)
	defer func() {
		if err != nil {
			// A failed backup leaves no partial copy; the directory goes too when nothing else shares it.
			_ = os.RemoveAll(memoryDir)
			_ = os.Remove(retained)
		}
	}()
	if err := os.MkdirAll(memoryDir, setup.RetainedDirectoryMode); err != nil {
		return err
	}
	admin, err := memory.DialAdmin(ctx, setAside)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, admin.Close()) }()
	out, err := admin.Backup(ctx, memory.BackupInput{Path: filepath.Join(memoryDir, memory.StoreFile)})
	if err != nil {
		return fmt.Errorf(texts.MemoryBackupStoreFailedFmt, err)
	}
	if result.RetainedMemory != model.Empty {
		// An earlier set-aside directory was backed up in this run too: its backup is still reported.
		result.Actions = append(result.Actions, texts.RetainedMemoryBackupPrefix+result.RetainedMemory)
	}
	result.RetainedDir, result.RetainedMemory = retained, out.Path
	return nil
}

// InjectCodegraph wires the codegraph MCP server into OpenCode, using
// codegraphCommand (from codegraph.Acquire) verbatim.
func InjectCodegraph(rootDir, codegraphCommand string) error {
	_, err := injectServer(codegraph.ServerKey, rootDir, codegraphCommand, codegraph.Inject, registerManagedCodegraph)
	return err
}

// RestoreCodegraph acquires the pinned CodeGraph tool and restores Takt's
// codegraph MCP server fields in OpenCode even where the user changed them,
// keeping user-added keys, and reports whether opencode.json changed.
func RestoreCodegraph(ctx context.Context, rootDir string) (bool, error) {
	command, err := acquireCodegraph(ctx, rootDir)
	if err != nil {
		return false, err
	}
	return injectServer(codegraph.ServerKey, rootDir, command, codegraph.Restore, registerManagedCodegraph)
}

// removeCodegraphTree clears the managed CodeGraph install once the
// manifest-driven uninstall dropped its marker file.
func removeCodegraphTree(rootDir string) error {
	marker := filepath.Join(rootDir, filepath.FromSlash(codegraph.ManagedMarkerKey))
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return removeManagedTree(rootDir, codegraph.ManagedPrefixKey, string(model.ComponentCodegraph))
}

// archifyRelease is what removeOwnedArchify did with the managed Archify tree.
type archifyRelease int

const (
	// archifyUntouched: the manifest records no managed tree, or the
	// recorded tree was already gone.
	archifyUntouched archifyRelease = iota
	// archifyRemoved: the managed tree was removed.
	archifyRemoved
	// archifyKept: the tree holds content its receipt does not list, so it
	// was left whole and released.
	archifyKept
)

// removeOwnedArchify removes the ownership-recorded Archify tree in place,
// guided by its receipt, and releases the record once the tree is gone, so a
// removal that stopped partway resumes on the next run. Only the recorded
// receipt digest qualifies, so another installation's copy is never mistaken
// for this one's. A tree carrying content the receipt does not list is left
// whole and released; so is a record whose receipt is already gone.
func removeOwnedArchify(rootDir string) (archifyRelease, error) {
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return archifyUntouched, nil
	}
	if err != nil {
		return archifyUntouched, fmt.Errorf(texts.SetupOwnershipManifestLoadFmt, err)
	}
	entry, owned := manifest.Entries[model.ArchifyManagedMarkerKey]
	if !owned {
		return archifyUntouched, nil
	}
	skillDir := model.ArchifySkillDir(rootDir)
	removable, err := archify.Removable(rootDir, entry.SHA256)
	if err != nil {
		return archifyUntouched, fmt.Errorf(texts.LifecycleInspectArchifyFmt, err)
	}
	release := archifyUntouched
	if removable {
		if err := archify.RemoveExtracted(rootDir, entry.SHA256); err != nil {
			return archifyUntouched, fmt.Errorf(texts.LifecycleRemoveArchifyFmt, err)
		}
		release = archifyRemoved
	} else {
		entries, err := os.ReadDir(skillDir)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return archifyUntouched, fmt.Errorf(texts.LifecycleRemoveArchifyFmt, err)
		case len(entries) > 0:
			release = archifyKept
		default:
			if err := os.Remove(skillDir); err != nil {
				return archifyUntouched, fmt.Errorf(texts.LifecycleRemoveArchifyFmt, err)
			}
		}
	}
	delete(manifest.Entries, model.ArchifyManagedMarkerKey)
	return release, manifest.Save(rootDir)
}

// removeManagedTree removes the managed tree at the slash-relative rel under
// rootDir. A symlinked ancestor that resolves inside rootDir is a supported
// layout; one that leaves it is refused before RemoveAll, so the removal never
// reaches outside the deployment root.
func removeManagedTree(rootDir, rel, label string) error {
	prefix, err := setup.SafeJoin(rootDir, rel)
	if err != nil {
		return fmt.Errorf(texts.LifecycleRemoveManagedFmt, label, err)
	}
	if err := os.RemoveAll(prefix); err != nil {
		return fmt.Errorf(texts.LifecycleRemoveManagedFmt, label, err)
	}
	return nil
}

// cleanupDeselectedArchify releases Takt's Archify artifacts when a sync
// deselects ComponentArchify. A managed tree changed since extraction is
// released and reported as retained (see removeOwnedArchify); the bridge skill
// files follow uninstall's rules through setup.ReleasePaths.
func cleanupDeselectedArchify(ctx context.Context, rootDir string) (retained, restored []string, err error) {
	release, err := removeOwnedArchify(rootDir)
	if err != nil {
		return nil, nil, err
	}
	if release == archifyKept {
		retained = append(retained, model.ArchifySkillRelDir)
	}
	pack, err := catalog.LoadPackages()
	if err != nil {
		return retained, nil, fmt.Errorf(texts.LoadCatalogPackagesFmt, err)
	}
	var paths []string
	for _, skill := range pack.Skills {
		if skill.ID != opencode.ArchifyBridgeSkill {
			continue
		}
		for _, f := range skill.Files {
			paths = append(paths, model.OpenCodeSkillsDir+model.Slash+opencode.ArchifyBridgeSkill+model.Slash+f.Path)
		}
	}
	// The deployment this cleanup follows has already committed, so the
	// cleanup finishes too, like the steps around it.
	released, err := setup.ReleasePaths(context.WithoutCancel(ctx), rootDir, paths...)
	if err != nil {
		return retained, nil, fmt.Errorf(texts.LifecycleReleaseBridgeSkillFmt, err)
	}
	return append(retained, released.Preserved...), released.Restored, nil
}
