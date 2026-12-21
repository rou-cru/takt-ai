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

//go:build linux

package vfs

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"
)

// ListDescendantPIDs returns live non-zombie descendant PIDs of rootPID from /proc.
func ListDescendantPIDs(rootPID int) []int {
	pids, _ := listDescendantPIDs(rootPID)
	return pids
}

// ReapAndKillDescendants terminates leadPID's process group and reaps descendants.
func ReapAndKillDescendants(leadPID int) bool { return reapAndKillDescendants(leadPID) }

// BuildLandlockPlanRules builds a Linux Landlock plan and rule slice, returning rule count.
func BuildLandlockPlanRules(p SandboxPolicy) (int, error) {
	plan, err := buildLandlockPlan(p)
	if err != nil {
		return 0, err
	}
	return len(landlockRules(plan)), nil
}

// ParseDoneControlMessage exposes control-pipe completion parsing for tests.
func ParseDoneControlMessage(msg string) (int, bool) {
	return parseDoneControlMessage(msg)
}

// RunLandlockChildForTest runs runLandlockChildWith using caller-supplied hooks.
func RunLandlockChildForTest(planPath string, ctrl io.WriteCloser, enableSubreaper func() error, restrict func() error) int {
	return runLandlockChildWith(planPath, ctrl, enableSubreaper, func(landlockPlan) error {
		if restrict != nil {
			return restrict()
		}
		return nil
	})
}

// SyncAndHarvestReflinkForTest exercises COW reference-clone staging (HasCRC == false)
// and subsequent harvestDelta comparison over multi-chunk files on any Linux filesystem.
func SyncAndHarvestReflinkForTest(rootDir, stageDir, baseDir string, scope []string, overlay map[string][]byte, mutate func(stageDir string) error) error {
	cloneFn := func(src, dst string, mode fs.FileMode, modTime time.Time) error {
		_, err := copyRegularFile(src, dst, mode, modTime)
		return err
	}
	baseline, err := syncWorkspaceViewWith(rootDir, stageDir, baseDir, nil, scope, overlay, sensitiveClassifier{}, cloneFn)
	if err != nil {
		return err
	}
	if mutate != nil {
		if err := mutate(stageDir); err != nil {
			return err
		}
	}
	// An out-of-scope change reports as ErrScopeDenied here; completion reverts it.
	res, err := harvestDelta(stageDir, baseDir, scope, baseline, sensitiveClassifier{})
	if err == nil && len(res.OutOfScope) > 0 {
		err = fmt.Errorf("%w: %v", ErrScopeDenied, res.OutOfScope)
	}
	return err
}

// ReadControlMessageForTest reads a helper control pipe with the production
// EOF deadline semantics.
func ReadControlMessageForTest(r *os.File, deadline time.Duration) (string, bool) {
	return readControlMessage(r)(deadline)
}
