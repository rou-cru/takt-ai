// Package modelpicker edits one harness's specialist model drafts.
package modelpicker

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// phase names the visible picker step.
type phase int

const (
	// phaseAssignments lists the specialists with their effective models.
	phaseAssignments phase = iota
	// phaseModels lists the model choices for one specialist.
	phaseModels
	// phaseDetail is the focused model's detail as a nested view, opened from
	// the list when the terminal is too narrow to show it beside the list.
	phaseDetail
)

const (
	// assignmentListOverhead reserves the position row under the table.
	assignmentListOverhead = 1
	// allAgentsOverhead reserves the All agents row and the gap below it.
	allAgentsOverhead = 2
	// resetHintOverhead reserves the reset hint and the gap above it.
	resetHintOverhead = 2
	// modelListOverhead reserves headings, search, and status rows above models.
	modelListOverhead = 6
	// tabsOverhead reserves the provider tabs row and its blank line.
	tabsOverhead = 2
	// noticeOverhead reserves a notice row and the gap below it.
	noticeOverhead = 2
)

const (
	// eventOpenModels opens the model list for the focused specialist.
	eventOpenModels = "open-models"
	// eventChooseModel confirms the focused model choice.
	eventChooseModel = "choose-model"
	// eventOpenDetail opens the focused model's detail as a nested view.
	eventOpenDetail = "open-detail"
)

// Model is the specialist model/effort draft.
type Model struct {
	agents      []specialist
	overrides   map[string]model.ModelAssignment
	base        map[string]model.ModelAssignment
	keymap      keys.KeyMap
	phase       phase
	focus       ui.Section
	cursor      int
	selected    string
	modelCursor int
	search      string
	// tab is the provider id whose models are listed; "" lists every provider.
	tab string
	// scroll is the nested detail's scroll offset.
	scroll int

	// available holds the discovered model references (provider/id), sorted
	// so each provider's models read together; info is the metadata OpenCode
	// states for each (its display name included) and providers maps a
	// provider id to its display name.
	available []string
	info      map[string]opencodeapi.Model
	providers map[string]string
	// loadErr reports a failed model discovery and providersErr unavailable
	// provider names, which leave the tabs labeled by provider id.
	loadErr, providersErr error
	// loading marks model discovery still running.
	loading bool
	// height is the terminal height; the list window derives from it through
	// the shell's own layout so the two never disagree. width decides whether
	// the detail pane fits beside the list.
	height, width int
}

// Discovery is what asking OpenCode for its models and provider names returned.
type Discovery struct {
	Models    []opencodeapi.Model
	Providers map[string]string
	// ModelsErr reports models that could not be listed; ProvidersErr, names
	// that could not be read.
	ModelsErr, ProvidersErr error
}

// specialist is one specialist instance as the picker lists it.
type specialist struct {
	// Name is the stable instance id assignments match by.
	Name string
	// Display is the catalog's user-facing name for the instance.
	Display string
	// Group is the logical block the instance is listed under.
	Group catalog.AgentGroup
}

// openCodeInstances lists the deployed OpenCode specialist instances once, in
// presentation order: catalog group, then display name. The embedded catalog
// never changes at runtime.
var openCodeInstances = sync.OnceValues(func() ([]specialist, error) {
	agents := []specialist{}
	loaded, err := catalog.LoadPackages()
	if err != nil {
		return nil, fmt.Errorf(texts.AgentCatalogErrFmt, err)
	}
	for _, def := range loaded.Agents {
		for _, instance := range def.Instances {
			agents = append(agents, specialist{Name: instance, Display: def.DisplayNames[instance], Group: def.Group})
		}
	}
	slices.SortFunc(agents, func(a, b specialist) int {
		return cmp.Or(
			cmp.Compare(slices.Index(catalog.AgentGroups, a.Group), slices.Index(catalog.AgentGroups, b.Group)),
			cmp.Compare(a.Display, b.Display),
		)
	})
	return agents, nil
})

// New creates a picker whose draft starts from the installed overrides and
// shows the models as loading until SetDiscovery answers. It fails when the
// agent catalog cannot be loaded.
func New(installed map[string]model.ModelAssignment) (Model, error) {
	agents, err := openCodeInstances()
	if err != nil {
		return Model{}, err
	}
	p := Model{
		keymap:    keys.Default(),
		agents:    agents,
		overrides: maps.Clone(installed),
		base:      maps.Clone(installed),
		loading:   true,
	}
	if installed == nil {
		p.overrides, p.base = map[string]model.ModelAssignment{}, map[string]model.ModelAssignment{}
	}
	return p, nil
}

