package tui_test

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

func step(t *testing.T, m tui.Model, msg tea.Msg) (tui.Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	model, ok := next.(tui.Model)
	if !ok {
		t.Fatalf("Update returned %T, want tui.Model", next)
	}
	return model, cmd
}

func screenText(m tui.Model) string { return ansi.Strip(m.View().Content) }

// guardOpen reports whether the pending-change overlay is on screen.
func guardOpen(m tui.Model) bool { return strings.Contains(screenText(m), texts.GuardDiscardBody) }

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestResizeReachesTheOpenFlow(t *testing.T) {
	app := wayOutOpenInstall(t)
	const height = 20
	if lines := strings.Count(app.View().Content, "\n") + 1; lines <= height {
		t.Fatalf("the flow drew %d lines before the resize, want more than %d", lines, height)
	}
	app, _ = step(t, app, tea.WindowSizeMsg{Width: 100, Height: height})
	if lines := strings.Count(app.View().Content, "\n") + 1; lines > height {
		t.Fatalf("the flow drew %d lines after the resize, want at most %d", lines, height)
	}
}

func TestCtrlCOnDirtyFlowOpensGuard(t *testing.T) {
	m := wayOutDirtyInstall(t)
	m, cmd := step(t, m, wayOutCtrlC)
	if isQuit(cmd) || !guardOpen(m) {
		t.Fatal("dirty ctrl+c did not open the guard")
	}

	// Keep editing (Enter on the first option) preserves the flow.
	m, cmd = step(t, m, keyEnter)
	if isQuit(cmd) || guardOpen(m) || m.CurrentRoute() != tui.RouteInstall {
		t.Fatalf("keep editing: quit=%v guard=%v route=%v", isQuit(cmd), guardOpen(m), m.CurrentRoute())
	}

	// Esc also keeps editing.
	m, _ = step(t, m, wayOutCtrlC)
	m, cmd = step(t, m, wayOutEsc)
	if isQuit(cmd) || guardOpen(m) || m.CurrentRoute() != tui.RouteInstall {
		t.Fatal("esc in guard did not keep editing")
	}

	// Discard changes quits.
	m, _ = step(t, m, wayOutCtrlC)
	m, _ = step(t, m, keyDown)
	_, cmd = step(t, m, keyEnter)
	if !isQuit(cmd) {
		t.Fatal("discard after ctrl+c did not quit")
	}
}

