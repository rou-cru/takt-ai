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
)

// LifecycleResult is the union of deploy and uninstall outcomes.
type LifecycleResult struct {
	Changed   []string
	Unchanged []string
	Removed   []string
	Preserved []string
	// Restored lists pre-existing files uninstall, or a sync deselecting
	// Archify, put back to their pre-install content
	// (setup.UninstallResult.Restored).
	Restored []string
	Actions  []string
	// Outcome says whether the operation completed or a cancellation stopped
	// it at a stable point; NotApplied lists the planned work a
	// cancellation left undone.
	Outcome    Outcome
	NotApplied []string
	// RetainedDir is the retained directory reserved for the memory backup, and RetainedMemory the
	// backup file inside it; both are empty when no memory was retained.
	RetainedDir    string
	RetainedMemory string
	// BackupDir is set when a cancelled operation replaced files whose
	// copies were written to setup.BackupDir during this run.
	BackupDir string
	// Incomplete lists requested work that has no supported removal
	// mechanism, reported honestly instead of failing the operation:
	// the uninstall completed, this entry did not.
	Incomplete []string
	// Retained lists planned paths kept as they are (setup.DeploymentResult.Retained).
	Retained []string
	// BackedUp lists replaced paths with the copy of their earlier content
	// under setup.BackupDir (setup.DeploymentResult.BackedUp).
	BackedUp []setup.Backup
	// ReloadAttempted and ReloadError describe the post-deployment OpenCode
	// handoff separately from file deployment. A reload failure is functional
	// evidence, not a rollback trigger: the files are already valid on disk.
	ReloadAttempted bool
	ReloadError     error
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
	prefix := opencode.ConfigDir() + "/"
	return slices.ContainsFunc(notApplied, func(path string) bool { return strings.HasPrefix(path, prefix) })
}

const (
	// removedMemorySuffix names the directory uninstall sets the memory directory aside into, so no
	// ensure finds it at its configured path and no adapter can relaunch an owner.
	removedMemorySuffix = ".removed-"

	// managedFileMode makes Takt-acquired executable files usable by their owner
	// and group while keeping other users from writing them.
	managedFileMode os.FileMode = 0o755
)

// Runtime carries external provider-action execution seams.
type Runtime struct {
	ProviderActions setup.ProviderRuntime
	// OpenCodeHandshake is an install preflight. Production constructors set it
	// to the native V2 API; nil keeps low-level lifecycle tests deterministic.
	OpenCodeHandshake func(context.Context) error
	// Reload is the final handoff after a completed OpenCode deployment.
	Reload func(context.Context) error
	// RetainMemory makes uninstall back the memory up into the retained directory before deleting
	// it (PR-INS-35). The zero value discards it.
	RetainMemory bool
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
	case "install", "sync":
		plans, removals, err := installPlans(request)
		if err != nil {
			return nil, err
		}
		conflicts, err := setup.DetectConflicts(rootDir, plans)
		if err != nil {
			return nil, err
		}
		return InstallPreview{Plans: plans, Conflicts: conflicts, Removals: removals}, nil
	case "uninstall":
		return setup.PreviewUninstall(rootDir, uninstallTargets()...)
	default:
		return nil, fmt.Errorf("unsupported action %q", action)
	}
}

// installPlans is every plan install and sync deploy: the OpenCode plan plus
// the active skills, with the removals dropped from the selection.
func installPlans(request setup.PlanRequest) ([]setup.TargetPlan, []catalog.Removal, error) {
	components, _, err := setup.ResolveComponents(request.Components)
	if err != nil {
		return nil, nil, err
	}
	plans, removals, err := setup.BuildTargetPlans(request)
	if err != nil {
		return nil, nil, err
	}
	skillPlan, err := skills.BuildSkillPlan(components...)
	if err != nil {
		return nil, nil, err
	}
	return append(plans, skillPlan), removals, nil
}

// uninstallTargets is what an uninstall removes: OpenCode plus the skills.
func uninstallTargets() []setup.OwnershipTarget {
	return []setup.OwnershipTarget{setup.TargetOpenCode, setup.TargetSkills}
}

// Run executes one lifecycle operation with this runtime's provider-action
// seams. preserve names paths to exclude from deployment. A cancellation is a
// typed Outcome with a nil error, never a failure.
func (runtime Runtime) Run(ctx context.Context, action string, rootDir string, request setup.PlanRequest, preserve ...string) (LifecycleResult, error) {
	switch action {
	case "install", "sync":
		return runtime.install(ctx, action, rootDir, request, preserve)
	case "uninstall":
		return runtime.uninstall(ctx, rootDir, request)
	default:
		return LifecycleResult{}, fmt.Errorf("unsupported action %q", action)
	}
}

