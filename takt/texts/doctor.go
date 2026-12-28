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

// Doctor report formatting, health check details, remedies, and sandbox confinement copy.
const (
	DoctorHeader          = Brand + " doctor\n\n"
	DoctorIconPass        = "[ok]"
	DoctorIconWarn        = "[!!]"
	DoctorIconFail        = "[xx]"
	DoctorCheckLineFmt    = "  %s  %-30s %s\n"
	DoctorRemedyLineFmt   = "       Remedy: %s\n"
	DoctorSummaryFmt      = "\nSummary: %d passed, %d failed, %d warnings\n"
	DoctorStatusHealthy   = "healthy"
	DoctorStatusDegraded  = "degraded"
	DoctorStatusUnhealthy = "unhealthy"
	DoctorStatusLineFmt   = "Status:  %s\n"
	// DoctorUnhealthy is the error doctor returns when at least one check failed.
	DoctorUnhealthy = "doctor: unhealthy"

	// Control plane event store checks.
	DoctorEventStoreUnusablePrefix   = "event store is unusable: "
	DoctorEventStoreMoveRemedyFmt    = "Move %s aside; " + Brand + " recreates it, but its recorded history is lost"
	DoctorEventStoreAbsent           = "no event store in this workspace yet"
	DoctorEventStoreReadableByOthers = "event store is readable by other users"
	DoctorEventStoreChmodRemedyFmt   = "Run 'chmod 600 %s'"
	DoctorEventStoreEmpty            = "event store is intact, with no events recorded"
	DoctorEventStoreIntactFmt        = "event store is intact: %d recorded, last at %s"
	DoctorControlBusDegradedFmt      = "the control bus lost signal %d time(s) in the latest session: execution around each loss ran unmonitored under static limits"
	DoctorControlBusDegradedRemedy   = "Check free disk space and permissions of the event store, then start a new session; the VFS journal kept recording the work done meanwhile"

	// PATH tool checks.
	DoctorToolNotFoundFmt         = "%s not found in PATH"
	DoctorToolInstallRemedyFmt    = "Install %s or add its directory to PATH"
	DoctorToolDuplicatesFmt       = "%s found at %s but %d copies found in PATH: %s"
	DoctorToolDuplicatesRemedyFmt = "Remove duplicate %s binaries from PATH directories to avoid shadowing"
	DoctorToolFoundFmt            = "%s found at %s"

	// Deployment manifest checks.
	DoctorManifestMissingFmt      = "no ownership manifest at %s (expected for first-time use)"
	DoctorManifestMissingRemedy   = "Run 'takt-ai setup install' to deploy agent configs"
	DoctorManifestRepairRemedy    = "Run 'takt-ai setup sync' or reinstall to repair"
	DoctorDeploymentManagedLabel  = "managed"
	DoctorDeploymentTargetsFmt    = " (%s)"
	DoctorDeploymentMissingFmt    = "%d of %d %s files missing"
	DoctorDeploymentRestoreRemedy = "Run 'takt-ai setup sync' to restore missing files"
	DoctorDeploymentDeployedFmt   = "%d %s files deployed"

	// Managed binary and CodeGraph checks.
	DoctorBinaryMissingFmt         = "no %s %s or newer on PATH or at %s"
	DoctorBinaryVersionFmt         = "%s version: %s"
	DoctorBinaryReinstallRemedyFmt = "Reinstall or update the %s binary"
	DoctorDetailRemedySep          = " — "
	DoctorCodeGraphMissingRemedy   = "Run 'takt-ai setup sync' to install " + CodeGraphLabel + " so agents can explore the codebase"

	// Archify skill checks.
	DoctorArchifySyncRemedy         = "Run 'takt-ai setup sync' to restore " + ArchifyLabel
	DoctorArchifyManifestRemedyFmt  = "Repair the ownership manifest at %s (%v) so " + Brand + " can tell whether it manages the " + ArchifyLabel + " copy, then run 'takt-ai doctor' again"
	DoctorArchifyUnmanagedRemedyFmt = "Repair or move aside the " + ArchifyLabel + " copy at %s, then run 'takt-ai setup sync'"
	DoctorArchifyMissingFmt         = "no " + ArchifyLabel + " %s or newer at %s"
	DoctorArchifyReadyFmt           = ArchifyLabel + " %s ready at %s"
	DoctorArchifyTimeoutFmt         = ArchifyLabel + " doctor did not finish within %s"
	DoctorArchifyUnchangedSuffix    = ": this copy matches the tree " + Brand + " extracted, so 'takt-ai setup sync' would keep it as is"
	DoctorArchifyStallRemedy        = "Check why Node.js on PATH stalls running the " + ArchifyLabel + " doctor probe"
	DoctorArchifyNodeRemedy         = "Ensure Node.js >= 18 is on PATH and runs the " + ArchifyLabel + " doctor probe"
	DoctorArchifyStallManifestFmt   = DoctorArchifyStallRemedy + ". Separately: " + DoctorArchifyManifestRemedyFmt
	DoctorArchifyStallUnmanagedFmt  = DoctorArchifyStallRemedy + ". If the copy is at fault: " + DoctorArchifyUnmanagedRemedyFmt
	DoctorArchifyNodePrefixFmt      = "Ensure Node.js >= 18 is on PATH. %s"

	// Memory service doctor remedies (details are shared in verify.go).
	DoctorMemoryStartInitRemedy = "Run 'takt-ai memory start --init'"
	DoctorMemorySocketRemedyFmt = "Stop whatever holds %s, then run 'takt-ai memory start'"
	DoctorMemoryEmbeddingRemedy = "Run 'takt-ai setup sync' to restore the embedding model"

	// OpenCode version and plugin checks.
	DoctorOpenCodeUpgradeRemedy         = "Upgrade " + OpenCodeLabel + ", then run 'takt-ai setup sync'"
	DoctorOpenCodeHandshakeFailedPrefix = OpenCodeLabel + " V2 handshake failed: "
	DoctorOpenCodeHandshakeRemedy       = "Check that 'opencode api GET /api/info' and the model API work"
	DoctorOpenCodeReadyFmt              = OpenCodeLabel + " %s with functional V2 API"
	DoctorPluginVFSLabel                = "VFS plugin"
	DoctorPluginVFSDeploys              = "the governed VFS plugin"
	DoctorPluginMemoryLabel             = "Memory binding"
	DoctorPluginMemoryDeploys           = "the plugin that binds each crew memory call to its session and agent"
	DoctorPluginDAGLabel                = "DAG plugin"
	DoctorPluginDAGDeploys              = "the DAG view plugin"
	DoctorPluginSharedLabel             = "Plugin helpers"
	DoctorPluginSharedDeploys           = "the helper module every Takt plugin imports"
	DoctorPluginNotInstalledFmt         = "%s not installed"
	DoctorPluginDeployRemedyFmt         = "Run 'takt-ai setup sync' to deploy %s"
	DoctorPluginNotRegularFmt           = "%s is not a regular file"
	DoctorPluginRemoveRemedy            = "Remove it and run 'takt-ai setup sync'"
	DoctorPluginInstalledFmt            = "plugin installed at %s"

	// Disk space checks.
	DoctorDiskUnknownFmt  = "could not determine free disk space for %s"
	DoctorDiskCriticalFmt = "critically low disk space: %d MB free on %s filesystem"
	DoctorDiskLowFmt      = "low disk space: %d MB free"
	DoctorDiskOKFmt       = "%d MB free on %s filesystem"

	// Kernel sandbox confinement checks (takt/vfs/sandbox_*.go).
	SandboxSeatbeltUnavailableFmt = "%s not available: %v"
	SandboxSeatbeltRequiredRemedy = "macOS Seatbelt (/usr/bin/sandbox-exec) is required for specialist kernel confinement"
	SandboxSeatbeltSmokeFailedFmt = "Seatbelt smoke check failed: %v"
	SandboxSeatbeltSmokeRemedy    = "Verify /usr/bin/sandbox-exec can enforce deny file-write* and deny file-read* profiles"
	SandboxSeatbeltActive         = "Seatbelt (/usr/bin/sandbox-exec) active"

	SandboxLandlockRequiredRemedy = "Run on Linux kernel >= 6.2 with Landlock LSM (ABI >= 3) enabled (no root or userns required)"
	SandboxLandlockSmokeFailedFmt = "Landlock smoke check failed: %v"
	SandboxLandlockSmokeRemedy    = "Verify container seccomp profile permits landlock_create_ruleset/landlock_add_rule/landlock_restrict_self and PR_SET_CHILD_SUBREAPER"
	SandboxLandlockActiveFmt      = "Landlock ABI v%d active"

	SandboxWorkspaceReadFailedFmt = "confined shell cannot read workspace %s: %v"
	SandboxWorkspaceReadRemedy    = "Place the workspace on a filesystem where the kernel sandbox applies path rules; Docker Desktop bind mounts do not under Landlock"

	SandboxUnsupportedDetail = "kernel confinement requires macOS Seatbelt or Linux Landlock"
	SandboxUnsupportedRemedy = "Run " + Brand + " on macOS ARM64 or Linux kernel >= 6.2 with Landlock ABI >= 3"
)
