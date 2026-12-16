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

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	artifactutil "github.com/rou-cru/takt-ai/takt/internal/artifacts"
	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
)

// loadOrCreateManifest loads the ownership manifest for rootDir, or returns an empty manifest when none exists.
func loadOrCreateManifest(rootDir string) (*OwnershipManifest, error) {
	manifest, err := LoadOwnershipManifest(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return NewOwnershipManifest(), nil
	}
	return manifest, err
}

// TargetPlan is the plain setup input supplied by a native adapter.
// Target is opaque to setup; its manifest and artifacts define the target's ownership.
type TargetPlan struct {
	// Target identifies the owning agent; setup treats it opaquely.
	Target string
	// ManagedPaths are the normalized paths this target owns.
	ManagedPaths []string
	// Artifacts is the rendered content ready for deployment.
	Artifacts []Artifact
	// Actions are provider commands that run after a complete deployment.
	Actions []ProviderAction
}

// ApplyContext applies plans with cooperative cancellation; see
// DeployContextProgress. Provider actions run only after a complete deployment.
func ApplyContext(ctx context.Context, rootDir string, plans []TargetPlan, runtime ProviderRuntime, preserve ...string) (DeploymentResult, error) {
	return deployPipeline(ctx, rootDir, plans, runtime, nil, false, preserve)
}

// ApplyContextProgress applies plans and reports staging and commit progress;
// applied events are provisional until it returns nil, because a later commit
// failure rolls the transaction back.
func ApplyContextProgress(ctx context.Context, rootDir string, plans []TargetPlan, runtime ProviderRuntime, progress func(DeploymentProgress), preserve ...string) (DeploymentResult, error) {
	return deployPipeline(ctx, rootDir, plans, runtime, progress, false, preserve)
}

// SyncContextProgress syncs plans while preserving locally edited managed
// files, so a sync never overwrites a user change; it reports staging and
// commit progress.
func SyncContextProgress(ctx context.Context, rootDir string, plans []TargetPlan, runtime ProviderRuntime, progress func(DeploymentProgress), preserve ...string) (DeploymentResult, error) {
	return deployPipeline(ctx, rootDir, plans, runtime, progress, true, preserve)
}

// deployPipeline deploys plans under deployPolicy, keeping what the user
// keeps, and every user change when syncing.
func deployPipeline(ctx context.Context, rootDir string, plans []TargetPlan, runtime ProviderRuntime, progress func(DeploymentProgress), syncing bool, preserve []string) (DeploymentResult, error) {
	if strings.TrimSpace(rootDir) == "" {
		return DeploymentResult{}, fmt.Errorf("deployment root is required")
	}
	_, artifacts, _, err := flattenPlans(plans)
	if err != nil {
		return DeploymentResult{}, err
	}
	manifest, err := loadOrCreateManifest(rootDir)
	if err != nil {
		return DeploymentResult{}, err
	}
	skip, wins, err := deployPolicy(rootDir, manifest, artifacts, syncing, preserve)
	if err != nil {
		return DeploymentResult{}, err
	}
	return applyPipeline(ctx, rootDir, plans, skip, manifest, runtime, progress, wins)
}

// applyPipeline runs the shared preflight→apply→provider-actions spine.
// skip holds the files left untouched; wins names, per JSON config, how a
// user change is decided (see plannedConfig for the default).
func applyPipeline(ctx context.Context, rootDir string, plans []TargetPlan, skip map[string]bool, manifest *OwnershipManifest, runtime ProviderRuntime, progress func(DeploymentProgress), wins map[string]filemerge.TaktWins) (DeploymentResult, error) {
	return applyPipelineSnapshots(ctx, rootDir, plans, skip, manifest, runtime, progress, wins, nil)
}

func applyPipelineSnapshots(ctx context.Context, rootDir string, plans []TargetPlan, skip map[string]bool, manifest *OwnershipManifest, runtime ProviderRuntime, progress func(DeploymentProgress), wins map[string]filemerge.TaktWins, snapshots map[string][]byte) (DeploymentResult, error) {
	actions, err := preflightProviderActions(plans, runtime)
	if err != nil {
		return DeploymentResult{}, err
	}
	result, err := applyPlans(ctx, rootDir, plans, skip, manifest, progress, wins, snapshots)
	if err != nil {
		return notAppliedActions(result, actions), err
	}
	return executeProviderActions(result, actions, runtime, progress)
}

// notAppliedActions adds the provider actions a cancelled deployment never
// reached to its not-applied work.
func notAppliedActions(result DeploymentResult, actions []ProviderAction) DeploymentResult {
	if len(result.NotApplied) == 0 {
		return result
	}
	for _, action := range actions {
		result.NotApplied = append(result.NotApplied, action.ID)
	}
	return result
}

// skipSet builds a skip map from a preserve-path list, or nil when empty so
// applyPlans keeps behaving exactly as it did before preserve existed.
func skipSet(preserve []string) map[string]bool {
	if len(preserve) == 0 {
		return nil
	}
	skip := make(map[string]bool, len(preserve))
	for _, path := range preserve {
		skip[path] = true
	}
	return skip
}

// ConflictEntry is a plan artifact whose on-disk content differs from what
// Takt would deploy, in a case where the automatic resolution is not
// obviously right for every user; see DetectConflicts.
type ConflictEntry struct {
	// Path is the artifact's root-relative path, suitable for passing back
	// into the preserve list of ApplyContext/SyncContext.
	Path string
	// Reason is "pre-existing" (unmanaged content Takt would overwrite, including
	// unmanaged JSON that does not parse as an object), "user-edited", or "missing".
	Reason string
	// Impact is ImpactUnrelated, ImpactUncertain or ImpactIncompatible; see
	// classifyConflict for the rule set.
	Impact string
	// Affects names the capability the file defines, in user terms.
	Affects string
	// Consequence explains, in one sentence, what keeping the file means.
	Consequence string
	// Alternative is the viable route when Impact is ImpactIncompatible.
	Alternative string
	// Fields are the JSON Pointers, in a JSON config, that both the user and
	// Takt changed: the only content keeping or restoring decides.
	Fields []string
	// SHA256 is the hex digest of the content on disk ("" when missing), the
	// content a risk acceptance refers to.
	SHA256 string
	// Accepted reports the user already kept this exact content with this impact, so it must not be asked again.
	Accepted bool
	// Line and Column locate the parse failure of unmanaged JSON that Takt
	// cannot merge into; both are zero for any other conflict.
	Line   int
	Column int
	// ReplaceErr explains why Takt cannot replace this unmanaged destination
	// (such as a symlink), allowing callers to keep it while blocking replacement.
	ReplaceErr string
}

// DetectConflicts previews where deploying would overwrite unowned content or
// discard a user edit, without writing or mutating state.
func DetectConflicts(rootDir string, plans []TargetPlan) ([]ConflictEntry, error) {
	_, artifacts, _, err := flattenPlans(plans)
	if err != nil {
		return nil, err
	}
	manifest, err := loadOrCreateManifest(rootDir)
	if err != nil {
		return nil, err
	}
	accepted := loadRiskAcceptances(rootDir)
	var conflicts []ConflictEntry
	for _, artifact := range artifacts {
		conflict, include, err := detectArtifactConflict(rootDir, artifact, manifest, accepted)
		if err != nil {
			return nil, err
		}
		if include {
			conflicts = append(conflicts, conflict)
		}
	}
	return conflicts, nil
}

