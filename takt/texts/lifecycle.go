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

package texts

// DeploymentProgress phase messages emitted by setup, lifecycle, and the TUI runtime.
const (
	PhasePreparingPlan         = "Preparing installation plan"
	PhaseCheckingOpenCode      = "Checking " + OpenCodeLabel + " connection"
	PhaseAcquiringMemoryModel  = "Acquiring the memory model"
	PhaseCheckingCodeGraph     = "Checking " + CodeGraphLabel + " capability"
	PhaseCheckingArchify       = "Checking " + ArchifyLabel + " capability"
	PhasePreparingManagedFiles = "Preparing managed files"
	PhasePreparingFiles        = "Preparing installation files"
	PhaseApplyingFiles         = "Applying installation files"
	PhaseRunningActions        = "Running integration actions"
	PhaseInstallingMemory      = "Installing memory integration"
	PhaseStartingMemory        = "Starting the memory service"
	PhaseInstallingCodeGraph   = "Installing " + CodeGraphLabel + " integration"
	PhaseRecordingInstallation = "Recording installation"
	PhaseReloadingOpenCode     = "Reloading " + OpenCodeLabel
	PhaseVerifyingInstallation = "Verifying installation"
)

// Lifecycle prerequisite, readiness, and memory-retirement copy.
const (
	MemoryModelUnavailableFmt   = "memory model unavailable: %w"
	CodeGraphUnavailableFmt     = "codegraph capability unavailable: requires " + CodeGraphLabel + " %s or newer, which is not on PATH and could not be installed: %w"
	ArchifyUnavailableFmt       = "archify capability unavailable: %w"
	OpenCodePreflightFailedFmt  = OpenCodeLabel + " V2 preflight failed: %w"
	MemoryServiceStartFailedFmt = "memory service did not become ready: %w"

	IncompleteMemoryPrefix      = "memory: "
	IncompleteMemoryModelPrefix = "memory model: "
	MemoryNotSetAsideSocketFmt  = "%s was not set aside and stays in place: its set-aside path cannot host an owner for the backup: %w"
	MemoryNotSetAsideFmt        = "%s was not set aside and stays in place: %w"
	MemoryKeptAtFmt             = "kept at %s: %w"
	MemoryBackupStoreFailedFmt  = "back up the store: %w"
	RetainedMemoryBackupPrefix  = "retained memory backup: "
)
