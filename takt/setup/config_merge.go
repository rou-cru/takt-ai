// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/model"
)

// Field ownership: in a JSON config Takt owns the fields it writes, recorded
// per writer in OwnershipEntry.Applied, not the file. Each write is a
// three-way merge against those fields (filemerge.ApplyFields), so content
// Takt never wrote is never compared, replaced or removed.

// isMergeableConfig reports whether a deployed file is a JSON config Takt
// owns by field instead of whole. OpenCode only deploys JSON configs.
func isMergeableConfig(path string) bool {
	return strings.HasSuffix(path, ".json")
}

// The user changes a deployment meets in a JSON config are decided by one of
// these, or kept by a nil policy.
var (
	// restoreChanged lets Takt's side win only where the operation changes the
	// field; a user change the operation leaves alone stays (PR-INS-21).
	restoreChanged filemerge.TaktWins = func(conflict filemerge.FieldConflict) bool { return conflict.Changed }
	// restoreAll restores every field Takt owns: an explicit drift correction.
	restoreAll filemerge.TaktWins = func(filemerge.FieldConflict) bool { return true }
)

// plannedConfig applies artifact's fields under its policy in wins. A config
// wins does not name restores what the operation changes, and every field
// when its fields are unknown, since such a file is decided whole.
func plannedConfig(rootDir string, artifact Artifact, entry OwnershipEntry, wins map[string]filemerge.TaktWins, snapshots map[string][]byte) (appliedConfig, error) {
	if policy, named := wins[artifact.Path]; named {
		return fieldAppliedConfig(rootDir, artifact, entry, policy, snapshots)
	}
	applied, err := fieldAppliedConfig(rootDir, artifact, entry, restoreChanged, snapshots)
	if err != nil || !applied.unknown {
		return applied, err
	}
	return fieldAppliedConfig(rootDir, artifact, entry, restoreAll, snapshots)
}

// appliedConfig is a planned JSON config with Takt's fields applied onto the
// file on disk.
type appliedConfig struct {
	artifact  Artifact
	conflicts []filemerge.FieldConflict
	// merged reports the fields were applied onto the file read, whose
	// SHA-256 is read; otherwise the rendered content deploys whole.
	merged bool
	read   string
	// unknown reports a file Takt last wrote before it recorded fields, and the
	// user changed since: which fields are Takt's is unknown, so the file is
	// decided whole.
	unknown bool
}

// fieldAppliedConfig applies artifact's fields onto the JSON config on disk
// (or its pre-read snapshot when provided), a user change taking Takt's side
// only where taktWins says so. A missing or empty file, or one that is not a
// JSON object, gets the rendered content whole: the takeover backup keeps
// unreadable bytes.
func fieldAppliedConfig(rootDir string, artifact Artifact, entry OwnershipEntry, taktWins filemerge.TaktWins, snapshots map[string][]byte) (appliedConfig, error) {
	plain := appliedConfig{artifact: artifact}
	if !isMergeableConfig(artifact.Path) {
		return plain, nil
	}
	live, hasSnapshot := snapshots[artifact.Path]
	if !hasSnapshot {
		var err error
		live, err = filemerge.ReadRegularFile(filepath.Join(rootDir, filepath.FromSlash(artifact.Path)))
		if errors.Is(err, os.ErrNotExist) {
			return plain, nil
		}
		if err != nil {
			return appliedConfig{}, fmt.Errorf("read existing config %q: %w", artifact.Path, err)
		}
	}
	if !isJSONObject(live) {
		return plain, nil
	}
	last, known, err := deployBaseline(rootDir, artifact, entry, live)
	if err != nil {
		return appliedConfig{}, err
	}
	applied, conflicts, err := filemerge.ApplyFields(live, last, artifact.Content, taktWins)
	if err != nil {
		return appliedConfig{}, fmt.Errorf("apply Takt's fields to %q: %w", artifact.Path, err)
	}
	artifact.Content = applied
	return appliedConfig{artifact: artifact, conflicts: conflicts, merged: true, read: hashOf(live), unknown: !known}, nil
}