// RejectKeptIncompatible refuses an apply that would keep an incompatible file:
// one the caller preserved, or a user-edited managed file during a sync. The
// error names the file and the way out, and nothing is written; restoring
// Takt's version is always applicable.
func RejectKeptIncompatible(rootDir string, plans []TargetPlan, syncing bool, preserve ...string) error {
	conflicts, err := DetectConflicts(rootDir, plans)
	if err != nil {
		return err
	}
	for _, conflict := range conflicts {
		kept := slices.Contains(preserve, conflict.Path) || (syncing && conflict.Reason == "user-edited")
		if kept && conflict.Impact == ImpactIncompatible {
			return fmt.Errorf("keeping %s cannot work with this update: %s %s", conflict.Path, conflict.Consequence, conflict.Alternative)
		}
		if !kept && conflict.ReplaceErr != "" {
			return fmt.Errorf("cannot replace %s: %s", conflict.Path, conflict.ReplaceErr)
		}
	}
	return nil
}

func detectArtifactConflict(rootDir string, artifact Artifact, manifest *OwnershipManifest, accepted map[string]RiskAcceptance) (ConflictEntry, bool, error) {
	entry, managed := manifest.Entries[artifact.Path]
	if managed && isMergeableConfig(artifact.Path) {
		applied, err := fieldAppliedConfig(rootDir, artifact, entry, nil, nil)
		if err != nil {
			return ConflictEntry{}, false, err
		}
		if applied.merged && !applied.unknown {
			return fieldConflict(artifact, entry, applied.conflicts, accepted)
		}
	}
	conflict, current, include, err := readConflict(rootDir, artifact, entry, managed)
	if err != nil || !include {
		return conflict, include, err
	}
	classifyConflict(&conflict, artifact, entry, managed, current, true)
	if conflict.Line > 0 {
		conflict.Consequence += fmt.Sprintf(" Its JSON does not parse at line %d, column %d.", conflict.Line, conflict.Column)
	}
	conflict.Accepted = conflictAccepted(conflict, accepted)
	return conflict, true, nil
}

// fieldConflict reports the fields of a managed JSON config the user
// changed. Only those need a decision: content Takt never wrote is not
// compared (PR-INS-3). When the operation changes some of them, the decision
// covers those alone, since a change the operation leaves alone is unrelated
// and stays either way (PR-INS-21). Its digest covers each field's value on
// disk and Takt's, so an acceptance holds until either side changes it again.
func fieldConflict(artifact Artifact, entry OwnershipEntry, fields []filemerge.FieldConflict, accepted map[string]RiskAcceptance) (ConflictEntry, bool, error) {
	if len(fields) == 0 {
		return ConflictEntry{}, false, nil
	}
	digest, err := json.Marshal(fields)
	if err != nil {
		return ConflictEntry{}, false, err
	}
	conflict := ConflictEntry{Path: artifact.Path, Reason: "user-edited", SHA256: hashOf(digest)}
	var changed []string
	for _, field := range fields {
		conflict.Fields = append(conflict.Fields, field.Path)
		if field.Changed {
			changed = append(changed, field.Path)
		}
	}
	if len(changed) > 0 {
		conflict.Fields = changed
	}
	classifyConflict(&conflict, artifact, entry, true, nil, len(changed) > 0)
	conflict.Accepted = conflictAccepted(conflict, accepted)
	return conflict, true, nil
}

func readConflict(rootDir string, artifact Artifact, entry OwnershipEntry, managed bool) (ConflictEntry, []byte, bool, error) {
	destination := filepath.Join(rootDir, filepath.FromSlash(artifact.Path))
	conflict := ConflictEntry{Path: artifact.Path}
	if !managed {
		return readUnmanagedConflict(rootDir, destination, artifact, conflict)
	}
	state, current, err := managedRegularState(destination, entry)
	if err != nil {
		return ConflictEntry{}, nil, false, err
	}
	switch {
	case state == managedMissing:
		conflict.Reason = "missing"
		return conflict, nil, true, nil
	case state == managedUnchanged, bytes.Equal(current, artifact.Content):
		return ConflictEntry{}, nil, false, nil
	}
	conflict.Reason = "user-edited"
	if state == managedChanged {
		conflict.SHA256 = hashOf(current)
	}
	return conflict, current, true, nil
}

func readUnmanagedConflict(rootDir, destination string, artifact Artifact, conflict ConflictEntry) (ConflictEntry, []byte, bool, error) {
	// Lstat before resolving or reading: missing paths must still fail symlinked ancestors,
	// and FIFOs/devices must never be opened.
	_, lstatErr := os.Lstat(destination)
	if errors.Is(lstatErr, os.ErrNotExist) {
		if _, deployErr := inspectDeploymentPath(rootDir, artifact.Path); deployErr != nil {
			return ConflictEntry{}, nil, false, fmt.Errorf("inspect managed file %q: %w", artifact.Path, deployErr)
		}
		return ConflictEntry{}, nil, false, nil
	}
	if lstatErr != nil {
		return ConflictEntry{}, nil, false, fmt.Errorf("inspect managed file %q: %w", artifact.Path, lstatErr)
	}
	current, readErr := readInRootRegularFile(rootDir, artifact.Path)
	if readErr != nil {
		return ConflictEntry{}, nil, false, fmt.Errorf("inspect managed file %q: %w", artifact.Path, readErr)
	}
	if _, deployErr := inspectDeploymentPath(rootDir, artifact.Path); deployErr != nil {
		if isMergeableConfig(artifact.Path) {
			return ConflictEntry{}, nil, false, fmt.Errorf("inspect managed file %q: %w", artifact.Path, deployErr)
		}
		// Keep unmanaged in-root symlinks selectable via Keep while blocking replacement.
		conflict.Reason, conflict.SHA256, conflict.ReplaceErr = "pre-existing", hashOf(current), deployErr.Error()
		return conflict, current, true, nil
	}
	if bytes.Equal(current, artifact.Content) {
		return ConflictEntry{}, nil, false, nil
	}
	if isMergeableConfig(artifact.Path) {
		invalid := unmergeableJSON(current)
		if invalid == nil {
			return ConflictEntry{}, nil, false, nil
		}
		conflict.Line, conflict.Column = invalid.Line, invalid.Column
	}
	conflict.Reason, conflict.SHA256 = "pre-existing", hashOf(current)
	return conflict, current, true, nil
}

// readInRootRegularFile resolves relPath inside rootDir, rejecting symlink
// escapes, broken links, non-regular targets, and oversized files.
func readInRootRegularFile(rootDir, relPath string) ([]byte, error) {
	joined, err := SafeJoin(rootDir, filepath.FromSlash(relPath))
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return nil, err
	}
	if !isWithin(resolved, rootReal) {
		return nil, fmt.Errorf("path %q escapes deployment root via symlink", relPath)
	}
	return filemerge.ReadRegularFile(resolved)
}

