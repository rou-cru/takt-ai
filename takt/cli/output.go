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

package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// zeroCount is a plan row's rendered count when the plan has none of that kind.
const zeroCount = "0"

// deploymentResult adds readiness info so old JSON readers keep working.
type deploymentResult struct {
	setup.DeploymentResult
	Verify *verify.Report `json:"verify,omitempty"`
}

// renderPlanText shows the preview as text so users can review before applying.
func renderPlanText(w io.Writer, command string, plan any) error {
	switch p := plan.(type) {
	case lifecycle.InstallPreview:
		return renderInstallPlanText(w, command, p, lifecycle.InstallSummary{})
	case setup.UninstallResult:
		return renderUninstallPlanText(w, p)
	default:
		return fmt.Errorf(texts.CLIRenderPlanUnsupportedFmt, plan)
	}
}

// renderInstallPlanText states what the plan sets up — the same summary the
// TUI review shows, as linear text — then any conflict needing a decision.
func renderInstallPlanText(w io.Writer, command string, plan lifecycle.InstallPreview, summary lifecycle.InstallSummary) error {
	managed := 0
	for _, targetPlan := range plan.Plans {
		managed += len(targetPlan.ManagedPaths)
	}
	if err := writef(w, texts.CLIPlanHeaderFmt, command); err != nil {
		return err
	}
	rows := [][2]string{{texts.CLIPlanRowAgents, fmt.Sprint(len(summary.Agents))}, {texts.CLIPlanRowSkills, fmt.Sprint(summary.Skills)},
		{texts.CLIPlanRowMCPServers, strings.Join(summary.MCPServers, model.ListSeparator)}, {texts.CLIPlanRowIntegrations, strings.Join(summary.Integrations, model.ListSeparator)},
		{texts.CLIPlanRowFiles, fmt.Sprintf(texts.CLIPlanManagedFilesFmt, managed)}}
	for _, row := range rows {
		if row[1] == model.Empty || row[1] == zeroCount {
			continue
		}
		if err := writef(w, texts.CLIPlanRowFmt, row[0], row[1]); err != nil {
			return err
		}
	}
	if len(plan.Conflicts) == 0 {
		return nil
	}
	if err := writeln(w, texts.CLIConflictsHeading); err != nil {
		return err
	}
	for _, conflict := range plan.Conflicts {
		label, _, explanation := conflict.Reason.Label()
		if err := writef(w, texts.CLILabeledLineFmt, label, conflict.Path, explanation); err != nil {
			return err
		}
	}
	return nil
}

// renderUninstallPlanText lists removals and restores so users can review before deleting.
func renderUninstallPlanText(w io.Writer, result setup.UninstallResult) error {
	if err := writef(w, texts.CLIUninstallPlanHeaderFmt, len(result.Removed), len(result.Preserved)); err != nil {
		return err
	}
	for _, path := range result.Removed {
		if err := writef(w, texts.CLIPathTagFmt, texts.CLITagRemove, path); err != nil {
			return err
		}
	}
	for _, path := range result.Preserved {
		label, _, explanation := result.PreservedReasons[path].Label()
		if err := writef(w, texts.CLIUninstallPreserveFmt, path, explanation, label); err != nil {
			return err
		}
	}
	for _, path := range result.Restored {
		if err := writef(w, texts.CLIUninstallRestoreFmt, path); err != nil {
			return err
		}
	}
	return nil
}

// renderResultText shows the result as text so users see what changed without parsing JSON.
func renderResultText(w io.Writer, command string, result any) error {
	switch r := result.(type) {
	case deploymentResult:
		return renderDeploymentResult(w, command, r)
	case setup.DeploymentResult:
		return renderDeployment(w, command, r)
	case setup.UninstallResult:
		return renderUninstall(w, r)
	default:
		return fmt.Errorf(texts.CLIRenderResultUnsupportedFmt, result)
	}
}