// SetDiscovery records OpenCode's answer: the models sorted by provider and id,
// their metadata and the provider names, or the reasons they are missing.
func (p *Model) SetDiscovery(discovery Discovery) {
	p.available = make([]string, 0, len(discovery.Models))
	p.info = make(map[string]opencodeapi.Model, len(discovery.Models))
	for _, discovered := range discovery.Models {
		ref := discovered.Ref.String()
		p.available = append(p.available, ref)
		p.info[ref] = discovered
	}
	slices.Sort(p.available)
	p.providers = discovery.Providers
	p.loadErr, p.providersErr, p.loading = discovery.ModelsErr, discovery.ProvidersErr, false
}

// Resize records the terminal size.
func (p *Model) Resize(width, height int) { p.width, p.height = width, height }

// Update handles one key within the picker.
func (p *Model) Update(key tea.KeyPressMsg) (done, back bool) {
	switch p.phase {
	case phaseModels:
		p.updateModels(key)
		return false, false
	case phaseDetail:
		p.updateDetail(key)
		return false, false
	case phaseAssignments:
		// Handled below.
	}

	if section, switched := ui.SwitchSection(p.focus, p.keymap, key); switched {
		p.focus = section
		return false, false
	}
	switch {
	case p.keymap.Up.Matches(key):
		if p.focus == ui.SectionBody {
			p.cursor = ui.MoveCursor(p.cursor, len(p.agents)+1, -1)
		}
	case p.keymap.Down.Matches(key):
		if p.focus == ui.SectionBody {
			p.cursor = ui.MoveCursor(p.cursor, len(p.agents)+1, 1)
		}
	case p.keymap.Confirm.Matches(key):
		if p.focus == ui.SectionFooter {
			// An unavailable action never activates.
			return p.Changes() > 0, false
		}
		p.applyTransition(eventOpenModels)
	case p.keymap.Reset.Matches(key):
		if p.focus == ui.SectionBody {
			p.assign(p.focusedAgent(), model.ModelAssignment{})
		}
	case p.keymap.Back.Matches(key):
		return false, true
	}
	return false, false
}

// transitions declares the picker flow between assignments and models.
func transitions() ui.Table[phase, Model] {
	return ui.Table[phase, Model]{
		{From: phaseAssignments, Event: eventOpenModels}: func(p *Model) (phase, tea.Cmd) {
			name := p.focusedAgent()
			if name != p.selected {
				// The filter belongs to one specialist's edit session.
				p.search = model.Empty
			}
			p.selected = name
			// Open on the provider of the model already in use, else the first.
			p.tab = model.Empty
			if current := p.current().Model; slices.Contains(p.available, current) {
				p.tab = providerOf(current)
			}
			p.modelCursor = max(0, p.currentModelIndex(p.models()))
			return phaseModels, nil
		},
		{From: phaseModels, Event: eventOpenDetail}: func(p *Model) (phase, tea.Cmd) {
			if p.loading || len(p.models()) == 0 {
				return phaseModels, nil
			}
			p.scroll = 0
			return phaseDetail, nil
		},
		{From: phaseDetail, Event: ui.EventBack}: func(*Model) (phase, tea.Cmd) {
			return phaseModels, nil
		},
		{From: phaseModels, Event: eventChooseModel}: chooseModel,
		{From: phaseDetail, Event: eventChooseModel}: chooseModel,
		{From: phaseModels, Event: ui.EventBack}: func(*Model) (phase, tea.Cmd) {
			return phaseAssignments, nil
		},
	}
}

// chooseModel assigns the focused model to the edited specialist and returns
// to the assignments.
func chooseModel(p *Model) (phase, tea.Cmd) {
	models := p.models()
	if p.loading || len(models) == 0 {
		return p.phase, nil
	}
	assignment := p.current()
	if chosen := models[p.modelCursor]; chosen != assignment.Model {
		// Variants belong to their model. Preserve an existing variant
		// when confirming that model, not when choosing a different one.
		assignment = model.ModelAssignment{Model: chosen}
	}
	p.assign(p.selected, assignment)
	p.focus = ui.SectionBody
	return phaseAssignments, nil
}