// unmergeableJSON returns why current does not parse as a JSON object, so a
// conflict can tell the user its JSON is unparseable and where, instead of
// merging over it.
func unmergeableJSON(current []byte) *filemerge.InvalidJSONError {
	_, err := filemerge.ParseJSONObject(current)
	var invalid *filemerge.InvalidJSONError
	if errors.As(err, &invalid) {
		return invalid
	}
	return nil
}

func conflictAccepted(conflict ConflictEntry, accepted map[string]RiskAcceptance) bool {
	prior, found := accepted[conflict.Path]
	return found && conflict.Impact == ImpactUncertain && prior.Impact == conflict.Impact && prior.SHA256 == conflict.SHA256
}

// UninstallContext uninstalls every selected target with cooperative
// cancellation: ctx is checked between entries, handled entries are
// finalized, and the rest stay in NotApplied with ctx.Err().
func UninstallContext(ctx context.Context, rootDir string, targets ...OwnershipTarget) (UninstallResult, error) {
	if strings.TrimSpace(rootDir) == "" {
		return UninstallResult{}, fmt.Errorf("deployment root is required")
	}
	selected, err := selectOwnershipTargets(targets)
	if err != nil {
		return UninstallResult{}, err
	}
	manifest, err := LoadOwnershipManifest(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return UninstallResult{Removed: []string{}, Preserved: []string{}}, nil
		}
		return UninstallResult{}, err
	}
	root, rootReal, err := uninstallRoots(rootDir)
	if err != nil {
		return UninstallResult{}, err
	}

	keepSharedSkills(manifest, selected)
	return runUninstallPlan(ctx, manifest, root, rootReal, planUninstall(manifest, selected))
}

// ReleasePaths releases the managed files at paths for a component deselected
// while the rest of the installation stays, applying uninstall's per-file
// rules: an unedited Takt-created file is removed, an edited one preserved, a
// pre-existing one restored while its backup still matches, and an absent one
// dropped from the manifest. Unrecorded paths are skipped.
func ReleasePaths(ctx context.Context, rootDir string, paths ...string) (UninstallResult, error) {
	manifest, err := LoadOwnershipManifest(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return UninstallResult{Removed: []string{}, Preserved: []string{}}, nil
		}
		return UninstallResult{}, err
	}
	root, rootReal, err := uninstallRoots(rootDir)
	if err != nil {
		return UninstallResult{}, err
	}
	var plan []uninstallPlanEntry
	for _, entryPath := range slices.Compact(slices.Sorted(slices.Values(paths))) {
		entry, owned := manifest.Entries[entryPath]
		if !owned {
			continue
		}
		action := actionRemove
		if entry.PreExisting {
			action = actionPreserve
		}
		plan = append(plan, uninstallPlanEntry{path: entryPath, action: action, entry: entry})
	}
	if len(plan) == 0 {
		return UninstallResult{Removed: []string{}, Preserved: []string{}}, nil
	}
	return runUninstallPlan(ctx, manifest, root, rootReal, plan)
}

// runUninstallPlan applies plan to manifest and the files under rootReal
// and persists the manifest at root, rolling every file back when either
// fails; the originals moved aside are purged only once the manifest is
// saved. A cancellation that left entries unapplied returns ctx.Err().
func runUninstallPlan(ctx context.Context, manifest *OwnershipManifest, root, rootReal string, plan []uninstallPlanEntry) (UninstallResult, error) {
	dir, err := os.MkdirTemp(rootReal, uninstallStagingPrefix)
	if err != nil {
		return UninstallResult{}, fmt.Errorf("stage managed files: %w", err)
	}
	staged := &uninstallStaging{dir: dir}
	result, err := applyUninstallPlan(ctx, manifest, rootReal, plan, staged)
	committed := false
	if err == nil {
		result, committed, err = finishUninstallCommitted(manifest, root, result)
	}
	if err != nil && !committed {
		return UninstallResult{}, errors.Join(err, staged.rollback())
	}
	staged.commit(rootReal)
	if err != nil {
		return result, err
	}
	if len(result.NotApplied) > 0 {
		err = ctx.Err()
	}
	return result, err
}

// PreviewUninstall classifies what Uninstall would do without touching disk.
// Callers present this plan before requiring explicit authorization to apply it.
func PreviewUninstall(rootDir string, targets ...OwnershipTarget) (UninstallResult, error) {
	if strings.TrimSpace(rootDir) == "" {
		return UninstallResult{}, fmt.Errorf("deployment root is required")
	}
	selected, err := selectOwnershipTargets(targets)
	if err != nil {
		return UninstallResult{}, err
	}
	manifest, err := LoadOwnershipManifest(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return UninstallResult{Removed: []string{}, Preserved: []string{}}, nil
		}
		return UninstallResult{}, err
	}
	_, rootReal, err := uninstallRoots(rootDir)
	if err != nil {
		return UninstallResult{}, err
	}

	result := UninstallResult{Removed: []string{}, Preserved: []string{}, PreservedReasons: map[string]string{}}
	keepSharedSkills(manifest, selected)
	for _, item := range planUninstall(manifest, selected) {
		if err := previewUninstallItem(rootReal, item, &result); err != nil {
			return result, err
		}
	}
	return result, nil
}

func uninstallRoots(rootDir string) (string, string, error) {
	root, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve deployment root: %w", err)
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		rootReal = root
	}
	return root, rootReal, nil
}

func previewUninstallItem(root string, item uninstallPlanEntry, result *UninstallResult) error {
	if releasesFields(root, item) {
		destination, err := SafeJoin(root, filepath.FromSlash(item.path))
		if err != nil {
			return err
		}
		released, err := releaseConfigFields(root, destination, item.entry)
		switch {
		case err != nil:
			return err
		case released.emptied:
			result.Removed = append(result.Removed, item.path)
		case released.restored:
			result.Restored = append(result.Restored, item.path)
		default:
			result.Preserved = append(result.Preserved, item.path)
			result.PreservedReasons[item.path] = preservedConfigReason(item.entry)
		}
		return nil
	}
	if item.action == actionPreserve {
		if restorablePreExisting(root, item.entry) {
			result.Restored = append(result.Restored, item.path)
			return nil
		}
		result.Preserved = append(result.Preserved, item.path)
		result.PreservedReasons[item.path] = "takt-additions"
		if outcome, err := classifyRemoval(root, item); err == nil && outcome == removalMissing {
			result.PreservedReasons[item.path] = "pre-existing"
		}
		return nil
	}
	outcome, err := classifyRemoval(root, item)
	if err != nil {
		return err
	}
	if outcome == removalEdited {
		result.Preserved = append(result.Preserved, item.path)
		result.PreservedReasons[item.path] = "user-edited"
	} else {
		result.Removed = append(result.Removed, item.path)
	}
	return nil
}