func renderDeploymentResult(w io.Writer, command string, r deploymentResult) error {
	if err := renderDeployment(w, command, r.DeploymentResult); err != nil {
		return err
	}
	return renderVerificationText(w, r.Verify)
}

func renderUninstall(w io.Writer, r setup.UninstallResult) error {
	var err error
	if len(r.Incomplete) > 0 {
		err = writef(w, texts.CLIUninstallIncompleteFmt, len(r.Removed), len(r.Preserved), len(r.Incomplete))
	} else {
		err = writef(w, texts.CLIUninstallCompleteFmt, len(r.Removed), len(r.Preserved))
	}
	if err != nil {
		return err
	}
	return renderUninstallPaths(w, r)
}

func renderUninstallPaths(w io.Writer, r setup.UninstallResult) error {
	for _, item := range []struct {
		label string
		paths []string
	}{{texts.CLITagRemoved, r.Removed}, {texts.CLITagPreserved, r.Preserved}, {texts.CLITagRestored, r.Restored}} {
		for _, path := range item.paths {
			if err := writef(w, texts.CLIPathTagFmt, item.label, path); err != nil {
				return err
			}
		}
	}
	for _, item := range r.Incomplete {
		if err := writef(w, texts.CLIPathTagFmt, texts.CLITagIncomplete, item); err != nil {
			return err
		}
	}
	return nil
}

// renderPartialResultText reports work that reached disk before a later step failed.
func renderPartialResultText(w io.Writer, command string, result any, cause error) error {
	if err := writef(w, texts.CLIPartialFailedFmt, capitalize(command), cause); err != nil {
		return err
	}
	switch r := result.(type) {
	case deploymentResult:
		if err := renderDeploymentStatus(w, command, r.DeploymentResult, texts.CLIStatusPartial); err != nil {
			return err
		}
	case setup.DeploymentResult:
		if err := renderDeploymentStatus(w, command, r, texts.CLIStatusPartial); err != nil {
			return err
		}
	default:
		return renderResultText(w, command, result)
	}
	return nil
}

// renderDeployment prints changed files so users can confirm what was applied.
func renderDeployment(w io.Writer, command string, r setup.DeploymentResult) error {
	status := texts.CLIStatusComplete
	if len(r.Incomplete) > 0 {
		status = texts.CLIStatusIncomplete
	}
	return renderDeploymentStatus(w, command, r, status)
}

func renderDeploymentStatus(w io.Writer, command string, r setup.DeploymentResult, status string) error {
	if err := writef(w, texts.CLIDeploymentSummaryFmt, capitalize(command), status, len(r.Changed), len(r.Unchanged)); err != nil {
		return err
	}
	for _, path := range r.Changed {
		if err := writef(w, texts.CLIPathTagFmt, texts.CLITagChanged, path); err != nil {
			return err
		}
	}
	for _, item := range r.Incomplete {
		if err := writef(w, texts.CLIPathTagFmt, texts.CLITagIncomplete, item); err != nil {
			return err
		}
	}
	for _, path := range r.Retained {
		if err := writef(w, texts.CLIPathTagFmt, texts.CLITagRetained, path); err != nil {
			return err
		}
	}
	return nil
}

// renderVerificationText shows readiness separately so a not-ready system never looks like failure.
func renderVerificationText(w io.Writer, report *verify.Report) error {
	if report == nil {
		return nil
	}
	if err := writeln(w, texts.CLIVerificationHeading); err != nil {
		return err
	}
	for _, check := range report.Checks {
		if err := writef(w, texts.CLILabeledLineFmt, string(check.State), texts.CapabilityName(check.ID), check.Explanation); err != nil {
			return err
		}
	}
	if report.Ready {
		if err := writeln(w, texts.CLIVerifyReadyLine); err != nil {
			return err
		}
	} else if report.Failed() {
		if err := writeln(w, texts.CLIIndent+texts.NotReady); err != nil {
			return err
		}
	} else if err := writeln(w, texts.CLIIndent+texts.Unconfirmed); err != nil {
		return err
	}
	if report.FinalNote == model.Empty {
		return nil
	}
	return writef(w, texts.CLIIndentLineFmt, report.FinalNote)
}

