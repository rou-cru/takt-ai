// Package theme is the single source of visual truth for the TUI: renderers ask
// for a role (TextPrimary, Caption), never a hex or palette name.
// The dark palette is the only theme; without color every role degrades to plain text, and
// without Unicode the glyph map degrades to ASCII while words and layout keep
// the meaning, so no screen shows a replacement character (PR-UX-6).
package theme

import (
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/rou-cru/takt-ai/takt/model"
)

// Text layout tokens every TUI renderer composes screens with, beyond the
// shared separators in model.
const (
	// Paragraph separates two blocks with one blank row.
	Paragraph = model.Newline + model.Newline
	// Indent sets a detail under the line it belongs to.
	Indent = "  "
	// IndentedLine starts a new line indented under its item.
	IndentedLine = model.Newline + Indent
	// NestedLine starts a new line indented under an indented line.
	NestedLine = IndentedLine + Indent
	// BracketOpen and BracketClose enclose a reason label and, in
	// monochrome, the focused button.
	BracketOpen, BracketClose = "[", "]"
	// SpinnerStill is the activity marker when animation is off.
	SpinnerStill = "*"
	// SearchCursorMono marks where typing lands when color is off.
	SearchCursorMono = "_"
)

// Environment variables and values the rendering capability is read from.
const (
	envNoColor     = "NO_COLOR"
	envTerm        = "TERM"
	termDumb       = "dumb"
	envNoAnimation = "TAKT_NO_ANIMATION"
	envLCAll       = "LC_ALL"
	envLCCtype     = "LC_CTYPE"
	envLang        = "LANG"
	// localeCodesetSep precedes a locale's codeset; localeModifierSep
	// precedes its modifier ("en_US.UTF-8@euro").
	localeCodesetSep  = "."
	localeModifierSep = "@"
	codesetUTF8       = "UTF-8"
	codesetUTF8Short  = "UTF8"
)

// Mode names the rendering capability the surface targets.
type Mode int

// Rendering modes are the closed set of surface capabilities.
const (
	// ModeColor paints the single dark theme with true-color SGR sequences.
	ModeColor Mode = iota
	// ModeColor256 paints the dark theme through the declared xterm-256
	// mapping (dark256), whose contrast pairs are verified on the mapped values.
	ModeColor256
	// ModeMono renders plain text with no ANSI styling; markers and labels
	// carry every semantic role so focus, selection and state stay readable.
	ModeMono
)

// mode is the active capability; resolve() maps every role through it.
var mode = ModeColor

// SetMode switches the capability and rebuilds every style.
func SetMode(m Mode) { mode = m; resolve() }

// DetectMode reads the environment for the documented no-color fallback. It
// seeds the first frame and stays authoritative afterwards: the program's
// reported color profile (ModeFor) picks the palette, but NO_COLOR and
// TERM=dumb always win over it.
func DetectMode() Mode {
	if os.Getenv(envNoColor) != model.Empty || os.Getenv(envTerm) == termDumb {
		return ModeMono
	}
	return ModeColor
}

// ModeFor maps the terminal's color profile onto a declared mode. Only true
// color and the verified 256-color table are colored: an unverified
// nearest-color downsample is not contrast evidence, so anything below 256
// colors renders monochrome.
func ModeFor(profile colorprofile.Profile) Mode {
	switch profile {
	case colorprofile.TrueColor:
		return ModeColor
	case colorprofile.ANSI256:
		return ModeColor256
	case colorprofile.Unknown, colorprofile.NoTTY, colorprofile.ASCII, colorprofile.ANSI:
		// Below 256 colors: monochrome.
	}
	return ModeMono
}

// Mono reports whether the surface renders without color.
func Mono() bool { return mode == ModeMono }

// Animation reports whether animated indicators may run. Set
// TAKT_NO_ANIMATION to any non-empty value for the documented
// animation-free mode; the ASCII baseline renders either way.
func Animation() bool { return os.Getenv(envNoAnimation) == model.Empty }

