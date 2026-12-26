// Package diagnostics presents functional checks without reinstalling.
package diagnostics

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// State identifies the visible diagnostics step, mirroring the drift and
// uninstall screens' state shape.
type State int

const (
	// StateCollecting is the async verify.Collect run.
	StateCollecting State = iota
	// StateNotInstalled short-circuits collection: there is nothing to check.
	StateNotInstalled
	// StateReport is the collected report.
	StateReport
)

const (
	// eventReport carries the collected report into the report screen.
	eventReport = "report"
)

// ReportMsg delivers a collected report; ID names the collection that
// produced it, so the answer to another one is ignored.
type ReportMsg struct {
	ID     uint64
	Report verify.Report
}

// action is a footer action; Enter decides by the action, the label is only
// what it shows.
type action int

const (
	// actionRepair opens the configure flow after a failed check.
	actionRepair action = iota
	// actionMenu returns to the menu.
	actionMenu
)

var actionLabels = map[action]string{
	actionRepair: texts.ActionRepair,
	actionMenu:   texts.ActionBackToMenu,
}

// Model displays one asynchronous diagnostic collection.
type Model struct {
	root  string
	state State
	// collect runs the collection, collectID names it and cancelCollect stops
	// it once its report arrives or the screen closes.
	collect       tea.Cmd
	collectID     uint64
	cancelCollect context.CancelFunc
	report        *verify.Report
	keymap        keys.KeyMap
	width, height int
	scroll        int
	cursor        int
}

// OpenRepairMsg asks the controller to open the configure flow, whose sync
// re-applies Takt's configuration, after a capability failed its check.
type OpenRepairMsg struct{}

// eventRepair opens the configure flow from a failed report.
const eventRepair = "repair"

// New creates a diagnostic screen rooted at the installation directory.
func New(root string) Model {
	m := Model{root: root, keymap: keys.Default()}
	if !setup.IsInstalled(root) {
		m.state = StateNotInstalled
		return m
	}
	ctx, cancel := context.WithCancel(context.Background())
	id := runtime.NextID()
	m.collectID, m.cancelCollect = id, cancel
	m.collect = func() tea.Msg { return ReportMsg{ID: id, Report: verify.Collect(ctx, root)} }
	return m
}

// Init collects diagnostics without modifying installation files; with
// nothing installed there is nothing to check, so collection is skipped.
func (m Model) Init() tea.Cmd { return m.collect }

// transitions declares the diagnostics flow: collection reaches the report,
// and every screen can go back.
func transitions() ui.Table[State, Model] {
	back := func(state State) func(*Model) (State, tea.Cmd) {
		return func(m *Model) (State, tea.Cmd) {
			m.Stop()
			return state, func() tea.Msg { return ui.BackMsg{} }
		}
	}
	return ui.Table[State, Model]{
		{From: StateCollecting, Event: eventReport}:    func(*Model) (State, tea.Cmd) { return StateReport, nil },
		{From: StateCollecting, Event: ui.EventBack}:   back(StateCollecting),
		{From: StateNotInstalled, Event: ui.EventBack}: back(StateNotInstalled),
		{From: StateReport, Event: ui.EventBack}:       back(StateReport),
		{From: StateReport, Event: eventRepair}: func(*Model) (State, tea.Cmd) {
			return StateReport, func() tea.Msg { return OpenRepairMsg{} }
		},
	}
}

// Stop cancels the collection still running; there is none when nothing is
// installed.
func (m Model) Stop() {
	if m.cancelCollect != nil {
		m.cancelCollect()
	}
}

// applyTransition applies one table rule to move between screens.
func (m Model) applyTransition(event ui.Event) (tea.Model, tea.Cmd) {
	next, cmd := transitions().Apply(&m, m.state, event)
	m.state = next
	return m, cmd
}

// Update receives checks or requests navigation back.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case ReportMsg:
		if msg.ID != m.collectID {
			return m, nil
		}
		m.Stop()
		m.report = &msg.Report
		return m.applyTransition(eventReport)
	case tea.KeyPressMsg:
		if scroll, ok := ui.Scroll(m.scroll, m.height, msg.String()); ok {
			m.scroll = scroll
			return m, nil
		}
		actions := m.actions()
		if ui.Nudge(&m.cursor, len(actions), m.keymap.Left, m.keymap.Right, msg) {
			return m, nil
		}
		switch {
		case m.keymap.Confirm.Matches(msg) && actions[min(m.cursor, len(actions)-1)] == actionRepair:
			return m.applyTransition(eventRepair)
		case m.keymap.Back.Matches(msg), m.keymap.Confirm.Matches(msg):
			return m.applyTransition(ui.EventBack)
		}
	}
	return m, nil
}

// actions offers Repair first when a capability failed its check; the way
// back is always available.
func (m Model) actions() []action {
	if m.state == StateReport && m.report != nil && m.report.Failed() {
		return []action{actionRepair, actionMenu}
	}
	return []action{actionMenu}
}

// Header identifies the task and current step for the stable header region.
func (m Model) Header() ui.Header {
	if m.state == StateReport {
		return ui.Header{Task: texts.MenuDiagnostics, Step: texts.StepCapabilities}
	}
	return ui.Header{Task: texts.MenuDiagnostics, Step: texts.StepChecking}
}

// View renders the checking state, the empty report, or the collected
// report inside the shared screen shell.
func (m Model) View() tea.View {
	body := theme.Caption.Render(texts.DiagBusy + theme.Icon.Ellipsis)
	switch {
	case m.state == StateNotInstalled:
		body = theme.Label.Render(setup.NotInstalledMessage)
	case m.state == StateReport && len(m.report.Checks) == 0:
		body = ui.Status(ui.StateWarning, texts.DiagNone) + theme.Paragraph + theme.Label.Render(m.report.FinalNote)
	case m.state == StateReport:
		body = ui.Verification(*m.report)
	}
	return tea.NewView(ui.Shell(ui.Frame{
		Header: m.Header(),
		Body:   body,
		Footer: ui.FooterActions(ui.ActionsOf(actionLabels, m.actions()...), min(m.cursor, len(m.actions())-1), true),
		Width:  m.width,
		Height: m.height,
		Scroll: m.scroll,
	}))
}
