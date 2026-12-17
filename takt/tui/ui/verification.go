package ui

import (
	"strings"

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
		b.WriteString(Status(StateWarning, texts.NotReady) + "\n\n")
	case !report.Ready && len(report.Checks) > 0:
		b.WriteString(Status(StateWarning, texts.Unconfirmed) + "\n\n")
	}
	b.WriteString(theme.Title.Render(texts.FunctionalTitle) + "\n")
	for _, check := range report.Checks {
		name := texts.CapabilityName(check.ID)
		switch check.State {
		case verify.Verified:
			b.WriteString(theme.SuccessText.Render(theme.Icon.Done) + " " + theme.Label.Render(name) + "\n")
		case verify.NotVerified:
			b.WriteString(theme.DangerText.Render(theme.Icon.Failed) + " " + theme.Label.Render(name) + theme.DangerText.Render(texts.StateNotWorking) + "\n")
			b.WriteString("  " + theme.Caption.Render(check.Explanation) + "\n")
		default:
			b.WriteString(theme.WarningText.Render(theme.Icon.Unchecked) + " " + theme.Label.Render(name) + theme.WarningText.Render(texts.StateNotChecked) + "\n")
			b.WriteString("  " + theme.Caption.Render(check.Explanation) + "\n")
		}
	}
	if report.FinalNote != "" {
		b.WriteString("\n" + theme.Caption.Render(report.FinalNote))
	}
	return strings.TrimRight(b.String(), "\n")
}
