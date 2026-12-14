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
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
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

// taktWinsAll restores every field Takt owns, overriding any user change.
func taktWinsAll(string) bool { return true }

// fieldAppliedConfig returns artifact with its fields applied onto the JSON
// config on disk, and the fields the user changed; Takt's value wins those
// only where taktWins reports so. A missing or empty file, or one that is not
// a JSON object, gets the rendered content whole: the takeover backup keeps
// unreadable bytes.
func fieldAppliedConfig(rootDir string, artifact Artifact, entry OwnershipEntry, taktWins func(string) bool) (Artifact, []filemerge.FieldConflict, error) {
	if !isMergeableConfig(artifact.Path) {
		return artifact, nil, nil
	}
	live, err := filemerge.ReadRegularFile(filepath.Join(rootDir, filepath.FromSlash(artifact.Path)))
	if errors.Is(err, os.ErrNotExist) {
		return artifact, nil, nil
	}
	if err != nil {
		return Artifact{}, nil, fmt.Errorf("read existing config %q: %w", artifact.Path, err)
	}
	if !isJSONObject(live) {
		return artifact, nil, nil
	}
	applied, conflicts, err := filemerge.ApplyFields(live, entry.Applied[DeployWriter], artifact.Content, taktWins)
	if err != nil {
		return Artifact{}, nil, fmt.Errorf("apply Takt's fields to %q: %w", artifact.Path, err)
	}
	artifact.Content = applied
	return artifact, conflicts, nil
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

// PlannedChanges classifies each planned artifact against disk without
// writing: add lists absent paths, modify present ones a deployment would
// change. A JSON config counts as modified only when Takt's fields in it
// would change.
func PlannedChanges(rootDir string, plans []TargetPlan) (add, modify []string, err error) {
	_, artifacts, _, err := flattenPlans(plans)
	if err != nil {
		return nil, nil, err
	}
	manifest, err := loadOrCreateManifest(rootDir)
	if err != nil {
		return nil, nil, err
	}
	for _, artifact := range artifacts {
		current, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(artifact.Path)))
		switch {
		case errors.Is(err, os.ErrNotExist):
			add = append(add, artifact.Path)
			continue
		case err != nil:
			return nil, nil, fmt.Errorf("inspect %q: %w", artifact.Path, err)
		}
		planned, _, err := fieldAppliedConfig(rootDir, artifact, manifest.Entries[artifact.Path], taktWinsAll)
		if err != nil {
			return nil, nil, err
		}
		if !bytes.Equal(current, planned.Content) {
			modify = append(modify, artifact.Path)
		}
	}
	return add, modify, nil
}

// releasesFields reports whether uninstalling item removes Takt's fields
// from a JSON config instead of handling the file whole. A pre-existing file
// untouched since Takt's last write is restored from its backup instead, and
// a missing or unreadable one is left to the whole-file rules.
func releasesFields(root string, item uninstallPlanEntry) bool {
	if item.action == actionKeep || len(item.entry.Applied) == 0 {
		return false
	}
	if item.action == actionPreserve && restorablePreExisting(root, item.entry) {
		return false
	}
	return liveJSONObject(root, item.path)
}

// releasedConfig computes the file left once every writer's fields are
// removed from the config at destination; emptied reports that nothing but
// an empty object would remain of a file Takt created. A file gone since
// planning reads as nil.
func releasedConfig(destination string, entry OwnershipEntry) (live, released []byte, emptied bool, err error) {
	live, err = filemerge.ReadRegularFile(destination)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, true, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read managed config %q: %w", entry.Path, err)
	}
	released = live
	for _, writer := range slices.Sorted(maps.Keys(entry.Applied)) {
		if released, _, err = filemerge.ApplyFields(released, entry.Applied[writer], nil, nil); err != nil {
			return nil, nil, false, fmt.Errorf("release Takt's fields from %q: %w", entry.Path, err)
		}
	}
	remaining, err := filemerge.ParseJSONObject(released)
	if err != nil {
		return nil, nil, false, err
	}
	return live, released, len(remaining) == 0 && !entry.PreExisting, nil
}

// preservedConfigReason says why a released config stays: it held the
// user's content before Takt, or the user added content Takt does not own.
func preservedConfigReason(entry OwnershipEntry) string {
	if entry.PreExisting {
		return "pre-existing"
	}
	return "user-content"
}

// releaseConfig removes Takt's fields from a managed JSON config, deleting
// the file when it was Takt's and nothing else remains; removed reports that.
func releaseConfig(root string, entry OwnershipEntry) (removed bool, err error) {
	destination, err := SafeJoin(root, filepath.FromSlash(entry.Path))
	if err != nil {
		return false, err
	}
	live, released, emptied, err := releasedConfig(destination, entry)
	switch {
	case err != nil:
		return false, err
	case live == nil:
		return true, nil
	case emptied:
		if err := os.Remove(destination); err != nil {
			return false, fmt.Errorf("remove managed config %q: %w", entry.Path, err)
		}
		return true, nil
	case !bytes.Equal(live, released):
		if _, err := filemerge.EditFileAtomic(destination, released); err != nil {
			return false, fmt.Errorf("write managed config %q: %w", entry.Path, err)
		}
	}
	return false, nil
}
