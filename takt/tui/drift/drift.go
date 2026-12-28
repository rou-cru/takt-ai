// Package drift shows which managed files differ from their installed
// definition and restores only the files the user selects.
package drift

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// State identifies the visible drift step.
type State int

// States are the drift flow's screens.
const (
	// StateReport is the read-only scan result.
	StateReport State = iota
	// StateSelect is the checklist of files to restore.
	StateSelect
	// StateReview names the files, their consequences and the commitment
	// action; it is the only authorization step.
	StateReview
	// StateResult is the post-correction result screen.
	StateResult
	// StateNotInstalled short-circuits scanning: there is nothing to compare.
	StateNotInstalled
)

// action is a footer action; Enter decides by the action, the label is only
// what it shows.
type action int

const (
	// actionSelect opens the checklist of files to restore.
	actionSelect action = iota
	// actionMenu returns to the menu without changing anything.
	actionMenu
	// actionRestore applies the reviewed selection.
	actionRestore
	// actionReselect returns to the selection to fix it.
	actionReselect
	// actionRescan rechecks the files after a correction.
	actionRescan
	// actionKeep leaves the current state after a partial correction.
	actionKeep
	// actionUpgrade opens the upgrade that resolves version drift.
	actionUpgrade
)

var actionLabels = map[action]string{
	actionSelect:   texts.ActionSelectFiles,
	actionMenu:     texts.ActionBackToMenu,
	actionRestore:  texts.ActionRestoreSelected,
	actionReselect: texts.ActionReselect,
	actionRescan:   texts.ActionRescan,
	actionKeep:     texts.ActionKeepCurrent,
	actionUpgrade:  texts.ActionUpgrade,
}

// OpenUpgradeMsg asks the controller to open the upgrade flow, the operation
// that resolves version drift; drift correction never crosses versions.
type OpenUpgradeMsg struct{}

// resultMsg carries the drift scan outcome into Update; id names the scan that
// produced it, so the answer to an earlier one is ignored.
type resultMsg struct {
	id               uint64
	conflicts        []setup.ConflictEntry
	installedVersion string
	err              error
}

// Model displays one asynchronous drift inspection.
type Model struct {
	root string
	// scanID names the scan whose result the screen waits for.
	scanID  uint64
	scanned bool
	result  resultMsg

	state      State
	cursor     int // checklist row
	action     int // footer action
	focus      ui.Section
	scroll     int
	selected   []string
	run        runtime.Run
	correction runtime.ActionResult
	correctErr error
	keymap     keys.KeyMap
	width      int
	height     int
}

// New creates a drift inspection screen rooted at the installation directory.
func New(root string) Model {
	m := Model{root: root, scanID: runtime.NextID(), keymap: keys.Default(), run: runtime.NewRun()}
	if !setup.IsInstalled(root) {
		m.state = StateNotInstalled
	}
	return m
}

// State reports the visible step.
func (m Model) State() State { return m.state }

// Init scans for drift without modifying anything on disk; with nothing
// installed there is nothing to compare, so the scan is skipped.
func (m Model) Init() tea.Cmd {
	if m.state == StateNotInstalled {
		return nil
	}
	root, id := m.root, m.scanID
	return func() tea.Msg {
		preview, err := lifecycle.InstalledPreview(root)
		return resultMsg{id: id, conflicts: preview.Conflicts, installedVersion: setup.InstalledVersion(root), err: err}
	}
}

// Run exposes the flow's action state so the shell gates quit and cancel.
func (m Model) Run() runtime.Run { return m.run }

// Update receives the scan result, drives selection/review, and requests
// navigation back.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if run, cmd, handled := m.run.Handle(msg); handled {
		m.run = run
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case runtime.ActionResultMsg:
		if message, ok := m.run.Result(msg); ok {
			m.correction, m.correctErr = message.Result, message.Err
			return m.applyTransition(ui.EventResult)
		}
		return m, nil
	case resultMsg:
		if msg.id != m.scanID {
			return m, nil
		}
		m.scanned = true
		m.result = msg
		return m, nil
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

const (
	// eventSelect opens the restore checklist.
	eventSelect = "select"
	// eventContinue carries the selection to review.
	eventContinue = "continue"
	// eventRestore applies the reviewed selection.
	eventRestore ui.Event = "restore"
	// eventRescan rechecks the files from a clean state.
	eventRescan ui.Event = "rescan"
	// eventUpgrade hands version drift to the upgrade flow.
	eventUpgrade ui.Event = "upgrade"
)

