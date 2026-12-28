// Package uninstall provides the target-scoped managed-file uninstall screen.
package uninstall

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	domain "github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// State identifies the visible uninstall step.
type State int

// States are the uninstall flow's screens, in walk order.
const (
	// StateModified asks what to do with each externally modified managed
	// file. Skipped when the preview finds none.
	StateModified State = iota
	// StateMemory asks whether to retain the memory before it is deleted.
	// Retain is preselected: the safe default.
	StateMemory
	// StateReview is the commitment point: scope, removals, kept content and
	// the Uninstall action. There is no second confirmation.
	StateReview
	// StateResult is the post-uninstall result screen.
	StateResult
	// StateNotInstalled short-circuits the flow: there is nothing to
	// uninstall.
	StateNotInstalled
)

// action is a footer action of the review, result and not-installed screens;
// Enter decides by the action, the label is only what it shows.
type action int

const (
	// actionUninstall commits the reviewed uninstall.
	actionUninstall action = iota
	// actionBack returns to the memory question without uninstalling.
	actionBack
	// actionMenu returns to the menu.
	actionMenu
	// actionKeep leaves the current state after a partial result.
	actionKeep
	// actionQuit exits the program.
	actionQuit
)

var actionLabels = map[action]string{
	actionUninstall: texts.ActionUninstall,
	actionBack:      texts.ActionBack,
	actionMenu:      texts.ActionBackToMenu,
	actionKeep:      texts.ActionKeepCurrent,
	actionQuit:      texts.ActionQuit,
}

// reviewActions are the review's footer actions, in order.
var reviewActions = []action{actionUninstall, actionBack}

// Choice indices follow their corresponding display lists.
const (
	choiceKeep = iota
	choiceRemove
)
const (
	memoryRetain = iota
	memoryDiscard
)

var modifiedChoices = []string{texts.KeepMine, texts.UninstallRemoveOpt}
var memoryChoices = []ui.Item{
	{Label: texts.MemoryRetain, Description: texts.MemoryRetainDesc},
	{Label: texts.MemoryDiscard, Description: texts.MemoryDiscardDesc},
}

// resultActions lists the result screen's footer actions: a stop that left
// changes applied offers keeping the current state instead of the menu.
func (model Model) resultActions() []action {
	if model.err == nil && model.result.Partial() {
		return []action{actionKeep, actionQuit}
	}
	return []action{actionMenu, actionQuit}
}

// Model owns only uninstall interaction state. It emits lifecycle action
// messages; runtime.Adapter owns the uninstall itself as one busy operation,
// including the retention handoff for modified files.
type Model struct {
	// RootDir is the installation directory the screen operates on.
	RootDir string

	// state is the visible uninstall step.
	state State
	// cursor is the focused row or footer action.
	cursor int
	// focus selects the checklist body or its footer action.
	focus ui.Section
	// modified lists the user-edited managed files of the preview.
	modified []string
	// decisions maps each decided path to true (keep) or false (remove).
	decisions map[string]bool
	// preview holds the planned removals the review shows.
	preview setup.UninstallResult
	// previewErr reports a plan that could not be prepared.
	previewErr error
	// memory is the StateMemory answer (memoryRetain or memoryDiscard); the
	// zero value is Retain, the safe default.
	memory int

	// run holds the in-flight uninstall request and its busy/cancel state.
	run runtime.Run
	// result carries the completed uninstall outcome.
	result runtime.ActionResult
	// err reports an uninstall that did not complete.
	err error

	// keymap is the shared navigation bindings.
	keymap keys.KeyMap
	// width and height size the rendered screen.
	width  int
	height int
}

// New creates an uninstall screen rooted at rootDir.
func New(rootDir string) Model {
	model := Model{RootDir: rootDir, keymap: keys.Default(), run: runtime.NewRun(), decisions: map[string]bool{}}
	if !setup.IsInstalled(rootDir) {
		model.state = StateNotInstalled
		return model
	}
	model.state = model.preparePreview()
	return model
}

