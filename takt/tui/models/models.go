// Package models lets the user reassign specialists' models after install,
// keeping the rest of a custom installation.
package models

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/modelpicker"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// modelsLoaded carries the discovered OpenCode models into Update.
type modelsLoaded struct {
	models    []opencodeapi.Model
	providers map[string]string
	err       error
}

// discoverModels lists the OpenCode models at the runtime boundary.
func discoverModels() tea.Msg {
	models, err := (runtime.Adapter{}).OpenCodeModels()
	// Provider names are cosmetic: without them tabs fall back to provider ids.
	providers, _ := (runtime.Adapter{}).OpenCodeProviderNames()
	return modelsLoaded{models, providers, err}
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

const (
	// eventConfirm applies the draft or opens the focused choice.
	eventConfirm = "confirm"
	// eventBack returns to the previous screen.
	eventBack = "back"
	// eventResult shows the assignment outcome.
	eventResult = "result"
)

// resultActions lists the result screen's footer actions in order.
var resultActions = []string{texts.ActionAssignAnother, texts.ActionBackToMenu}

// Model owns model-reassignment interaction state.
type Model struct {
	root    string
	loadErr error
	// notInstalled reports an installation with no recorded harness.
	notInstalled bool

	state  State
	picker modelpicker.Model
	run    runtime.Run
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

// loadPicker builds a fresh picker from the installed configuration.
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
	m.picker = modelpicker.New()
	m.picker.Preload(deployed)
	m.picker.Height = m.height
	m.picker.Loading = true
}

// unavailable reports that no assignment can be made.
func (m Model) unavailable() bool { return m.loadErr != nil || m.notInstalled }

// Init discovers the available models for the picker New opened.
func (m Model) Init() tea.Cmd {
	if m.unavailable() {
		return nil
	}
	return discoverModels
}

// Run exposes the flow's action state so the shell gates quit and cancel.
func (m Model) Run() runtime.Run { return m.run }

// transitions declares the confirm/back flow; the picker phases stay nested
// and report only completion and exit.
func transitions() ui.Table[State, Model] {
	return ui.Table[State, Model]{
		{From: StatePicker, Event: eventConfirm}: func(m *Model) (State, tea.Cmd) {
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
		{From: StatePicker, Event: eventBack}: func(*Model) (State, tea.Cmd) {
			return StatePicker, ui.Back
		},
		{From: StatePicker, Event: eventResult}: func(m *Model) (State, tea.Cmd) {
			m.run = m.run.End()
			m.resultCursor = 0
			return StateResult, nil
		},
		{From: StateResult, Event: eventConfirm}: func(m *Model) (State, tea.Cmd) {
			if m.resultCursor == 1 {
				return StateResult, ui.Back
			}
			m.loadPicker()
			return StatePicker, discoverModels
		},
		{From: StateResult, Event: eventBack}: func(*Model) (State, tea.Cmd) {
			return StateResult, ui.Back
		},
	}
}

// applyTransition applies one table rule to move between screens.
func (m Model) applyTransition(event string) (tea.Model, tea.Cmd) {
	next, cmd, _ := transitions().Apply(&m, m.state, event)
	m.state = next
	return m, cmd
}

// Update handles interaction and action results without performing lifecycle work.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.resize(msg), nil
	case modelsLoaded:
		return m.modelsLoaded(msg), nil
	case runtime.ActionResultMsg:
		return m.actionResult(msg)
	case runtime.CancelRequest:
		m.run = m.run.Cancel(msg)
		return m, nil
	case spinner.TickMsg:
		// Same-screen animation only: no navigation, no table event.
		var cmd tea.Cmd
		m.run, cmd = m.run.Tick(msg)
		return m, cmd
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
	m.picker.Height, m.picker.Width = m.height, m.width
	return m
}
func (m Model) modelsLoaded(msg modelsLoaded) Model {
	// Sorted by provider/model so each provider's models read together.
	refs, names, info := make([]string, 0, len(msg.models)), make(map[string]string, len(msg.models)), make(map[string]opencodeapi.Model, len(msg.models))
	for _, model := range msg.models {
		ref := model.Ref.String()
		refs, names[ref], info[ref] = append(refs, ref), model.Name, model
	}
	slices.Sort(refs)
	m.picker.Available, m.picker.Names, m.picker.LoadErr, m.picker.Loading = refs, names, msg.err, false
	m.picker.Info, m.picker.Providers = info, msg.providers
	return m
}
func (m Model) actionResult(msg runtime.ActionResultMsg) (tea.Model, tea.Cmd) {
	if message, ok := m.run.Result(msg); ok {
		m.result, m.err = message.Result, message.Err
		return m.applyTransition(eventResult)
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
			return m.applyTransition(eventBack)
		}
		if done {
			return m.applyTransition(eventConfirm)
		}
		return m, nil
	case StateResult:
		if ui.NudgeHorizontal(&m.resultCursor, len(resultActions), m.keymap, key) {
			return m, nil
		}
	}
	switch {
	case m.keymap.Confirm.Matches(key):
		return m.applyTransition(eventConfirm)
	case m.keymap.Back.Matches(key):
		return m.applyTransition(eventBack)
	}
	return m, nil
}

