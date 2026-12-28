// Package models lets the user reassign specialists' models after install,
// keeping the rest of a custom installation.
package models

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/modelpicker"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// modelsLoaded carries the discovered OpenCode models into Update; id names
// the request that asked, so an answer to an earlier one is ignored.
type modelsLoaded struct {
	id uint64
	modelpicker.Discovery
}

// discover asks OpenCode for its models and provider names while ctx lives.
func discover(ctx context.Context, id uint64) tea.Cmd {
	return func() tea.Msg {
		models, err := runtime.OpenCodeModels(ctx)
		if err != nil {
			return modelsLoaded{id: id, Discovery: modelpicker.Discovery{ModelsErr: err}}
		}
		providers, providersErr := runtime.OpenCodeProviderNames(ctx)
		return modelsLoaded{id: id, Discovery: modelpicker.Discovery{Models: models, Providers: providers, ProvidersErr: providersErr}}
	}
}

// State identifies the visible reassignment step.
type State int

// States are the model-reassignment flow's screens.
const (
	// StatePicker is the nested assignment list, model and effort pickers
	// for the harness.
	StatePicker State = iota
	// StateResult is the post-assignment result screen.
	StateResult
)

// action is a footer action of the result and blocked screens; the flow
// decides by the action, the label is only what it shows.
type action int

const (
	// actionAssignAnother reopens the assignments from the installed state.
	actionAssignAnother action = iota
	// actionMenu returns to the menu without changing anything.
	actionMenu
	// actionKeep leaves the current state after a partial result.
	actionKeep
)

var actionLabels = map[action]string{
	actionAssignAnother: texts.ActionAssignAnother,
	actionMenu:          texts.ActionBackToMenu,
	actionKeep:          texts.ActionKeepCurrent,
}

// Model owns model-reassignment interaction state.
type Model struct {
	root    string
	loadErr error

	state  State
	picker modelpicker.Model
	run    runtime.Run
	// discovery asks OpenCode for the models; discoveryID names that request
	// and cancelDiscovery stops it once its answer arrives or the screen closes.
	discovery       tea.Cmd
	discoveryID     uint64
	cancelDiscovery context.CancelFunc
	// changes are the agents the pending request reassigns.
	changes      []modelpicker.Change
	result       runtime.ActionResult
	err          error
	resultCursor int
	keymap       keys.KeyMap
	width        int
	height       int
}

// New creates a model-reassignment screen rooted at the installation
// directory; a missing configuration is reported in View instead of blocking.
func New(root string) Model {
	m := Model{root: root, keymap: keys.Default(), run: runtime.NewRun()}
	m.loadPicker()
	return m
}

// loadPicker builds a fresh picker from the installed configuration and asks
// OpenCode for the models it lists.
func (m *Model) loadPicker() {
	if _, err := setup.LoadInstalledConfig(m.root); err != nil {
		m.loadErr = err
		return
	}
	deployed, err := setup.LoadDeployedModels(m.root)
	if err != nil {
		m.loadErr = err
		return
	}
	picker, err := modelpicker.New(deployed)
	if err != nil {
		m.loadErr = err
		return
	}
	m.picker = picker
	m.picker.Resize(m.width, m.height)
	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	m.discoveryID, m.cancelDiscovery = runtime.NextID(), cancel
	m.discovery = discover(ctx, m.discoveryID)
}

// Stop cancels the request still asking OpenCode for models.
func (m Model) Stop() {
	if m.cancelDiscovery != nil {
		m.cancelDiscovery()
	}
}

// leave stops the discovery of a screen that is closing; a draft the guard may
// keep open leaves it running.
func (m *Model) leave() tea.Cmd {
	if !m.Dirty() {
		m.Stop()
	}
	return ui.Back
}

// unavailable reports that no assignment can be made.
func (m Model) unavailable() bool { return m.loadErr != nil }

// Init discovers the available models for the picker New opened.
func (m Model) Init() tea.Cmd {
	return m.discovery
}

// Run exposes the flow's action state so the shell gates quit and cancel.
func (m Model) Run() runtime.Run { return m.run }

