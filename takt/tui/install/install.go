// Package install provides the focused install selection flow.
package install

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// Step identifies the currently visible install screen.
type Step int

// Steps are the install flow's screens, in walk order.
const (
	// StepComponents is the optional component checklist, opened from review
	// through Personalize.
	StepComponents Step = iota
	// StepConflicts lets the user choose, per conflicting file, whether to
	// keep their own version or restore Takt's; it is reached only when a
	// conflict needs a decision.
	StepConflicts
	// StepReview is the commitment point: scope, change categories and the
	// Install / Apply changes action. There is no separate confirmation.
	StepReview
	// StepResult is the post-install result screen.
	StepResult
)

// choice is one of the two answers a conflicting file gets.
type choice int

const (
	// choiceKeep leaves the user's version in place.
	choiceKeep choice = iota
	// choiceRestore replaces it with Takt's version.
	choiceRestore
)

// choiceLabels are the conflict choices in row order, indexed by choice.
var choiceLabels = []string{choiceKeep: texts.KeepMine, choiceRestore: texts.RestoreTakt}

// OpenModelsMsg signals the user chose "Assign models" from the post-install
// result screen and wants the standalone model-assignment flow.
type OpenModelsMsg struct{}

// openCodeOnPath reports whether the OpenCode CLI is on PATH. Its absence is
// a notice, never a block: installing configuration needs no binary.
func openCodeOnPath() bool {
	_, err := exec.LookPath(model.OpenCodeBinary)
	return err == nil
}

// action is a footer action of the review and result screens; the flow
// decides by the action, the label is only what it shows.
type action int

const (
	// actionPersonalize returns to the component checklist to fix choices.
	actionPersonalize action = iota
	// actionInstall commits a fresh installation.
	actionInstall
	// actionApply commits configuration changes.
	actionApply
	// actionUpgrade adopts this build's definitions with the recorded choices.
	actionUpgrade
	// actionRetry re-reviews the same choices after a failure.
	actionRetry
	// actionReview re-reviews the actual files after a stop.
	actionReview
	// actionKeep leaves the current state after a partial result.
	actionKeep
	// actionAssign opens the standalone model-assignment flow.
	actionAssign
	// actionMenu returns to the menu without changing anything.
	actionMenu
	// actionQuit exits the program.
	actionQuit
)

var actionLabels = map[action]string{
	actionPersonalize: texts.ActionPersonalize,
	actionInstall:     texts.ActionInstall,
	actionApply:       texts.ActionApplyChanges,
	actionUpgrade:     texts.ActionUpgrade,
	actionRetry:       texts.ActionRetry,
	actionReview:      texts.ActionReviewAgain,
	actionKeep:        texts.ActionKeepCurrent,
	actionAssign:      texts.ActionAssignModels,
	actionMenu:        texts.ActionBackToMenu,
	actionQuit:        texts.ActionQuit,
}

// planMsg delivers a prepared plan; id names the preparation that produced
// it, so the answer to an earlier one is ignored.
type planMsg struct {
	id   uint64
	plan runtime.InstallPlan
	err  error
}

// Model is a standalone Bubble Tea install flow.
type Model struct {
	rootDir     string
	configuring bool
	// upgrading adopts this build's definitions; upgradeFrom is the version it replaces.
	upgrading     bool
	upgradeFrom   string
	scroll        int
	width, height int
	step          Step
	cursor        int
	focus         ui.Section
	notice        string
	setupCustom   bool
	selectable    []catalog.Capability
	components    []model.ComponentID
	plan          runtime.InstallPlan
	previewErr    error
	restorePaths  []string
	run           runtime.Run
	outcome       runtime.ActionResultMsg
	keymap        keys.KeyMap
	initial       initialSelection
	// prepare previews the plan of the opening choices, prepareID names the
	// running preview and cancelPrepare stops it; the flow waits for its plan
	// while cancelPrepare is set.
	prepare       tea.Cmd
	prepareID     uint64
	cancelPrepare context.CancelFunc
}

// initialSelection is the draft baseline for Dirty.
type initialSelection struct {
	components []model.ComponentID
}

// New creates an install flow for rootDir.
func New(rootDir string) Model {
	m := Model{rootDir: rootDir, keymap: keys.Default(), run: runtime.NewRun()}
	selectable, err := catalog.SelectableOrder()
	if err != nil {
		m.notice = fmt.Sprintf(texts.InstallCatalogUnavailableFmt, err)
		return m
	}
	m.selectable = selectable
	for _, capability := range selectable {
		m.components = append(m.components, capability.ID)
	}
	m.initial = initialSelection{components: slices.Clone(m.components)}
	recordErr := m.loadRecord()
	if !m.configuring && !openCodeOnPath() {
		m.notice = texts.OpenCodeNotFound
	}
	m.step = StepReview
	if recordErr != nil {
		// A record that no longer matches the catalog is shown, never replaced
		// by an empty selection; Personalize starts over from every component.
		m.previewErr = recordErr
	} else {
		// The flow opens on the prepared plan: review (or the files needing a
		// decision first) is the starting point, Personalize the way to change it.
		m.prepare = m.startPrepare()
	}
	m.cursor = m.cursorFor(m.step)
	return m
}