// transitions is the drift flow's declarative screen-transition table: every
// (State, event) combination the flow accepts maps to one rule here.
func transitions() ui.Table[State, Model] {
	back := func(m *Model) (State, tea.Cmd) { return m.state, func() tea.Msg { return ui.BackMsg{} } }
	return ui.Table[State, Model]{
		{From: StateNotInstalled, Event: ui.EventBack}: back,
		{From: StateReport, Event: ui.EventBack}:       back,
		{From: StateReport, Event: eventUpgrade}: func(m *Model) (State, tea.Cmd) {
			return StateReport, func() tea.Msg { return OpenUpgradeMsg{} }
		},
		{From: StateReport, Event: eventSelect}: func(m *Model) (State, tea.Cmd) {
			// Correction cannot restore another version's definitions.
			if !m.hasDrift() || m.versionDrift() {
				return StateReport, nil
			}
			m.focus = ui.SectionBody
			return StateSelect, nil
		},
		{From: StateSelect, Event: ui.EventBack}: func(m *Model) (State, tea.Cmd) {
			return StateReport, nil
		},
		{From: StateSelect, Event: eventContinue}: func(m *Model) (State, tea.Cmd) {
			if len(m.selected) == 0 {
				return StateSelect, nil
			}
			return StateReview, nil
		},
		{From: StateReview, Event: ui.EventBack}: func(m *Model) (State, tea.Cmd) {
			return StateSelect, nil
		},
		{From: StateReview, Event: eventRestore}: func(m *Model) (State, tea.Cmd) {
			request := runtime.ActionRequest{
				ID:                 runtime.NextID(),
				Action:             runtime.ActionCorrectDrift,
				RootDir:            m.root,
				SelectedDriftPaths: append([]string(nil), m.selected...),
			}
			m.run = m.run.Start(request)
			return StateReview, func() tea.Msg { return request }
		},
		{From: StateReview, Event: ui.EventResult}: func(m *Model) (State, tea.Cmd) {
			m.run = m.run.End()
			return StateResult, nil
		},
		{From: StateResult, Event: ui.EventBack}: back,
		{From: StateResult, Event: eventRescan}: func(m *Model) (State, tea.Cmd) {
			m.scanned, m.result, m.selected, m.cursor = false, resultMsg{}, nil, 0
			m.scanID = runtime.NextID()
			return StateReport, m.Init()
		},
	}
}

// applyTransition applies one table rule, resetting the footer action and
// scroll on a screen change.
func (m Model) applyTransition(event ui.Event) (tea.Model, tea.Cmd) {
	previous := m.state
	next, cmd := transitions().Apply(&m, m.state, event)
	if next != m.state {
		m.scroll = 0
	}
	m.state = next
	if next != previous {
		m.action = 0
		if next == StateReview {
			// The destructive restore is never the default action.
			m.action = slices.Index(m.actions(), actionReselect)
		}
	}
	return m, cmd
}

// key handles same-screen interaction (movement, toggling, scrolling) and
// maps Enter on the focused action to a table event.
func (m Model) key(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.run.Busy() {
		return m, nil
	}
	if scroll, ok := ui.Scroll(m.scroll, m.height, key.String()); ok {
		m.scroll = scroll
		return m, nil
	}
	if m.keymap.Back.Matches(key) {
		return m.applyTransition(ui.EventBack)
	}
	actions := m.actions()
	if m.state == StateSelect {
		if next, cmd, handled := m.selectKey(key, len(actions) > 0); handled {
			return next, cmd
		}
	} else if len(actions) > 0 && ui.Nudge(&m.action, len(actions), m.keymap.Left, m.keymap.Right, key) {
		return m, nil
	}
	if m.keymap.Confirm.Matches(key) && m.action < len(actions) {
		return m.applyTransition(eventFor(actions[m.action]))
	}
	return m, nil
}