// glyphsFromEnvironment picks the glyph map for the documented fallback
// (PR-UX-6). TERM=dumb proves an ASCII-only surface and prevails over the
// locale; otherwise LC_ALL, LC_CTYPE, then LANG decides, and a locale without
// UTF-8 falls back to ASCII, since a wrong Unicode guess draws replacement
// characters while a wrong ASCII guess only reads plainer. NO_COLOR says
// nothing about glyphs.
func glyphsFromEnvironment() Glyphs {
	if os.Getenv(envTerm) == termDumb {
		return asciiGlyphs
	}
	for _, name := range []string{envLCAll, envLCCtype, envLang} {
		if locale := os.Getenv(name); locale != model.Empty {
			if !localeDeclaresUTF8(locale) {
				return asciiGlyphs
			}
			return unicodeGlyphs
		}
	}
	return unicodeGlyphs
}

// localeDeclaresUTF8 reports whether a locale names the UTF-8 codeset:
// either the whole value ("UTF-8", as some terminals set LC_CTYPE) or the
// codeset after the territory suffix, before any "@" modifier
// ("en_US.UTF-8", "C.utf8").
func localeDeclaresUTF8(locale string) bool {
	codeset := locale
	if _, after, found := strings.Cut(locale, localeCodesetSep); found {
		codeset = after
	}
	codeset, _, _ = strings.Cut(codeset, localeModifierSep)
	switch strings.ToUpper(codeset) {
	case codesetUTF8, codesetUTF8Short:
		return true
	}
	return false
}

// palette holds one theme's tokens so renderers ask for roles, never hex values.
type palette struct {
	Canvas, Surface, TextPrimary, TextSecondary, TextMuted, Signature,
	FocusRing, InfoFg, BorderControl, BorderSubtle, SelectionFg, SelectionBg,
	SuccessFg, WarningFg, DangerFg, DisabledBg, DisabledFg,
	ActionDangerBg, ActionDangerFg color.Color
}

// dark maps the brand's dark semantic tokens onto the terminal (brand.md
// §5.2–5.3 dark column; canvas and signature per VDS_TUI.md §3).
var dark = palette{
	// The terminal canvas is the VDS's neutral black, darker than bg.canvas.
	Canvas:  lipgloss.Color("#0D0D0D"),
	Surface: lipgloss.Color("#18262C"), // N900
	// text.primary, text.secondary, text.muted: N50, N200, N300.
	TextPrimary: lipgloss.Color("#F5F7F7"), TextSecondary: lipgloss.Color("#D2DCDD"), TextMuted: lipgloss.Color("#ADBDC0"),
	// The signature is P400, kept apart from focus.ring (P300).
	Signature: lipgloss.Color("#4BA3B0"),
	FocusRing: lipgloss.Color("#80C3CB"), InfoFg: lipgloss.Color("#80C3CB"),
	BorderControl: lipgloss.Color("#82979C"), BorderSubtle: lipgloss.Color("#35464D"),
	SelectionFg: lipgloss.Color("#D9EEF0"), SelectionBg: lipgloss.Color("#1E3B46"),
	SuccessFg: lipgloss.Color("#6EE7B7"), WarningFg: lipgloss.Color("#FCD34D"), DangerFg: lipgloss.Color("#FCA5A5"),
	DisabledBg: lipgloss.Color("#25343A"), DisabledFg: lipgloss.Color("#ADBDC0"),
	ActionDangerBg: lipgloss.Color("#FCA5A5"), ActionDangerFg: lipgloss.Color("#450A0A"),
}

// dark256 is the declared xterm-256 mapping of dark: each token's nearest
// palette index, kept only because every contrast pair still holds on the
// mapped values (theme_test.go recomputes them from the rendered roles).
var dark256 = palette{
	Canvas: lipgloss.ANSIColor(232), Surface: lipgloss.ANSIColor(235),
	TextPrimary: lipgloss.ANSIColor(255), TextSecondary: lipgloss.ANSIColor(253), TextMuted: lipgloss.ANSIColor(250),
	Signature: lipgloss.ANSIColor(73),
	FocusRing: lipgloss.ANSIColor(110), InfoFg: lipgloss.ANSIColor(110),
	BorderControl: lipgloss.ANSIColor(246), BorderSubtle: lipgloss.ANSIColor(238),
	SelectionFg: lipgloss.ANSIColor(254), SelectionBg: lipgloss.ANSIColor(236),
	SuccessFg: lipgloss.ANSIColor(79), WarningFg: lipgloss.ANSIColor(221), DangerFg: lipgloss.ANSIColor(217),
	DisabledBg: lipgloss.ANSIColor(236), DisabledFg: lipgloss.ANSIColor(250),
	ActionDangerBg: lipgloss.ANSIColor(217), ActionDangerFg: lipgloss.ANSIColor(52),
}