// applyTransition moves the picker to the next phase for one event.
func (p *Model) applyTransition(event ui.Event) {
	next, _ := transitions().Apply(p, p.phase, event)
	p.phase = next
}

// updateModels types the search filter or moves within the model list.
func (p *Model) updateModels(key tea.KeyPressMsg) {
	if p.searchKey(key) {
		return
	}
	models := p.models()
	switch {
	case p.keymap.Left.Matches(key):
		p.moveTab(-1)
	case p.keymap.Right.Matches(key):
		p.moveTab(1)
	case p.keymap.Up.Matches(key):
		p.modelCursor = ui.MoveCursor(p.modelCursor, len(models), -1)
	case p.keymap.Down.Matches(key):
		p.modelCursor = ui.MoveCursor(p.modelCursor, len(models), 1)
	case p.keymap.Confirm.Matches(key):
		// Beside the list the detail is already visible, so Enter chooses;
		// otherwise it opens the detail first (PR-UX-2, PR-UX-11).
		if p.sideBySide() {
			p.applyTransition(eventChooseModel)
		} else {
			p.applyTransition(eventOpenDetail)
		}
	case p.keymap.Back.Matches(key):
		p.applyTransition(ui.EventBack)
	}
}

// updateDetail scrolls the nested detail, chooses its model or returns to the
// list with the filter and cursor as they were.
func (p *Model) updateDetail(key tea.KeyPressMsg) {
	if scroll, ok := ui.Scroll(p.scroll, p.height, key.String()); ok {
		p.scroll = scroll
		return
	}
	switch {
	case p.keymap.Confirm.Matches(key):
		p.applyTransition(eventChooseModel)
	case p.keymap.Back.Matches(key):
		p.applyTransition(ui.EventBack)
	}
}

func (p *Model) searchKey(key tea.KeyPressMsg) bool {
	if !p.Searching() {
		return false
	}
	if key.Mod != 0 {
		return p.clearSearchKey(key)
	}
	if key.Code == tea.KeySpace {
		p.search, p.modelCursor = p.search+model.Space, 0
		return true
	}
	if key.Code == tea.KeyBackspace {
		return p.backspaceSearch()
	}
	if key.Text != model.Empty && key.Code >= ' ' && key.Code < tea.KeyExtended {
		p.search, p.modelCursor = p.search+key.Text, 0
		return true
	}
	return false
}

func (p *Model) clearSearchKey(key tea.KeyPressMsg) bool {
	if key.Code == 'u' || key.Code == 'U' {
		p.search, p.modelCursor = model.Empty, 0
	}
	return true
}
func (p *Model) backspaceSearch() bool {
	if runes := []rune(p.search); len(runes) > 0 {
		p.search, p.modelCursor = string(runes[:len(runes)-1]), 0
	}
	return true
}

// Paste enters pasted text into the search filter.
func (p *Model) Paste(text string) {
	if !p.Searching() || text == model.Empty {
		return
	}
	p.search, p.modelCursor = p.search+text, 0
}

// allAgents selects the row that assigns one model to every agent at once.
const allAgents = ""

// focusedAgent is the agent under the assignment cursor; row 0 is All agents.
func (p Model) focusedAgent() string {
	if p.cursor > 0 {
		return p.agents[p.cursor-1].Name
	}
	return allAgents
}

// assign records the choice for one agent, or for every agent on the All
// agents row; individual rows stay editable afterwards. An empty assignment
// clears the override, so the agent falls back to the default model.
func (p *Model) assign(name string, assignment model.ModelAssignment) {
	targets := []string{name}
	if name == allAgents {
		targets = targets[:0]
		for _, agent := range p.agents {
			targets = append(targets, agent.Name)
		}
	}
	for _, name := range targets {
		if assignment.Model == model.Empty {
			delete(p.overrides, name)
		} else {
			p.overrides[name] = assignment
		}
	}
}

// Change is one agent whose draft model differs from the installed one.
type Change struct {
	Agent, From, To string
}

// Pending lists the agents whose draft model differs from the installed
// baseline, in roster order, as their user-facing labels.
func (p Model) Pending() []Change {
	var changes []Change
	for _, agent := range p.agents {
		before, after := p.base[agent.Name], p.overrides[agent.Name]
		if before != after {
			changes = append(changes, Change{Agent: agent.Display, From: p.assignmentLabel(before), To: p.assignmentLabel(after)})
		}
	}
	return changes
}