func (runtime Runtime) install(ctx context.Context, action, rootDir string, request setup.PlanRequest, preserve []string) (LifecycleResult, error) {
	started := time.Now()
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Preparing installation plan"})
	// Removals were already surfaced to the user by PreviewLifecycle before
	// this request was authorized; applying does not need to see them again.
	plans, _, err := installPlans(request)
	if err != nil {
		return LifecycleResult{}, err
	}
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Checking OpenCode connection"})
	if err := runtime.handshake(ctx, request); err != nil {
		return LifecycleResult{}, err
	}
	end, err := setup.BeginOperation(rootDir, action)
	if err != nil {
		return LifecycleResult{}, err
	}
	defer end()
	// Decided under the operation lock, before any prerequisite or file is written.
	if err := setup.RejectKeptIncompatible(rootDir, plans, action == "sync", preserve...); err != nil {
		return LifecycleResult{}, err
	}
	// Acquiring a prerequisite replaces a stale managed copy, so that copy is
	// set aside into the backups first and restored when nothing is applied.
	var aside []setup.SetAsideEntry
	var archifyInstalled bool
	notApplied := func(result LifecycleResult, err error) (LifecycleResult, error) {
		// An Archify tree this run extracted is discarded with nothing applied;
		// a reused copy stays, and a replaced one returns through its set-aside entry.
		if archifyInstalled {
			err = errors.Join(err, removeManagedTree(rootDir, model.ArchifySkillRelDir, "archify"))
		}
		return result, errors.Join(err, restoreSetAside(aside))
	}
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Acquiring the memory model"})
	err = runtime.acquireModel(ctx, rootDir)
	if Cancelled(ctx, err) {
		return notApplied(LifecycleResult{Outcome: OutcomeCancelledNothingApplied, NotApplied: plannedPaths(plans)}, nil)
	}
	if err != nil {
		return notApplied(LifecycleResult{}, fmt.Errorf("memory model unavailable: %w", err))
	}
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Checking CodeGraph capability"})
	if aside, err = setAsideStale(rootDir, codegraph.ManagedPrefixKey(), codegraph.Resolve, aside); err != nil {
		return notApplied(LifecycleResult{}, err)
	}
	codegraphCommand, err := acquireCodegraph(ctx, rootDir)
	if Cancelled(ctx, err) {
		return notApplied(LifecycleResult{Outcome: OutcomeCancelledNothingApplied, NotApplied: plannedPaths(plans)}, nil)
	}
	if err != nil {
		return notApplied(LifecycleResult{}, fmt.Errorf("codegraph capability unavailable: requires CodeGraph %s or newer, which is not on PATH and could not be installed: %w", codegraph.CodegraphVersion, err))
	}
	resolvedComponents, _, _ := setup.ResolveComponents(request.Components)
	archifySelected := slices.Contains(resolvedComponents, model.ComponentArchify)
	if archifySelected {
		runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Checking Archify capability"})
		manifest := runtime.archifyManifest()
		if archifyMarkerOwned(rootDir) {
			// A managed copy that no longer matches the tree Takt extracted, such
			// as one missing an asset, is replaced like an incompatible one.
			usable := func(root string) (string, bool) {
				binPath, found := manifest.Resolve(root)
				return binPath, found && archify.Intact(root)
			}
			if aside, err = setAsideStale(rootDir, model.ArchifySkillRelDir, usable, aside); err != nil {
				return notApplied(LifecycleResult{}, err)
			}
		}
		_, archifyInstalled, err = manifest.Acquire(ctx, http.DefaultClient, rootDir)
		if Cancelled(ctx, err) {
			return notApplied(LifecycleResult{Outcome: OutcomeCancelledNothingApplied, NotApplied: plannedPaths(plans)}, nil)
		}
		if err != nil {
			return notApplied(LifecycleResult{}, fmt.Errorf("archify capability unavailable: %w", err))
		}
	}
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Preparing managed files", Total: len(plannedPaths(plans))})
	result, err := deploy(ctx, action, rootDir, plans, runtime.ProviderActions, runtime.Progress, preserve...)
	// Files are written from here on: a later failure still reports them
	// alongside the error, so callers can show partial work honestly.
	deployed := LifecycleResult{
		Changed:    result.Changed,
		Unchanged:  result.Unchanged,
		Actions:    result.Actions,
		NotApplied: result.NotApplied,
		Incomplete: result.Incomplete,
		Retained:   result.Retained,
		BackedUp:   result.BackedUp,
		Outcome:    OutcomeCompleted,
	}
	cancelled := Cancelled(ctx, err)
	if len(result.Changed) == 0 && (err != nil || cancelled) {
		if cancelled {
			return notApplied(recordCancelled(rootDir, request, deployed, started))
		}
		return notApplied(deployed, err)
	}
	for _, entry := range aside {
		deployed.BackedUp = append(deployed.BackedUp, entry.Backup())
	}
	if cancelled {
		return recordCancelled(rootDir, request, deployed, started)
	}
	if err != nil {
		return deployed, err
	}
	return runtime.finishInstall(ctx, action, rootDir, request, codegraphCommand, archifySelected, archifyInstalled, deployed)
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
// store; sync only ensures the owner. A running owner that reports another version than this build is
// replaced, here only (PR-SET-37).
func startMemory(ctx context.Context, action string) error {
	dir, err := memory.ResolveDir()
	if err != nil {
		return err
	}
	status, err := memory.Start(ctx, dir, action == "install")
	if err != nil || status.Version == setup.BuildVersion {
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

func (runtime Runtime) handshake(ctx context.Context, request setup.PlanRequest) error {
	if runtime.OpenCodeHandshake == nil {
		return nil
	}
	if err := runtime.OpenCodeHandshake(ctx); err != nil {
		return fmt.Errorf("OpenCode V2 preflight failed: %w", err)
	}
	return nil
}

func deploy(ctx context.Context, action, rootDir string, plans []setup.TargetPlan, provider setup.ProviderRuntime, progress func(setup.DeploymentProgress), preserve ...string) (setup.DeploymentResult, error) {
	if action == "install" {
		return setup.ApplyContextProgress(ctx, rootDir, plans, provider, progress, preserve...)
	}
	return setup.SyncContextProgress(ctx, rootDir, plans, provider, progress, preserve...)
}

// finishInstall registers the memory and CodeGraph MCP servers after deployment, starts the memory
// service when asked, installs the sandbox dependency, records Archify ownership or cleans up
// deselected Archify assets, records the installation, and reloads OpenCode.
func (runtime Runtime) finishInstall(ctx context.Context, action, rootDir string, request setup.PlanRequest, codegraphCommand string, archifySelected, archifyInstalled bool, deployed LifecycleResult) (LifecycleResult, error) {
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Installing memory integration"})
	if err := InjectMemory(rootDir); err != nil {
		return deployed, err
	}
	if runtime.StartMemory {
		runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Starting the memory service"})
		if err := startMemory(ctx, action); err != nil {
			return deployed, fmt.Errorf("memory service did not become ready: %w", err)
		}
	}
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Installing CodeGraph integration"})
	if err := InjectCodegraph(rootDir, codegraphCommand); err != nil {
		return deployed, fmt.Errorf("inject CodeGraph MCP server: %w", err)
	}
	deployed.Actions = append(deployed.Actions, "codegraph-install")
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
			deployed.Actions = append(deployed.Actions, "archify-install")
		}
	} else {
		retained, restored, err := cleanupDeselectedArchify(ctx, rootDir)
		if err != nil {
			return deployed, err
		}
		deployed.Retained = append(deployed.Retained, retained...)
		deployed.Restored = append(deployed.Restored, restored...)
	}
	retained, restored, retired, err := retireSandboxAdapter(ctx, rootDir)
	if err != nil {
		deployed.Incomplete = append(deployed.Incomplete, fmt.Sprintf("retired sandbox adapter was not removed: %v", err))
	}
	if retired {
		deployed.Actions = append(deployed.Actions, "sandbox-adapter-retired")
	}
	deployed.Retained = append(deployed.Retained, retained...)
	deployed.Restored = append(deployed.Restored, restored...)
	runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Recording installation"})
	if err := setup.RecordInstallation(rootDir, request); err != nil {
		return deployed, err
	}
	if runtime.Reload != nil {
		runtime.report(setup.DeploymentProgress{Stage: "preparing", Message: "Reloading OpenCode"})
		deployed.ReloadAttempted = true
		deployed.ReloadError = runtime.Reload(ctx)
	}
	return deployed, nil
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
	end, err := setup.BeginOperation(rootDir, "uninstall")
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
	result, err := setup.UninstallContext(ctx, rootDir, uninstallTargets()...)
	removed := LifecycleResult{Removed: result.Removed, Preserved: result.Preserved, Restored: result.Restored, NotApplied: result.NotApplied, Outcome: OutcomeCompleted}
	switch archifyRelease {
	case archifyRemoved:
		removed.Removed = append(removed.Removed, model.ArchifySkillRelDir)
	case archifyKept:
		removed.Preserved = append(removed.Preserved, model.ArchifySkillRelDir)
	}
	if Cancelled(ctx, err) {
		// Targets stay recorded as installed: part of them remains. A removed
		// Archify tree counts as applied work.
		removed.Outcome = CancelledOutcome(len(removed.Removed) + len(removed.Restored))
		return removed, nil
	}
	if err != nil {
		return removed, err
	}
	if err := removeMemoryServer(rootDir); err != nil {
		return removed, err
	}
	if err := removeCodegraph(rootDir); err != nil {
		return removed, err
	}
	if !runtime.removeMemory(ctx, rootDir, &removed) {
		// The memory may be kept set aside: the installation stays recorded, so the next uninstall
		// resumes its retirement instead of losing track of the user's data.
		return removed, nil
	}
	return removed, setup.ForgetInstallation(rootDir)
}

// acquireCodegraph is the CodeGraph prerequisite seam; tests replace it to avoid PATH and network.
var acquireCodegraph = codegraph.Acquire

// retiredSandboxAdapter is the plugin module earlier releases deployed to wrap
// specialist shells with @anthropic-ai/sandbox-runtime, and
// retiredSandboxRuntime the package they npm-installed beside it. Shells are now
// supervised by the VFS plugin itself, so both are retired from installations
// that still carry them.
var (
	retiredSandboxAdapter = opencode.ConfigDir() + "/plugins/takt-sandbox.mjs"
	retiredSandboxRuntime = opencode.ConfigDir() + "/plugins/node_modules/@anthropic-ai/sandbox-runtime"
)

// retireSandboxAdapter releases the retired adapter the way a deselected
// component's files are released, and removes the package installed for it.
// It reports the paths kept or restored, and whether anything was retired.
func retireSandboxAdapter(ctx context.Context, rootDir string) (retained, restored []string, retired bool, err error) {
	// The deployment this cleanup follows has already committed, so the
	// cleanup finishes too, like the steps around it.
	released, err := setup.ReleasePaths(context.WithoutCancel(ctx), rootDir, retiredSandboxAdapter)
	if err != nil {
		return nil, nil, false, fmt.Errorf("release %s: %w", retiredSandboxAdapter, err)
	}
	retired = len(released.Removed) > 0 || len(released.Restored) > 0
	runtimeDir := filepath.Join(rootDir, filepath.FromSlash(retiredSandboxRuntime))
	if _, statErr := os.Lstat(runtimeDir); statErr == nil {
		if err := os.RemoveAll(runtimeDir); err != nil {
			return released.Preserved, released.Restored, retired, fmt.Errorf("remove %s: %w", retiredSandboxRuntime, err)
		}
		retired = true
	}
	return released.Preserved, released.Restored, retired, nil
}

// InstallCodegraph acquires the pinned CodeGraph tool and writes the MCP entry
// with its resolved absolute path. CodeGraph is a required workspace capability;
// acquisition or injection errors must be reported to the caller.
func InstallCodegraph(ctx context.Context, rootDir string) error {
	command, err := acquireCodegraph(ctx, rootDir)
	if err != nil {
		return err
	}
	return InjectCodegraph(rootDir, command)
}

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
	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve takt-ai executable: %w", err)
	}
	injected, err := filemerge.InjectMCPServer(model.OpenCodeConfigPath(rootDir), memory.ServerKey, append([]string{binary}, memoryCrewArgs...))
	if err != nil {
		return fmt.Errorf("inject %s: %w", memory.ServerKey, err)
	}
	return refreshManagedOwnership(rootDir, injected.Files)
}