// Dirty reports draft assignments that differ from the installed baseline.
func (m Model) Dirty() bool {
	return m.state == StatePicker && !m.run.Busy() && m.picker.Changes() > 0
}

// Title identifies the flow and current step for the stable header region.
func (m Model) Title() string {
	switch {
	case m.unavailable():
		return texts.ModelsTitle
	case m.state == StateResult:
		return texts.ModelsResultTitle
	}
	// The specialist being edited is named inside the panel, not here.
	return fmt.Sprintf(texts.ModelsTitleFmt, texts.ModelsAgentsStep)
}

// View renders the active reassignment step.
func (m Model) View() tea.View {
	var frame ui.Frame
	switch {
	case m.unavailable():
		frame = m.unavailableFrame()
	case m.run.Busy():
		frame = ui.Frame{Body: ui.Busy(texts.ModelsBusy, m.run.SpinView(), m.run.ProgressView()), Footer: ui.BusyFooter(m.run.CancelRequested)}
	case m.state == StateResult:
		frame = m.resultFrame()
	default:
		frame = m.picker.Frame()
	}
	frame.Header, frame.Width, frame.Height = m.Title(), m.width, m.height
	return tea.NewView(ui.Shell(frame))
}

// blockedActions is the blocked screen's single labeled return below the
// panel; Enter activates it and Esc reaches the same menu.
var blockedActions = []string{texts.ActionBackToMenu}

// unavailableFrame explains why nothing is assignable yet and offers the
// labeled return to the menu.
func (m Model) unavailableFrame() ui.Frame {
	footer := ui.FooterActions(ui.Actions(blockedActions...), 0, true)
	if m.loadErr != nil {
		body := ui.Status(ui.StateFailed, texts.ModelsLoadFail+m.loadErr.Error()) + "\n\n" + theme.Caption.Render(texts.OutcomeNothing)
		return ui.Frame{Body: body, Footer: footer}
	}
	return ui.Frame{Body: theme.Label.Render(texts.ModelsNothing), Footer: footer}
}

// resultFrame reports what happened, what changed, when it takes effect,
// and the next actions.
func (m Model) resultFrame() ui.Frame {
	harness := texts.OpenCodeLabel
	var b strings.Builder
	actions := resultActions
	switch {
	case m.result.Cancelled() && m.err == nil:
		b.WriteString(runtime.CancelledBody(m.result))
		b.WriteString("\n\n")
		b.WriteString(theme.Label.Render(texts.ModelsAssignAgain))
		if m.result.Partial() {
			actions = []string{resultActions[0], texts.ActionKeepCurrent}
		}
	case m.err != nil:
		b.WriteString(ui.Status(ui.StateFailed, texts.ModelsAssignFail+harness+": "+m.err.Error()))
		b.WriteString("\n\n")
		b.WriteString(theme.Caption.Render(texts.ModelsFailNote))
	case len(m.result.Changed) == 0:
		b.WriteString(ui.Status(ui.StateSuccess, texts.ModelsNoChanges))
	default:
		b.WriteString(ui.Status(ui.StateSuccess, ui.AgentsAssigned(len(m.changes))))
		if note := runtime.LateCancelNote(m.result); note != "" {
			b.WriteString("\n" + note)
		}
		b.WriteString("\n\n")
		fields := make([]ui.Field, len(m.changes))
		for index, change := range m.changes {
			fields[index] = ui.Field{Label: change.Agent, Value: change.To}
		}
		b.WriteString(ui.Fields(fields) + "\n")
		b.WriteString(theme.Label.Render(texts.ModelsTakeEffect + harness + "."))
	}
	return ui.Frame{Body: b.String(), Footer: ui.FooterActions(ui.Actions(actions...), m.resultCursor, true)}
}
