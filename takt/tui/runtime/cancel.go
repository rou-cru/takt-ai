package runtime

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// CancelledBody explains a cancelled result so users know what stayed applied.
func CancelledBody(result ActionResult) string {
	applied := slices.Concat(result.Changed, result.Uninstall.Released, result.Uninstall.Removed, result.Uninstall.Restored, result.Retained)
	if !result.Partial() {
		return ui.Status(ui.StateWarning, texts.CancelledNone) + theme.Paragraph + theme.Label.Render(texts.OutcomeNothing)
	}
	var b strings.Builder
	b.WriteString(ui.Status(ui.StatePartial, fmt.Sprintf(texts.CancelledPartFmt, len(applied), len(applied)+len(result.NotAppliedPaths()))))
	b.WriteString(theme.Paragraph + theme.Label.Render(texts.OutcomeAppliedHead))
	for _, path := range applied {
		b.WriteString(model.Newline + theme.Label.Render(theme.Indent+path))
	}
	notApplied := ui.Plural(len(result.NotAppliedPaths()), texts.OneNotApplied, texts.NotAppliedFmt)
	b.WriteString(theme.Paragraph + theme.Label.Render(texts.AppliedStaysIntro+notApplied+texts.SentenceEnd))
	recovery := texts.NoRollback
	if result.BackupDir != model.Empty {
		recovery += texts.BackupKeptIntro + result.BackupDir + texts.SentenceEnd
	}
	b.WriteString(model.Newline + theme.Label.Render(recovery))
	if note := BackedUpNote(result); note != model.Empty {
		b.WriteString(theme.Paragraph + note)
	}
	return b.String()
}

// BackedUpNote names every replaced file with the copy of its earlier
// content, so no replacement is silent whatever the outcome (PR-INS-18).
// It is empty when nothing was backed up.
func BackedUpNote(result ActionResult) string {
	if len(result.BackedUp) == 0 {
		return model.Empty
	}
	var b strings.Builder
	b.WriteString(theme.Label.Render(texts.BackedUp))
	for _, backup := range result.BackedUp {
		b.WriteString(theme.IndentedLine + theme.Label.Render(backup.Path+model.Space+theme.Icon.Arrow+model.Space+backup.Copy))
	}
	return b.String()
}

// LateCancelNote explains a result that finished before cancellation took effect.
func LateCancelNote(result ActionResult) string {
	if !result.CancelRequested || result.Cancelled() {
		return model.Empty
	}
	return theme.Label.Render(texts.LateCancel)
}