// preparePreview plans the uninstall and returns the first screen: the
// modified-file questions when the preview found any, the memory question
// otherwise.
func (model *Model) preparePreview() State {
	model.preview, model.previewErr = lifecycle.PreviewUninstall(model.RootDir)
	if model.previewErr != nil {
		return StateMemory
	}
	for _, path := range model.preview.Preserved {
		if model.preview.PreservedReasons[path] == setup.ReasonUserEdited {
			model.modified = append(model.modified, path)
		}
	}
	if len(model.modified) > 0 {
		return StateModified
	}
	return StateMemory
}

// Init has no startup work.
func (Model) Init() tea.Cmd { return nil }

// Run exposes the flow's action state so the shell gates quit and cancel.
func (m Model) Run() runtime.Run { return m.run }

// State returns the visible uninstall step.
func (model Model) State() State { return model.state }

// Dirty reports answers that have not been applied yet.
func (model Model) Dirty() bool {
	if model.state == StateResult || model.state == StateNotInstalled {
		return false
	}
	return len(model.decisions) > 0 || model.memory != memoryRetain
}

// Update handles interaction and action results without performing lifecycle work.
func (model Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if run, cmd, handled := model.run.Handle(message); handled {
		model.run = run
		return model, cmd
	}
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		model.width, model.height = message.Width, message.Height
		return model, nil
	case runtime.ActionResultMsg:
		if message, ok := model.run.Result(message); ok {
			model.result, model.err = message.Result, message.Err
			return model.applyTransition(ui.EventResult)
		}
		return model, nil
	}

	return model.updateKey(message)
}

func (model Model) updateKey(message tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := message.(tea.KeyPressMsg)
	if !ok || model.run.Busy() {
		return model, nil
	}
	switch model.state {
	case StateNotInstalled:
		if model.keymap.Back.Matches(key) || model.keymap.Confirm.Matches(key) {
			return model.applyTransition(ui.EventBack)
		}
	case StateModified:
		return model.updateModified(key)
	case StateMemory:
		return model.updateMemory(key)
	case StateReview, StateResult:
		return model.updateActions(key)
	}
	return model, nil
}

// retentionChoices splits decided files into kept and removed paths.
func (model Model) retentionChoices() setup.RetentionChoices {
	choices := setup.RetentionChoices{}
	for _, path := range model.modified {
		keep, decided := model.decisions[path]
		switch {
		case !decided:
		case keep:
			choices.Keep = append(choices.Keep, path)
		default:
			choices.Remove = append(choices.Remove, path)
		}
	}
	return choices
}

// allDecided reports whether every modified file has a choice.
func (model Model) allDecided() bool {
	for _, path := range model.modified {
		if _, ok := model.decisions[path]; !ok {
			return false
		}
	}
	return true
}

// transitions is the uninstall flow's declarative screen-transition table:
// every (State, event) combination the flow accepts maps to one rule here.
func transitions() ui.Table[State, Model] {
	return ui.Table[State, Model]{
		{From: StateNotInstalled, Event: ui.EventBack}: func(model *Model) (State, tea.Cmd) {
			return StateNotInstalled, ui.Back
		},
		{From: StateNotInstalled, Event: ui.EventConfirm}: func(model *Model) (State, tea.Cmd) {
			return StateNotInstalled, ui.Back
		},
		{From: StateModified, Event: ui.EventConfirm}: func(model *Model) (State, tea.Cmd) {
			if !model.allDecided() {
				return StateModified, nil
			}
			model.cursor, model.focus = model.memory, ui.SectionBody
			return StateMemory, nil
		},
		{From: StateModified, Event: ui.EventBack}: func(model *Model) (State, tea.Cmd) {
			return StateModified, ui.Back
		},
		{From: StateMemory, Event: ui.EventConfirm}: func(model *Model) (State, tea.Cmd) {
			if model.previewErr != nil {
				return StateMemory, nil
			}
			// The destructive action is never the default: focus starts on Back.
			model.cursor, model.focus = slices.Index(reviewActions, actionBack), ui.SectionFooter
			return StateReview, nil
		},
		{From: StateMemory, Event: ui.EventBack}: func(model *Model) (State, tea.Cmd) {
			model.cursor, model.focus = 0, ui.SectionBody
			if len(model.modified) > 0 {
				return StateModified, nil
			}
			return StateMemory, ui.Back
		},
		{From: StateReview, Event: ui.EventConfirm}: uninstallReviewConfirm,
		{From: StateReview, Event: ui.EventBack}: func(model *Model) (State, tea.Cmd) {
			return model.reviewBack()
		},
		{From: StateReview, Event: ui.EventResult}: func(model *Model) (State, tea.Cmd) {
			model.run = model.run.End()
			model.cursor, model.focus = 0, ui.SectionFooter
			if model.err == nil && !model.result.Cancelled() {
				model.decisions = map[string]bool{}
				model.memory = memoryRetain
			}
			return StateResult, nil
		},
		{From: StateResult, Event: ui.EventConfirm}: uninstallResultConfirm,
		{From: StateResult, Event: ui.EventBack}: func(model *Model) (State, tea.Cmd) {
			return StateResult, ui.Back
		},
	}
}

