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

	OperationStartedFmt          = " (started %s)"
	OperationNoticeUnfinishedFmt = "A previous %s did not finish%s. " + Brand + " will check the actual files before any change."
	OperationNoticeNoBackup      = "Rollback is not automatic and no replaced content was backed up."
	OperationNoticeRestoreFmt    = "Run 'takt-ai restore --root %s' to restore the files it replaced (backed up under %s)."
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

// DriftLabel maps a conflict or preserved-file reason to one display label,
// severity, and explanation so CLI and TUI always describe the same state.
func DriftLabel(reason string) (label, severity, explanation string) {
	switch reason {
	case "missing":
		return DriftLabelMissing, DriftSeverityDanger, DriftExplanationMissing
	case "takt-additions":
		return DriftLabelPreExisting, DriftSeverityWarning, DriftExplanationTaktAdditions
	case "user-edited":
		return DriftLabelModified, DriftSeverityWarning, DriftExplanationUserEdited
	case "user-content":
		return DriftLabelUserContent, DriftSeverityInfo, ReasonUserContent
	default:
		return DriftLabelPreExisting, DriftSeverityWarning, DriftExplanationPreExisting
	}
}
