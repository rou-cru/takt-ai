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
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// FileConflict reasons, one per destination state restore refuses to overwrite.
const (
	// ConflictUnverifiedSinceInstall marks destination bytes that differ from
	// the backup and cannot be shown to match the deployed content: edited
	// after install, or recorded with an unknown installed digest.
	ConflictUnverifiedSinceInstall = "unverified_since_install"
	// ConflictDestinationType marks a destination that is not a regular
	// file, such as a directory or symlink.
	ConflictDestinationType = "destination_type"
)

// FileConflict is one managed path restore left untouched because its
// destination state is not safe to overwrite.
type FileConflict struct {
	// Path is the managed path.
	Path string `json:"path"`
	// CurrentHash is the digest of the current destination bytes; empty when the destination is not a regular file.
	CurrentHash string `json:"currentHash"`
	// ReplacementHash is the digest of the backup content restore would put in place.
	ReplacementHash string `json:"replacementHash"`
	// Reason is the FileConflict constant naming why restore left the path alone.
	Reason string `json:"reason"`
}

// RestoreResult reports each file's disposition — restored, preserved,
// conflicted, incomplete — so a caller can show what changed and what was
// deliberately left alone.
type RestoreResult struct {
	// Restored lists managed paths whose backed-up pre-existing content was put back.
	Restored []string `json:"restored"`
	// Preserved lists managed paths whose current bytes stayed in place: files that already held the backup bytes.
	Preserved []string `json:"preserved,omitempty"`
	// Conflicts lists managed paths that restore refused to overwrite; their bytes are untouched.
	Conflicts []FileConflict `json:"conflicts,omitempty"`
	// Incomplete lists managed paths whose restore could not be carried out; the returned error names each failure.
	Incomplete []string `json:"incomplete,omitempty"`
}

// restoreDisposition classifies one backed-up entry before any write.
type restoreDisposition int

const (
	// restoreEligible: the destination is missing or unchanged since install, so restoring is safe.
	restoreEligible restoreDisposition = iota
	// restoreNoop: the destination already holds the backup bytes, so restoring changes nothing.
	restoreNoop
	// restoreConflicted: the destination state is left untouched and reported as a conflict.
	restoreConflicted
)

// restorePlan is one backed-up entry classified before any write, so a
// destination that is unsafe to overwrite is known before restore touches it.
type restorePlan struct {
	// path is the normalized managed path, slash-relative.
	path string
	// destination is the safe-joined destination inside the deployment root.
	destination string
	// content is the backup content restore writes.
	content []byte
	// replacementHash is hashOf(content).
	replacementHash string
	// currentHash is the digest of the current destination bytes; empty when the destination is not a regular file.
	currentHash string
	// mode is the permission bits the restored file gets.
	mode os.FileMode
	// disposition is the classification before any write.
	disposition restoreDisposition
	// reason is the FileConflict reason when disposition is restoreConflicted.
	reason string
}

// Restore restores each entry's backed-up pre-existing content, undoing
// Takt's takeover. Entries without backups are skipped; crafted paths can
// never write outside rootDir. A destination edited after the backup was
// taken is never overwritten: the edit survives and the file is reported in
// RestoreResult.Conflicts.
func Restore(rootDir string, manifest *OwnershipManifest) (RestoreResult, error) {
	if manifest == nil {
		return RestoreResult{}, fmt.Errorf(texts.SetupOwnershipManifestRequired)
	}
	root, err := filepath.Abs(rootDir)
	if err != nil {
		return RestoreResult{}, fmt.Errorf(texts.SetupRootResolveFmt, err)
	}
	result := RestoreResult{}
	var failures []error
	for _, entryPath := range sortedEntryPaths(manifest) {
		entry := manifest.Entries[entryPath]
		if entry.BackupPath == model.Empty {
			// Entries without a backup hold no pre-existing content to restore.
			continue
		}
		plan, err := classifyRestoreEntry(root, entry)
		if err != nil {
			result.Incomplete = append(result.Incomplete, entry.Path)
			failures = append(failures, err)
			continue
		}
		switch plan.disposition {
		case restoreNoop:
			// The destination already holds the restored bytes.
			result.Preserved = append(result.Preserved, plan.path)
		case restoreEligible:
			if err := applyRestorePlan(plan); err != nil {
				result.Incomplete = append(result.Incomplete, plan.path)
				failures = append(failures, err)
				break
			}
			result.Restored = append(result.Restored, plan.path)
		case restoreConflicted:
			result.Conflicts = append(result.Conflicts, FileConflict{
				Path:            plan.path,
				CurrentHash:     plan.currentHash,
				ReplacementHash: plan.replacementHash,
				Reason:          plan.reason,
			})
		}
	}
	return result, errors.Join(failures...)
}