func uninstallReviewConfirm(model *Model) (State, tea.Cmd) {
	if reviewActions[model.cursor] == actionBack {
		return model.reviewBack()
	}
	choices := model.retentionChoices()
	request := runtime.ActionRequest{ID: runtime.NextID(), Action: runtime.ActionUninstall, RootDir: model.RootDir, RetainPaths: choices.Keep, RemovePaths: choices.Remove, RetainMemory: model.memory == memoryRetain}
	model.run = model.run.Start(request)
	return StateReview, func() tea.Msg { return request }
}
func uninstallResultConfirm(model *Model) (State, tea.Cmd) {
	if model.resultActions()[model.cursor] == actionQuit {
		return StateResult, tea.Quit
	}
	return StateResult, ui.Back
}

// reviewBack returns to the memory question to fix answers.
func (model *Model) reviewBack() (State, tea.Cmd) {
	model.cursor, model.focus = 0, ui.SectionBody
	return StateMemory, nil
}

// applyTransition applies one table rule to move between screens.
func (model Model) applyTransition(event ui.Event) (tea.Model, tea.Cmd) {
	next, cmd := transitions().Apply(&model, model.state, event)
	model.state = next
	return model, cmd
}

// updateModified: each file has two rows (Keep my version, Remove). Enter
// records the focused row's choice and moves to the next undecided file; once
// every file is decided it advances (PR-UX-15: no Continue button).
func (model Model) updateModified(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	rows := len(modifiedChoices) * len(model.modified)
	switch {
	case model.keymap.Up.Matches(key):
		model.cursor = ui.MoveCursor(model.cursor, rows, -1)
	case model.keymap.Down.Matches(key):
		model.cursor = ui.MoveCursor(model.cursor, rows, 1)
	case model.keymap.Confirm.Matches(key):
		file := model.cursor / len(modifiedChoices)
		model.decisions[model.modified[file]] = model.cursor%len(modifiedChoices) == choiceKeep
		if next, ok := model.nextUndecided(file); ok {
			model.cursor = next * len(modifiedChoices)
			return model, nil
		}
		return model.applyTransition(ui.EventConfirm)
	case model.keymap.Back.Matches(key):
		return model.applyTransition(ui.EventBack)
	}
	return model, nil
}

// nextUndecided finds the first undecided file after from, wrapping around.
func (model Model) nextUndecided(from int) (int, bool) {
	for step := 1; step <= len(model.modified); step++ {
		index := (from + step) % len(model.modified)
		if _, decided := model.decisions[model.modified[index]]; !decided {
			return index, true
		}
	}
	return 0, false
}