// selectOwnershipTargets validates that every uninstall target is known; at
// least one is required, so a call that names none cannot silently uninstall
// everything.
func selectOwnershipTargets(targets []OwnershipTarget) (map[OwnershipTarget]bool, error) {
	selected := make(map[OwnershipTarget]bool, len(targets))
	for _, target := range targets {
		if !ownershipTargets[target] {
			return nil, fmt.Errorf("unknown ownership target %q", target)
		}
		selected[target] = true
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("at least one ownership target is required")
	}
	return selected, nil
}

// keepSharedSkills drops TargetSkills from selected while any unselected harness still owns entries.
// Skills are shared, so a partial uninstall must leave them for the harnesses that remain.
func keepSharedSkills(manifest *OwnershipManifest, selected map[OwnershipTarget]bool) {
	if !selected[TargetSkills] {
		return
	}
	for _, entry := range manifest.Entries {
		for _, owner := range entry.Targets {
			if owner != TargetSkills && !selected[owner] {
				delete(selected, TargetSkills)
				return
			}
		}
	}
}

// sortedEntryPaths lists manifest paths in stable order for deterministic planning.
func sortedEntryPaths(manifest *OwnershipManifest) []string {
	return slices.Sorted(maps.Keys(manifest.Entries))
}

// uninstallAction classifies what Uninstall does with one manifest entry:
// keep for a target still owned elsewhere, preserve for content the user
// owns, and remove only for unedited Takt content.
type uninstallAction int

const (
	actionKeep     uninstallAction = iota // still owned by others: keep, prune targets
	actionPreserve                        // pre-existing or user-edited: keep file + entry
	actionRemove                          // Takt-created, unedited: delete
)

// uninstallPlanEntry is one manifest entry classified as keep, preserve, or remove.
type uninstallPlanEntry struct {
	path      string
	action    uninstallAction
	entry     OwnershipEntry
	remaining []OwnershipTarget
}

// uninstallStagingPrefix names each uninstall attempt's own staging
// directory under the root.
const uninstallStagingPrefix = ".takt-uninstall-staging-"

// uninstallStaging is one uninstall attempt's directory and the files it
// moved there or placed, so the attempt commits or rolls back only its own.
type uninstallStaging struct {
	dir   string
	files []stagedFile
}

// stagedFile tracks a file moved aside for uninstall so failures can restore it.
type stagedFile struct {
	original string
	// staged is where the original waits, empty when there was none.
	staged string
	// placed is the SHA-256 of what the uninstall put at original, empty
	// when it put nothing; rollback removes only that content.
	placed string
	// placedMode and placedInfo restore writable permissions on commit while
	// keeping uncommitted placed inodes read-only across rollback windows.
	placedMode os.FileMode
	placedInfo os.FileInfo
}

// planUninstall classifies every manifest entry against the selected targets, purely in memory.
// The on-disk edited-file check happens at removal time, so planning cannot fail on transient I/O.
func planUninstall(manifest *OwnershipManifest, selected map[OwnershipTarget]bool) []uninstallPlanEntry {
	plan := make([]uninstallPlanEntry, 0, len(manifest.Entries))
	for _, entryPath := range sortedEntryPaths(manifest) {
		entry := manifest.Entries[entryPath]
		remaining := make([]OwnershipTarget, 0, len(entry.Targets))
		fullySelected := true
		for _, owner := range entry.Targets {
			if selected[owner] {
				continue
			}
			remaining = append(remaining, owner)
			fullySelected = false
		}
		if !fullySelected {
			slices.Sort(remaining)
			plan = append(plan, uninstallPlanEntry{path: entryPath, action: actionKeep, entry: entry, remaining: remaining})
			continue
		}
		if entry.PreExisting {
			plan = append(plan, uninstallPlanEntry{path: entryPath, action: actionPreserve, entry: entry})
			continue
		}
		plan = append(plan, uninstallPlanEntry{path: entryPath, action: actionRemove, entry: entry})
	}
	return plan
}

// stageRemoval classifies one managed file and stages it aside when it is
// clean; a missing file only drops its manifest entry, an edited one is preserved.
func stageRemoval(root string, item uninstallPlanEntry, manifest *OwnershipManifest, result *UninstallResult, staged *uninstallStaging) error {
	outcome, err := classifyRemoval(root, item)
	if err != nil {
		return err
	}
	switch outcome {
	case removalMissing:
		delete(manifest.Entries, item.path)
		result.Removed = append(result.Removed, item.path)
	case removalEdited:
		result.Preserved = append(result.Preserved, item.path)
	case removalClean:
		original, err := SafeJoin(root, item.path)
		if err != nil {
			return err
		}
		stagedPath, err := staged.moveAside(original)
		if err != nil {
			return fmt.Errorf("stage managed file %q: %w", item.path, err)
		}
		staged.files = append(staged.files, stagedFile{original: original, staged: stagedPath})
		delete(manifest.Entries, item.path)
		result.Removed = append(result.Removed, item.path)
	}
	return nil
}

// applyUninstallPlan mutates the in-memory manifest and moves removals aside
// into staged. Restores and field releases come after the plan, each moving
// the original aside first, so a failure rolls every file back; an entry
// leaves the manifest only once its file is handled, and a cancellation
// leaves the rest recorded and reported as not applied.
func applyUninstallPlan(ctx context.Context, manifest *OwnershipManifest, root string, plan []uninstallPlanEntry, staged *uninstallStaging) (UninstallResult, error) {
	result := UninstallResult{Removed: []string{}, Preserved: []string{}}
	var restores, releases []OwnershipEntry
	for index, item := range plan {
		if ctx.Err() != nil {
			for _, rest := range plan[index:] {
				result.NotApplied = append(result.NotApplied, rest.path)
			}
			break
		}
		if releasesFields(root, item) {
			releases = append(releases, item.entry)
			continue
		}
		restore, err := applyUninstallItem(root, item, manifest, &result, staged)
		if err != nil {
			return result, err
		}
		if restore {
			restores = append(restores, item.entry)
		}
	}

	deferred := slices.Concat(restores, releases)
	for index, entry := range deferred {
		if ctx.Err() != nil {
			for _, rest := range deferred[index:] {
				result.NotApplied = append(result.NotApplied, rest.Path)
			}
			break
		}
		var err error
		if index < len(restores) {
			err = restoreStaged(root, entry, staged, &result)
		} else {
			err = releaseStaged(root, entry, staged, &result)
		}
		if err != nil {
			return result, err
		}
		delete(manifest.Entries, entry.Path)
	}
	return result, nil
}

// commit restores writable modes on placed files, discards the originals
// the attempt moved aside, and prunes the directories their removal emptied.
func (staged *uninstallStaging) commit(root string) {
	for _, s := range staged.files {
		if s.placed != "" && s.placedInfo != nil {
			if info, err := os.Lstat(s.original); err == nil && os.SameFile(info, s.placedInfo) {
				_ = os.Chmod(s.original, s.placedMode)
			}
		}
		pruneEmptyDirs(root, filepath.Dir(s.original))
	}
	_ = os.RemoveAll(staged.dir)
}

