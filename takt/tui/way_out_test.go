package tui_test

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

var (
	wayOutEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	wayOutEsc   = tea.KeyPressMsg{Code: tea.KeyEscape}
	wayOutLeft  = tea.KeyPressMsg{Code: tea.KeyLeft}
	wayOutRight = tea.KeyPressMsg{Code: tea.KeyRight}
	wayOutSpace = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	wayOutCtrlC = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	wayOutQ     = tea.KeyPressMsg{Code: 'q', Text: "q"}
)

func wayOutScreen(app tui.Model) string { return ansi.Strip(app.View().Content) }

// wayOutSized opens the controller at a fixed terminal size.
func wayOutSized(t *testing.T, app tui.Model) tui.Model {
	t.Helper()
	app, _ = step(t, app, tea.WindowSizeMsg{Width: 120, Height: 40})
	return app
}

// wayOutMessages runs a command produced by a key press and flattens batches.
// It is only used on commands that start no lifecycle action.
func wayOutMessages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var all []tea.Msg
		for _, inner := range batch {
			all = append(all, wayOutMessages(inner)...)
		}
		return all
	}
	return []tea.Msg{msg}
}

func wayOutQuits(cmd tea.Cmd) bool {
	return slices.ContainsFunc(wayOutMessages(cmd), func(msg tea.Msg) bool { _, ok := msg.(tea.QuitMsg); return ok })
}

// wayOutPress sends a key and feeds back the Back request it produces, the
// way the program loop would.
func wayOutPress(t *testing.T, app tui.Model, key tea.KeyPressMsg) tui.Model {
	t.Helper()
	app, cmd := step(t, app, key)
	if wayOutQuits(cmd) {
		t.Fatalf("key %q quit the program", key.String())
	}
	for _, msg := range wayOutMessages(cmd) {
		if back, ok := msg.(ui.BackMsg); ok {
			app, _ = step(t, app, back)
		}
	}
	return app
}

// wayOutOpenInstall opens the install flow from a fresh menu, on its review.
func wayOutOpenInstall(t *testing.T) tui.Model {
	t.Helper()
	app := wayOutSized(t, tui.New(t.TempDir()))
	app, cmd := step(t, app, wayOutEnter)
	return feed(t, app, cmd)
}

// wayOutDirtyInstall opens the install flow, personalizes, toggles a
// component and returns to the review: an unapplied draft.
func wayOutDirtyInstall(t *testing.T) tui.Model {
	t.Helper()
	app := wayOutOpenInstall(t)
	for _, key := range []tea.KeyPressMsg{wayOutLeft, wayOutEnter, wayOutSpace, wayOutEsc} {
		var cmd tea.Cmd
		app, cmd = step(t, app, key)
		app = feed(t, app, cmd)
	}
	return app
}

// wayOutStartInstall commits the review and hands the controller the install
// request, whose command is never run: no file is written.
func wayOutStartInstall(t *testing.T, app tui.Model) (tui.Model, runtime.ActionRequest) {
	t.Helper()
	app, cmd := step(t, app, wayOutEnter)
	request, ok := wayOutMessages(cmd)[0].(runtime.ActionRequest)
	if !ok {
		t.Fatal("the review commit did not emit an action request")
	}
	app, _ = step(t, app, request)
	return app, request
}

// A clean exit asks nothing; leaving an unapplied edit offers keep
// editing or discard, and each choice reaches its destination.
func TestPendingChangeGuard(t *testing.T) {
	t.Run("clean exit", func(t *testing.T) {
		app := wayOutPress(t, wayOutOpenInstall(t), wayOutEsc)
		if app.CurrentRoute() != tui.RouteMenu {
			t.Fatalf("clean Esc left the route at %q, want the menu", app.CurrentRoute())
		}
	})

	guarded := func(t *testing.T, app tui.Model, key tea.KeyPressMsg) tui.Model {
		t.Helper()
		app = wayOutPress(t, app, key)
		screen := wayOutScreen(app)
		if !strings.Contains(screen, texts.GuardKeepEditing) || !strings.Contains(screen, texts.GuardDiscard) || app.CurrentRoute() != tui.RouteInstall {
			t.Fatalf("leaving an unapplied edit must stay on the edit and offer keep editing or discard:\n%s", screen)
		}
		return app
	}

	t.Run("keep editing", func(t *testing.T) {
		app := guarded(t, wayOutDirtyInstall(t), wayOutEsc)
		app = wayOutPress(t, app, wayOutEnter)
		// The draft survives: leaving again still asks.
		guarded(t, app, wayOutEsc)
	})
	t.Run("discard", func(t *testing.T) {
		app := guarded(t, wayOutDirtyInstall(t), wayOutEsc)
		app, _ = step(t, app, wayOutRight)
		app = wayOutPress(t, app, wayOutEnter)
		if app.CurrentRoute() != tui.RouteMenu {
			t.Fatalf("Discard changes left the route at %q, want the menu", app.CurrentRoute())
		}
	})
}

// During mutation Ctrl+C shows cancellation pending, and neither exit
// nor navigation takes effect before a typed result; the result screen then
// offers a labeled exit.
func TestCancellationDuringMutation(t *testing.T) {
	app, request := wayOutStartInstall(t, wayOutOpenInstall(t))

	// wayOutPress fails on a quit, so Ctrl+C may not exit.
	app = wayOutPress(t, app, wayOutCtrlC)
	if app.CurrentRoute() != tui.RouteInstall || !strings.Contains(wayOutScreen(app), texts.CancelRequested) {
		t.Fatalf("Ctrl+C during mutation navigated to %q or hid cancellation pending", app.CurrentRoute())
	}

	stopped := runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{Outcome: lifecycle.OutcomeCancelledNothingApplied}, Action: runtime.ActionInstall, CancelRequested: true}
	app, _ = step(t, app, runtime.ActionResultMsg{Request: request, Result: stopped})
	if screen := wayOutScreen(app); strings.Contains(screen, texts.CancelRequested) || !strings.Contains(screen, texts.ActionBackToMenu) {
		t.Fatalf("the typed result screen must drop cancellation pending and offer a labeled exit:\n%s", screen)
	}
	app, _ = step(t, app, wayOutRight)
	app = wayOutPress(t, app, wayOutEnter)
	if app.CurrentRoute() != tui.RouteMenu {
		t.Fatalf("Back to menu on the result left the route at %q", app.CurrentRoute())
	}
}

// The other screens reach a valid destination through their existing action.
func TestOtherScreensWayOut(t *testing.T) {
	home := wayOutSized(t, tui.New(t.TempDir()))
	if _, cmd := step(t, home, wayOutQ); !wayOutQuits(cmd) {
		t.Fatal("Quit on the idle menu does not exit")
	}
}