// Changes counts specialists whose draft assignment differs from the installed baseline.
func (p Model) Changes() int {
	count := 0
	for id, assignment := range p.overrides {
		if base, ok := p.base[id]; !ok || base != assignment {
			count++
		}
	}
	for id := range p.base {
		if _, ok := p.overrides[id]; !ok {
			count++
		}
	}
	return count
}

// current is the selected agent's effective draft assignment; for All
// agents, the assignment they share, or a "different models" marker.
func (p Model) current() model.ModelAssignment {
	// No catalog defaults: a missing override inherits the harness model.
	if p.selected != allAgents {
		return p.overrides[p.selected]
	}
	shared, ok := p.sharedAssignment()
	if !ok {
		return model.ModelAssignment{Model: texts.PickerMixed}
	}
	return shared
}

// sharedAssignment is the assignment every agent has, if they all agree.
func (p Model) sharedAssignment() (model.ModelAssignment, bool) {
	if len(p.agents) == 0 {
		return model.ModelAssignment{}, true
	}
	shared := p.overrides[p.agents[0].Name]
	for _, agent := range p.agents[1:] {
		if p.overrides[agent.Name] != shared {
			return model.ModelAssignment{}, false
		}
	}
	return shared, true
}

// models lists the active tab's models that match the search.
func (p Model) models() []string {
	return p.modelsIn(p.activeTab())
}

// modelsIn lists one provider's models that match the search; the tab counts
// and the list position read the same set, so they always agree.
func (p Model) modelsIn(provider string) []string {
	refs := slices.DeleteFunc(slices.Clone(p.available), func(ref string) bool { return providerOf(ref) != provider })
	return filterModels(refs, p.search, p.info)
}

// label is a model's display name, or its reference when OpenCode gives none.
func (p Model) label(ref string) string {
	if name := p.info[ref].Name; name != model.Empty {
		return name
	}
	return ref
}

// filterModels keeps the choices matching query, case-insensitively; an empty
// query keeps every choice.
func filterModels(all []string, query string, info map[string]opencodeapi.Model) []string {
	if strings.TrimSpace(query) == model.Empty {
		return all
	}
	needle := strings.ToLower(query)
	out := make([]string, 0, len(all))
	for _, id := range all {
		if strings.Contains(strings.ToLower(id), needle) || strings.Contains(strings.ToLower(info[id].Name), needle) {
			out = append(out, id)
		}
	}
	return out
}

// currentModelIndex locates the effective model in the list, or -1 when absent.
func (p Model) currentModelIndex(models []string) int {
	return slices.Index(models, p.current().Model)
}

// Detail names the specialist being edited, or "" on the assignment list.
func (p Model) Detail() string {
	if p.phase == phaseAssignments {
		return model.Empty
	}
	if p.selected == allAgents {
		return texts.PickerAllAgents
	}
	return p.displayName(p.selected)
}

// Searching reports that the search field owns printable keys.
func (p Model) Searching() bool {
	return p.phase == phaseModels && !p.loading && p.loadErr == nil
}

// Frame returns the active phase's body and footer; the caller adds header and size.
func (p Model) Frame() ui.Frame {
	switch p.phase {
	case phaseModels:
		return ui.Frame{Body: p.modelsView()}
	case phaseDetail:
		return ui.Frame{Body: p.detailBody(), Footer: ui.FooterActions([]ui.FooterAction{{Label: texts.ActionChooseModel}}, 0, true), Scroll: p.scroll}
	case phaseAssignments:
		// The assignments table below.
	}
	return ui.Frame{Body: p.assignmentsView(), Footer: p.footer()}
}

// footer renders Apply changes, unavailable with its reason while the draft
// matches the installed baseline.
func (p Model) footer() string {
	action := ui.FooterAction{Label: texts.ActionApplyChanges}
	if p.Changes() == 0 {
		action.Unavailable = texts.PickerNoChanges
	}
	return ui.FooterActions([]ui.FooterAction{action}, 0, p.focus == ui.SectionFooter)
}