// rollback puts every original back, newest first. What the attempt placed
// is moved aside before its content is checked, so a save that lands in
// between is the one put back; an original whose place someone else took
// or a placed file that could not be moved aside stays named in the error,
// and the staging directory is retained.
func (staged *uninstallStaging) rollback() error {
	var kept []string
	for _, s := range slices.Backward(staged.files) {
		if s.placed != "" {
			aside, err := staged.moveAside(s.original)
			switch {
			case err == nil:
				if current, readErr := filemerge.ReadRegularFile(aside); readErr != nil || hashOf(current) != s.placed {
					if linkErr := os.Link(aside, s.original); linkErr != nil {
						kept = append(kept, fmt.Sprintf("%s is kept at %s", s.original, aside))
					}
				}
			case !errors.Is(err, os.ErrNotExist):
				kept = append(kept, fmt.Sprintf("%s could not be moved aside (%v)", s.original, err))
			}
		}
		if s.staged == "" {
			continue
		}
		// A file that took the original's place is never replaced.
		if err := os.Link(s.staged, s.original); err != nil {
			kept = append(kept, fmt.Sprintf("%s is kept at %s", s.original, s.staged))
		}
	}
	if len(kept) > 0 {
		return fmt.Errorf("rollback could not restore originals: %s", strings.Join(kept, "; "))
	}
	_ = os.RemoveAll(staged.dir)
	return nil
}

// moveAside renames original into a directory of its own under the attempt's
// staging directory, on root's filesystem so rollback can link it back.
func (staged *uninstallStaging) moveAside(original string) (string, error) {
	holder, err := os.MkdirTemp(staged.dir, "")
	if err != nil {
		return "", err
	}
	moved := filepath.Join(holder, filepath.Base(original))
	if err := renameFile(original, moved); err != nil {
		return "", err
	}
	return moved, nil
}

// restoreStaged puts a pre-existing file's backup back in place, the
// destination first moved aside for rollback.
func restoreStaged(root string, entry OwnershipEntry, staged *uninstallStaging, result *UninstallResult) error {
	plan, err := classifyRestoreEntry(root, entry)
	if err != nil {
		return err
	}
	switch plan.disposition {
	case restoreConflicted:
		return fmt.Errorf("restore %q: %s", plan.path, plan.reason)
	case restoreEligible:
		if err := stageOriginal(plan.path, plan.destination, plan.currentHash, staged); err != nil {
			return err
		}
		if err := placeStaged(plan.path, plan.content, plan.mode, staged); err != nil {
			return err
		}
	}
	result.Restored = append(result.Restored, plan.path)
	return nil
}

// releaseStaged removes Takt's fields from a managed JSON config, deleting
// the file when it was Takt's and nothing else remains. The original is
// moved aside first, and refused when it is no longer what the release read.
func releaseStaged(root string, entry OwnershipEntry, staged *uninstallStaging, result *UninstallResult) error {
	destination, err := SafeJoin(root, filepath.FromSlash(entry.Path))
	if err != nil {
		return err
	}
	released, err := releaseConfigFields(root, destination, entry)
	if err != nil {
		return err
	}
	var mode os.FileMode
	if released.live == nil {
		result.Removed = append(result.Removed, entry.Path)
		return nil
	}
	unchanged := !released.emptied && bytes.Equal(released.live, released.content)
	if !unchanged {
		info, err := os.Lstat(destination)
		if err != nil {
			return fmt.Errorf("inspect managed config %q: %w", entry.Path, err)
		}
		mode = info.Mode().Perm()
		if err := stageOriginal(entry.Path, destination, hashOf(released.live), staged); err != nil {
			return err
		}
	}
	switch {
	case released.emptied:
		result.Removed = append(result.Removed, entry.Path)
		return nil
	case released.restored:
		result.Restored = append(result.Restored, entry.Path)
	default:
		result.Preserved = append(result.Preserved, entry.Path)
		if !unchanged {
			result.Released = append(result.Released, entry.Path)
		}
	}
	if unchanged {
		return nil
	}
	return placeStaged(entry.Path, released.content, mode, staged)
}

// stageOriginal moves destination aside so rollback can put it back, and
// refuses it unless it held the content whose SHA-256 is expected; with
// nothing expected there, rollback removes what the caller creates.
func stageOriginal(rel, destination, expected string, staged *uninstallStaging) error {
	if expected == "" {
		staged.files = append(staged.files, stagedFile{original: destination})
		return nil
	}
	moved, err := staged.moveAside(destination)
	if err != nil {
		return fmt.Errorf("stage managed file %q: %w", rel, err)
	}
	staged.files = append(staged.files, stagedFile{original: destination, staged: moved})
	content, err := filemerge.ReadRegularFile(moved)
	if err != nil || hashOf(content) != expected {
		return changedDuringUninstall(rel)
	}
	return nil
}

// placeStaged writes content where the last staged original was, only while
// nothing has taken its place: a file created after the original moved aside
// is never replaced.
func placeStaged(rel string, content []byte, mode os.FileMode, staged *uninstallStaging) error {
	last := &staged.files[len(staged.files)-1]
	directory := filepath.Dir(last.original)
	if err := os.MkdirAll(directory, ManagedDirectoryMode); err != nil {
		return fmt.Errorf("prepare destination for %q: %w", rel, err)
	}
	// Keep uncommitted placed files read-only so an open-fd writer cannot
	// mutate the inode before rollback; commit restores mode once durable.
	temp, err := stageFile(directory, content, mode&^0o222)
	if err != nil {
		return fmt.Errorf("stage %q: %w", rel, err)
	}
	defer func() { _ = os.Remove(temp) }()
	if err := os.Link(temp, last.original); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return changedDuringUninstall(rel)
		}
		return fmt.Errorf("write %q: %w", rel, err)
	}
	last.placed = hashOf(content)
	last.placedMode = mode
	last.placedInfo, _ = os.Lstat(last.original)
	return syncDir(directory)
}

func changedDuringUninstall(rel string) error {
	return fmt.Errorf("%q changed while it was being uninstalled; the uninstall was stopped and rolled back, run it again", rel)
}

func applyUninstallItem(root string, item uninstallPlanEntry, manifest *OwnershipManifest, result *UninstallResult, staged *uninstallStaging) (bool, error) {
	switch item.action {
	case actionKeep:
		entry := item.entry
		entry.Targets = item.remaining
		manifest.Entries[item.path] = entry
	case actionPreserve:
		// A restored entry leaves the manifest once its file is back.
		shouldRestore := restorablePreExisting(root, item.entry)
		if !shouldRestore {
			result.Preserved = append(result.Preserved, item.path)
			delete(manifest.Entries, item.path)
		}
		return shouldRestore, nil
	case actionRemove:
		if err := stageRemoval(root, item, manifest, result, staged); err != nil {
			return false, err
		}
	}
	return false, nil
}

// removalOutcome classifies a removable entry against the file now on disk,
// so uninstall deletes only unedited Takt content and keeps a user edit.
type removalOutcome int

const (
	removalMissing removalOutcome = iota // already gone: report removed, nothing to stage
	// removalEdited keeps user-edited files instead of deleting them.
	removalEdited
	// removalClean removes unedited Takt-owned content safely.
	removalClean
)