// updateMemory: Retain is preselected (safe default); Enter chooses the
// focused answer and advances to review.
func (model Model) updateMemory(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case model.keymap.Up.Matches(key):
		model.cursor = ui.MoveCursor(model.cursor, len(memoryChoices), -1)
	case model.keymap.Down.Matches(key):
		model.cursor = ui.MoveCursor(model.cursor, len(memoryChoices), 1)
	case model.keymap.Confirm.Matches(key):
		model.memory = model.cursor
		return model.applyTransition(ui.EventConfirm)
	case model.keymap.Back.Matches(key):
		return model.applyTransition(ui.EventBack)
	}
	return model, nil
}

// updateActions drives footer-only screens (review, result).
func (model Model) updateActions(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	count := len(reviewActions)
	if model.state == StateResult {
		count = len(model.resultActions())
	}
	switch {
	case ui.Nudge(&model.cursor, count, model.keymap.Left, model.keymap.Right, key):
	case model.keymap.Confirm.Matches(key):
		return model.applyTransition(ui.EventConfirm)
	case model.keymap.Back.Matches(key):
		return model.applyTransition(ui.EventBack)
	}
	return model, nil
}

// Header identifies the flow and current step for the stable header region.
func (model Model) Header() ui.Header {
	header := ui.Header{Task: texts.MenuUninstall}
	switch model.state {
	case StateNotInstalled:
		// Nothing installed: no step to name.
	case StateModified:
		header.Step = texts.StepModifiedFiles
	case StateMemory:
		header.Step = texts.StepMemory
	case StateReview:
		header.Step = texts.StepReview
	case StateResult:
		header.Step = texts.StepResult
	}
	return header
}

// View renders the active uninstall step.
func (model Model) View() tea.View {
	frame := ui.Frame{Header: model.Header(), Width: model.width, Height: model.height}
	model.fillFrame(&frame)
	return tea.NewView(ui.Shell(frame))
}

func (model Model) fillFrame(frame *ui.Frame) {
	switch {
	case model.run.Busy():
		frame.Body, frame.Footer = model.run.BusyView(texts.UninstallBusy)
	case model.state == StateNotInstalled:
		frame.Body = theme.Label.Render(setup.NotInstalledMessage)
		frame.Footer = ui.FooterActions(ui.ActionsOf(actionLabels, actionMenu), 0, true)
	case model.state == StateModified:
		model.modifiedFrame(frame)
	case model.state == StateMemory:
		model.memoryFrame(frame)
	case model.state == StateReview:
		frame.Body = model.reviewBody()
		frame.Footer = model.reviewFooter()
	case model.state == StateResult:
		model.resultFrame(frame)
	}
}

func (model Model) modifiedFrame(frame *ui.Frame) {
	frame.Body = model.modifiedBody()
}

// memoryFrame asks the memory question; a plan that could not be prepared is
// reported here, and choosing does not advance until it can.
func (model Model) memoryFrame(frame *ui.Frame) {
	frame.Body = model.memoryBody()
	if model.previewErr != nil {
		frame.Body += theme.Paragraph + ui.Status(ui.StateFailed, texts.UninstallCannotPlan+model.previewErr.Error())
	}
}

func (model Model) resultFrame(frame *ui.Frame) {
	frame.Body = model.resultBody()
	frame.Footer = ui.FooterActions(ui.ActionsOf(actionLabels, model.resultActions()...), model.cursor, true)
}

// reviewFooter renders the review's actions, the uninstall as the destructive one.
func (model Model) reviewFooter() string {
	footer := ui.ActionsOf(actionLabels, reviewActions...)
	for index, chosen := range reviewActions {
		footer[index].Danger = chosen == actionUninstall
	}
	return ui.FooterActions(footer, model.cursor, true)
}