// assignmentsView is the agent | model table, led by the All agents row;
// a • marks agents whose model changes when applied, and a rule separates
// the catalog's groups.
func (p Model) assignmentsView() string {
	width := lipgloss.Width(texts.PickerAllAgents)
	for _, agent := range p.agents {
		width = max(width, lipgloss.Width(agent.Display))
	}
	row := func(name, marker, value string) string {
		return name + strings.Repeat(model.Space, width-lipgloss.Width(name)+columnGap) + marker + value
	}
	allValue := theme.Caption.Render(texts.PickerMixed)
	if shared, ok := p.sharedAssignment(); ok {
		allValue = p.assignmentValue(shared)
	}
	allRow := row(texts.PickerAllAgents, unchangedMark, allValue)
	rows := p.agentRows(row)
	// A rule is as wide as the table's widest row, so it ends where the table does.
	ruleWidth := lipgloss.Width(allRow)
	for _, text := range rows {
		ruleWidth = max(ruleWidth, lipgloss.Width(text))
	}
	rule := theme.Caption.Render(strings.Repeat(theme.Icon.Border.Top, ruleWidth))
	table, cursorRow := p.groupedTable(rows, rule)
	focused := p.focus == ui.SectionBody
	// All agents stands apart from the specialists it assigns to.
	allCursor := -1
	if p.cursor == 0 {
		allCursor = 0
	}
	var b strings.Builder
	b.WriteString(ui.Options([]string{allRow}, allCursor, focused) + model.Newline)
	start, end, overflow := p.windowBounds(len(table), cursorRow, assignmentListOverhead+allAgentsOverhead+resetHintOverhead)
	start, end = trimRules(table, rule, start, end)
	b.WriteString(strings.TrimSuffix(ui.Options(table[start:end], cursorRow-start, focused && p.cursor > 0), model.Newline))
	if overflow {
		b.WriteString(model.Newline + theme.Caption.Render(fmt.Sprintf(texts.PickerPosFmt, p.cursor+1, len(p.agents)+1)))
	}
	if p.resettable() {
		b.WriteString(theme.Paragraph + theme.Caption.Render(theme.Icon.Backspace+model.Space+texts.PickerResetHint))
	}
	return b.String()
}

// assignmentValue renders an assignment's model; the default reads muted
// because it is the absence of an assignment.
func (p Model) assignmentValue(assignment model.ModelAssignment) string {
	if assignment.Model == model.Empty {
		return theme.Caption.Render(defaultLabel())
	}
	return p.modelLabel(assignment.Model)
}

// agentRows renders one table row per agent, marking those whose draft
// differs from the installed baseline.
func (p Model) agentRows(row func(name, marker, value string) string) []string {
	rows := make([]string, 0, len(p.agents))
	for _, agent := range p.agents {
		marker := unchangedMark
		if p.overrides[agent.Name] != p.base[agent.Name] {
			marker = theme.Icon.Chosen
		}
		rows = append(rows, row(agent.Display, marker, p.assignmentValue(p.overrides[agent.Name])))
	}
	return rows
}

// groupedTable puts rule between the agent rows of different catalog groups
// and returns the table index of the row under the cursor.
func (p Model) groupedTable(rows []string, rule string) (table []string, cursorRow int) {
	table = make([]string, 0, len(rows)+len(catalog.AgentGroups))
	for index, text := range rows {
		if index > 0 && p.agents[index].Group != p.agents[index-1].Group {
			table = append(table, rule)
		}
		if index == p.cursor-1 {
			cursorRow = len(table)
		}
		table = append(table, text)
	}
	return table, cursorRow
}

// trimRules narrows [start, end) so a rule cut off at either edge of the
// window, which would separate nothing, is not shown.
func trimRules(table []string, rule string, start, end int) (int, int) {
	for start < end && table[start] == rule {
		start++
	}
	for end > start && table[end-1] == rule {
		end--
	}
	return start, end
}

// resettable reports whether the focused row has a model to clear.
func (p Model) resettable() bool {
	if name := p.focusedAgent(); name != allAgents {
		return p.overrides[name].Model != model.Empty
	}
	return len(p.overrides) > 0
}

// columnGap separates the agent column from the model column; unchangedMark
// keeps unchanged rows aligned with the changed-row marker.
const (
	columnGap     = 2
	unchangedMark = "  "
)

// displayName is the catalog's user-facing name for an instance id.
func (p Model) displayName(name string) string {
	for _, a := range p.agents {
		if a.Name == name {
			return a.Display
		}
	}
	return name
}