// classifyRemoval inspects whether a Takt-owned file is still present and unedited, without mutating anything.
// Safe to call from both the apply path and PreviewUninstall.
func classifyRemoval(root string, item uninstallPlanEntry) (removalOutcome, error) {
	original, err := SafeJoin(root, item.path)
	if err != nil {
		return 0, err
	}
	state, _, err := managedRegularState(original, item.entry)
	switch {
	case err != nil:
		return 0, err
	case state == managedMissing:
		return removalMissing, nil
	case state == managedUnchanged:
		return removalClean, nil
	}
	return removalEdited, nil
}

// finishUninstall persists the pruned manifest, or removes it once its last
// entry is gone, so an uninstall leaves no empty ownership claim behind.
func finishUninstall(manifest *OwnershipManifest, root string, result UninstallResult) (UninstallResult, error) {
	res, _, err := finishUninstallCommitted(manifest, root, result)
	return res, err
}

func finishUninstallCommitted(manifest *OwnershipManifest, root string, result UninstallResult) (UninstallResult, bool, error) {
	if len(manifest.Entries) == 0 {
		if err := os.Remove(filepath.Join(root, OwnershipManifestFilename)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return UninstallResult{}, false, fmt.Errorf("remove ownership manifest: %w", err)
		}
		if err := syncDir(root); err != nil {
			return result, true, fmt.Errorf("remove ownership manifest: %w", err)
		}
		return result, true, nil
	}
	committed, err := saveRecordCommitted(root, OwnershipManifestFilename, "ownership manifest", manifest)
	if !committed {
		return UninstallResult{}, false, err
	}
	if err != nil {
		return result, true, err
	}
	return result, true, nil
}

// UninstallResult reports each file's disposition — removed, preserved,
// restored, not applied — so a caller can show what happened instead of a
// single count.
type UninstallResult struct {
	// Removed lists deleted Takt-owned paths.
	Removed []string `json:"removed"`
	// Preserved lists paths kept because the user changed them or never owned them.
	Preserved []string `json:"preserved"`
	// Restored lists pre-existing files put back to their pre-Takt content; see restorablePreExisting.
	Restored []string `json:"restored,omitempty"`
	// Released lists Preserved configs rewritten without Takt's fields.
	Released []string `json:"released,omitempty"`
	// NotApplied lists manifest entries a cancellation left installed.
	NotApplied []string `json:"notApplied,omitempty"`
	// PreservedReasons maps a Preserved path to why it stayed: "pre-existing", "takt-additions", "user-edited", or "user-content" (a JSON config left with only the user's settings).
	// Only PreviewUninstall populates this; Uninstall leaves it nil.
	PreservedReasons map[string]string `json:"preservedReasons,omitempty"`
}

// pruneEmptyDirs removes empty directories upward from directory until reaching root or encountering an unremovable directory.
func pruneEmptyDirs(root, directory string) {
	for directory != root {
		if err := os.Remove(directory); err != nil {
			return
		}
		directory = filepath.Dir(directory)
	}
}

// applyPlans deploys the plans, records ownership of what it wrote and saves
// the manifest; skipped paths are reported unchanged. A failure after the
// deployment commit still returns the committed result beside the error.
func applyPlans(ctx context.Context, rootDir string, plans []TargetPlan, skip map[string]bool, manifest *OwnershipManifest, progress func(DeploymentProgress), wins map[string]filemerge.TaktWins, snapshots map[string][]byte) (DeploymentResult, error) {
	prepared, err := prepareApply(rootDir, plans, skip, manifest, wins, snapshots)
	if err != nil {
		return DeploymentResult{}, err
	}
	manifest = prepared.manifest
	priors, err := collectPriorStates(rootDir, prepared.artifacts, manifest)
	if err != nil {
		return DeploymentResult{}, err
	}
	// A merged config deploys only over the bytes its merge read; the
	// deployment's own checks then hold the file to them until the commit.
	for path, read := range prepared.read {
		if priors[path].observedSHA256 != read {
			return DeploymentResult{}, changedDuringApply(path)
		}
	}
	// Validate every ownership entry (target mapping + metadata) before
	// Deploy so an unsupported target fails fast and leaves no artifacts or
	// ownership manifest on disk.
	validated, err := buildOwnershipEntries(prepared, priors)
	if err != nil {
		return DeploymentResult{}, err
	}

	result, err := deployObserved(ctx, rootDir, prepared.paths, prepared.artifacts, observedFrom(priors), progress)
	cancelled := deploymentCancelled(ctx, err)
	// The inventory is complete before any return: an error after the
	// commit keeps what is on disk, and its backups, beside the error.
	markSkippedPaths(&result, prepared.skip, prepared.targetByPath, prepared.retained)
	markBackedUpPaths(&result, priors)
	if err != nil && !cancelled {
		return result, err
	}
	if cancelled && len(result.Changed) == 0 {
		return result, err
	}
	// A cancelled deployment records ownership only for what is on disk now.
	validated = slices.DeleteFunc(validated, func(entry OwnershipEntry) bool { return slices.Contains(result.NotApplied, entry.Path) })
	// The deployment is committed: any bookkeeping failure below returns the
	// committed inventory beside the error.
	if err := manifest.Add(validated...); err != nil {
		return result, err
	}
	if saveErr := manifest.Save(rootDir); saveErr != nil {
		return result, saveErr
	}
	return result, err
}

// deploymentCancelled reports whether err is ctx's own cancellation, which
// leaves committed work in place rather than failing the apply.
func deploymentCancelled(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err())
}

// preparedApply is what one apply deploys and records.
type preparedApply struct {
	paths        []string
	artifacts    []Artifact
	targetByPath map[string]string
	manifest     *OwnershipManifest
	// skip holds the files left untouched.
	skip map[string]bool
	// fields maps each JSON config to the fields this deployment writes, the
	// DeployWriter fields its ownership entry records.
	fields map[string][]byte
	// read maps each JSON config merged onto the file on disk to the SHA-256
	// of the bytes the merge read.
	read map[string]string
	// retained lists JSON configs where conflicting fields kept the user's values.
	retained []string
}

// prepareApply flattens and validates the plans, loads the manifest when the
// caller has none, and applies each JSON config's fields onto the file on
// disk under its policy in wins (see plannedConfig). Skipped files are left
// untouched.
func prepareApply(rootDir string, plans []TargetPlan, skip map[string]bool, manifest *OwnershipManifest, wins map[string]filemerge.TaktWins, snapshots map[string][]byte) (preparedApply, error) {
	managedPaths, artifacts, targetByPath, err := flattenPlans(plans)
	if err != nil {
		return preparedApply{}, err
	}
	if manifest == nil {
		manifest, err = loadOrCreateManifest(rootDir)
		if err != nil {
			return preparedApply{}, err
		}
	}
	prepared := preparedApply{targetByPath: targetByPath, manifest: manifest, skip: map[string]bool{}, fields: map[string][]byte{}, read: map[string]string{}}
	maps.Copy(prepared.skip, skip)
	prepared.paths, prepared.artifacts = activeWithoutSkipped(managedPaths, artifacts, prepared.skip)
	for index, artifact := range prepared.artifacts {
		applied, err := plannedConfig(rootDir, artifact, manifest.Entries[artifact.Path], wins, snapshots)
		if err != nil {
			return preparedApply{}, err
		}
		if isMergeableConfig(artifact.Path) {
			prepared.fields[artifact.Path] = artifact.Content
		}
		if applied.merged {
			prepared.read[artifact.Path] = applied.read
		}
		if policy, named := wins[artifact.Path]; named && policy == nil && len(applied.conflicts) > 0 {
			prepared.retained = append(prepared.retained, artifact.Path)
		}
		prepared.artifacts[index] = applied.artifact
	}
	return prepared, nil
}

