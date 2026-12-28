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

// Setup installation, conflict, drift, and recovery copy.
const (
	// NotInstalledMessage is shown by surfaces that require a prior installation.
	NotInstalledMessage = "Nothing installed yet — install first."

	// Drift display labels, severities, and explanations shared across CLI and TUI.
	DriftLabelMissing     = "missing/corrupt"
	DriftLabelPreExisting = "pre-existing"
	DriftLabelModified    = "modified"
	DriftLabelUserContent = "user-content"

	DriftSeverityDanger  = "danger"
	DriftSeverityWarning = "warning"
	DriftSeverityInfo    = "info"

	DriftExplanationMissing       = "expected on disk but not found"
	DriftExplanationTaktAdditions = "still contains settings " + Brand + " added"
	DriftExplanationUserEdited    = "content no longer matches what " + Brand + " deployed"
	DriftExplanationPreExisting   = "unmanaged file " + Brand + " would otherwise overwrite"

	// Conflict impact descriptions and capability names.
	ConflictMissingInjectedConsequence = Brand + " memory setup recreates this file, so it cannot stay deleted."
	ConflictMissingInjectedAlternative = "Restore " + Brand + " version to recreate it."
	ConflictInvalidJSONConsequence     = "Your version is not valid JSON, so " + Brand + " memory setup would replace its content instead of merging into it."
	ConflictInvalidJSONAlternativeFmt  = "Restore " + Brand + " version, or fix the JSON in %s and run this operation again."
	ConflictUnrelatedConsequence       = "This operation does not change " + Brand + "'s version of this file."
	ConflictUncertainKeptFmt           = Brand + " cannot guarantee the %s while your version is kept."
	ConflictUncertainDeletedFmt        = Brand + " cannot guarantee the %s while this file stays deleted."
	ConflictInvalidJSONLocationFmt     = " Its JSON does not parse at line %d, column %d."

	ConflictAffectsSettingFmt   = OpenCodeLabel + " %s setting"
	ConflictAffectsAgentFmt     = OpenCodeLabel + " %s agent"
	ConflictAffectsMCPServerFmt = "%s MCP server"
	ConflictAffectsSkillFmt     = "%s skill"
	ConflictAffectsConfig       = OpenCodeLabel + " orchestrator agent and " + Brand + " configuration"
	ConflictAffectsFileFmt      = OpenCodeLabel + " %s"

	// Setup refusal and concurrent-edit copy.
	RejectKeptIncompatibleFmt = "keeping %s cannot work with this update: %s %s"
	RejectCannotReplaceFmt    = "cannot replace %s: %s"
	ChangedDuringApplyFmt     = "%q changed while the installation was being applied; the installation was stopped and rolled back, review and apply again"
	ChangedDuringUninstallFmt = "%q changed while it was being uninstalled; the uninstall was stopped and rolled back, run it again"

	// Interrupted operation notice copy.
	OperationActionInstall        = "installation"
	OperationActionSync           = "configuration change"
	OperationActionUninstall      = "uninstall"
	OperationActionCorrectDrift   = "drift correction"
	OperationActionReassignModels = "model assignment"
	OperationActionDefault        = "operation"

	OperationBusyFmt             = "another " + Brand + " operation is running on %s; wait for it to finish and retry the same command"
	OperationStartedFmt          = " (started %s)"
	OperationNoticeUnfinishedFmt = "A previous %s did not finish%s. " + Brand + " will check the actual files before any change."
	OperationNoticeNoBackup      = "Rollback is not automatic and no replaced content was backed up."
	OperationNoticeRestoreFmt    = "Run 'takt-ai restore --root %s' to restore the files it replaced (backed up under %s)."
)

// Setup component selection and request errors.
const (
	SetupComponentOrderLoadFmt = "load selectable component order: %w"
	SetupComponentNameEmpty    = "component name is empty"
	SetupComponentUnknownFmt   = "unknown component %q"
	SetupComponentDuplicateFmt = "duplicate component %q"
	SetupComponentReconcileFmt = "reconcile components: %w"
	SetupExecutableResolveFmt  = "resolve takt-ai executable for the OpenCode memory and VFS plugins: %w"
	SetupDefaultRequestFmt     = "default setup request: %w"
)

// Setup deployment root errors.
const (
	SetupRootRequired   = "deployment root is required"
	SetupRootResolveFmt = "resolve deployment root: %w"
)

// Setup field-owned JSON config errors.
const (
	SetupConfigReadExistingFmt   = "read existing config %q: %w"
	SetupConfigApplyFieldsFmt    = "apply Takt's fields to %q: %w"
	SetupConfigInspectFmt        = "inspect %q: %w"
	SetupConfigReadManagedFmt    = "read managed config %q: %w"
	SetupConfigInspectManagedFmt = "inspect managed config %q: %w"
	SetupConfigReadBackupFmt     = "read the backup of %q: %w"
	SetupConfigReleaseFieldsFmt  = "release Takt's fields from %q: %w"
	SetupConfigReleaseServerFmt  = "release the %s server from %q: %w"
)