// loadRestorePlan resolves an entry's paths through SafeJoin, so neither can
// escape root, and reads its backup content.
func loadRestorePlan(root string, entry OwnershipEntry) (restorePlan, error) {
	cleanPath, cleanBackup, err := normalizeRestorePaths(entry)
	if err != nil {
		return restorePlan{}, err
	}
	backupSrc, err := SafeJoin(root, filepath.FromSlash(cleanBackup))
	if err != nil {
		return restorePlan{}, fmt.Errorf(texts.SetupBackupResolveFmt, cleanPath, err)
	}
	content, err := filemerge.ReadRegularFile(backupSrc)
	if err != nil {
		return restorePlan{}, fmt.Errorf(texts.SetupBackupReadFmt, cleanPath, err)
	}
	destination, err := SafeJoin(root, filepath.FromSlash(cleanPath))
	if err != nil {
		return restorePlan{}, fmt.Errorf(texts.SetupDestinationResolveFmt, cleanPath, err)
	}
	return restorePlan{
		path:            cleanPath,
		destination:     destination,
		content:         content,
		replacementHash: hashOf(content),
		mode:            restoreMode(entry.Mode),
	}, nil
}

// classifyRestoreEntry reads one entry's backup and destination and decides
// its disposition before any write. Nothing is mutated here.
func classifyRestoreEntry(root string, entry OwnershipEntry) (restorePlan, error) {
	plan, err := loadRestorePlan(root, entry)
	if err != nil {
		return restorePlan{}, err
	}
	state, current, err := managedFileState(plan.destination, entry)
	if err != nil {
		return restorePlan{}, err
	}
	// Only the bytes recorded at takeover are restored, never a substitute.
	if plan.replacementHash != entry.PriorSHA256 {
		return restorePlan{}, fmt.Errorf(texts.SetupBackupMismatchFmt, plan.path)
	}
	if current != nil {
		plan.currentHash = hashOf(current)
	}
	switch {
	case state == managedNotRegular:
		// Restore never deletes a non-file destination to put a file in place.
		plan.disposition, plan.reason = restoreConflicted, ConflictDestinationType
	case current != nil && plan.currentHash == plan.replacementHash:
		plan.disposition = restoreNoop
	case len(entry.Applied) > 0 && isJSONObject(current):
		// A config Takt owns by field: its digest also covers what the user
		// kept there, so the backup comes back only when nothing but Takt's
		// own fields would go.
		released, err := releaseConfigFields(root, plan.destination, entry)
		if err != nil {
			return restorePlan{}, err
		}
		plan.disposition = restoreEligible
		if !released.restored {
			plan.disposition, plan.reason = restoreConflicted, ConflictUnverifiedSinceInstall
		}
	case state == managedChanged:
		plan.disposition, plan.reason = restoreConflicted, ConflictUnverifiedSinceInstall
	default:
		// Missing or unchanged since install: nothing of the user's is lost.
		plan.disposition = restoreEligible
	}
	return plan, nil
}

// applyRestorePlan writes one plan's backup content to its destination.
// classifyRestoreEntry read the destination immediately before this call,
// which is the scoped content recheck before replacing.
func applyRestorePlan(plan restorePlan) error {
	directory := filepath.Dir(plan.destination)
	if err := os.MkdirAll(directory, ManagedDirectoryMode); err != nil {
		return fmt.Errorf(texts.SetupDestinationPrepareFmt, plan.path, err)
	}
	staged, err := stageFile(directory, plan.content, plan.mode)
	if err != nil {
		return fmt.Errorf(texts.SetupRestoreStageFmt, plan.path, err)
	}
	if err := renameFile(staged, plan.destination); err != nil {
		_ = os.Remove(staged)
		return fmt.Errorf(texts.SetupRestoreFmt, plan.path, err)
	}
	if err := syncDir(directory); err != nil {
		return fmt.Errorf(texts.SetupRestoreFmt, plan.path, err)
	}
	return nil
}

// restoreMode returns the permission bits a restored file gets, defaulting
// to 0o644 when the entry recorded none.
func restoreMode(mode uint32) os.FileMode {
	if mode == 0 {
		return 0o644
	}
	return os.FileMode(mode)
}

// normalizeRestorePaths validates an entry's managed and backup paths as
// root-relative locations, so neither can address outside the deployment
// root.
func normalizeRestorePaths(entry OwnershipEntry) (string, string, error) {
	cleanPath, err := model.NormalizeRelPath(entry.Path)
	if err != nil {
		return model.Empty, model.Empty, fmt.Errorf(texts.SetupManagedPathInvalidQuoteFmt, entry.Path, err)
	}
	cleanBackup, err := model.NormalizeRelPath(entry.BackupPath)
	if err != nil {
		return model.Empty, model.Empty, fmt.Errorf(texts.SetupBackupPathInvalidFmt, entry.BackupPath, err)
	}
	return cleanPath, cleanBackup, nil
}