// assignmentLabel describes one effective assignment: the model, or the
// default when none is assigned.
func (p Model) assignmentLabel(assignment model.ModelAssignment) string {
	if assignment.Model == model.Empty {
		return defaultLabel()
	}
	return p.modelLabel(assignment.Model)
}

// modelLabel names a model by its display name without the provider prefix the
// provider tabs already carry. A name shared within the provider falls back to
// the model id, and a name shared across providers keeps the provider, so every
// label stays distinguishable.
func (p Model) modelLabel(ref string) string {
	name, provider := p.shortName(ref), providerOf(ref)
	sameProvider, otherProvider := false, false
	for _, other := range p.available {
		if other == ref || p.shortName(other) != name {
			continue
		}
		if providerOf(other) == provider {
			sameProvider = true
		} else {
			otherProvider = true
		}
	}
	if sameProvider {
		name = modelID(ref)
	}
	if otherProvider {
		name += theme.Icon.Separator + p.providerLabel(provider)
	}
	return name
}

// shortName is a model's display name, or its id when OpenCode gives none.
func (p Model) shortName(ref string) string {
	if name := p.info[ref].Name; name != model.Empty {
		return name
	}
	return modelID(ref)
}

// modelID is the part of a model reference after the provider.
func modelID(ref string) string {
	if _, id, found := strings.Cut(ref, model.Slash); found {
		return id
	}
	return ref
}

// defaultLabel names what an agent without an assigned model runs.
func defaultLabel() string {
	return texts.PickerDefault
}

// loadFailReason names why the catalog is missing in the user's terms; the
// adapter's error chain is diagnostic detail, not a reason.
func loadFailReason(err error) string {
	if errors.Is(err, opencodeapi.ErrBinaryMissing) {
		return texts.PickerNotInstalled
	}
	return texts.PickerNoAnswer
}

// editLine names the specialist being edited and its current model.
func (p Model) editLine() string {
	return theme.Label.Render(p.Detail() + theme.Icon.Separator + texts.PickerCurrent + p.assignmentLabel(p.current()))
}

// detailBody is the nested detail view: the edited specialist and the focused
// model's detail across the panel.
func (p Model) detailBody() string {
	models := p.models()
	ref := models[min(p.modelCursor, len(models)-1)]
	return p.editLine() + theme.Paragraph + p.detailView(ref, ui.ContentWidth(p.termWidth()))
}

// modelsView renders the model list with search, loading, and failure states.
func (p Model) modelsView() string {
	var b strings.Builder
	b.WriteString(p.editLine())
	b.WriteString(theme.Paragraph)
	if p.loading {
		b.WriteString(ui.Status(ui.StatePending, fmt.Sprintf(texts.PickerLoadingFmt, texts.OpenCodeLabel)))
		return b.String()
	}
	overhead := modelListOverhead
	if p.loadErr != nil {
		b.WriteString(ui.Status(ui.StateWarning, fmt.Sprintf(texts.PickerLoadFailFmt, texts.OpenCodeLabel, loadFailReason(p.loadErr))))
		b.WriteString(theme.Paragraph)
	}
	if p.providersErr != nil {
		b.WriteString(ui.Status(ui.StateWarning, fmt.Sprintf(texts.PickerProvidersFailFmt, texts.OpenCodeLabel, loadFailReason(p.providersErr))))
		b.WriteString(theme.Paragraph)
		overhead += noticeOverhead
	}
	if tabs := p.tabsView(ui.ContentWidth(p.termWidth())); tabs != model.Empty {
		b.WriteString(tabs + theme.Paragraph)
		overhead += tabsOverhead
	}
	if p.Searching() {
		b.WriteString(theme.Focus.Render(theme.Icon.FieldBar) + theme.Label.Render(texts.PickerSearchIntro+p.search) + searchCursor())
		b.WriteString(theme.Paragraph)
	}
	models := p.models()
	if len(models) == 0 {
		// A failed discovery already said why there is nothing to list.
		if len(p.available) > 0 {
			b.WriteString(theme.Label.Render(fmt.Sprintf(texts.PickerNoMatchFmt, p.search)))
		}
		return strings.TrimRight(b.String(), model.Newline)
	}
	listWidth, paneWidth := p.columns()
	list, overflow := p.window(p.modelRows(models, listWidth-lipgloss.Width(theme.Icon.Cursor)), p.modelCursor, true, overhead)
	b.WriteString(p.withDetail(list, listWidth, paneWidth, models[min(p.modelCursor, len(models)-1)]))
	if overflow {
		b.WriteString(model.Newline + theme.Caption.Render(fmt.Sprintf(texts.PickerPosFmt, p.modelCursor+1, len(models))))
	}
	return b.String()
}