// activeWithoutSkipped drops preserved paths so partial redeploys touch only selected files.
func activeWithoutSkipped(managedPaths []string, artifacts []Artifact, skip map[string]bool) ([]string, []Artifact) {
	activePaths := make([]string, 0, len(managedPaths))
	for _, managedPath := range managedPaths {
		if !skip[managedPath] {
			activePaths = append(activePaths, managedPath)
		}
	}
	activeArtifacts := make([]Artifact, 0, len(artifacts))
	for _, artifact := range artifacts {
		if !skip[artifact.Path] {
			activeArtifacts = append(activeArtifacts, artifact)
		}
	}
	return activePaths, activeArtifacts
}

// collectPriorStates captures per-artifact takeover state so manifest entries can be upserted after deployment.
func collectPriorStates(rootDir string, artifacts []Artifact, manifest *OwnershipManifest) (map[string]priorState, error) {
	root, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve deployment root: %w", err)
	}
	priors := make(map[string]priorState, len(artifacts))
	for _, artifact := range artifacts {
		state, err := priorStateFor(root, artifact, manifest)
		if err != nil {
			return nil, err
		}
		priors[artifact.Path] = state
	}
	return priors, nil
}

// BackupDir holds preserved copies of pre-existing content Takt is about to take over.
// Addressed through SafeJoin so crafted artifact paths can never write outside root.
const BackupDir = ".takt-backups"

// priorStateFor captures an artifact's takeover state, backing up edited bytes before Deploy overwrites them.
func priorStateFor(root string, artifact Artifact, manifest *OwnershipManifest) (priorState, error) {
	if entry, exists := manifest.Entries[artifact.Path]; exists {
		return managedPriorState(root, artifact.Path, entry)
	}
	return preexistingPriorState(root, artifact.Path)
}

// managedPriorState carries a managed path's takeover metadata forward,
// recording what is on disk now and copying a local edit to BackupDir.
func managedPriorState(root, artifactPath string, entry OwnershipEntry) (priorState, error) {
	state := priorState{preExisting: entry.PreExisting, priorSHA256: entry.PriorSHA256, backupPath: entry.BackupPath, mode: os.FileMode(entry.Mode)}
	destination, err := SafeJoin(root, filepath.FromSlash(artifactPath))
	if err != nil {
		return priorState{}, fmt.Errorf("inspect managed file %q: %w", artifactPath, err)
	}
	// Only a regular file is read: Deploy refuses a symlink or other non-file,
	// so no outside content is ever copied into the backups.
	current, content, err := managedFileState(destination, entry)
	if err != nil {
		return priorState{}, err
	}
	switch current {
	case managedMissing:
		state.observed = true
	case managedUnchanged, managedChanged:
		state.observed, state.observedSHA256 = true, hashOf(content)
	}
	if current != managedChanged {
		return state, nil
	}
	// The edit is backed up with the mode it has now, which the user may have
	// tightened since the takeover.
	info, err := os.Lstat(destination)
	if err != nil {
		return priorState{}, fmt.Errorf("inspect managed file %q: %w", artifactPath, err)
	}
	edited, err := backedUpState(root, artifactPath, content, info.Mode().Perm())
	if err != nil {
		return priorState{}, err
	}
	// Uninstall must still restore the original takeover backup, not this edit.
	if !entry.PreExisting {
		state.priorSHA256, state.backupPath, state.mode = edited.priorSHA256, edited.backupPath, edited.mode
	}
	state.copied = edited.backupPath
	return state, nil
}

// preexistingPriorState records an unmanaged destination and copies a
// regular file found there to BackupDir before Takt takes it over.
func preexistingPriorState(root, artifactPath string) (priorState, error) {
	state := priorState{mode: ManagedFileMode}
	destination, err := SafeJoin(root, filepath.FromSlash(artifactPath))
	if err != nil {
		return priorState{}, fmt.Errorf("inspect managed file %q: %w", artifactPath, err)
	}
	info, err := os.Lstat(destination)
	if errors.Is(err, os.ErrNotExist) {
		state.observed = true
		return state, nil
	}
	if err != nil {
		return priorState{}, fmt.Errorf("inspect managed file %q: %w", artifactPath, err)
	}
	if !info.Mode().IsRegular() {
		// Nothing is read through a symlink or from a non-file; Deploy refuses it.
		return state, nil
	}
	current, err := filemerge.ReadRegularFile(destination)
	if err != nil {
		return priorState{}, fmt.Errorf("inspect managed file %q: %w", artifactPath, err)
	}
	state, err = backedUpState(root, artifactPath, current, info.Mode().Perm())
	if err != nil {
		return priorState{}, err
	}
	state.preExisting = true
	state.observed, state.observedSHA256 = true, state.priorSHA256
	return state, nil
}

// backedUpState copies content to BackupDir and describes that copy.
func backedUpState(root, artifactPath string, content []byte, mode os.FileMode) (priorState, error) {
	backup, err := backupContent(root, artifactPath, content, mode)
	if err != nil {
		return priorState{}, err
	}
	return priorState{priorSHA256: hashOf(content), backupPath: backup, mode: mode, copied: backup}, nil
}

// backupDirectoryMode keeps preserved copies, which may come from owner-only
// files, out of other users' reach.
const backupDirectoryMode os.FileMode = 0o700

// backupContent copies content to BackupDir/<artifactPath> beneath root and returns the backup path.
// An existing backup with other content is never overwritten: the copy gains a hash suffix instead.
// The copy keeps the original's mode and is renamed into place, which replaces
// a planted symlink rather than writing through it.
func backupContent(root, artifactPath string, content []byte, mode os.FileMode) (string, error) {
	backupRel := path.Join(BackupDir, artifactPath)
	backupDest, err := SafeJoin(root, filepath.FromSlash(backupRel))
	if err != nil {
		return "", fmt.Errorf("stage backup for %q: %w", artifactPath, err)
	}
	if _, statErr := os.Lstat(backupDest); statErr == nil {
		if existing, readErr := filemerge.ReadRegularFile(backupDest); readErr != nil || !bytes.Equal(existing, content) {
			backupRel += "." + hashOf(content)[:8]
			if backupDest, err = SafeJoin(root, filepath.FromSlash(backupRel)); err != nil {
				return "", fmt.Errorf("stage backup for %q: %w", artifactPath, err)
			}
			if holdsOtherBackup(backupDest, content) {
				return "", fmt.Errorf("stage backup for %q: %s already holds other content", artifactPath, backupRel)
			}
		}
	}
	directory := filepath.Dir(backupDest)
	if err := os.MkdirAll(directory, backupDirectoryMode); err != nil {
		return "", fmt.Errorf("stage backup for %q: %w", artifactPath, err)
	}
	staged, err := stageFile(directory, content, mode)
	if err != nil {
		return "", fmt.Errorf("write backup for %q: %w", artifactPath, err)
	}
	if err := renameFile(staged, backupDest); err != nil {
		_ = os.Remove(staged)
		return "", fmt.Errorf("write backup for %q: %w", artifactPath, err)
	}
	if err := syncDir(directory); err != nil {
		return "", fmt.Errorf("write backup for %q: %w", artifactPath, err)
	}
	return backupRel, nil
}