// selectKey handles the conflict-selection screen.
func (m Model) selectKey(key tea.KeyPressMsg, hasActions bool) (tea.Model, tea.Cmd, bool) {
	if hasActions {
		if section, switched := ui.SwitchSection(m.focus, m.keymap, key); switched {
			m.focus = section
			return m, nil, true
		}
	}
	if m.focus != ui.SectionBody {
		return m, nil, false
	}
	if ui.Nudge(&m.cursor, len(m.result.conflicts), m.keymap.Up, m.keymap.Down, key) {
		return m, nil, true
	}
	switch {
	case m.keymap.Toggle.Matches(key):
		m.selected = ui.Toggle(m.selected, m.result.conflicts[m.cursor].Path)
	case m.keymap.Confirm.Matches(key):
		// Enter never toggles: it completes the screen.
		next, cmd := m.applyTransition(eventContinue)
		return next, cmd, true
	}
	return m, nil, true
}

// eventFor maps a footer action to its table event.
func eventFor(chosen action) ui.Event {
	switch chosen {
	case actionSelect:
		return eventSelect
	case actionRestore:
		return eventRestore
	case actionRescan:
		return eventRescan
	case actionUpgrade:
		return eventUpgrade
	case actionMenu, actionReselect, actionKeep:
		// Menu, keep and reselect all leave the screen they are on.
	}
	return ui.EventBack
}

// actions lists the current screen's footer actions in display order.
func (m Model) actions() []action {
	switch m.state {
	case StateNotInstalled:
		return []action{actionMenu}
	case StateReport:
		switch {
		case m.versionDrift() && setup.UpgradeAvailable(m.result.installedVersion):
			// The upgrade resolves the version drift and decides each edited file.
			return []action{actionUpgrade, actionMenu}
		case m.versionDrift():
			return []action{actionMenu}
		case m.hasDrift():
			return []action{actionSelect, actionMenu}
		}
		return []action{actionMenu}
	case StateSelect:
		return nil
	case StateReview:
		return []action{actionRestore, actionReselect}
	case StateResult:
		if m.correction.Partial() && m.correctErr == nil {
			return []action{actionRescan, actionKeep}
		}
		return []action{actionRescan, actionMenu}
	}
	return nil
}

// sameVersion reports whether the installed reference matches this build;
// correction only restores definitions of the same version.
func (m Model) sameVersion() bool {
	return setup.IsCurrentVersion(m.result.installedVersion)
}

// versionDrift reports a completed scan of an installation recorded with
// another version than this build.
func (m Model) versionDrift() bool {
	return m.scanned && m.result.err == nil && !m.sameVersion()
}

// hasDrift reports a completed scan that found restorable files.
func (m Model) hasDrift() bool {
	return m.scanned && m.result.err == nil && len(m.result.conflicts) > 0
}

// Dirty reports a file selection that has not been applied yet.
func (m Model) Dirty() bool {
	return len(m.selected) > 0 && m.state != StateResult && !m.run.Busy()
}

// Header identifies the flow and current step for the stable header region.
func (m Model) Header() ui.Header {
	step := texts.StepReport
	switch m.state {
	case StateReport:
		// The default step.
	case StateSelect:
		step = texts.StepSelect
	case StateReview:
		step = texts.StepReview
	case StateResult:
		step = texts.StepResult
	case StateNotInstalled:
		step = texts.StepNothingInstalled
	}
	return ui.Header{Task: texts.MenuCheckDrift, Step: step}
}

// View renders the active drift step.
func (m Model) View() tea.View {
	if m.run.Busy() {
		body, footer := m.run.BusyView(texts.DriftBusy)
		return tea.NewView(ui.Shell(ui.Frame{Header: m.Header(), Body: body, Footer: footer, Width: m.width, Height: m.height}))
	}
	switch m.state {
	case StateNotInstalled:
		return tea.NewView(m.actionView(theme.Label.Render(setup.NotInstalledMessage)))
	case StateSelect:
		return tea.NewView(m.selectView())
	case StateReview:
		return tea.NewView(m.actionView(m.review()))
	case StateResult:
		return tea.NewView(m.actionView(m.resultBody()))
	case StateReport:
	}
	return tea.NewView(m.actionView(m.report()))
}

// actionView frames a static body followed by the screen's labeled actions,
// which own focus.
func (m Model) actionView(body string) string {
	actions := m.actions()
	footer := ui.ActionsOf(actionLabels, actions...)
	for index, chosen := range actions {
		// Destructive commitment: the restore action renders as danger.
		footer[index].Danger = chosen == actionRestore
	}
	return ui.Shell(ui.Frame{
		Header: m.Header(),
		Body:   body,
		Footer: ui.FooterActions(footer, m.action, true),
		Width:  m.width,
		Height: m.height,
		Scroll: m.scroll,
	})
}