// modifiedBody renders each modified file with its keep/remove choice.
func (model Model) modifiedBody() string {
	var view strings.Builder
	view.WriteString(theme.Caption.Render(texts.UninstallModifiedIntro))
	view.WriteString(domain.Newline)
	for index, path := range model.modified {
		cursor := -1
		if model.cursor/len(modifiedChoices) == index {
			cursor = model.cursor % len(modifiedChoices)
		}
		chosen := -1
		if keep, decided := model.decisions[path]; decided {
			chosen = choiceRemove
			if keep {
				chosen = choiceKeep
			}
		}
		view.WriteString(domain.Newline + theme.Strong.Render(path) + domain.Newline)
		view.WriteString(ui.Selector(modifiedChoices, cursor, chosen, cursor >= 0))
	}
	view.WriteString(domain.Newline + theme.Caption.Render(texts.UninstallKeptMoveIntro+model.retainedHint()+texts.UninstallKeptMoveOutro))
	return view.String()
}

// retainedHint names the retention directory before its timestamp exists.
func (model Model) retainedHint() string {
	return filepath.Join(model.RootDir, setup.RetainedDirName, texts.UninstallRetainedStamp) + string(filepath.Separator)
}

// memoryBody asks the retention question: valuable data is asked
// about, never inferred from the uninstall request itself.
func (model Model) memoryBody() string {
	var view strings.Builder
	view.WriteString(theme.Caption.Render(texts.MemoryQuestion))
	view.WriteString(domain.Newline + ui.SelectorDescribed(memoryChoices, model.cursor, model.memory))
	return view.String()
}

// reviewBody shows scope, removals, kept content, and the Uninstall action.
func (model Model) reviewBody() string {
	choices := model.retentionChoices()
	var keptInPlace []string
	for _, path := range model.preview.Preserved {
		if _, decided := model.decisions[path]; !decided {
			keptInPlace = append(keptInPlace, path+texts.ReasonSep+preserveReasonLabel(model.preview.PreservedReasons[path]))
		}
	}
	removeCount := len(model.preview.Removed) + len(choices.Remove)

	var view strings.Builder
	view.WriteString(theme.Label.Render(fmt.Sprintf(texts.ScopeFmt, texts.OpenCodeLabel, theme.Icon.Separator)))
	view.WriteString(theme.Paragraph + ui.TitledList(fmt.Sprintf(texts.UninstallRemoveFmt, files(removeCount)),
		append(slices.Clone(model.preview.Removed), suffixed(choices.Remove, texts.ModifiedSuffix)...)))
	view.WriteString(domain.Newline + theme.Label.Render(texts.UninstallMemoryLine))
	model.reviewKeptSections(&view, keptInPlace, choices.Keep)
	if len(choices.Keep) > 0 || model.memory == memoryRetain {
		view.WriteString(theme.Paragraph + theme.Label.Render(texts.UninstallRetainedData+model.retainedHint()))
	}
	view.WriteString(theme.Paragraph + theme.WarningText.Render(texts.UninstallNoBackup))
	if model.memory == memoryRetain {
		view.WriteString(domain.Newline + theme.Caption.Render(texts.UninstallMemoryRetains))
	} else {
		view.WriteString(domain.Newline + theme.Caption.Render(texts.UninstallMemoryGoes))
	}
	return view.String()
}

func (model Model) reviewKeptSections(view *strings.Builder, keptInPlace, kept []string) {
	if len(model.preview.Restored) > 0 {
		view.WriteString(theme.Paragraph + ui.TitledList(texts.UninstallRestoreTitle, model.preview.Restored))
	}
	if len(keptInPlace) > 0 {
		view.WriteString(theme.Paragraph + ui.TitledList(texts.UninstallKeepInPlace, keptInPlace))
	}
	if len(kept) > 0 {
		view.WriteString(theme.Paragraph + ui.TitledList(texts.UninstallKeepMine, kept))
	}
}