// loadRecord opens the flow on the installed record's choices, which become
// its baseline. With nothing recorded the flow keeps its components; a record
// that no longer matches the catalog is returned and its components are not
// taken.
func (m *Model) loadRecord() error {
	installed, err := setup.LoadInstalledConfig(m.rootDir)
	if err != nil {
		return nil
	}
	m.configuring, m.setupCustom = true, true
	components, err := setup.ValidateComponents(installed.Components)
	if err != nil {
		return fmt.Errorf(texts.InstalledComponentsErrFmt, err)
	}
	m.components = components
	m.initial = initialSelection{components: slices.Clone(components)}
	return nil
}

// NewUpgrade creates the upgrade flow: the configuration flow over the
// recorded choices, reviewed and committed as one upgrade.
func NewUpgrade(rootDir string) Model {
	m := New(rootDir)
	m.upgrading, m.upgradeFrom = true, setup.InstalledVersion(rootDir)
	m.cursor = m.cursorFor(m.step)
	return m
}

// Init previews the plan the flow opens on; an unreadable installed record
// has none to preview.
func (m Model) Init() tea.Cmd { return m.prepare }

// Run exposes the flow's action state so the shell gates quit and cancel.
func (m Model) Run() runtime.Run { return m.run }

// Step returns the visible screen.
func (m Model) Step() Step { return m.step }

// Dirty reports unapplied selections that differ from the flow's baseline.
func (m Model) Dirty() bool {
	if m.step == StepResult || m.run.Busy() {
		return false
	}
	return !sameSet(m.components, m.initial.components) || len(m.restorePaths) > 0
}

// sameSet ignores order.
func sameSet[T comparable](left, right []T) bool {
	if len(left) != len(right) {
		return false
	}
	for _, item := range left {
		if !slices.Contains(right, item) {
			return false
		}
	}
	return true
}

// Update advances the flow or emits an install action from the review.
func (m Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if run, cmd, handled := m.run.Handle(message); handled {
		m.run = run
		return m, cmd
	}
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = message.Width, message.Height
	case planMsg:
		if m.preparing() && message.id == m.prepareID {
			m.plan, m.previewErr = message.plan, message.err
			return m.apply(eventPlanned)
		}
	case runtime.ActionResultMsg:
		if message, ok := m.run.Result(message); ok {
			m.outcome = message
			return m.apply(ui.EventResult)
		}
	case tea.KeyPressMsg:
		return m.key(message)
	}
	return m, nil
}

// key handles same-screen interaction and maps Confirm and Back to table events.
func (m Model) key(message tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.run.Busy() {
		return m, nil
	}
	if m.preparing() {
		// No plan to act on yet: Back leaves, and the preview stops unless the
		// guard keeps unapplied choices open.
		if m.keymap.Back.Matches(message) {
			if !m.Dirty() {
				m.Stop()
			}
			return m, ui.Back
		}
		return m, nil
	}
	if m.scrollKey(message) {
		return m, nil
	}
	return m.actionKey(message)
}

func (m *Model) scrollKey(message tea.KeyPressMsg) bool {
	scroll, ok := ui.Scroll(m.scroll, m.height, message.String())
	if ok {
		m.scroll = scroll
	}
	return ok
}

func (m Model) actionKey(message tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.step == StepConflicts && m.keymap.Confirm.Matches(message) {
		// PR-UX-15: Enter records the file's choice and moves to the next
		// file; on the last one it advances, unless a kept file cannot work.
		m.choose()
		file, _ := m.focusedConflict()
		if file+1 < len(m.decisions()) {
			next := choiceKeep
			if slices.Contains(m.restorePaths, m.decisions()[file+1].Path) {
				next = choiceRestore
			}
			m.cursor = conflictRow(file+1, next)
			return m, nil
		}
		return m.confirm()
	}
	if m.step == StepReview || m.step == StepResult {
		if ui.Nudge(&m.cursor, m.rows(), m.keymap.Left, m.keymap.Right, message) {
			return m, nil
		}
		switch {
		case m.keymap.Confirm.Matches(message):
			return m.confirm()
		case m.keymap.Back.Matches(message):
			return m.back()
		default:
			return m, nil
		}
	}
	if m.keymap.Toggle.Matches(message) {
		return m.toggleKey()
	}
	switch {
	case m.keymap.Up.Matches(message):
		m.moveCursor(-1)
	case m.keymap.Down.Matches(message):
		m.moveCursor(1)
	case m.keymap.Confirm.Matches(message):
		return m.confirm()
	case m.keymap.Back.Matches(message):
		return m.back()
	}
	return m, nil
}

func (m Model) toggleKey() (tea.Model, tea.Cmd) {
	if m.isChecklist() && m.focus == ui.SectionBody {
		m.toggle()
	}
	return m, nil
}

// isChecklist reports whether the step is a Space-toggled checklist.
func (m Model) isChecklist() bool {
	return m.step == StepComponents || m.step == StepConflicts
}

