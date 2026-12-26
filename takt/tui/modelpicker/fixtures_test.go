package modelpicker_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

func TestFixtureAssignments(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		p := newPicker(t, map[string]model.ModelAssignment{"takt": {Model: "openai/gpt-6-luna"}, "analyst": {Model: "openai/gpt-6-luna"}})
		p.Resize(width, height)
		discover(&p, "opencode-go/hy4-preview")
		if !focusAgent(t, &p, "dev") {
			t.Fatal("dev missing from assignment targets")
		}
		p.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // open the models
		// Assign the only one: Enter chooses it, or opens its detail first on a narrow terminal.
		for p.Detail() != "" {
			p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		// Rest on the second specialist, as the user would after scanning the list.
		for !strings.HasPrefix(focusedRow(body(p)), texts.PickerAllAgents) {
			p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		frame := p.Frame()
		frame.Header, frame.Width, frame.Height = ui.Header{Task: "Assign models", Step: "Agents"}, width, height
		return ui.Shell(frame)
	})
}