// report renders the scan outcome: loading, failure, clean, or the drifted list.
func (m Model) report() string {
	switch {
	case !m.scanned:
		return theme.Label.Render(texts.DriftChecking)
	case m.result.err != nil:
		return ui.Status(ui.StateFailed, texts.DriftCannotCheck+m.result.err.Error())
	case m.versionDrift():
		return m.versionReport()
	case len(m.result.conflicts) == 0:
		return ui.Status(ui.StateSuccess, texts.DriftClean) +
			theme.Paragraph + theme.Caption.Render(texts.DriftNoVerify)
	}
	var b strings.Builder
	b.WriteString(ui.Status(ui.StateWarning, count(len(m.result.conflicts))+texts.DriftDifferOutro))
	b.WriteString(model.Newline)
	for _, conflict := range m.result.conflicts {
		b.WriteString(model.Newline + row(conflict))
	}
	return b.String()
}

// versionReport states the version drift first, then any edited files, and
// what resolves both.
func (m Model) versionReport() string {
	var b strings.Builder
	b.WriteString(ui.Status(ui.StateWarning, fmt.Sprintf(texts.DriftVersionFmt, m.result.installedVersion, setup.BuildVersion)))
	b.WriteString(theme.Paragraph)
	if len(m.result.conflicts) == 0 {
		b.WriteString(theme.Label.Render(texts.DriftFilesMatch))
	} else {
		b.WriteString(theme.Label.Render(count(len(m.result.conflicts)) + texts.DriftDifferOutro))
		for _, conflict := range m.result.conflicts {
			b.WriteString(model.Newline + row(conflict))
		}
	}
	b.WriteString(theme.Paragraph)
	switch {
	case !setup.UpgradeAvailable(m.result.installedVersion):
		b.WriteString(theme.Label.Render(texts.DriftNoUpgrade))
	case len(m.result.conflicts) == 0:
		b.WriteString(theme.Label.Render(texts.DriftUpgradeNext))
	default:
		b.WriteString(theme.Label.Render(texts.DriftUpgradeAsks))
	}
	return b.String()
}

// selectView renders the restore checklist.
func (m Model) selectView() string {
	items := make([]ui.Item, 0, len(m.result.conflicts))
	for _, conflict := range m.result.conflicts {
		items = append(items, ui.Item{Label: row(conflict), Checked: slices.Contains(m.selected, conflict.Path)})
	}
	body := theme.Label.Render(texts.DriftSelectIntro) + theme.Paragraph +
		ui.CheckList(items, m.cursor, m.focus == ui.SectionBody)
	if len(m.selected) == 0 {
		body += theme.Paragraph + theme.Label.Render(texts.DriftSelectStar)
	}
	return ui.Shell(ui.Frame{Header: m.Header(), Body: body, Width: m.width, Height: m.height, Scroll: m.scroll})
}

// review is the commitment point: scope, restored files, and preserved files.
func (m Model) review() string {
	var b strings.Builder
	b.WriteString(theme.Label.Render(fmt.Sprintf(texts.ScopeSimpleFmt, count(len(m.selected)))))
	b.WriteString(model.Newline)
	b.WriteString(theme.Label.Render(m.reference()))
	b.WriteString(theme.Paragraph + theme.Title.Render(texts.DriftRestoreHead))
	for _, path := range m.selected {
		b.WriteString(theme.IndentedLine + theme.Label.Render(path))
		b.WriteString(theme.NestedLine + theme.Label.Render(consequence(m.reason(path))))
	}
	b.WriteString(theme.Paragraph + theme.Title.Render(texts.DriftPreserveHead))
	b.WriteString(theme.IndentedLine + theme.Label.Render(texts.DriftPreserveAll))
	return b.String()
}

// reference names the version-specific definitions a correction restores.
func (m Model) reference() string {
	return fmt.Sprintf(texts.DriftRefFmt, m.result.installedVersion)
}