// Setup deployment transaction errors.
const (
	SetupDeployCleanupFailedFmt   = "deployment committed but temporary cleanup failed: %w"
	SetupArtifactInspectFmt       = "inspect managed artifact %q: %w"
	SetupArtifactNotRegularFmt    = "managed artifact %q is not a regular file"
	SetupArtifactReadFmt          = "read managed artifact %q: %w"
	SetupArtifactPrepareFmt       = "prepare managed artifact %q: %w"
	SetupArtifactStageFmt         = "stage managed artifact %q: %w"
	SetupArtifactBackupFmt        = "backup managed artifact %q: %w"
	SetupArtifactInstallFmt       = "install managed artifact %q: %w"
	SetupArtifactRestoreFmt       = "restore managed artifact %q: %w"
	SetupArtifactRestoreSyncFmt   = "sync managed artifact %q parent after restore: %w"
	SetupArtifactRemoveNewFmt     = "remove new managed artifact %q: %w"
	SetupArtifactRemovalSyncFmt   = "sync managed artifact %q parent after removal: %w"
	SetupRollbackFailedFmt        = "%w; rollback failed: %w"
	SetupCreatedDirSyncFmt        = "sync created directory %q: %w"
	SetupCreatedDirRemoveFmt      = "remove created directory %q: %w"
	SetupRemovedDirParentSyncFmt  = "sync parent of removed directory %q: %w"
	SetupTempFileRemoveFmt        = "remove temporary file %q: %w"
	SetupBackupRenameRemoveFmt    = "rename backup: %w; remove installed file: %w"
	SetupBackupRenameRetryFmt     = "rename backup: %w; retry restore: %w"
	SetupArtifactChildConflictFmt = "artifact path %q conflicts with child artifact %q"
	SetupDeployPathInspectFmt     = "inspect deployment path %q: %w"
	SetupDeployPathSymlinkFmt     = "deployment path %q contains a symlink"
	SetupArtifactParentNotDirFmt  = "parent directory for managed artifact %q is not a directory"
	SetupParentDirCreateFmt       = "create parent directory %q: %w"
)

// Setup managed and artifact path validation errors and labels.
const (
	SetupManagedPathLabel           = "managed path"
	SetupArtifactPathLabel          = "artifact path"
	SetupManagedPathInvalidFmt      = "invalid managed path: %w"
	SetupManagedPathInvalidQuoteFmt = "invalid managed path %q: %w"
	SetupManagedPathDuplicateFmt    = "duplicate managed path %q"
	SetupArtifactPathInvalidFmt     = "invalid artifact path: %w"
	SetupArtifactPathDuplicateFmt   = "duplicate artifact path %q"
	SetupArtifactPathUnmanagedFmt   = "artifact path %q is not managed"
	SetupPathClaimConflictFmt       = "%s %q belongs to targets %q and %q"
	SetupPathSymlinkEscapeFmt       = "path %q escapes deployment root via symlink"
)

// Setup target plan validation errors.
const (
	SetupTargetPlanRequired         = "at least one target plan is required"
	SetupTargetPlanIdentityRequired = "target plan identity is required"
	SetupTargetUnsupportedFmt       = "unsupported target %q"
	SetupTargetPlanDuplicateFmt     = "duplicate target plan %q"
	SetupTargetPlanNoPathsFmt       = "target plan %q has no managed paths"
)

// Setup managed file errors.
const (
	SetupManagedFileInspectFmt    = "inspect managed file %q: %w"
	SetupManagedFileNotRegularFmt = "inspect managed file %q: destination is not a regular file"
	SetupManagedFileStageFmt      = "stage managed file %q: %w"
	SetupManagedFilesStageFmt     = "stage managed files: %w"
	SetupDestinationPrepareFmt    = "prepare destination for %q: %w"
	SetupStageFmt                 = "stage %q: %w"
	SetupWriteFmt                 = "write %q: %w"
)

// Setup deployed model and model reassignment errors.
const (
	SetupDeployedModelsReadFmt   = "read deployed models from %q: %w"
	SetupDeployedModelsParseFmt  = "parse deployed models in %q: %w"
	SetupModelsUnmanagedFmt      = "reassign models in %q: config is not managed by Takt"
	SetupModelsReadRequestedFmt  = "read the requested models in %q: %w"
	SetupModelsReadRecordedFmt   = "read the recorded models in %q: %w"
	SetupModelsAdoptFmt          = "adopt the requested models in %q: %w"
	SetupRenderedConfigReadFmt   = "read rendered config %q: %w"
	SetupModelsReassignFmt       = "reassign models in %q (file left untouched): %w"
	SetupModelsAgentNotObjectFmt = "reassign models in %q (file left untouched): agent %q is not an object"
)