// Role colors resolve from the active palette so screens never repeat tokens.
var (
	Canvas, Surface, TextPrimary, textSecondary, textMuted, signature,
	FocusRing, infoFg, borderControl, BorderSubtle, selectionFg, selectionBg,
	successFg, warningFg, dangerFg, disabledBg, disabledFg,
	actionDangerBg, actionDangerFg color.Color

	// SignatureText marks the "Takt AI" wordmark.
	SignatureText lipgloss.Style
	// Title marks headings with primary weight.
	Title lipgloss.Style
	// Label marks content text.
	Label lipgloss.Style
	// Secondary marks supporting content one step below Label.
	Secondary lipgloss.Style
	// Caption marks supporting text so it stays readable without faint styling.
	Caption lipgloss.Style
	// Focus marks the focus gutter so the cursor has one color.
	Focus lipgloss.Style
	// FocusStrong marks the active tab: the focus color with weight, plain in mono.
	FocusStrong lipgloss.Style
	// Selected marks persistent selection so choice survives focus moves.
	Selected lipgloss.Style
	// Checked marks a checked checklist label; CheckMarker its [x]/[ ] marker.
	Checked, CheckMarker lipgloss.Style
	// StatusSuccess, StatusWarning, StatusDanger and StatusInfo color a state
	// label with weight; SuccessText, WarningText and DangerText color running
	// text (a consequence, a notice) without it.
	StatusSuccess, StatusWarning, StatusDanger, StatusInfo lipgloss.Style
	SuccessText, WarningText, DangerText                   lipgloss.Style
	// Strong marks an inline identifier that leads its block (a file path).
	Strong lipgloss.Style
	// Panel wraps a body in an untitled bordered panel (bg.surface, border.control).
	Panel lipgloss.Style
	// Button marks a secondary action: text.secondary, no fill.
	Button lipgloss.Style
	// ButtonFocus marks the focused action (canvas text on focus.ring fill).
	ButtonFocus lipgloss.Style
	// ButtonDanger marks an unfocused destructive action: danger.fg, no fill.
	ButtonDanger lipgloss.Style
	// ButtonDangerFocus marks a focused destructive action (action.danger pair).
	ButtonDangerFocus lipgloss.Style
	// ButtonDisabled marks an unavailable action (disabled pair), focused or not.
	ButtonDisabled lipgloss.Style
)

// active is the palette the current mode paints with.
func active() palette {
	if mode == ModeColor256 {
		return dark256
	}
	return dark
}

// role resolves a raw color through the active mode so mono is plain text.
func role(c color.Color) color.Color {
	if Mono() {
		return lipgloss.NoColor{}
	}
	return c
}

// init resolves roles, styles and glyphs so no renderer repeats tokens.
func init() {
	Icon = glyphsFromEnvironment()
	SetMode(DetectMode())
}