// rows returns the number of cursor positions: checklist rows, setup choices
// or the footer actions of review and result.
func (m Model) rows() int {
	switch m.step {
	case StepComponents:
		return m.customChoiceRows()
	case StepConflicts:
		return len(choiceLabels) * len(m.decisions())
	case StepReview:
		return len(m.reviewActions())
	case StepResult:
		return len(m.resultActions())
	}
	return 0
}

// moveCursor moves the cursor within the step's rows.
func (m *Model) moveCursor(delta int) {
	rows := m.rows()
	if rows > 0 {
		m.cursor = ui.MoveCursor(m.cursor, rows, delta)
	}
}

// toggle clones before ui.Toggle.
func (m *Model) toggle() {
	if m.step == StepComponents && m.cursor < len(m.selectable) {
		m.components = ui.Toggle(slices.Clone(m.components), m.selectable[m.cursor].ID)
	}
}

// focusedConflict splits the cursor into the conflicting file and the choice
// under it.
func (m Model) focusedConflict() (file int, focused choice) {
	return m.cursor / len(choiceLabels), choice(m.cursor % len(choiceLabels))
}

// conflictRow is the cursor row of a file's choice.
func conflictRow(file int, focused choice) int { return file*len(choiceLabels) + int(focused) }

// choose applies the focused single-selector row.
func (m *Model) choose() {
	decisions := m.decisions()
	file, focused := m.focusedConflict()
	if file >= len(decisions) {
		return
	}
	path := decisions[file].Path
	m.restorePaths = slices.DeleteFunc(slices.Clone(m.restorePaths), func(p string) bool { return p == path })
	if focused == choiceRestore {
		m.restorePaths = append(m.restorePaths, path)
	}
}

// decisions are the conflicts the user must resolve, skipping files
// unrelated to the operation or already accepted unchanged.
func (m Model) decisions() []setup.ConflictEntry {
	return slices.DeleteFunc(slices.Clone(m.plan.Conflicts), func(c setup.ConflictEntry) bool {
		return c.Impact == setup.ImpactUnrelated || c.Accepted
	})
}

// keptConflicts are the conflicts whose on-disk version the operation keeps.
func (m Model) keptConflicts() []setup.ConflictEntry {
	return slices.DeleteFunc(slices.Clone(m.plan.Conflicts), func(c setup.ConflictEntry) bool { return slices.Contains(m.restorePaths, c.Path) })
}

// blocked returns the first conflict whose current choice cannot proceed: a
// kept file that cannot work with the operation, or a file selected for
// replacement that cannot be replaced.
func (m Model) blocked() (setup.ConflictEntry, bool) {
	for _, conflict := range m.keptConflicts() {
		if conflict.Impact == setup.ImpactIncompatible {
			return conflict, true
		}
	}
	for _, conflict := range m.plan.Conflicts {
		if conflict.ReplaceErr != model.Empty && slices.Contains(m.restorePaths, conflict.Path) {
			return conflict, true
		}
	}
	return setup.ConflictEntry{}, false
}

// kept reports whether path is a conflict whose on-disk version is kept.
func (m Model) kept(path string) bool {
	return slices.ContainsFunc(m.keptConflicts(), func(c setup.ConflictEntry) bool { return c.Path == path })
}

// uncertainKept are the kept files whose capability Takt cannot guarantee.
func (m Model) uncertainKept() []setup.ConflictEntry {
	return slices.DeleteFunc(m.keptConflicts(), func(c setup.ConflictEntry) bool { return c.Impact != setup.ImpactUncertain })
}

// eventPlanned delivers the plan the flow waited for; the flow waits on the review.
const eventPlanned ui.Event = "planned"

// installTransitions declares every screen transition of the install flow;
// toggling and cursor movement stay outside it.
func installTransitions() ui.Table[Step, Model] {
	return ui.Table[Step, Model]{
		{From: StepComponents, Event: ui.EventConfirm}: func(m *Model) (Step, tea.Cmd) {
			return StepReview, m.startPrepare()
		},
		{From: StepReview, Event: eventPlanned}:       installPlanned,
		{From: StepConflicts, Event: ui.EventConfirm}: installConflictsConfirm,
		{From: StepReview, Event: ui.EventConfirm}:    installReviewConfirm,
		{From: StepReview, Event: ui.EventResult}: func(m *Model) (Step, tea.Cmd) {
			m.run = m.run.End()
			return StepResult, nil
		},
		{From: StepResult, Event: ui.EventConfirm}: installResultConfirm,
		// Back from the checklist returns to review with the choices kept.
		{From: StepComponents, Event: ui.EventBack}: func(m *Model) (Step, tea.Cmd) {
			return StepReview, m.startPrepare()
		},
		{From: StepConflicts, Event: ui.EventBack}: installConflictsBack,
		{From: StepReview, Event: ui.EventBack}:    installReviewBack,
		{From: StepResult, Event: ui.EventBack}: func(m *Model) (Step, tea.Cmd) {
			return StepResult, func() tea.Msg { return ui.BackMsg{} }
		},
	}
}

