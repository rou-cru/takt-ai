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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rou-cru/takt-ai/takt/internal/semver"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// InstalledConfigFilename records the PlanRequest last applied, so later operations reapply real custom choices.
const InstalledConfigFilename = ".takt-installed-config.json"

// DevVersion is the version a build without a release version records.
const DevVersion = "dev"

// BuildVersion is the version this build records on installation, so upgrade
// and drift decisions compare against the build that actually ran.
var BuildVersion = DevVersion

// installedRecord is the on-disk shape: the applied PlanRequest plus the
// version that produced it, so a later operation can reapply the real custom
// choices and know which build made them.
type installedRecord struct {
	PlanRequest
	TaktVersion string `json:"takt_version"`
}

// SaveInstalledConfig persists request as the installed snapshot, keeping the recorded version.
// Partial changes must not claim the whole installation matches this build, so the version stays.
func SaveInstalledConfig(rootDir string, request PlanRequest) error {
	return saveInstalledRecord(rootDir, installedRecord{PlanRequest: request, TaktVersion: InstalledVersion(rootDir)})
}

// RecordInstallation persists the request a full install or sync applied
// together with this build's version, so later operations can tell a complete
// reapply from a partial change.
func RecordInstallation(rootDir string, request PlanRequest) error {
	return saveInstalledRecord(rootDir, installedRecord{PlanRequest: request, TaktVersion: BuildVersion})
}

// saveInstalledRecord writes one installed record atomically so partial reads never occur.
func saveInstalledRecord(rootDir string, record installedRecord) error {
	return saveRecord(rootDir, InstalledConfigFilename, texts.SetupInstalledConfigLabel, record)
}

// LoadInstalledConfig reads the installed snapshot; a missing file wraps os.ErrNotExist for fallback logic.
func LoadInstalledConfig(rootDir string) (PlanRequest, error) {
	record, err := loadInstalledRecord(rootDir)
	return record.PlanRequest, err
}

// loadInstalledRecord reads and parses the installed record; a missing file
// keeps os.ErrNotExist wrapped so callers can fall back to defaults.
func loadInstalledRecord(rootDir string) (installedRecord, error) {
	raw, err := os.ReadFile(filepath.Join(rootDir, InstalledConfigFilename))
	if err != nil {
		return installedRecord{}, fmt.Errorf(texts.SetupInstalledConfigLoadFmt, err)
	}
	var record installedRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return installedRecord{}, fmt.Errorf(texts.SetupInstalledConfigParseFmt, err)
	}
	if record.TaktVersion == model.Empty {
		return installedRecord{}, errors.New(texts.SetupInstalledConfigNoVersion)
	}
	return record, nil
}

// InstalledVersion returns rootDir's recorded Takt version, empty when no
// installation is recorded.
func InstalledVersion(rootDir string) string {
	record, _ := loadInstalledRecord(rootDir)
	return record.TaktVersion
}

// IsCurrentVersion reports whether installed matches this build, so drift
// correction never restores another version's definitions.
func IsCurrentVersion(installed string) bool {
	return installed == BuildVersion
}

// UpgradeAvailable reports whether this build is newer than installed, so an
// upgrade never downgrades. An installed version that cannot be ordered is
// never upgraded. A non-release build is never an upgrade.
func UpgradeAvailable(installed string) bool {
	if !semver.Valid(BuildVersion) {
		return false
	}
	return semver.Valid(installed) && !semver.AtLeast(installed, BuildVersion)
}

// ForgetInstallation drops the installed record and the risk acceptances
// recorded with it, so an uninstalled OpenCode leaves no claim that anything
// is installed.
func ForgetInstallation(rootDir string) error {
	for _, name := range []string{InstalledConfigFilename, RiskAcceptanceFilename} {
		if err := os.Remove(filepath.Join(rootDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf(texts.SetupInstalledConfigRemoveFmt, err)
		}
	}
	return nil
}

// IsInstalled reports whether a prior installation is recorded; an unreadable
// record counts as nothing installed, so callers prompt an install instead of
// acting on unverifiable state.
func IsInstalled(rootDir string) bool {
	_, err := LoadInstalledConfig(rootDir)
	return err == nil
}

// NotInstalledMessage is the full sentence shown by screens that require a
// prior installation, so every such screen shows the same wording.
const NotInstalledMessage = texts.NotInstalledMessage