// deployBaseline returns the fields Takt's deployment last wrote to live, the
// JSON config at artifact.Path, and whether they are known. A file Takt does
// not manage has none yet. An entry recorded before Takt recorded fields
// holds none either. While live is still what Takt last wrote, every field of
// it that the installed plan or this one renders is Takt's, as it stands. Once
// the user changed live they are unknown: the installed plan's rendering
// stands in, so each user change still surfaces as a conflict.
func deployBaseline(rootDir string, artifact Artifact, entry OwnershipEntry, live []byte) ([]byte, bool, error) {
	if fields, recorded := entry.Applied[DeployWriter]; recorded || entry.SHA256 == "" {
		return fields, true, nil
	}
	installed, err := installedRender(rootDir, artifact.Path)
	if err != nil {
		return nil, false, err
	}
	if hashOf(live) != entry.SHA256 && installed != nil {
		return installed, false, nil
	}
	fields, err := filemerge.ProjectFields(live, installed, artifact.Content)
	if err != nil {
		return nil, false, fmt.Errorf("read Takt's fields in %q: %w", artifact.Path, err)
	}
	return fields, hashOf(live) == entry.SHA256, nil
}

// installedRender renders path for the recorded installation, or nil when
// none is recorded.
func installedRender(rootDir, path string) ([]byte, error) {
	request, err := LoadInstalledConfig(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plans, _, err := BuildTargetPlans(request)
	if err != nil {
		return nil, fmt.Errorf("render the installed plan: %w", err)
	}
	for _, plan := range plans {
		for _, artifact := range plan.Artifacts {
			if artifact.Path == path {
				return artifact.Content, nil
			}
		}
	}
	return nil, nil
}

// isJSONObject reports whether content holds a non-empty JSON object Takt
// can apply fields to.
func isJSONObject(content []byte) bool {
	return len(bytes.TrimSpace(content)) > 0 && unmergeableJSON(content) == nil
}

// liveJSONObject reports whether the file at rel beneath rootDir is a JSON
// object Takt can apply fields to.
func liveJSONObject(rootDir, rel string) bool {
	live, err := filemerge.ReadRegularFile(filepath.Join(rootDir, filepath.FromSlash(rel)))
	return err == nil && isJSONObject(live)
}

// fieldOwned reports whether path is a managed JSON config whose fields Takt
// can tell apart from the user's, so keeping the user's changes still applies
// the rest of Takt's fields.
func fieldOwned(rootDir string, artifact Artifact, manifest *OwnershipManifest) (bool, error) {
	entry, managed := manifest.Entries[artifact.Path]
	if !managed {
		return false, nil
	}
	applied, err := fieldAppliedConfig(rootDir, artifact, entry, nil, nil)
	return applied.merged && !applied.unknown, err
}

// deployPolicy turns the paths the user keeps into what a deployment leaves
// alone: a JSON config whose fields Takt can tell apart keeps the user's
// changes while the rest of Takt's fields apply (a nil policy in wins), and
// any other kept file is skipped. A sync keeps every user change in each
// managed file, while a deleted one stays deployable.
func deployPolicy(rootDir string, manifest *OwnershipManifest, artifacts []Artifact, syncing bool, preserve []string) (map[string]bool, map[string]filemerge.TaktWins, error) {
	skip := map[string]bool{}
	wins := map[string]filemerge.TaktWins{}
	keep := func(artifact Artifact) error {
		owned, err := fieldOwned(rootDir, artifact, manifest)
		if owned {
			wins[artifact.Path] = nil
		} else {
			skip[artifact.Path] = true
		}
		return err
	}
	planned := map[string]Artifact{}
	for _, artifact := range artifacts {
		planned[artifact.Path] = artifact
	}
	for _, path := range preserve {
		artifact, ok := planned[path]
		if !ok {
			skip[path] = true
			continue
		}
		if err := keep(artifact); err != nil {
			return nil, nil, err
		}
	}
	if !syncing {
		return skip, wins, nil
	}
	for _, artifact := range artifacts {
		entry, managed := manifest.Entries[artifact.Path]
		_, decided := wins[artifact.Path]
		if !managed || decided || skip[artifact.Path] {
			continue
		}
		state, _, err := managedRegularState(filepath.Join(rootDir, filepath.FromSlash(artifact.Path)), entry)
		if err != nil {
			return nil, nil, err
		}
		// A config's recorded digest covers user values an earlier sync kept,
		// so an unchanged one is kept too.
		if state == managedChanged || state == managedUnchanged && isMergeableConfig(artifact.Path) {
			if err := keep(artifact); err != nil {
				return nil, nil, err
			}
		}
	}
	return skip, wins, nil
}

// PlannedChanges classifies each planned artifact against disk without
// writing, under the policy the deployment applies (a sync keeps the user's
// changes): add lists absent paths, modify present ones the deployment would
// change. keptModify lists the JSON configs that still change when the user
// keeps their conflicting fields, because the rest of Takt's fields apply.
func PlannedChanges(rootDir string, plans []TargetPlan, syncing bool) (add, modify, keptModify []string, err error) {
	_, artifacts, _, err := flattenPlans(plans)
	if err != nil {
		return nil, nil, nil, err
	}
	manifest, err := loadOrCreateManifest(rootDir)
	if err != nil {
		return nil, nil, nil, err
	}
	skip, wins, err := deployPolicy(rootDir, manifest, artifacts, syncing, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, artifact := range artifacts {
		if skip[artifact.Path] {
			continue
		}
		current, err := filemerge.ReadRegularFile(filepath.Join(rootDir, filepath.FromSlash(artifact.Path)))
		switch {
		case errors.Is(err, os.ErrNotExist):
			add = append(add, artifact.Path)
			continue
		case err != nil:
			_, managed := manifest.Entries[artifact.Path]
			if !managed && !isMergeableConfig(artifact.Path) {
				if inRootCurrent, readErr := readInRootRegularFile(rootDir, artifact.Path); readErr == nil {
					if !bytes.Equal(inRootCurrent, artifact.Content) {
						modify = append(modify, artifact.Path)
					}
					continue
				}
			}
			// The deployment refuses what it cannot read, so the preview does too.
			return nil, nil, nil, fmt.Errorf("inspect %q: %w", artifact.Path, err)
		}
		entry := manifest.Entries[artifact.Path]
		planned, err := plannedConfig(rootDir, artifact, entry, wins, nil)
		if err != nil {
			return nil, nil, nil, err
		}
		if !bytes.Equal(current, planned.artifact.Content) {
			modify = append(modify, artifact.Path)
		}
		if syncing || !planned.merged || planned.unknown {
			continue
		}
		kept, err := fieldAppliedConfig(rootDir, artifact, entry, nil, nil)
		if err != nil {
			return nil, nil, nil, err
		}
		if !bytes.Equal(current, kept.artifact.Content) {
			keptModify = append(keptModify, artifact.Path)
		}
	}
	return add, modify, keptModify, nil
}

// releasesFields reports whether uninstalling item removes Takt's fields
// from a JSON config instead of handling the file whole: always for a config
// Takt owns by field, since its recorded digest also covers what the user
// kept there, so restoring the whole backup could discard it, and for a legacy
// unrecorded OpenCode config that still holds Takt-injected MCP servers.
func releasesFields(root string, item uninstallPlanEntry) bool {
	if item.action == actionKeep {
		return false
	}
	if len(item.entry.Applied) > 0 {
		return liveJSONObject(root, item.path)
	}
	if item.path != model.OpenCodeConfigRelativePath {
		return false
	}
	if !item.entry.PreExisting {
		if outcome, err := classifyRemoval(root, item); err == nil && outcome == removalClean {
			return false
		}
	} else if restorablePreExisting(root, item.entry) {
		return false
	}
	live, err := filemerge.ReadRegularFile(filepath.Join(root, filepath.FromSlash(item.path)))
	if err != nil {
		return false
	}
	return hasLegacyMCPServers(live)
}

func legacyMCPServers() []string {
	return []string{model.MemoryServerKey, string(model.ComponentCodegraph)}
}

func hasLegacyMCPServers(live []byte) bool {
	object, err := filemerge.ParseJSONObject(live)
	if err != nil {
		return false
	}
	mcp, hasMCP := object[model.MCPKeyOpenCode].(map[string]any)
	if !hasMCP {
		return false
	}
	servers, hasServers := mcp[model.MCPServersKeyOpenCode].(map[string]any)
	if !hasServers {
		return false
	}
	for _, server := range legacyMCPServers() {
		if _, ok := servers[server].(map[string]any); ok {
			return true
		}
	}
	return false
}

// releasedConfig is a managed JSON config with Takt's fields released.
type releasedConfig struct {
	// live is the file read, nil when it is gone.
	live []byte
	// content is what remains once each writer's fields are released.
	content []byte
	// emptied reports a file Takt created that keeps nothing but an empty object.
	emptied bool
	// restored reports content is exactly the pre-existing backup.
	restored bool
}

// releaseConfigFields releases every writer's fields from the config at
// destination. A field still holding Takt's value takes back its value from
// before the takeover, or goes when it had none; one the user changed stays.
// An injected server's entry goes whole, a fragment being no valid server.
func releaseConfigFields(root, destination string, entry OwnershipEntry) (releasedConfig, error) {
	live, err := filemerge.ReadRegularFile(destination)
	if errors.Is(err, os.ErrNotExist) {
		return releasedConfig{emptied: true}, nil
	}
	if err != nil {
		return releasedConfig{}, fmt.Errorf("read managed config %q: %w", entry.Path, err)
	}
	prior, err := priorContent(root, entry)
	if err != nil {
		return releasedConfig{}, err
	}
	// Content before the takeover that is no JSON object held no field of
	// Takt's to give back.
	var priorFields []byte
	if isJSONObject(prior) {
		priorFields = prior
	}
	released := live
	for _, writer := range slices.Sorted(maps.Keys(entry.Applied)) {
		if writer == DeployWriter {
			continue
		}
		if released, err = filemerge.ReleaseEntry(released, entry.Applied[writer], priorFields, model.MCPKeyOpenCode, model.MCPServersKeyOpenCode, writer); err != nil {
			return releasedConfig{}, fmt.Errorf("release the %s server from %q: %w", writer, entry.Path, err)
		}
	}
	if entry.Path == model.OpenCodeConfigRelativePath {
		for _, server := range legacyMCPServers() {
			if _, recorded := entry.Applied[server]; recorded {
				continue
			}
			shape, marshalErr := json.Marshal(map[string]any{model.MCPKeyOpenCode: map[string]any{model.MCPServersKeyOpenCode: map[string]any{server: map[string]any{}}}})
			if marshalErr != nil {
				return releasedConfig{}, marshalErr
			}
			projected, projErr := filemerge.ProjectFields(released, shape)
			if projErr != nil {
				return releasedConfig{}, fmt.Errorf("read the %s server in %q: %w", server, entry.Path, projErr)
			}
			if released, err = filemerge.ReleaseEntry(released, projected, priorFields, model.MCPKeyOpenCode, model.MCPServersKeyOpenCode, server); err != nil {
				return releasedConfig{}, fmt.Errorf("release the %s server from %q: %w", server, entry.Path, err)
			}
		}
	}
	previous, err := filemerge.ProjectFields(priorFields, entry.Applied[DeployWriter])
	if err != nil {
		return releasedConfig{}, fmt.Errorf("read the backup of %q: %w", entry.Path, err)
	}
	if released, _, err = filemerge.ApplyFields(released, entry.Applied[DeployWriter], previous, nil); err != nil {
		return releasedConfig{}, fmt.Errorf("release Takt's fields from %q: %w", entry.Path, err)
	}
	remaining, err := filemerge.ParseJSONObject(released)
	if err != nil {
		return releasedConfig{}, err
	}
	if prior != nil && sameJSON(remaining, priorFields) && filemerge.SameJSONComments(released, priorFields) {
		// Nothing but the content before Takt remains, so its bytes come
		// back: comments and formatting included, or content that was no
		// JSON object at all.
		return releasedConfig{live: live, content: prior, restored: true}, nil
	}
	return releasedConfig{
		live:    live,
		content: released,
		emptied: len(remaining) == 0 && !entry.PreExisting && filemerge.SameJSONComments(released, nil),
	}, nil
}

// priorContent reads the backup of a pre-existing file's content before the
// takeover, verified against its recorded digest, or nil when Takt created
// the file or the backup is gone or no longer what was taken over.
func priorContent(root string, entry OwnershipEntry) ([]byte, error) {
	if !entry.PreExisting || entry.BackupPath == "" {
		return nil, nil
	}
	backup, err := SafeJoin(root, filepath.FromSlash(entry.BackupPath))
	if err != nil {
		return nil, err
	}
	content, err := filemerge.ReadRegularFile(backup)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the backup of %q: %w", entry.Path, err)
	}
	if hashOf(content) != entry.PriorSHA256 {
		return nil, nil
	}
	return content, nil
}

// sameJSON reports whether content holds the same JSON object as object;
// empty content holds an empty one.
func sameJSON(object map[string]any, content []byte) bool {
	other, err := filemerge.ParseJSONObject(content)
	return err == nil && reflect.DeepEqual(object, other)
}

// preservedConfigReason says why a released config stays: it held the
// user's content before Takt, or the user added content Takt does not own.
func preservedConfigReason(entry OwnershipEntry) string {
	if entry.PreExisting {
		return "pre-existing"
	}
	return "user-content"
}
