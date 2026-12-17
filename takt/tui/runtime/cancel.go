package runtime

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// CancelledBody explains a cancelled result so users know what stayed applied.
func CancelledBody(result ActionResult) string {
	applied := slices.Concat(result.Changed, result.Removed, result.Restored, result.Retained)
	if !result.Partial() {
		return ui.Status(ui.StateWarning, texts.CancelledNone) + "\n\n" + theme.Label.Render(texts.OutcomeNothing)
	}
	var b strings.Builder
	b.WriteString(ui.Status(ui.StatePartial, fmt.Sprintf(texts.CancelledPartFmt, len(applied), len(applied)+len(result.NotApplied))))
	b.WriteString("\n\n" + theme.Label.Render(texts.OutcomeAppliedHead))
	for _, path := range applied {
		b.WriteString("\n" + theme.Label.Render("  "+path))
	}
	notApplied := fmt.Sprintf(texts.NotAppliedFmt, len(result.NotApplied))
	if len(result.NotApplied) == 1 {
		notApplied = texts.OneNotApplied
	}
	b.WriteString("\n\n" + theme.Label.Render(texts.AppliedStaysIntro+notApplied+"."))
	recovery := texts.NoRollback
	if result.BackupDir != "" {
		recovery += texts.BackupKeptIntro + result.BackupDir + "."
	}
	b.WriteString("\n" + theme.Label.Render(recovery))
	if note := BackedUpNote(result); note != "" {
		b.WriteString("\n\n" + note)
	}
	return b.String()
}

// BackedUpNote names every replaced file with the copy of its earlier
// content, so no replacement is silent whatever the outcome (PR-INS-18).
// It is empty when nothing was backed up.
func BackedUpNote(result ActionResult) string {
	if len(result.BackedUp) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(theme.Label.Render(texts.BackedUp))
	for _, backup := range result.BackedUp {
		b.WriteString("\n  " + theme.Label.Render(backup.Path+" → "+backup.Copy))
	}
	return b.String()
}

// LateCancelNote explains a result that finished before cancellation took effect.
func LateCancelNote(result ActionResult) string {
	if !result.CancelRequested || result.Cancelled() {
		return ""
	}
	return theme.Label.Render(texts.LateCancel)
}