// resolve rebuilds every exported role and style from the active palette.
func resolve() {
	p := active()
	Canvas, Surface = role(p.Canvas), role(p.Surface)
	TextPrimary, textSecondary, textMuted = role(p.TextPrimary), role(p.TextSecondary), role(p.TextMuted)
	signature, FocusRing, infoFg = role(p.Signature), role(p.FocusRing), role(p.InfoFg)
	borderControl, BorderSubtle = role(p.BorderControl), role(p.BorderSubtle)
	selectionFg, selectionBg = role(p.SelectionFg), role(p.SelectionBg)
	successFg, warningFg, dangerFg = role(p.SuccessFg), role(p.WarningFg), role(p.DangerFg)
	disabledBg, disabledFg = role(p.DisabledBg), role(p.DisabledFg)
	actionDangerBg, actionDangerFg = role(p.ActionDangerBg), role(p.ActionDangerFg)

	// Bold marks hierarchy; in mono only order and labels carry it.
	bold := !Mono()
	text := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	SignatureText = text(signature).Bold(bold)
	Title = text(TextPrimary).Bold(bold)
	Label = text(TextPrimary)
	Secondary = text(textSecondary)
	Caption = text(textMuted)
	Focus = text(FocusRing)
	FocusStrong = text(FocusRing).Bold(bold)
	Selected = text(selectionFg).Background(selectionBg)
	Checked = text(successFg)
	CheckMarker = text(textMuted)
	StatusSuccess = text(successFg).Bold(bold)
	StatusWarning = text(warningFg).Bold(bold)
	StatusDanger = text(dangerFg).Bold(bold)
	StatusInfo = text(infoFg).Bold(bold)
	SuccessText, WarningText, DangerText = text(successFg), text(warningFg), text(dangerFg)
	Strong = text(TextPrimary).Bold(bold)
	Panel = text(TextPrimary).Background(Surface).Padding(0, 1).
		Border(Icon.Border).BorderForeground(borderControl)
	Button = text(textSecondary)
	ButtonFocus = text(Canvas).Background(FocusRing).Bold(bold)
	ButtonDanger = text(dangerFg)
	ButtonDangerFocus = text(actionDangerFg).Background(actionDangerBg).Bold(bold)
	ButtonDisabled = text(disabledFg).Background(disabledBg)
}

// Glyphs is the central glyph map: the one definition of every border, marker
// and bar character, so one state never renders as two marks and a capability
// change never edits a screen.
type Glyphs struct {
	// Cursor is the focus-gutter marker; FieldBar marks a focused text field.
	Cursor, FieldBar string
	// Done, Failed and Unchecked mark completed, failed and unverified steps.
	Done, Failed, Unchecked string
	// Chosen and Unchosen mark the selected and the unselected value of one
	// single choice; CheckboxOn and CheckboxOff mark multiple selection.
	Chosen, Unchosen, CheckboxOn, CheckboxOff string
	// Separator joins inline summary tokens.
	Separator string
	// Ellipsis marks a cut or unfinished text; Arrow joins a source to its
	// destination; Range joins the ends of a span; AtMost reads "up to";
	// Backspace names the erase key.
	Ellipsis, Arrow, Range, AtMost, Backspace string
	// BarFill and BarEmpty draw a progress bar's completed and open cells.
	BarFill, BarEmpty rune
	// Border draws a panel.
	Border lipgloss.Border
}

// unicodeGlyphs is the enhancement set: box-drawing borders and
// pictographic markers, no Nerd Font glyphs.
var unicodeGlyphs = Glyphs{
	Cursor:      "> ",
	Done:        "✓",
	Failed:      "✗",
	Unchecked:   "?",
	Chosen:      "• ",
	Unchosen:    "  ",
	CheckboxOn:  "[x]",
	CheckboxOff: "[ ]",
	FieldBar:    "┃ ",
	Separator:   " · ",
	Ellipsis:    "…",
	Arrow:       "→",
	Range:       "–",
	AtMost:      "≤",
	Backspace:   "⌫",
	BarFill:     '█',
	BarEmpty:    '░',
	Border: lipgloss.Border{
		Top: "─", Bottom: "─", Left: "│", Right: "│",
		TopLeft: "┌", TopRight: "┐", BottomLeft: "└", BottomRight: "┘",
	},
}

// asciiGlyphs is the fallback set (PR-UX-6): plain ASCII for the approved
// control vocabulary — > focus, [x]/[ ] selection, | field focus, x completed
// step, * active value — with Done and Failed kept distinct.
var asciiGlyphs = Glyphs{
	Cursor:      "> ",
	Done:        "x",
	Failed:      "X",
	Unchecked:   "?",
	Chosen:      "* ",
	Unchosen:    "  ",
	CheckboxOn:  "[x]",
	CheckboxOff: "[ ]",
	FieldBar:    "| ",
	Separator:   " - ",
	Ellipsis:    "...",
	Arrow:       "->",
	Range:       "-",
	AtMost:      "<=",
	Backspace:   "Bksp",
	BarFill:     '#',
	BarEmpty:    '.',
	Border: lipgloss.Border{
		Top: "-", Bottom: "-", Left: "|", Right: "|",
		TopLeft: "+", TopRight: "+", BottomLeft: "+", BottomRight: "+",
	},
}

// Icon is the glyph map init picks from the environment; screens read it at
// render time.
var Icon Glyphs