// injectServer runs one MCP server's injection plus its ownership bookkeeping.
func injectServer(name, rootDir, command string,
	inject func(string, string) (model.InjectionResult, error),
	register func(string, string) error) error {
	injected, err := inject(rootDir, command)
	if err != nil {
		return fmt.Errorf("inject %s: %w", name, err)
	}
	if err := refreshManagedOwnership(rootDir, injected.Files); err != nil {
		return err
	}
	return register(rootDir, command)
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
		filepath.Join(rootDir, filepath.FromSlash(codegraph.ManagedMarkerKey())))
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
		return fmt.Errorf("load ownership manifest: %w", err)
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
		return fmt.Errorf("record ownership of %q: %w", relative, err)
	}
	entry, err := setup.NewOwnershipEntry(relative, content, mode, false, "", "", owners...)
	if err != nil {
		return err
	}
	if err := manifest.Add(entry); err != nil {
		return err
	}
	return manifest.Save(rootDir)
}

// refreshManagedOwnership keeps the ownership manifest's SHA-256 baseline in
// step with the post-injection bytes. Servers inject after the deploy records
// ownership, so without this refresh a later uninstall would see the modified
// managed file as user-edited content and preserve it instead of removing it.
// Files without a manifest entry (server-only files) are not Takt-owned and are skipped.
func refreshManagedOwnership(rootDir string, files []string) error {
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("load ownership manifest: %w", err)
	}
	changed := false
	for _, file := range files {
		relative, relErr := filepath.Rel(rootDir, file)
		if relErr != nil || strings.HasPrefix(relative, "..") {
			continue
		}
		entry, managed := manifest.Entries[relative]
		if !managed {
			continue
		}
		current, readErr := os.ReadFile(file)
		if readErr != nil {
			return fmt.Errorf("refresh ownership for %q: %w", relative, readErr)
		}
		digest := sha256.Sum256(current)
		entry.SHA256 = hex.EncodeToString(digest[:])
		manifest.Entries[relative] = entry
		changed = true
	}
	if !changed {
		return nil
	}
	return manifest.Save(rootDir)
}