// transitions declares the confirm/back flow; the picker phases stay nested
// and report only completion and exit.
func transitions() ui.Table[State, Model] {
	return ui.Table[State, Model]{
		{From: StatePicker, Event: ui.EventConfirm}: func(m *Model) (State, tea.Cmd) {
			m.changes = m.picker.Pending()
			request := runtime.ActionRequest{
				ID:                runtime.NextID(),
				Action:            runtime.ActionReassignModels,
				RootDir:           m.root,
				ReassignOverrides: m.picker.SparseOverrides(),
			}
			m.run = m.run.Start(request)
			return StatePicker, func() tea.Msg { return request }
		},
		// Leaving an unapplied draft asks whether to keep editing or discard.
		{From: StatePicker, Event: ui.EventBack}: func(m *Model) (State, tea.Cmd) {
			return StatePicker, m.leave()
		},
		{From: StatePicker, Event: ui.EventResult}: func(m *Model) (State, tea.Cmd) {
			m.run = m.run.End()
			m.resultCursor = 0
			return StateResult, nil
		},
		{From: StateResult, Event: ui.EventConfirm}: func(m *Model) (State, tea.Cmd) {
			if m.resultActions()[m.resultCursor] != actionAssignAnother {
				return StateResult, m.leave()
			}
			m.loadPicker()
			return StatePicker, m.discovery
		},
		{From: StateResult, Event: ui.EventBack}: func(m *Model) (State, tea.Cmd) {
			return StateResult, m.leave()
		},
	}
}

// applyTransition applies one table rule to move between screens.
func (m Model) applyTransition(event ui.Event) (tea.Model, tea.Cmd) {
	next, cmd := transitions().Apply(&m, m.state, event)
	m.state = next
	return m, cmd
}

// Update handles interaction and action results without performing lifecycle work.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if run, cmd, handled := m.run.Handle(msg); handled {
		m.run = run
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.resize(msg), nil
	case modelsLoaded:
		return m.modelsLoaded(msg), nil
	case runtime.ActionResultMsg:
		return m.actionResult(msg)
	case tea.PasteMsg:
		return m.paste(msg)
	case tea.KeyPressMsg:
		if m.run.Busy() {
			return m, nil
		}
		return m.updateKey(msg)
	}
	return m, nil
}

func (m Model) resize(msg tea.WindowSizeMsg) Model {
	m.width, m.height = msg.Width, msg.Height
	m.picker.Resize(m.width, m.height)
	return m
}

// modelsLoaded applies the answer to the request this screen is waiting for;
// any other answer is stale and ignored (PR-TUI-21).
func (m Model) modelsLoaded(msg modelsLoaded) Model {
	if msg.id != m.discoveryID || m.unavailable() {
		return m
	}
	m.Stop()
	m.picker.SetDiscovery(msg.Discovery)
	return m
}
func (m Model) actionResult(msg runtime.ActionResultMsg) (tea.Model, tea.Cmd) {
	if message, ok := m.run.Result(msg); ok {
		m.result, m.err = message.Result, message.Err
		return m.applyTransition(ui.EventResult)
	}
	return m, nil
}

func (m Model) paste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if !m.run.Busy() && m.state == StatePicker {
		m.picker.Paste(msg.Content)
	}
	return m, nil
}

func (m Model) updateKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.unavailable() {
		if m.keymap.Back.Matches(key) || m.keymap.Confirm.Matches(key) {
			return m, ui.Back
		}
		return m, nil
	}
	switch m.state {
	case StatePicker:
		done, exit := m.picker.Update(key)
		if exit {
			return m.applyTransition(ui.EventBack)
		}
		if done {
			return m.applyTransition(ui.EventConfirm)
		}
		return m, nil
	case StateResult:
		if ui.Nudge(&m.resultCursor, len(m.resultActions()), m.keymap.Left, m.keymap.Right, key) {
			return m, nil
		}
	}
	switch {
	case m.keymap.Confirm.Matches(key):
		return m.applyTransition(ui.EventConfirm)
	case m.keymap.Back.Matches(key):
		return m.applyTransition(ui.EventBack)
	}
	return m, nil
}