func installConflictsConfirm(m *Model) (Step, tea.Cmd) {
	if _, blocked := m.blocked(); blocked {
		return StepConflicts, nil
	}
	return StepReview, nil
}

// installReviewConfirm commits the review: Retry resolves the plan again, Personalize opens the
// checklist, and the operation starts otherwise.
func installReviewConfirm(m *Model) (Step, tea.Cmd) {
	switch m.reviewActions()[m.cursor] {
	case actionRetry:
		// The recorded choices are read again: a record still unreadable stays
		// reported instead of upgrading every component.
		if err := m.loadRecord(); err != nil {
			m.previewErr = err
			return StepReview, nil
		}
		return StepReview, m.startPrepare()
	case actionPersonalize:
		m.setupCustom = true
		return StepComponents, nil
	case actionInstall, actionApply, actionUpgrade:
		return StepReview, m.start()
	case actionReview, actionKeep, actionAssign, actionMenu, actionQuit:
		// Result-screen actions: reviewActions never lists them.
	}
	return StepReview, nil
}
func installResultConfirm(m *Model) (Step, tea.Cmd) {
	switch m.resultActions()[m.cursor] {
	case actionRetry, actionReview:
		return StepReview, m.startPrepare()
	case actionAssign:
		return StepResult, func() tea.Msg { return OpenModelsMsg{} }
	case actionMenu, actionKeep:
		return StepResult, func() tea.Msg { return ui.BackMsg{} }
	case actionQuit:
		return StepResult, tea.Quit
	case actionPersonalize, actionInstall, actionApply, actionUpgrade:
		// Review actions: resultActions never lists them.
	}
	return StepResult, nil
}
func installReviewBack(m *Model) (Step, tea.Cmd) {
	if len(m.decisions()) > 0 && m.previewErr == nil {
		return StepConflicts, nil
	}
	return StepReview, func() tea.Msg { return ui.BackMsg{} }
}

// installConflictsBack returns to the checklist when Personalize led here,
// otherwise leaves the flow: conflicts are then its first step.
func installConflictsBack(m *Model) (Step, tea.Cmd) {
	if m.setupCustom && !m.configuring && !m.upgrading {
		return StepComponents, nil
	}
	return StepConflicts, func() tea.Msg { return ui.BackMsg{} }
}

// confirm advances the flow for the confirm action.
func (m Model) confirm() (tea.Model, tea.Cmd) { return m.apply(ui.EventConfirm) }

// back moves the flow back one step.
func (m Model) back() (tea.Model, tea.Cmd) { return m.apply(ui.EventBack) }

// apply runs one table rule and, on a step change, places the cursor on the
// step's current value: the chosen setup mode, or the review's commit action.
func (m Model) apply(event ui.Event) (tea.Model, tea.Cmd) {
	previous := m.step
	next, cmd := installTransitions().Apply(&m, m.step, event)
	if next != previous {
		m.step, m.scroll, m.focus = next, 0, ui.SectionBody
		m.cursor = m.cursorFor(next)
	}
	return m, cmd
}

// cursorFor places the cursor on a step's current value when it is entered:
// the review's commit action, or the first row elsewhere.
func (m Model) cursorFor(step Step) int {
	if step == StepReview {
		return len(m.reviewActions()) - 1
	}
	return 0
}

// startPrepare asks for the plan of the current choices without changing
// anything; it arrives as a planMsg, and a plan still being prepared is
// dropped.
func (m *Model) startPrepare() tea.Cmd {
	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	id := runtime.NextID()
	m.prepareID, m.cancelPrepare = id, cancel
	request := runtime.PreviewRequest{Action: runtime.ActionInstall, RootDir: m.rootDir, Components: m.componentNames()}
	return func() tea.Msg {
		plan, err := runtime.PreviewPlan(ctx, request)
		return planMsg{id: id, plan: plan, err: err}
	}
}

// Stop cancels the preview still preparing the plan.
func (m Model) Stop() {
	if m.preparing() {
		m.cancelPrepare()
	}
}

// preparing reports that the flow waits for its plan.
func (m Model) preparing() bool { return m.cancelPrepare != nil }

// installPlanned takes the plan the flow waited for: the files needing a
// decision come first, the review otherwise.
func installPlanned(m *Model) (Step, tea.Cmd) {
	m.cancelPrepare()
	m.cancelPrepare = nil
	decisions := m.decisions()
	m.restorePaths = slices.DeleteFunc(slices.Clone(m.restorePaths), func(path string) bool {
		return !slices.ContainsFunc(decisions, func(c setup.ConflictEntry) bool { return c.Path == path })
	})
	next := StepReview
	if m.previewErr == nil && len(decisions) > 0 {
		next = StepConflicts
	}
	m.scroll, m.focus, m.cursor = 0, ui.SectionBody, m.cursorFor(next)
	return next, nil
}

