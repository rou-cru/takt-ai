package theme_test

import (
	"image/color"
	"math"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/rou-cru/takt-ai/takt/tui/theme"
)

func TestModeForOnlyColorsVerifiedProfiles(t *testing.T) {
	for profile, want := range map[colorprofile.Profile]theme.Mode{
		colorprofile.TrueColor: theme.ModeColor,
		colorprofile.ANSI256:   theme.ModeColor256,
		colorprofile.ANSI:      theme.ModeMono,
		colorprofile.ASCII:     theme.ModeMono,
		colorprofile.NoTTY:     theme.ModeMono,
	} {
		if got := theme.ModeFor(profile); got != want {
			t.Errorf("ModeFor(%v) = %v, want %v", profile, got, want)
		}
	}
}

// wcagMinText and wcagMinGraphic are the internal targets of brand.md §5.4.
const (
	wcagMinText    = 4.5
	wcagMinGraphic = 3.0
)

// Each palette the TUI paints with must hold every pair it renders, measured
// on the values the rendered roles actually emit: for the 256-color mode that
// is the xterm palette entry, not the true-color token it approximates.
func TestPalettesHoldTheirContrastPairs(t *testing.T) {
	t.Cleanup(func() { theme.SetMode(theme.ModeColor) })
	for name, mode := range map[string]theme.Mode{"color": theme.ModeColor, "color256": theme.ModeColor256} {
		theme.SetMode(mode)
		fg := func(s lipgloss.Style) color.Color { return s.GetForeground() }
		bg := func(s lipgloss.Style) color.Color { return s.GetBackground() }
		pairs := []struct {
			fg, bg  color.Color
			minimum float64
			label   string
		}{
			{fg(theme.Label), theme.Canvas, wcagMinText, "text.primary/canvas"},
			{fg(theme.Label), theme.Surface, wcagMinText, "text.primary/surface"},
			{fg(theme.Secondary), theme.Canvas, wcagMinText, "text.secondary/canvas"},
			{fg(theme.Secondary), theme.Surface, wcagMinText, "text.secondary/surface"},
			{fg(theme.Caption), theme.Canvas, wcagMinText, "text.muted/canvas"},
			{fg(theme.Caption), theme.Surface, wcagMinText, "text.muted/surface"},
			{fg(theme.SignatureText), theme.Canvas, wcagMinText, "signature/canvas"},
			{fg(theme.ButtonFocus), bg(theme.ButtonFocus), wcagMinText, "focused button"},
			{theme.FocusRing, theme.Surface, wcagMinGraphic, "focus/surface"},
			{fg(theme.StatusSuccess), theme.Surface, wcagMinText, "success/surface"},
			{fg(theme.StatusWarning), theme.Surface, wcagMinText, "warning/surface"},
			{fg(theme.StatusDanger), theme.Surface, wcagMinText, "danger/surface"},
			{fg(theme.StatusInfo), theme.Surface, wcagMinText, "info/surface"},
			{fg(theme.Selected), bg(theme.Selected), wcagMinText, "selection"},
			{fg(theme.ButtonDisabled), bg(theme.ButtonDisabled), wcagMinText, "disabled"},
			{fg(theme.ButtonDangerFocus), bg(theme.ButtonDangerFocus), wcagMinText, "action.danger"},
			{theme.Panel.GetBorderTopForeground(), theme.Surface, wcagMinGraphic, "border.control/surface"},
			{theme.Panel.GetBorderTopForeground(), theme.Canvas, wcagMinGraphic, "border.control/canvas"},
		}
		for _, pair := range pairs {
			if got := contrast(pair.fg, pair.bg); got < pair.minimum {
				t.Errorf("%s %s = %.2f:1, want at least %.1f:1", name, pair.label, got, pair.minimum)
			}
		}
	}
}

func contrast(a, b color.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	linear := func(v uint32) float64 {
		s := float64(v>>8) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}