func TestCtrlBOnCleanFlowPopsAndCtrlCQuits(t *testing.T) {
	m := step1(t, wayOutOpenInstall(t), tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if guardOpen(m) || !onMenu(m) {
		t.Fatalf("clean ctrl+b: guard=%v route=%v, want the menu", guardOpen(m), m.CurrentRoute())
	}
	if _, cmd := step(t, wayOutOpenInstall(t), wayOutCtrlC); !isQuit(cmd) {
		t.Fatal("clean ctrl+c did not quit")
	}
}

func TestCtrlCWhileBusyRequestsCancellation(t *testing.T) {
	m, request := wayOutStartInstall(t, wayOutDirtyInstall(t))
	for range 3 {
		var cmd tea.Cmd
		m, cmd = step(t, m, wayOutCtrlC)
		if isQuit(cmd) || guardOpen(m) {
			t.Fatal("ctrl+c while busy quit or opened the guard")
		}
	}
	if !strings.Contains(screenText(m), texts.CancelRequested) {
		t.Fatalf("ctrl+c while busy did not show the cancellation pending:\n%s", screenText(m))
	}
	m, _ = step(t, m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	m, _ = step(t, m, ui.BackMsg{})
	if m.CurrentRoute() != tui.RouteInstall || guardOpen(m) {
		t.Fatal("navigation took effect while busy")
	}
	// Once the result arrives the flow is idle again: ctrl+c quits.
	stopped := runtime.ActionResult{Action: runtime.ActionInstall, CancelRequested: true}
	m, _ = step(t, m, runtime.ActionResultMsg{Request: request, Result: stopped})
	if _, cmd := step(t, m, wayOutCtrlC); !isQuit(cmd) {
		t.Fatal("result did not reset busy/cancel state")
	}
}

// A termination request while an action runs reaches Update and cancels it
// cooperatively; the program exits once the action has stopped.
func TestTerminationWhileBusyCancelsCooperatively(t *testing.T) {
	for _, signal := range []tea.Msg{tea.QuitMsg{}, tea.InterruptMsg{}} {
		m, request := wayOutStartInstall(t, wayOutDirtyInstall(t))
		routed := tui.RouteTermination(m, signal)
		if routed == signal {
			t.Fatalf("%T passed through the filter while an action ran", signal)
		}
		var cmd tea.Cmd
		for range 2 {
			m, cmd = step(t, m, routed)
			if isQuit(cmd) {
				t.Fatalf("%T quit while the action was still running", signal)
			}
		}
		if !strings.Contains(screenText(m), texts.CancelRequested) {
			t.Fatalf("%T did not show the cancellation pending:\n%s", signal, screenText(m))
		}
		stopped := runtime.ActionResult{Action: runtime.ActionInstall, CancelRequested: true}
		_, cmd = step(t, m, runtime.ActionResultMsg{Request: request, Result: stopped})
		if !wayOutQuits(cmd) {
			t.Fatalf("%T: the program did not exit after the action stopped", signal)
		}
	}
}

// With nothing running the end request passes through unchanged.
func TestTerminationWhenIdlePassesThrough(t *testing.T) {
	for _, signal := range []tea.Msg{tea.QuitMsg{}, tea.InterruptMsg{}} {
		if got := tui.RouteTermination(wayOutOpenInstall(t), signal); got != signal {
			t.Fatalf("idle %T was routed to %T", signal, got)
		}
	}
}

// The first animation frame for a busy action respects TAKT_NO_ANIMATION:
// the adapter command always runs, but the manual spinner tick is only
// batched alongside it when animation is enabled. tea.Batch of a single
// non-nil command returns that command directly rather than wrapping it, so
// hasTick handles both the wrapped and unwrapped shapes.
func TestUpdateActionSpinnerTickRespectsNoAnimation(t *testing.T) {
	hasTick := func(cmd tea.Cmd) bool {
		msg := cmd()
		batch, ok := msg.(tea.BatchMsg)
		if !ok {
			_, isTick := msg.(spinner.TickMsg)
			return isTick
		}
		for _, sub := range batch {
			if _, isTick := sub().(spinner.TickMsg); isTick {
				return true
			}
		}
		return false
	}

	_, cmd := step(t, tui.New(t.TempDir()), runtime.ActionRequest{ID: 42})
	if !hasTick(cmd) {
		t.Fatal("animated action command did not batch a spinner tick")
	}

	t.Setenv("TAKT_NO_ANIMATION", "1")
	_, cmd2 := step(t, tui.New(t.TempDir()), runtime.ActionRequest{ID: 43})
	if hasTick(cmd2) {
		t.Fatal("TAKT_NO_ANIMATION action command still batched a spinner tick")
	}
}

// A result the controller's runtime never requested is ignored.
func TestStaleActionResultIsIgnored(t *testing.T) {
	m, request := wayOutStartInstall(t, wayOutOpenInstall(t))
	foreign := request
	foreign.ID++
	m, _ = step(t, m, runtime.ActionResultMsg{Request: foreign})
	// A clean flow quits on ctrl+c only when no action runs.
	if _, cmd := step(t, m, wayOutCtrlC); isQuit(cmd) {
		t.Fatal("a foreign result ended the running action")
	}
	m, _ = step(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{Action: runtime.ActionInstall}})
	if _, cmd := step(t, m, wayOutCtrlC); !isQuit(cmd) {
		t.Fatal("the matching result did not end the running action")
	}
}

// The controller owns the terminal-level view fields (PR-TUI-13): alt
// screen, no mouse, no focus reporting, and the painted dark backgrounds.
// Flows declare content only.
func TestControllerDeclaresTerminalViewFields(t *testing.T) {
	// Restore the mode the original environment selects, not the temporary one.
	prior := theme.DetectMode()
	t.Cleanup(func() { theme.SetMode(prior) })
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	theme.SetMode(theme.ModeColor)
	for _, m := range []tui.Model{tui.New(t.TempDir()), wayOutOpenInstall(t)} {
		v := m.View()
		if !v.AltScreen || v.MouseMode != tea.MouseModeNone || v.ReportFocus {
			t.Fatalf("controller must own alt/mouse/focus: %+v", v)
		}
		if v.BackgroundColor != theme.Canvas || v.ForegroundColor != theme.TextPrimary {
			t.Fatalf("controller must paint the dark canvas: bg=%v fg=%v", v.BackgroundColor, v.ForegroundColor)
		}
	}
}

// The program's reported color profile selects the palette: hints only seed
// the first frame.
func TestColorProfileSelectsThePaletteMode(t *testing.T) {
	t.Cleanup(func() { theme.SetMode(theme.ModeColor) })
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	m := tui.New(t.TempDir())
	textPrimary := func(mode theme.Mode) color.Color {
		theme.SetMode(mode)
		return theme.TextPrimary
	}
	for _, step := range []struct {
		profile colorprofile.Profile
		want    color.Color
	}{
		{colorprofile.ANSI256, textPrimary(theme.ModeColor256)},
		{colorprofile.ANSI, lipgloss.NoColor{}},
		{colorprofile.TrueColor, textPrimary(theme.ModeColor)},
	} {
		m.Update(tea.ColorProfileMsg{Profile: step.profile})
		if theme.TextPrimary != step.want {
			t.Errorf("after %v: text.primary = %v, want %v", step.profile, theme.TextPrimary, step.want)
		}
	}
}

// NO_COLOR forces monochrome whatever its value: the reported profile never
// colors the surface back.
func TestColorProfileKeepsNoColorMonochrome(t *testing.T) {
	t.Cleanup(func() { theme.SetMode(theme.ModeColor) })
	t.Setenv("NO_COLOR", "0")
	m := tui.New(t.TempDir())
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	if !theme.Mono() {
		t.Fatalf("NO_COLOR=0 with a true-color profile rendered color: text.primary = %v", theme.TextPrimary)
	}
}

// feed runs cmd and every command it batches and hands their messages back
// to the controller, as the program loop would.
func feed(t *testing.T, m tui.Model, cmd tea.Cmd) tui.Model {
	t.Helper()
	for _, msg := range wayOutMessages(cmd) {
		m = step1(t, m, msg)
	}
	return m
}

// A paste filters the model picker, and does nothing while the pending-change
// guard is over it.
func TestPasteFiltersThePickerExceptBehindTheGuard(t *testing.T) {
	root := t.TempDir()
	if _, err := (lifecycle.Runtime{Model: testutil.FakeModel(t)}).Run(context.Background(), "install", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	bin := t.TempDir()
	testutil.WriteFakeTool(t, bin, "opencode", testutil.FakeOpenCodeModelsScript)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Assign models is the second entry; its Init lists the models.
	m := wayOutSized(t, tui.New(root))
	m, cmd := step(t, step1(t, m, keyDown), keyEnter)
	m = feed(t, m, cmd)
	if m.CurrentRoute() != tui.RouteModels {
		t.Fatalf("route = %v, want models", m.CurrentRoute())
	}

	// Open the model list for All agents and filter it.
	m = step1(t, m, keyEnter)
	// Each provider has a tab with its model count.
	if got := screenText(m); !strings.Contains(got, fmt.Sprintf(texts.PickerTabFmt, "opencode", 1)) || !strings.Contains(got, fmt.Sprintf(texts.PickerTabFmt, "provider", 1)) {
		t.Fatalf("model list = %q, want both discovered providers", got)
	}
	m = step1(t, m, tea.PasteMsg{Content: "pickle"})
	if got := screenText(m); !strings.Contains(got, texts.PickerSearchIntro+"pickle") || !strings.Contains(got, "big-pickle") || strings.Contains(got, fmt.Sprintf(texts.PickerTabFmt, "provider", 1)) {
		t.Fatalf("model list after paste = %q, want the filter and only the matching model", got)
	}

	// Choose it, then open the list again: an unapplied choice with the
	// filter still taking input.
	m = step1(t, m, keyEnter)
	m = step1(t, m, keyEnter)
	filtered := screenText(m)
	m = step1(t, m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if !guardOpen(m) {
		t.Fatalf("ctrl+b on an unapplied model choice did not open the guard:\n%s", screenText(m))
	}
	behindGuard := screenText(m)
	if m = step1(t, m, tea.PasteMsg{Content: "zzz"}); screenText(m) != behindGuard {
		t.Error("paste changed the guard view")
	}
	m = step1(t, m, keyEnter)
	if guardOpen(m) || screenText(m) != filtered {
		t.Errorf("after keeping the edit the picker shows %q, want it as before the guard %q", screenText(m), filtered)
	}
	// The filter still takes pastes once the guard is gone.
	if got := screenText(step1(t, m, tea.PasteMsg{Content: "zzz"})); got == filtered {
		t.Error("paste did not reach the picker after the guard closed")
	}
}