// renderCancelledText explains a cancelled change so users know what stayed and how to finish.
func renderCancelledText(w io.Writer, command string, result lifecycle.LifecycleResult) error {
	if result.Outcome == lifecycle.OutcomeCancelledNothingApplied {
		return writef(w, texts.CLICancelledNoneFmt, capitalize(command))
	}
	applied := slices.Concat(result.Changed, result.Uninstall.Released, result.Uninstall.Removed, result.Uninstall.Restored)
	if err := writef(w, texts.CLICancelledPartialFmt, capitalize(command), len(applied), len(applied)+len(result.NotAppliedPaths())); err != nil {
		return err
	}
	for _, path := range applied {
		if err := writef(w, texts.CLIPathTagFmt, texts.CLITagApplied, path); err != nil {
			return err
		}
	}
	if err := writef(w, texts.CLINotAppliedStaysFmt, len(result.NotAppliedPaths())); err != nil {
		return err
	}
	recovery := texts.NoRollback
	if result.BackupDir != model.Empty {
		recovery += texts.BackupKeptIntro + result.BackupDir + texts.SentenceEnd
	}
	if err := writeln(w, recovery); err != nil {
		return err
	}
	return writef(w, texts.CLICancelledRetryFmt, command)
}

func writef(w io.Writer, format string, args ...any) error {
	_, err := fmt.Fprintf(w, format, args...)
	return err
}

func writeln(w io.Writer, args ...any) error {
	_, err := fmt.Fprintln(w, args...)
	return err
}

// capitalize uppercases the first letter so command names read well in sentences.
func capitalize(s string) string {
	if s == model.Empty {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// blockOnConflicts stops on risky files so the CLI never guesses where the TUI must decide.
func blockOnConflicts(command string, conflicts []setup.ConflictEntry) ([]string, error) {
	var unrelated []string
	var blocking []setup.ConflictEntry
	for _, conflict := range conflicts {
		// A prior acceptance of this exact content is honored instead of
		// asked again; it never extends to new content or incompatibilities.
		if conflict.Impact == setup.ImpactUnrelated || (conflict.Accepted && conflict.Impact == setup.ImpactUncertain) {
			unrelated = append(unrelated, conflict.Path)
		} else {
			blocking = append(blocking, conflict)
		}
	}
	if len(blocking) == 0 {
		return unrelated, nil
	}
	var b strings.Builder
	if err := writef(&b, texts.CLIBlockOnConflictsFmt, command, len(blocking)); err != nil {
		return nil, err
	}
	for _, conflict := range blocking {
		label, _, explanation := conflict.Reason.Label()
		if err := writef(&b, texts.CLILabeledLineFmt, label, conflict.Path, explanation); err != nil {
			return nil, err
		}
	}
	return nil, errors.New(strings.TrimRight(b.String(), model.Newline))
}

// blockOnModifiedFiles stops uninstall on edited files so users never lose edits silently.
func blockOnModifiedFiles(preview setup.UninstallResult) error {
	var modified []string
	for _, path := range preview.Preserved {
		if preview.PreservedReasons[path] == setup.ReasonUserEdited {
			modified = append(modified, path)
		}
	}
	if len(modified) == 0 {
		return nil
	}
	var b strings.Builder
	if err := writef(&b, texts.CLIBlockOnModifiedFmt, len(modified)); err != nil {
		return err
	}
	for _, path := range modified {
		if err := writef(&b, texts.CLIPathTagFmt, texts.CLITagModified, path); err != nil {
			return err
		}
	}
	return errors.New(strings.TrimRight(b.String(), model.Newline))
}