// Setup record persistence errors and record labels.
const (
	SetupRecordMarshalFmt         = "marshal %s: %w"
	SetupRecordPrepareDirFmt      = "prepare %s directory: %w"
	SetupRecordWriteFmt           = "write %s: %w"
	SetupInstalledConfigLabel     = "installed config"
	SetupInstalledConfigLoadFmt   = "load installed config: %w"
	SetupInstalledConfigParseFmt  = "parse installed config: %w"
	SetupInstalledConfigNoVersion = "parse installed config: no takt_version recorded"
	SetupInstalledConfigRemoveFmt = "remove installed config: %w"
	SetupRiskMarshalFmt           = "marshal accepted risks: %w"
	SetupRiskWriteFmt             = "write accepted risks: %w"
)

// Setup ownership manifest errors and label.
const (
	SetupOwnershipManifestLabel           = "ownership manifest"
	SetupOwnershipManifestRequired        = "ownership manifest is required"
	SetupOwnershipManifestLoadFmt         = "load ownership manifest: %w"
	SetupOwnershipManifestParseFmt        = "parse ownership manifest: %w"
	SetupOwnershipManifestRemoveFmt       = "remove ownership manifest: %w"
	SetupOwnershipManifestEscapeFmt       = "load ownership manifest: entry path %q escapes deployment root: %w"
	SetupOwnershipEntryPathInvalidFmt     = "invalid ownership entry path %q: %w"
	SetupOwnershipEntryNoContentFmt       = "ownership entry %q requires managed content"
	SetupOwnershipEntryNoModeFmt          = "ownership entry %q requires a non-zero file mode"
	SetupOwnershipEntryPreExistingSHAFmt  = "ownership entry %q pre-existing requires a valid prior SHA-256"
	SetupOwnershipEntryPriorSHAFmt        = "ownership entry %q requires a valid prior SHA-256"
	SetupOwnershipEntryUnknownTargetFmt   = "ownership entry %q has unknown target %q"
	SetupOwnershipEntryDuplicateTargetFmt = "ownership entry %q duplicates target %q"
	SetupOwnershipEntryNoTargetFmt        = "ownership entry %q requires at least one target"
)

// Setup safe-join path confinement errors.
const (
	SetupSafeJoinEmpty       = "safe join: empty relative path"
	SetupSafeJoinAbsoluteFmt = "safe join: absolute path not allowed: %q"
	SetupSafeJoinEscapeFmt   = "safe join: relative path escapes root: %q"
	SetupSafeJoinRootFmt     = "safe join: cannot resolve root %q: %w"
	SetupSafeJoinSymlinkFmt  = "safe join: parent directory %q escapes deployment root via symlink"
)

// Setup backup, restore, and set-aside errors.
const (
	SetupBackupStageFmt        = "stage backup for %q: %w"
	SetupBackupOccupiedFmt     = "stage backup for %q: %s already holds other content"
	SetupBackupWriteFmt        = "write backup for %q: %w"
	SetupBackupResolveFmt      = "resolve backup for %q: %w"
	SetupBackupReadFmt         = "read backup for %q: %w"
	SetupBackupMismatchFmt     = "read backup for %q: content does not match the recorded prior SHA-256"
	SetupBackupPathInvalidFmt  = "invalid backup path %q: %w"
	SetupDestinationResolveFmt = "resolve destination for %q: %w"
	SetupRestoreStageFmt       = "stage restore for %q: %w"
	SetupRestoreFmt            = "restore %q: %w"
	SetupRestoreReasonFmt      = "restore %q: %s"
	SetupRestoreFromFmt        = "restore %q from %s: %w"
	SetupSetAsideFmt           = "set aside %q: %w"
	SetupSetAsideOccupiedFmt   = "set aside %q: %s already holds other content"
)

// Setup uninstall staging rollback and retention errors.
const (
	SetupUninstallKeptAtFmt          = "%s is kept at %s"
	SetupUninstallMoveAsideFailedFmt = "%s could not be moved aside (%v)"
	SetupUninstallRollbackFailedFmt  = "rollback could not restore originals: %s"
	SetupRetentionUnmanaged          = "no longer recorded as managed"
	SetupRetentionDirNotRealFmt      = "retention directory %q is not a real directory"
)

// Setup operation lock errors.
const (
	SetupOperationBusy       = "operation busy"
	SetupOperationBusyErrFmt = "%w: " + OperationBusyFmt
)

var operationActionLabels = map[string]string{
	"install":         OperationActionInstall,
	"sync":            OperationActionSync,
	"uninstall":       OperationActionUninstall,
	"correct-drift":   OperationActionCorrectDrift,
	"reassign-models": OperationActionReassignModels,
}

// OperationActionLabel maps a persisted operation action key to its
// human-facing noun phrase for recovery notices.
func OperationActionLabel(action string) string {
	if label, ok := operationActionLabels[action]; ok {
		return label
	}
	return OperationActionDefault
}