// removeMemoryServer unregisters the crew's memory MCP server, so new OpenCode starts spawn no adapter.
func removeMemoryServer(rootDir string) error {
	return removeServer(memory.ServerKey, rootDir, func(root string) (model.InjectionResult, error) {
		return filemerge.RemoveMCPServer(model.OpenCodeConfigPath(root), memory.ServerKey)
	})
}

// removeMemory deletes the memory and its model. A failure of either is reported as incomplete work,
// never as success. It reports whether the memory retirement finished; when it did not, the store may be
// kept set aside and a later uninstall resumes it.
func (runtime Runtime) removeMemory(ctx context.Context, rootDir string, result *LifecycleResult) bool {
	retired := true
	if err := runtime.retireMemory(ctx, rootDir, result); err != nil {
		result.Incomplete = append(result.Incomplete, "memory: "+err.Error())
		retired = false
	}
	if err := os.RemoveAll(embed.ModelDir(rootDir)); err != nil {
		result.Incomplete = append(result.Incomplete, "memory model: "+err.Error())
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
		setAside := fmt.Sprintf("%s%s%d", dir, removedMemorySuffix, now.UnixNano())
		if _, err := memory.SocketPath(setAside); err != nil {
			return fmt.Errorf("%s was not set aside and stays in place: its set-aside path cannot host an owner for the backup: %w", dir, err)
		}
		if err := os.Rename(dir, setAside); err != nil {
			return fmt.Errorf("%s was not set aside and stays in place: %w", dir, err)
		}
		pending = append(pending, setAside)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var errs []error
	for _, setAside := range pending {
		if err := runtime.finishRetirement(ctx, rootDir, setAside, now, result); err != nil {
			errs = append(errs, fmt.Errorf("kept at %s: %w", setAside, err))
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
func stopMemoryOwner(ctx context.Context, dir string) error {
	probeCtx, cancel := context.WithTimeout(ctx, memory.ProbeTimeout)
	defer cancel()
	_, err := memory.Probe(probeCtx, dir)
	if err != nil && !errors.Is(err, memory.ErrUnreachable) {
		return err
	}
	if errors.Is(err, memory.ErrUnreachable) {
		// An owner takes the lock before it binds its socket, so an unanswered socket proves no owner
		// only when there is no lock file. StopOwner leaves a lock nobody holds alone.
		if _, statErr := os.Stat(filepath.Join(dir, memory.LockFile)); errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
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
		return fmt.Errorf("back up the store: %w", err)
	}
	if result.RetainedMemory != "" {
		// An earlier set-aside directory was backed up in this run too: its backup is still reported.
		result.Actions = append(result.Actions, "retained memory backup: "+result.RetainedMemory)
	}
	result.RetainedDir, result.RetainedMemory = retained, out.Path
	return nil
}

// removeServer strips one MCP server's footprint.
func removeServer(name, rootDir string, remove func(string) (model.InjectionResult, error)) error {
	if _, err := remove(rootDir); err != nil {
		return fmt.Errorf("remove %s: %w", name, err)
	}
	return nil
}

// InjectCodegraph wires the codegraph MCP server into OpenCode, using
// codegraphCommand (from codegraph.Acquire) verbatim.
func InjectCodegraph(rootDir, codegraphCommand string) error {
	return injectServer("codegraph", rootDir, codegraphCommand, codegraph.Inject, registerManagedCodegraph)
}

// removeCodegraph strips the codegraph MCP entry from the uninstalled harness
// and, once the manifest-driven uninstall dropped the managed install's marker
// file, clears the rest of that tree.
func removeCodegraph(rootDir string) error {
	if err := removeServer("codegraph", rootDir, codegraph.Remove); err != nil {
		return err
	}
	marker := filepath.Join(rootDir, filepath.FromSlash(codegraph.ManagedMarkerKey()))
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return removeManagedTree(rootDir, codegraph.ManagedPrefixKey(), "codegraph")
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

// removeOwnedArchify removes the Archify tree the ownership manifest records
// as Takt's, in place and guided by its receipt (archify.RemoveExtracted), and
// releases the record only once the tree is gone. Only the receipt whose
// digest the manifest recorded qualifies, so a copy from another installation
// is never taken for this one's. A removal that stops partway keeps the record
// and leaves a tree that is still removable, so the next run resumes it. A
// tree that could not be inspected keeps the record too, so a retry once it
// is readable again still removes it. A tree with content the receipt does
// not list is left whole and released. A record whose receipt is gone, left
// by a run that removed the tree but failed to save the manifest, is
// released, keeping whatever content remains.
func removeOwnedArchify(rootDir string) (archifyRelease, error) {
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return archifyUntouched, nil
	}
	if err != nil {
		return archifyUntouched, fmt.Errorf("load ownership manifest: %w", err)
	}
	entry, owned := manifest.Entries[model.ArchifyManagedMarkerKey]
	if !owned {
		return archifyUntouched, nil
	}
	skillDir := model.ArchifySkillDir(rootDir)
	removable, err := archify.Removable(rootDir, entry.SHA256)
	if err != nil {
		return archifyUntouched, fmt.Errorf("inspect managed archify: %w", err)
	}
	release := archifyUntouched
	if removable {
		if err := archify.RemoveExtracted(rootDir, entry.SHA256); err != nil {
			return archifyUntouched, fmt.Errorf("remove managed archify: %w", err)
		}
		release = archifyRemoved
	} else {
		entries, err := os.ReadDir(skillDir)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return archifyUntouched, fmt.Errorf("remove managed archify: %w", err)
		case len(entries) > 0:
			release = archifyKept
		default:
			if err := os.Remove(skillDir); err != nil {
				return archifyUntouched, fmt.Errorf("remove managed archify: %w", err)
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
		return fmt.Errorf("remove managed %s: %w", label, err)
	}
	if err := os.RemoveAll(prefix); err != nil {
		return fmt.Errorf("remove managed %s: %w", label, err)
	}
	return nil
}

// archifyBridgeSkill is the catalog skill that introduces Archify to agents.
const archifyBridgeSkill = "takt-archify"

// cleanupDeselectedArchify releases Takt's Archify artifacts when a sync
// deselects ComponentArchify. A managed tree changed since extraction is
// released and returned as retained (see removeOwnedArchify). Bridge skill
// files go through setup.ReleasePaths, as uninstall treats them: unchanged
// files Takt created are removed, edited ones are retained, and a file that
// predates Takt is restored from its backup or kept as it is.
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
		return retained, nil, fmt.Errorf("load catalog packages: %w", err)
	}
	// The bridge skill is deployed under both skill roots.
	bridgeRoots := []string{model.OpenCodeSkillsDir + "/" + archifyBridgeSkill, opencode.DeployPath("skills/" + archifyBridgeSkill)}
	var paths []string
	for _, skill := range pack.Skills {
		if skill.ID != archifyBridgeSkill {
			continue
		}
		for _, f := range skill.Files {
			for _, bridgeRoot := range bridgeRoots {
				paths = append(paths, bridgeRoot+"/"+f.Path)
			}
		}
	}
	// The deployment this cleanup follows has already committed, so the
	// cleanup finishes too, like the steps around it.
	released, err := setup.ReleasePaths(context.WithoutCancel(ctx), rootDir, paths...)
	if err != nil {
		return retained, nil, fmt.Errorf("release archify bridge skill: %w", err)
	}
	return append(retained, released.Preserved...), released.Restored, nil
}