// start emits the install request once.
func (m *Model) start() tea.Cmd {
	request := runtime.ActionRequest{
		ID:         runtime.NextID(),
		Action:     runtime.ActionInstall,
		RootDir:    m.rootDir,
		Components: m.componentNames(),
	}
	for _, conflict := range m.keptConflicts() {
		request.PreservePaths = append(request.PreservePaths, conflict.Path)
	}
	for _, conflict := range m.uncertainKept() {
		request.AcceptedRisks = append(request.AcceptedRisks, setup.RiskAcceptance{Path: conflict.Path, SHA256: conflict.SHA256, Impact: conflict.Impact})
	}
	m.run = m.run.Start(request)
	return func() tea.Msg { return request }
}

// reviewActions lists the review screen's commit actions in order.
func (m Model) reviewActions() []action {
	if m.upgrading {
		// Choices are the recorded ones: an upgrade never personalizes.
		if m.previewErr != nil {
			return []action{actionRetry}
		}
		return []action{actionUpgrade}
	}
	if m.previewErr != nil {
		return []action{actionPersonalize}
	}
	if m.configuring {
		return []action{actionPersonalize, actionApply}
	}
	return []action{actionPersonalize, actionInstall}
}

// resultActions lists the result screen's actions for the current outcome.
func (m Model) resultActions() []action {
	if m.outcome.Err != nil {
		return []action{actionRetry, actionMenu, actionQuit}
	}
	// No rollback exists: a stop offers keeping the current state or a fresh
	// review of the actual files.
	if m.outcome.Result.Partial() {
		return []action{actionReview, actionKeep, actionQuit}
	}
	if m.outcome.Result.Cancelled() {
		return []action{actionReview, actionMenu, actionQuit}
	}
	return []action{actionAssign, actionMenu, actionQuit}
}

// componentNames returns the selected component names.
func (m Model) componentNames() []string {
	names := []string{}
	for _, c := range m.selectable {
		if !m.setupCustom || slices.Contains(m.components, c.ID) {
			names = append(names, string(c.ID))
		}
	}
	return names
}

// customChoiceRows counts the component checklist rows.
func (m Model) customChoiceRows() int {
	return len(m.selectable)
}

// Header identifies the task and current step for the stable header region.
func (m Model) Header() ui.Header {
	task := texts.MenuInstall
	switch {
	case m.upgrading:
		task = texts.MenuUpgrade
	case m.configuring:
		task = texts.MenuConfigure
	}
	step := map[Step]string{StepComponents: texts.StepComponents, StepConflicts: texts.StepExisting, StepReview: texts.StepReview, StepResult: texts.StepResult}[m.step]
	if m.run.Busy() {
		step = map[bool]string{false: texts.StepInstalling, true: texts.StepApplying}[m.configuring]
	}
	return ui.Header{Task: task, Step: step}
}

// View renders the current screen with a visible step and keyboard guidance.
func (m Model) View() tea.View {
	frame := ui.Frame{Header: m.Header(), Width: m.width, Height: m.height, Scroll: m.scroll}
	switch {
	case m.preparing():
		frame.Body = theme.Caption.Render(texts.InstallPreparing + theme.Icon.Ellipsis)
	case m.run.Busy():
		operation := map[bool]string{false: texts.BusyInstallation, true: texts.BusyConfiguration}[m.configuring]
		if m.upgrading {
			operation = texts.BusyUpgrade
		}
		frame.Body, frame.Footer = m.run.BusyView(operation)
	case m.step == StepConflicts:
		frame.Body = m.conflictsBody()
	case m.step == StepComponents:
		frame.Body = m.componentsBody()
	case m.step == StepReview:
		actions := m.reviewActions()
		frame.Body, frame.Footer = m.reviewBody(), ui.FooterActions(ui.ActionsOf(actionLabels, actions...), m.cursor, true)
	case m.step == StepResult:
		frame.Body, frame.Footer = m.resultBody(), ui.FooterActions(ui.ActionsOf(actionLabels, m.resultActions()...), m.cursor, true)
	}
	return tea.NewView(ui.Shell(frame))
}

// componentsBody renders the optional component checklist.
func (m Model) componentsBody() string {
	items := make([]ui.Item, 0, len(m.selectable)+1)
	for _, capability := range m.selectable {
		items = append(items, ui.Item{Label: capability.Name, Description: capability.Description, Checked: slices.Contains(m.components, capability.ID)})
	}
	return theme.Label.Render(texts.ComponentsIntro) + theme.Paragraph +
		ui.CheckList(items, m.cursor, m.focus == ui.SectionBody)
}

// conflictSources explains where each conflicting file came from.
var conflictSources = map[setup.Reason]string{
	setup.ReasonPreExisting: texts.ConflictPreexisting,
	setup.ReasonUserEdited:  texts.ConflictEdited,
	setup.ReasonMissing:     texts.ConflictMissing,
}