// resultBody reports what was removed, restored, kept, or left incomplete.
func (model Model) resultBody() string {
	var view strings.Builder
	result := model.result
	if model.err == nil && result.Cancelled() {
		return runtime.CancelledBody(result) + theme.Paragraph + theme.Label.Render(texts.UninstallAgainNote)
	}
	if model.err != nil && len(result.Uninstall.Removed)+len(result.Uninstall.Restored)+len(result.Retained) == 0 {
		view.WriteString(ui.Status(ui.StateFailed, texts.UninstallFailedIntro+model.err.Error()))
		return view.String()
	}

	// Work done before a failure is still reported, with the failure as
	// incomplete cleanup.
	incomplete := make([]string, 0, len(result.Uninstall.Incomplete)+1)
	for _, item := range result.Uninstall.Incomplete {
		incomplete = append(incomplete, item.String())
	}
	if model.err != nil {
		incomplete = append(incomplete, model.err.Error())
	}
	names := texts.OpenCodeLabel
	if len(incomplete) > 0 {
		view.WriteString(ui.Status(ui.StatePartial, fmt.Sprintf(texts.UninstallPartialFmt, names)))
	} else {
		view.WriteString(ui.Status(ui.StateSuccess, fmt.Sprintf(texts.UninstallOkFmt, names)))
	}
	if note := runtime.LateCancelNote(result); note != domain.Empty {
		view.WriteString(domain.Newline + note)
	}

	view.WriteString(theme.Paragraph + model.resultFilesBody())
	if len(incomplete) > 0 {
		view.WriteString(theme.Paragraph + ui.TitledList(texts.UninstallIncomplete, incomplete))
	}
	view.WriteString(theme.Paragraph + theme.Label.Render(fmt.Sprintf(texts.TakeEffectFmt, names)))
	return view.String()
}

// resultFilesBody reports completed file changes and retained data locations.
func (model Model) resultFilesBody() string {
	var view strings.Builder
	result := model.result
	view.WriteString(ui.TitledList(fmt.Sprintf(texts.UninstallRemovedFmt, files(len(result.Uninstall.Removed))), result.Uninstall.Removed))
	if len(result.Uninstall.Restored) > 0 {
		view.WriteString(theme.Paragraph + ui.TitledList(texts.UninstallRestoreTitle, result.Uninstall.Restored))
	}
	if keptInPlace := model.resultKeptInPlace(); len(keptInPlace) > 0 {
		view.WriteString(theme.Paragraph + ui.TitledList(texts.UninstallKeepInPlace, keptInPlace))
	}
	if len(result.Retained) > 0 {
		view.WriteString(theme.Paragraph + ui.TitledList(texts.UninstallKeptChoice, result.Retained))
		view.WriteString(theme.Paragraph + theme.Label.Render(texts.UninstallRetainedIn+result.RetainedDir))
	}
	if result.RetainedMemory != domain.Empty {
		view.WriteString(theme.Paragraph + theme.Label.Render(texts.UninstallMemoryKept+result.RetainedMemory))
	}
	return view.String()
}

// resultKeptInPlace excludes paths with a removal, retention, or cleanup failure
// from the preserved list so each path is reported with its actual outcome.
func (model Model) resultKeptInPlace() []string {
	result := model.result
	decided := slices.Concat(result.Retained, result.Uninstall.Removed)
	for _, item := range result.Uninstall.Incomplete {
		decided = append(decided, item.Subject)
	}
	var kept []string
	for _, path := range result.Uninstall.Preserved {
		if !slices.Contains(decided, path) {
			kept = append(kept, path+texts.ReasonSep+preserveReasonLabel(model.preview.PreservedReasons[path]))
		}
	}
	return kept
}

// suffixed appends the same note to every item.
func suffixed(items []string, suffix string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item+suffix)
	}
	return out
}

// files phrases a file count for section titles.
func files(count int) string { return ui.Plural(count, texts.OneFile, texts.FilesFmt) }

// preserveReasonLabel explains why PreviewUninstall keeps a file in place.
func preserveReasonLabel(reason setup.Reason) string {
	switch reason {
	case setup.ReasonPreExisting:
		return texts.ReasonPreexisting
	case setup.ReasonTaktAdditions:
		return texts.ReasonAdditions
	case setup.ReasonUserContent:
		return texts.ReasonUserContent
	case setup.ReasonUserEdited:
		return texts.DriftExplanationUserEdited
	case setup.ReasonMissing:
		// A deleted file has nothing to keep: never a preserved reason.
	}
	return string(reason)
}