// Dirty reports draft assignments that differ from the installed baseline.
func (m Model) Dirty() bool {
	return m.state == StatePicker && !m.run.Busy() && m.picker.Changes() > 0
}

// Header identifies the flow and current step for the stable header region.
func (m Model) Header() ui.Header {
	switch {
	case m.unavailable():
		return ui.Header{Task: texts.MenuAssignModels}
	case m.state == StateResult:
		return ui.Header{Task: texts.MenuAssignModels, Step: texts.StepResult}
	}
	// The specialist being edited is named inside the panel, not here.
	return ui.Header{Task: texts.MenuAssignModels, Step: texts.ModelsAgentsStep}
}

// View renders the active reassignment step.
func (m Model) View() tea.View {
	var frame ui.Frame
	switch {
	case m.unavailable():
		frame = m.unavailableFrame()
	case m.run.Busy():
		frame.Body, frame.Footer = m.run.BusyView(texts.ModelsBusy)
	case m.state == StateResult:
		frame = m.resultFrame()
	default:
		frame = m.picker.Frame()
	}
	frame.Header, frame.Width, frame.Height = m.Header(), m.width, m.height
	return tea.NewView(ui.Shell(frame))
}

// unavailableFrame explains why nothing is assignable yet and offers the
// labeled return to the menu; Enter activates it and Esc reaches the same menu.
func (m Model) unavailableFrame() ui.Frame {
	footer := ui.FooterActions(ui.ActionsOf(actionLabels, actionMenu), 0, true)
	body := ui.Status(ui.StateFailed, texts.ModelsLoadFail+m.loadErr.Error()) + theme.Paragraph + theme.Caption.Render(texts.OutcomeNothing)
	return ui.Frame{Body: body, Footer: footer}
}

// resultActions lists the result screen's actions: a stop that left changes
// applied offers keeping the current state instead of the menu.
func (m Model) resultActions() []action {
	if m.err == nil && m.result.Partial() {
		return []action{actionAssignAnother, actionKeep}
	}
	return []action{actionAssignAnother, actionMenu}
}

// resultFrame reports what happened, what changed, when it takes effect,
// and the next actions.
func (m Model) resultFrame() ui.Frame {
	harness := texts.OpenCodeLabel
	var b strings.Builder
	switch {
	case m.result.Cancelled() && m.err == nil:
		b.WriteString(runtime.CancelledBody(m.result))
		b.WriteString(theme.Paragraph)
		b.WriteString(theme.Label.Render(texts.ModelsAssignAgain))
	case m.err != nil:
		b.WriteString(ui.Status(ui.StateFailed, fmt.Sprintf(texts.LabelDetailFmt, texts.ModelsAssignFail+harness, m.err.Error())))
		b.WriteString(theme.Paragraph)
		b.WriteString(theme.Caption.Render(texts.ModelsFailNote))
	case len(m.result.Changed) == 0:
		b.WriteString(ui.Status(ui.StateSuccess, texts.ModelsNoChanges))
	default:
		b.WriteString(ui.Status(ui.StateSuccess, ui.Plural(len(m.changes), texts.ModelsAssignedOne, texts.ModelsAssignedFmt)))
		if note := runtime.LateCancelNote(m.result); note != model.Empty {
			b.WriteString(model.Newline + note)
		}
		b.WriteString(theme.Paragraph)
		fields := make([]ui.Field, len(m.changes))
		for index, change := range m.changes {
			fields[index] = ui.Field{Label: change.Agent, Value: change.To}
		}
		b.WriteString(ui.Fields(fields) + model.Newline)
		b.WriteString(theme.Label.Render(fmt.Sprintf(texts.TakeEffectFmt, harness)))
	}
	return ui.Frame{Body: b.String(), Footer: ui.FooterActions(ui.ActionsOf(actionLabels, m.resultActions()...), m.resultCursor, true)}
}
