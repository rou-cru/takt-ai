package tui_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/rou-cru/takt-ai/takt/tui"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

func TestFixtureHome(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		app, _ := step(t, tui.New("/takt-fixture-home"), tea.WindowSizeMsg{Width: width, Height: height})
		return app.View().Content
	})
}

// The pending-change overlay over an install draft.
func TestFixtureGuard(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		app, _ := step(t, tui.New("/takt-fixture-home"), tea.WindowSizeMsg{Width: width, Height: height})
		app, cmd := step(t, app, wayOutEnter)
		app = feed(t, app, cmd)
		for _, key := range []tea.KeyPressMsg{wayOutLeft, wayOutEnter, wayOutSpace, wayOutEsc, wayOutEsc} {
			app, cmd = step(t, app, key)
			app = feed(t, app, cmd)
		}
		return app.View().Content
	})
}