// conflictsBody explains each undecided file and offers its keep/restore
// choice; decided files are listed once, collapsed.
func (m Model) conflictsBody() string {
	var b strings.Builder
	b.WriteString(theme.Label.Render(texts.ConflictsIntro) + model.Newline)
	for index, conflict := range m.decisions() {
		b.WriteString(m.conflictLines(index, conflict))
	}
	var accepted, unrelated []string
	for _, conflict := range m.plan.Conflicts {
		switch {
		case conflict.Impact == setup.ImpactUnrelated:
			unrelated = append(unrelated, conflict.Path)
		case conflict.Accepted:
			accepted = append(accepted, fmt.Sprintf(texts.AcceptedConflictFmt, conflict.Path, conflict.Affects))
		}
	}
	if len(accepted) > 0 {
		b.WriteString(model.Newline + ui.TitledList(texts.PreviouslyKeptTitle, accepted) + theme.Paragraph)
	}
	if len(unrelated) > 0 {
		b.WriteString(model.Newline + ui.TitledList(texts.NotAffectedTitle, unrelated) + theme.Paragraph)
	}
	// A conflict whose current choice cannot proceed holds the flow here; say why.
	if conflict, blocked := m.blocked(); blocked {
		if conflict.ReplaceErr != model.Empty && slices.Contains(m.restorePaths, conflict.Path) {
			b.WriteString(model.Newline + theme.DangerText.Render(fmt.Sprintf(texts.LabelDetailFmt, conflict.Path, conflict.ReplaceErr)))
		} else {
			b.WriteString(model.Newline + theme.DangerText.Render(fmt.Sprintf(texts.KeepCannotWorkFmt, conflict.Path, conflict.Alternative)))
		}
	}
	return b.String()
}

// conflictIndent sets a file's details under its path.
const conflictIndent = theme.Indent

func (m Model) conflictLines(index int, conflict setup.ConflictEntry) string {
	text := model.Newline + theme.Strong.Render(conflict.Path) + model.Newline + theme.Label.Render(conflictIndent+texts.ConflictSource+conflictSources[conflict.Reason]) + model.Newline + theme.Label.Render(conflictIndent+texts.ConflictAffects+conflict.Affects) + model.Newline
	if conflict.Impact == setup.ImpactIncompatible {
		text += theme.DangerText.Render(conflictIndent+texts.ConflictKnown+conflict.Consequence) + model.Newline + theme.Label.Render(conflictIndent+texts.ConflictAlternative+conflict.Alternative) + model.Newline
	} else {
		text += theme.WarningText.Render(conflictIndent+texts.ConflictUncertain+conflict.Consequence) + model.Newline + theme.Label.Render(conflictIndent+texts.ConflictRecommend) + model.Newline
	}
	cursor := -1
	if file, focused := m.focusedConflict(); file == index {
		cursor = int(focused)
	}
	chosen := choiceKeep
	if slices.Contains(m.restorePaths, conflict.Path) {
		chosen = choiceRestore
	}
	return text + ui.Selector(choiceLabels, cursor, int(chosen), cursor >= 0)
}

// reviewBody states what the install sets up in the user's terms (agents,
// skills, MCP servers, integrations) and which of their files it touches, as
// a title and two groups; an unresolvable plan offers no commit action.
func (m Model) reviewBody() string {
	if m.previewErr != nil {
		return m.reviewError()
	}
	var b strings.Builder
	if m.notice != model.Empty {
		b.WriteString(ui.Status(ui.StateWarning, m.notice) + theme.Paragraph)
	}
	added := len(slices.DeleteFunc(slices.Clone(m.plan.Add), m.kept))
	// A kept JSON config still changes when the rest of Takt's fields apply.
	updated := len(slices.DeleteFunc(slices.Clone(m.plan.Modify), m.kept)) + len(slices.DeleteFunc(slices.Clone(m.plan.KeptModify), func(path string) bool { return !m.kept(path) }))
	if added+updated == 0 {
		b.WriteString(theme.Label.Render(texts.NothingToChange) + theme.Paragraph)
	}
	titleFmt := texts.ReviewInstallFmt
	if m.configuring {
		titleFmt = texts.ReviewApplyFmt
	}
	b.WriteString(theme.Title.Render(fmt.Sprintf(titleFmt, model.HomePrefix+model.OpenCodeConfigDir)) + model.Newline + theme.Caption.Render(texts.ReviewScope) + theme.Paragraph)
	var groups []string
	if installs := m.installRows(); len(installs) > 0 {
		groups = append(groups, ui.Group(texts.GroupInstalls, installs))
	}
	if disk := m.diskRows(added, updated); len(disk) > 0 {
		groups = append(groups, ui.Group(texts.GroupDisk, disk))
	}
	b.WriteString(strings.Join(groups, model.Newline))
	return b.String()
}