// holdsOtherBackup reports whether dest is a regular file with content other
// than content: an earlier backup that must never be replaced. A symlink is not
// a backup; the rename replaces the link itself, never its target.
func holdsOtherBackup(dest string, content []byte) bool {
	info, err := os.Lstat(dest)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	existing, err := filemerge.ReadRegularFile(dest)
	return err != nil || !bytes.Equal(existing, content)
}

// markSkippedPaths reports preserved paths as unchanged so results stay
// complete, and the planned ones as retained, with the JSON configs whose
// conflicting fields kept the user's values.
func markSkippedPaths(result *DeploymentResult, skip map[string]bool, targetByPath map[string]string, retained []string) {
	result.Retained = append(result.Retained, retained...)
	for skippedPath := range skip {
		result.Unchanged = append(result.Unchanged, skippedPath)
		if _, planned := targetByPath[skippedPath]; planned {
			result.Retained = append(result.Retained, skippedPath)
		}
	}
	slices.Sort(result.Unchanged)
	slices.Sort(result.Retained)
}

// markBackedUpPaths reports every replaced path whose earlier content this run
// copied to BackupDir, so a replacement is never silent (PR-INS-18, PR-INS-47).
func markBackedUpPaths(result *DeploymentResult, priors map[string]priorState) {
	for _, changed := range result.Changed {
		if copied := priors[changed].copied; copied != "" {
			result.BackedUp = append(result.BackedUp, Backup{Path: changed, Copy: copied})
		}
	}
	slices.SortFunc(result.BackedUp, func(a, b Backup) int { return strings.Compare(a.Path, b.Path) })
}

// observedFrom hands deployment the destination content each prior state
// observed, so a later edit is refused instead of replaced unpreserved.
func observedFrom(priors map[string]priorState) observedDestinations {
	observed := make(observedDestinations, len(priors))
	for path, state := range priors {
		if state.observed {
			observed[path] = state.observedSHA256
		}
	}
	return observed
}

// buildOwnershipEntries validates and constructs ownership entries without mutating the manifest.
// Callers reject bad input before any artifact reaches disk.
// A JSON config's entry records the fields this deployment writes beside
// those other writers recorded.
func buildOwnershipEntries(prepared preparedApply, priors map[string]priorState) ([]OwnershipEntry, error) {
	entries := make([]OwnershipEntry, 0, len(prepared.artifacts))
	for _, artifact := range prepared.artifacts {
		target, err := OwnershipTargetFor(prepared.targetByPath[artifact.Path])
		if err != nil {
			return nil, err
		}
		state := priors[artifact.Path]
		entry, err := NewOwnershipEntry(artifact.Path, artifact.Content, state.mode, state.preExisting, state.priorSHA256, state.backupPath, target)
		if err != nil {
			return nil, err
		}
		if fields, ok := prepared.fields[artifact.Path]; ok {
			entry.Applied = maps.Clone(prepared.manifest.Entries[artifact.Path].Applied)
			if entry.Applied == nil {
				entry.Applied = map[string]json.RawMessage{}
			}
			entry.Applied[DeployWriter] = fields
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// priorState carries an artifact's takeover metadata into its new ownership
// entry, including what this run observed on disk, so a later edit is refused
// instead of replaced unpreserved.
type priorState struct {
	preExisting bool
	priorSHA256 string
	backupPath  string
	mode        os.FileMode
	// copied is the root-relative copy this run wrote to BackupDir of the
	// content on disk, empty when it wrote none.
	copied string
	// observed reports that this run inspected the destination as a regular
	// file or as absent; observedSHA256 is that file's hash, empty when absent.
	observed       bool
	observedSHA256 string
}

// flattenPlans combines plans' managed paths and artifacts with per-path
// ownership; empty, duplicate or cross-target paths are refused, so one file
// is never claimed by two targets.
func flattenPlans(plans []TargetPlan) ([]string, []Artifact, map[string]string, error) {
	if len(plans) == 0 {
		return nil, nil, nil, fmt.Errorf("at least one target plan is required")
	}
	flat := flattenedPlans{targetByPath: make(map[string]string)}
	seenTargets := make(map[string]struct{}, len(plans))
	for _, plan := range plans {
		if err := flat.addPlan(strings.TrimSpace(plan.Target), plan, seenTargets); err != nil {
			return nil, nil, nil, err
		}
	}
	return flat.managedPaths, flat.artifacts, flat.targetByPath, nil
}

// flattenedPlans accumulates combined managed paths with per-path ownership
// while addPlan checks each path against the target already recorded, so the
// merge cannot assign one path to two targets.
type flattenedPlans struct {
	managedPaths []string
	artifacts    []Artifact
	targetByPath map[string]string
}

// addPlan merges one target's paths and artifacts, rejecting a duplicate
// target, an empty plan and a path another target already owns, so a
// malformed plan fails before any deployment.
func (flat *flattenedPlans) addPlan(target string, plan TargetPlan, seenTargets map[string]struct{}) error {
	if target == "" {
		return fmt.Errorf("target plan identity is required")
	}
	if _, exists := seenTargets[target]; exists {
		return fmt.Errorf("duplicate target plan %q", target)
	}
	seenTargets[target] = struct{}{}
	if len(plan.ManagedPaths) == 0 {
		return fmt.Errorf("target plan %q has no managed paths", target)
	}
	for _, managedPath := range plan.ManagedPaths {
		clean, err := artifactutil.NormalizeRelPath(managedPath)
		if err != nil {
			return fmt.Errorf("invalid managed path: %w", err)
		}
		if err := flat.claim(clean, target, "managed path"); err != nil {
			return err
		}
		flat.managedPaths = append(flat.managedPaths, clean)
	}
	for _, artifact := range plan.Artifacts {
		clean, err := artifactutil.NormalizeRelPath(artifact.Path)
		if err != nil {
			return fmt.Errorf("invalid artifact path: %w", err)
		}
		if err := flat.claim(clean, target, "artifact path"); err != nil {
			return err
		}
		artifact.Path = clean
		flat.artifacts = append(flat.artifacts, artifact)
	}
	return nil
}

// claim assigns one clean path to a target, rejecting paths already owned by another target.
func (flat *flattenedPlans) claim(clean, target, kind string) error {
	if owner, exists := flat.targetByPath[clean]; exists && owner != target {
		return fmt.Errorf("%s %q belongs to targets %q and %q", kind, clean, owner, target)
	}
	flat.targetByPath[clean] = target
	return nil
}