// termWidth is the terminal width, defaulting like the shell does.
func (p Model) termWidth() int {
	if p.width <= 0 {
		return ui.DefaultWidth
	}
	return p.width
}

// sideBySide reports a terminal wide enough for the detail beside the list.
func (p Model) sideBySide() bool { return p.termWidth() >= sideBySideMinWidth }

// columns splits the panel into the list and the detail pane. The list is as
// wide as the longest name of any provider, so switching tabs never moves the
// divider, and the pane keeps at least detailMinWidth. Below
// sideBySideMinWidth the list gets the whole panel (paneWidth 0) and the
// detail is a nested view; from it the list column is never under 32 columns
// (PR-UX-2).
func (p Model) columns() (listWidth, paneWidth int) {
	content := ui.ContentWidth(p.termWidth())
	for _, ref := range p.available {
		listWidth = max(listWidth, lipgloss.Width(p.label(ref)))
	}
	listWidth += lipgloss.Width(theme.Icon.Cursor)
	if !p.sideBySide() {
		return min(listWidth, content), 0
	}
	chrome := 2*paneGap + lipgloss.Width(theme.Icon.Border.Left)
	listWidth = min(listWidth, content-chrome-detailMinWidth)
	return listWidth, content - chrome - listWidth
}

// withDetail sets the focused model's detail pane beside the list, the
// divider as tall as the taller of the two.
func (p Model) withDetail(list string, listWidth, paneWidth int, ref string) string {
	if paneWidth == 0 {
		return list
	}
	detail := p.detailView(ref, paneWidth)
	gap := strings.Repeat(model.Space, paneGap)
	height := max(lipgloss.Height(list), lipgloss.Height(detail))
	divider := strings.TrimSuffix(strings.Repeat(theme.Caption.Render(theme.Icon.Border.Left)+model.Newline, height), model.Newline)
	return lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(listWidth).Render(list), gap, divider, gap, lipgloss.NewStyle().Width(paneWidth).Render(detail))
}

// modelRows shows each model's name, cut to the list column; everything else
// about a model lives in the detail pane, never in the row.
func (p Model) modelRows(models []string, width int) []string {
	rows := make([]string, len(models))
	for index, ref := range models {
		rows[index] = ansi.Truncate(p.label(ref), max(1, width), theme.Icon.Ellipsis)
	}
	return rows
}

// searchCursor marks where typing lands: a focus-colored block, or an
// underscore when color is off.
func searchCursor() string {
	if theme.Mono() {
		return theme.SearchCursorMono
	}
	return theme.ButtonFocus.Render(model.Space)
}

// SparseOverrides returns the draft overrides, or nil when there are none.
func (p Model) SparseOverrides() map[string]model.ModelAssignment {
	if len(p.overrides) == 0 {
		return nil
	}
	result := make(map[string]model.ModelAssignment, len(p.overrides))
	for name, assignment := range p.overrides {
		result[name] = assignment
	}
	return result
}

// window keeps the cursor visible in long lists, reporting whether the list
// overflows so the caller can show the position.
func (p Model) window(items []string, cursor int, focused bool, overhead int) (string, bool) {
	start, end, overflow := p.windowBounds(len(items), cursor, overhead)
	return strings.TrimSuffix(ui.Options(items[start:end], cursor-start, focused), model.Newline), overflow
}

// windowBounds is the slice of total rows that fits the viewport with the
// cursor row last once the list scrolls, and whether the list overflows.
func (p Model) windowBounds(total, cursor, overhead int) (start, end int, overflow bool) {
	height := p.height
	if height <= 0 {
		height = ui.DefaultHeight
	}
	footer := 0
	if p.phase == phaseAssignments {
		footer = lipgloss.Height(p.footer())
	}
	count := max(1, ui.ContentRows(height, footer)-overhead)
	start = max(0, cursor-count+1)
	return start, min(total, start+count), total > count
}