// installRows counts what the install sets up, numbers aligned on their last
// digit, with names and model groups as muted details; zero counts are
// omitted.
func (m Model) installRows() []ui.Row {
	summary := m.plan.Summary
	agents := len(summary.Agents)
	width := len(fmt.Sprint(max(agents, summary.Skills, len(summary.MCPServers), len(summary.Integrations))))
	var rows []ui.Row
	if agents > 0 {
		rows = agentRows(summary.Agents, width)
	}
	if summary.Skills > 0 {
		rows = append(rows, ui.Row{Lead: counted(summary.Skills, width, texts.SkillOne, texts.SkillManyFmt)})
	}
	if len(summary.MCPServers) > 0 {
		rows = append(rows, ui.Row{
			Lead:   counted(len(summary.MCPServers), width, texts.MCPServerOne, texts.MCPServerManyFmt),
			Detail: strings.Join(summary.MCPServers, theme.Icon.Separator),
		})
	}
	if len(summary.Integrations) > 0 {
		rows = append(rows, ui.Row{
			Lead:   counted(len(summary.Integrations), width, texts.IntegrationOne, texts.IntegrationManyFmt),
			Detail: strings.Join(summary.Integrations, theme.Icon.Separator),
		})
	}
	return rows
}

// agentRows counts the agents by role and groups them by the model they run
// on, one continuation row per model.
func agentRows(agents []lifecycle.AgentModel, width int) []ui.Row {
	orchestrators, byModel := 0, map[string]int{}
	for _, agent := range agents {
		if agent.Role == model.RoleOrchestrator {
			orchestrators++
		}
		byModel[agent.Model]++
	}
	rows := []ui.Row{{
		Lead:   counted(len(agents), width, texts.AgentOne, texts.AgentManyFmt),
		Detail: fmt.Sprintf(texts.AgentRolesFmt, orchestrators, theme.Icon.Separator, len(agents)-orchestrators),
	}}
	models := slices.SortedFunc(maps.Keys(byModel), func(a, b string) int {
		return cmp.Or(byModel[b]-byModel[a], strings.Compare(a, b))
	})
	for _, name := range models {
		label := name
		if label == model.Empty {
			label = texts.InheritedModel
		}
		detail := fmt.Sprintf(texts.AgentModelsFmt, byModel[name], label)
		if len(models) == 1 {
			detail = fmt.Sprintf(texts.AgentModelsAllFmt, label)
		}
		rows = append(rows, ui.Row{Detail: detail})
	}
	return rows
}

// diskRows states the file counts, then each of the user's configuration
// files the install touches, then what stays as it is, is left out, or is
// uncertain; each optional part appears only with content.
func (m Model) diskRows(added, updated int) []ui.Row {
	var rows []ui.Row
	var counts []string
	if added > 0 {
		counts = append(counts, counted(added, 0, texts.NewFileOne, texts.NewFileManyFmt))
	}
	if updated > 0 {
		counts = append(counts, fmt.Sprintf(texts.UpdatedCountFmt, updated))
	}
	if len(counts) > 0 {
		rows = append(rows, ui.Row{Lead: strings.Join(counts, theme.Icon.Separator)})
	}
	for _, config := range m.configChanges() {
		rows = append(rows, ui.Row{Lead: path.Base(config.path), Detail: config.note})
	}
	rows = append(rows, labeledRows(texts.FieldKept, m.preserveLines())...)
	rows = append(rows, labeledRows(texts.FieldNotInstalled, m.removalLines())...)
	return append(rows, labeledRows(texts.FieldUncertain, m.uncertainLines())...)
}

// counted states n in proper number, padded to width digits so a column of
// counts aligns on its last digit.
func counted(n, width int, one, manyFmt string) string {
	return strings.Repeat(model.Space, max(0, width-len(strconv.Itoa(n)))) + ui.Plural(n, one, manyFmt)
}

// labeledRows puts label as the lead of the first line and continues the
// rest under it.
func labeledRows(label string, lines []string) []ui.Row {
	rows := make([]ui.Row, len(lines))
	for index, line := range lines {
		rows[index] = ui.Row{Detail: line}
	}
	if len(rows) > 0 {
		rows[0].Lead = label
	}
	return rows
}

// configChange is one of the user's configuration files the install
// changes, and whether their own settings survive.
type configChange struct {
	path, note string
}

// configChanges lists the user's configuration files the install changes,
// skipping the ones kept as they are; a kept JSON config still changes when
// the rest of Takt's fields apply around the user's.
func (m Model) configChanges() []configChange {
	var changes []configChange
	for _, config := range m.plan.Summary.Configs {
		kept := m.kept(config.Path)
		if kept && !slices.Contains(m.plan.KeptModify, config.Path) {
			continue
		}
		note := texts.ConfigUpdated
		switch {
		case kept:
			note = texts.ConfigMerged
		case slices.Contains(m.restorePaths, config.Path):
			note = texts.ReplacesYoursNote
		case config.Merged:
			note = texts.ConfigMerged
		}
		changes = append(changes, configChange{path: config.Path, note: note})
	}
	return changes
}

func (m Model) reviewError() string {
	return ui.Status(ui.StateFailed, texts.CannotPrepareIntro+m.previewErr.Error()) + theme.Paragraph + theme.Label.Render(texts.NothingChangedRetry)
}

func (m Model) removalLines() []string {
	lines := make([]string, len(m.plan.Removals))
	for index, removal := range m.plan.Removals {
		lines[index] = fmt.Sprintf(texts.RemovalFmt, removal.Component, removal.Reason)
	}
	return lines
}