// resultBody reports what the correction changed and what still differs.
func (m Model) resultBody() string {
	if m.correctErr == nil && m.correction.Cancelled() {
		return runtime.CancelledBody(m.correction) + theme.Paragraph + theme.Label.Render(texts.DriftCheckAgain)
	}
	if m.correctErr != nil {
		return m.failedBody()
	}
	restored, unresolved := m.correction.Changed, m.correction.Unresolved
	var b strings.Builder
	b.WriteString(correctionStatus(restored, unresolved))
	if note := runtime.LateCancelNote(m.correction); note != model.Empty {
		b.WriteString(model.Newline + note)
	}
	if len(restored) > 0 {
		b.WriteString(theme.Paragraph + ui.TitledList(texts.DriftRestoredHead, restored))
	}
	if len(unresolved) > 0 {
		b.WriteString(theme.Paragraph + theme.Title.Render(texts.DriftUnplanned))
		for _, path := range unresolved {
			b.WriteString(theme.IndentedLine + theme.Label.Render(path))
			b.WriteString(theme.NestedLine + theme.Label.Render(texts.DriftLeftAsIs))
		}
	}
	b.WriteString(theme.Paragraph + theme.Label.Render(texts.DriftNoFuncVerify))
	if len(restored) > 0 {
		b.WriteString(model.Newline + theme.Label.Render(fmt.Sprintf(texts.TakeEffectFmt, texts.OpenCodeLabel)))
	}
	if m.backedUp(restored) {
		b.WriteString(model.Newline + theme.Label.Render(texts.DriftBackupIntro+setup.BackupDir+texts.SentenceEnd))
	}
	return b.String()
}

// failedBody reports a correction that ended in error, listing what was
// restored before it failed.
func (m Model) failedBody() string {
	var b strings.Builder
	if changed := m.correction.Changed; len(changed) > 0 {
		// Files were restored before a later step failed: report both.
		b.WriteString(ui.Status(ui.StatePartial, fmt.Sprintf(texts.DriftRestoredFmt, count(len(changed)), m.correctErr.Error())))
		b.WriteString(theme.Paragraph + ui.TitledList(texts.DriftRestoredHead, changed))
	} else {
		// The runtime may fail after some files were written (for example
		// while reapplying memory content), so nothing is claimed as unchanged.
		b.WriteString(ui.Status(ui.StateFailed, texts.DriftFailedIntro+m.correctErr.Error()))
	}
	b.WriteString(theme.Paragraph + theme.Label.Render(texts.DriftSeeCurrent))
	return b.String()
}

// correctionStatus is the headline for a correction that returned without error.
func correctionStatus(restored, unresolved []string) string {
	switch {
	case len(unresolved) > 0 && len(restored) > 0:
		return ui.Status(ui.StatePartial, fmt.Sprintf(texts.DriftPartialFmt, count(len(restored)), len(unresolved)))
	case len(unresolved) > 0:
		return ui.Status(ui.StateFailed, texts.DriftNoPlanned)
	case len(restored) == 0:
		return ui.Status(ui.StateSuccess, texts.DriftAlreadyMatch)
	default:
		return ui.Status(ui.StateSuccess, texts.DriftRestoredOk+count(len(restored))+texts.DriftRestoredOut)
	}
}

// backedUp reports whether any restored path replaced existing content,
// which setup's priorStateFor copies to setup.BackupDir before overwriting.
func (m Model) backedUp(restored []string) bool {
	for _, path := range restored {
		if reason := m.reason(path); reason == setup.ReasonUserEdited || reason == setup.ReasonPreExisting {
			return true
		}
	}
	return false
}

// reason returns the recorded drift reason for a path, or empty when unknown.
func (m Model) reason(path string) setup.Reason {
	for _, conflict := range m.result.conflicts {
		if conflict.Path == path {
			return conflict.Reason
		}
	}
	return model.Empty
}

// consequence states what restoring a file of that reason does, including
// whether a backup copy is kept first.
func consequence(reason setup.Reason) string {
	switch reason {
	case setup.ReasonMissing:
		return texts.DriftRecreated
	case setup.ReasonUserEdited:
		return texts.DriftReplacedEdit
	case setup.ReasonPreExisting, setup.ReasonTaktAdditions, setup.ReasonUserContent:
		// The file is replaced.
	}
	return texts.DriftReplacedFile
}

// row renders one drift entry with a textual label, path, and explanation.
func row(conflict setup.ConflictEntry) string {
	label, severity, explanation := conflict.Reason.Label()
	style := theme.WarningText
	if severity == texts.DriftSeverityDanger {
		style = theme.DangerText
	}
	return style.Render(theme.BracketOpen+label+theme.BracketClose) + model.Space + theme.Label.Render(conflict.Path+texts.ReasonSep+explanation)
}

// count phrases a file count for scope lines.
func count(n int) string { return ui.Plural(n, texts.DriftOneManaged, texts.DriftManagedFmt) }
