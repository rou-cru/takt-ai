package ui

import (
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// Verification shows the verdict once, then one row per capability (PR-UX-27):
// verified rows are just their name; the others add state and explanation.
func Verification(report verify.Report) string {
	var b strings.Builder
	switch {
	case report.Failed():
		b.WriteString(Status(StateWarning, texts.NotReady) + theme.Paragraph)
	case !report.Ready && len(report.Checks) > 0:
		b.WriteString(Status(StateWarning, texts.Unconfirmed) + theme.Paragraph)
	}
	b.WriteString(theme.Title.Render(texts.FunctionalTitle) + model.Newline)
	for _, check := range report.Checks {
		name := texts.CapabilityName(check.ID)
		switch check.State {
		case verify.Verified:
			b.WriteString(theme.SuccessText.Render(theme.Icon.Done) + model.Space + theme.Label.Render(name) + model.Newline)
		case verify.NotVerified:
			b.WriteString(theme.DangerText.Render(theme.Icon.Failed) + model.Space + theme.Label.Render(name) + theme.DangerText.Render(texts.StateNotWorking) + model.Newline)
			b.WriteString(theme.Indent + theme.Caption.Render(check.Explanation) + model.Newline)
		case verify.NotVerifiable:
			b.WriteString(theme.WarningText.Render(theme.Icon.Unchecked) + model.Space + theme.Label.Render(name) + theme.WarningText.Render(texts.StateNotChecked) + model.Newline)
			b.WriteString(theme.Indent + theme.Caption.Render(check.Explanation) + model.Newline)
		}
	}
	if report.FinalNote != model.Empty {
		b.WriteString(model.Newline + theme.Caption.Render(report.FinalNote))
	}
	return strings.TrimRight(b.String(), model.Newline)
}