// preserveLines lists the files left as they are, and why.
func (m Model) preserveLines() []string {
	var preserve []string
	for _, conflict := range m.keptConflicts() {
		note := texts.YourVersionKept
		switch {
		case conflict.Impact == setup.ImpactUnrelated:
			note = texts.NotAffectedNote
		case conflict.Accepted:
			note = texts.PreviouslyKeptNote
		}
		preserve = append(preserve, conflict.Path+note)
	}
	return preserve
}

func (m Model) uncertainLines() []string {
	uncertain := m.uncertainKept()
	lines := make([]string, len(uncertain))
	for index, conflict := range uncertain {
		lines[index] = conflict.Consequence
	}
	return lines
}

// resultBody reports what happened, what changed, availability, and when
// changes take effect, in that order.
func (m Model) resultBody() string {
	if err := m.outcome.Err; err != nil {
		return m.resultError(err)
	}
	if m.outcome.Result.Cancelled() {
		return runtime.CancelledBody(m.outcome.Result) + theme.Paragraph + theme.Label.Render(texts.ReviewAgainNote)
	}
	return m.resultSuccess()
}

// resultError reports a failed operation with the retry note that fits it.
func (m Model) resultError(err error) string {
	retry := texts.RetryInstall
	switch {
	case m.upgrading:
		retry = texts.RetryUpgrade
	case m.configuring:
		retry = texts.RetryApply
	}
	result := m.outcome.Result
	body := ui.Status(ui.StateFailed, err.Error())
	// Work committed before the failure stays on disk: name what it changed,
	// what it left unfinished and where the replaced content went.
	if len(result.Changed) > 0 {
		body += theme.Paragraph + ui.TitledList(texts.OutcomeAppliedHead, result.Changed)
	}
	if len(result.Incomplete) > 0 {
		body += theme.Paragraph + ui.TitledList(texts.IncompleteWorkTitle, result.Incomplete)
	}
	if note := runtime.BackedUpNote(result); note != model.Empty {
		body += theme.Paragraph + note
	}
	return body + theme.Paragraph + theme.Label.Render(retry)
}

// resultSuccess reports a completed operation: what it set up, what it kept, and what to check
// next.
func (m Model) resultSuccess() string {
	harness := texts.OpenCodeLabel
	var b strings.Builder
	message := fmt.Sprintf(texts.InstalledForFmt, harness)
	switch {
	case m.upgrading:
		message = fmt.Sprintf(texts.UpgradedFmt, m.upgradeFrom, setup.BuildVersion)
	case m.configuring:
		message = fmt.Sprintf(texts.UpdatedForFmt, harness)
	}
	b.WriteString(ui.Status(ui.StateSuccess, message) + model.Newline)
	if note := runtime.LateCancelNote(m.outcome.Result); note != model.Empty {
		b.WriteString(note + model.Newline)
	}
	result := m.outcome.Result
	counts := fmt.Sprintf(texts.FilesChangedFmt, len(result.Changed), len(result.Unchanged))
	if len(result.Uninstall.Preserved) > 0 {
		counts += fmt.Sprintf(texts.PreservedFmt, len(result.Uninstall.Preserved))
	}
	b.WriteString(theme.Label.Render(counts+texts.SentenceEnd) + theme.Paragraph)
	// A replacement is never silent: earlier content, including an edit made
	// after the plan was reviewed, is named with where its copy is.
	if note := runtime.BackedUpNote(result); note != model.Empty {
		b.WriteString(note + theme.Paragraph)
	}
	if result.Verify != nil {
		b.WriteString(ui.Verification(*result.Verify) + theme.Paragraph)
	}
	if result.Verify == nil {
		b.WriteString(ui.Status(ui.StateWarning, texts.NotReady) + theme.Paragraph)
	}
	if len(result.Incomplete) > 0 {
		b.WriteString(ui.Status(ui.StateWarning, texts.IncompleteWorkIntro) + model.Newline)
		b.WriteString(theme.Title.Render(texts.IncompleteWorkTitle))
		for _, item := range result.Incomplete {
			b.WriteString(theme.IndentedLine + theme.Label.Render(item))
		}
		b.WriteString(theme.Paragraph)
	}
	// Kept drift is a functional warning, never an operation failure.
	if uncertain := m.uncertainKept(); len(uncertain) > 0 {
		names := make([]string, len(uncertain))
		for index, conflict := range uncertain {
			names[index] = conflict.Affects
		}
		b.WriteString(ui.Status(ui.StateWarning, fmt.Sprintf(texts.CannotGuaranteeFmt, strings.Join(names, model.ListSeparator))) + model.Newline)
		b.WriteString(theme.Label.Render(texts.UseDrift) + theme.Paragraph)
	}
	// A completed reload already applied the changes; only otherwise do they
	// wait for OpenCode's next start (PR-UX-24).
	if !result.ReloadAttempted || result.ReloadError != nil {
		b.WriteString(theme.Label.Render(fmt.Sprintf(texts.TakeEffectFmt, harness)))
	}
	return strings.TrimRight(b.String(), model.Newline)
}
