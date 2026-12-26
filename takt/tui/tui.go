// Package tui composes Takt's interactive lifecycle flows.
package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/diagnostics"
	"github.com/rou-cru/takt-ai/takt/tui/drift"
	"github.com/rou-cru/takt-ai/takt/tui/install"
	"github.com/rou-cru/takt-ai/takt/tui/keys"
	"github.com/rou-cru/takt-ai/takt/tui/models"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/styles"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
	"github.com/rou-cru/takt-ai/takt/tui/uninstall"
)

// Route identifies a screen in the top-level application.
type Route string

// Routes are the closed set of top-level screens.
const (
	// RouteMenu is the main menu screen.
	RouteMenu Route = "menu"
	// RouteInstall is the install flow screen.
	RouteInstall Route = "install"
	// RouteDiagnostics shows reusable functional checks.
	RouteDiagnostics Route = "diagnostics"
	// RouteDrift shows read-only drift inspection against the ownership manifest.
	RouteDrift Route = "drift"
	// RouteUninstall is the uninstall flow screen.
	RouteUninstall Route = "uninstall"
	// RouteModels is the model-reassignment flow screen.
	RouteModels Route = "models"
	// RouteUpgrade adopts this build's definitions with the recorded choices.
	RouteUpgrade Route = "upgrade"
)

// menuItem is one main-menu entry and the route it opens.
type menuItem struct {
	route       Route
	label       string
	description string
}

var menuItems = []menuItem{
	{RouteInstall, texts.MenuInstall, texts.MenuInstallDesc},
	{RouteModels, texts.MenuAssignModels, texts.MenuAssignModelsDesc},
	{RouteDrift, texts.MenuCheckDrift, texts.MenuCheckDriftDesc},
	{RouteUpgrade, texts.MenuUpgrade, texts.MenuUpgradeDesc},
	{RouteUninstall, texts.MenuUninstall, texts.MenuUninstallDesc},
	{RouteDiagnostics, texts.MenuDiagnostics, texts.MenuDiagnosticsDesc},
}

// home is the main menu's state: the operations that can run and the notice
// of an operation that ended abruptly. It is read from the installation in New
// and in Update, so View only renders it.
type home struct {
	items  []menuItem
	notice []string
}

// loadHome reads the installation under root: only operations that can
// actually run are offered.
func loadHome(root string) home {
	record, incomplete := setup.IncompleteOperation(root)
	var notice []string
	if incomplete {
		notice = record.Notice(root)
	}
	if !setup.IsInstalled(root) {
		return home{items: menuItems[:1], notice: notice}
	}
	upgradable := setup.UpgradeAvailable(setup.InstalledVersion(root))
	items := slices.DeleteFunc(slices.Clone(menuItems), func(item menuItem) bool {
		return item.route == RouteUpgrade && !upgradable
	})
	items[0].label, items[0].description = texts.MenuConfigure, texts.MenuConfigureDesc
	return home{items: items, notice: notice}
}

// screen is one open flow and the route that opened it.
type screen struct {
	route Route
	model tea.Model
}

// Model owns navigation and the action boundary shared by lifecycle flows.
type Model struct {
	root   string
	home   home
	cursor int
	stack  []screen
	// actionCancel stops the running action's context; nil when idle.
	actionCancel context.CancelFunc
	// terminating is set when the process was asked to end while an action
	// ran: the program exits once that action stops.
	terminating  bool
	adapter      runtime.Adapter
	width        int
	height       int
	guard        guard
	sendProgress func(tea.Msg)
	// logoAt is where the logo image was last placed; zero when it is not
	// on screen.
	logoAt logoRect
}

// logoRect is a block of screen cells, zero-based.
type logoRect struct{ x, y, cols, rows int }

// logoRefreshMsg asks to place the logo image again after a frame that may
// have erased it.
type logoRefreshMsg struct{}

// logoFrameDelay outlasts a few frames, so a command scheduled with it runs
// after the renderer has drawn what the current update produced.
const logoFrameDelay = 50 * time.Millisecond

// guard is the controller-owned pending-change overlay: open
// while asking Keep editing / Discard changes; quit records whether Discard
// exits the app (ctrl+c) or pops the active flow (ctrl+b, back); title is the
// interrupted flow's header, captured when the guard opens.
type guard struct {
	state  guardState
	cursor int
	quit   bool
	header ui.Header
}

type guardState int

const (
	guardClosed guardState = iota
	guardOpen
)

const (
	eventClose         ui.Event = "close"
	eventReplaceModels ui.Event = "replace-models"
	eventRepair        ui.Event = "repair"
	eventUpgrade       ui.Event = "upgrade"
	eventGuardBack     ui.Event = "guard-back"
	eventGuardQuit     ui.Event = "guard-quit"
	eventGuardKeep     ui.Event = "guard-keep"
	eventGuardDiscard  ui.Event = "guard-discard"
)

// guardAction is one option of the pending-change overlay; the guard decides
// by the action, the label is only what it shows.
type guardAction int

const (
	guardActionKeep guardAction = iota
	guardActionDiscard
)

var guardActions = []guardAction{guardActionKeep, guardActionDiscard}

var guardLabels = map[guardAction]string{
	guardActionKeep:    texts.GuardKeepEditing,
	guardActionDiscard: texts.GuardDiscard,
}

// active returns the top of the stack, or nil at the menu.
func (m Model) active() tea.Model {
	if len(m.stack) == 0 {
		return nil
	}
	return m.stack[len(m.stack)-1].model
}

// push opens a new independent screen above the current one.
func (m *Model) push(route Route, model tea.Model) {
	model, _ = model.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	m.stack = append(m.stack, screen{route, model})
}

// pop closes the active screen via the single uniform mechanism, stopping its
// in-flight work and restoring the immediately lower model. At depth 1 that is
// the menu.
func (m *Model) pop() Route {
	if len(m.stack) == 0 {
		return RouteMenu
	}
	stop(m.active())
	m.stack = m.stack[:len(m.stack)-1]
	return m.CurrentRoute()
}

// stop ends the in-flight work of a flow the controller drops.
func stop(flow tea.Model) {
	if stopper, ok := flow.(ui.Stopper); ok {
		stopper.Stop()
	}
}

// openEventPrefix starts the event that opens a route's flow.
const openEventPrefix = "open:"

func openEvent(route Route) ui.Event { return ui.Event(openEventPrefix + string(route)) }

// routeTransitions is the controller's declarative route table: every flow opened, closed or handed
// off to another.
func routeTransitions() ui.Table[Route, Model] {
	open := func(route Route, screen func(string) tea.Model) func(*Model) (Route, tea.Cmd) {
		return func(m *Model) (Route, tea.Cmd) {
			m.push(route, screen(m.root))
			return route, m.active().Init()
		}
	}
	closeScreen := func(m *Model) (Route, tea.Cmd) { return m.pop(), nil }
	// replace hands off to another flow, which becomes the only one on the stack.
	replace := func(route Route, screen func(string) tea.Model) func(*Model) (Route, tea.Cmd) {
		return func(m *Model) (Route, tea.Cmd) {
			for _, dropped := range m.stack {
				stop(dropped.model)
			}
			m.stack = nil
			return open(route, screen)(m)
		}
	}
	return ui.Table[Route, Model]{
		{From: RouteMenu, Event: openEvent(RouteInstall)}:     open(RouteInstall, func(root string) tea.Model { return install.New(root) }),
		{From: RouteMenu, Event: openEvent(RouteDiagnostics)}: open(RouteDiagnostics, func(root string) tea.Model { return diagnostics.New(root) }),
		{From: RouteMenu, Event: openEvent(RouteDrift)}:       open(RouteDrift, func(root string) tea.Model { return drift.New(root) }),
		{From: RouteMenu, Event: openEvent(RouteUpgrade)}:     open(RouteUpgrade, func(root string) tea.Model { return install.NewUpgrade(root) }),
		{From: RouteMenu, Event: openEvent(RouteUninstall)}:   open(RouteUninstall, func(root string) tea.Model { return uninstall.New(root) }),
		{From: RouteMenu, Event: openEvent(RouteModels)}:      open(RouteModels, func(root string) tea.Model { return models.New(root) }),
		{From: RouteInstall, Event: eventClose}:               closeScreen,
		{From: RouteDiagnostics, Event: eventClose}:           closeScreen,
		{From: RouteDrift, Event: eventClose}:                 closeScreen,
		{From: RouteUpgrade, Event: eventClose}:               closeScreen,
		{From: RouteUninstall, Event: eventClose}:             closeScreen,
		{From: RouteModels, Event: eventClose}:                closeScreen,
		{From: RouteDiagnostics, Event: eventRepair}:          replace(RouteInstall, func(root string) tea.Model { return install.New(root) }),
		{From: RouteDrift, Event: eventUpgrade}:               replace(RouteUpgrade, func(root string) tea.Model { return install.NewUpgrade(root) }),
		{From: RouteInstall, Event: eventReplaceModels}:       replace(RouteModels, func(root string) tea.Model { return models.New(root) }),
		{From: RouteUpgrade, Event: eventReplaceModels}:       replace(RouteModels, func(root string) tea.Model { return models.New(root) }),
	}
}

func (m *Model) applyRoute(event ui.Event) tea.Cmd {
	_, cmd := routeTransitions().Apply(m, m.CurrentRoute(), event)
	return cmd
}

func guardTransitions() ui.Table[guardState, Model] {
	open := func(quit bool) func(*Model) (guardState, tea.Cmd) {
		return func(m *Model) (guardState, tea.Cmd) {
			m.guard.quit = quit
			return guardOpen, nil
		}
	}
	return ui.Table[guardState, Model]{
		{From: guardClosed, Event: eventGuardBack}: open(false),
		{From: guardClosed, Event: eventGuardQuit}: open(true),
		{From: guardOpen, Event: eventGuardKeep}: func(m *Model) (guardState, tea.Cmd) {
			m.guard.cursor, m.guard.quit = 0, false
			return guardClosed, nil
		},
		{From: guardOpen, Event: eventGuardDiscard}: func(m *Model) (guardState, tea.Cmd) {
			quit := m.guard.quit
			m.guard.cursor, m.guard.quit = 0, false
			return guardClosed, m.discard(quit)
		},
	}
}

func (m *Model) applyGuard(event ui.Event) tea.Cmd {
	next, cmd := guardTransitions().Apply(m, m.guard.state, event)
	m.guard.state = next
	return cmd
}

// New creates the top-level TUI rooted at root.
func New(root string) Model {
	return Model{root: root, home: loadHome(root), adapter: runtime.NewAdapter(), width: ui.DefaultWidth, height: ui.DefaultHeight}
}

// Run starts the TUI with explicit streams.
func Run(input io.Reader, output io.Writer) error {
	root, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf(texts.ResolveHomeDirFmt, err)
	}
	measureLogoMode(input, output)
	// AltScreen is declared on the view, not the program; see Model.View.
	model := New(root)
	var program *tea.Program
	model.sendProgress = func(message tea.Msg) {
		if program != nil {
			program.Send(message)
		}
	}
	program = tea.NewProgram(model, tea.WithInput(input), tea.WithOutput(output), tea.WithFilter(RouteTermination))
	_, err = program.Run()
	return err
}

// measureLogoMode measures how the logo is drawn on the real terminal
// streams before the program owns them; mono and non-file streams get
// quadrants, whatever an earlier run chose.
func measureLogoMode(input io.Reader, output io.Writer) {
	in, inOK := input.(*os.File)
	out, outOK := output.(*os.File)
	if !inOK || !outOK || theme.Mono() {
		styles.SetLogoMode(styles.ModeQuadrants)
		return
	}
	styles.SetLogoMode(styles.ProbeLogoMode(in, out))
}

// Init stores the logo image in the terminal when the logo is drawn as one.
func (Model) Init() tea.Cmd {
	if styles.ImageLogo() {
		return tea.Raw(styles.TransmitLogo())
	}
	return nil
}

// CurrentRoute returns the active route.
func (m Model) CurrentRoute() Route {
	if len(m.stack) == 0 {
		return RouteMenu
	}
	return m.stack[len(m.stack)-1].route
}

// flowRun reports the active flow's action state; zero when none is running.
func (m Model) flowRun() runtime.Run {
	if runner, ok := m.active().(runtime.Runner); ok {
		return runner.Run()
	}
	return runtime.Run{}
}

// Update routes input to the visible screen and action messages through
// runtime, then keeps the logo image over the cells the home reserves.
func (m Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(message)
	model, ok := next.(Model)
	if !ok {
		return next, cmd
	}
	if model.onHome() {
		model.home = loadHome(model.root)
	}
	if !styles.ImageLogo() {
		return model, cmd
	}
	placed := model.logoAt
	model.logoAt = logoRect{}
	// A key press that leaves the home as it was only moves the cursor, which
	// never moves the logo, so the screen is not rendered again to find it.
	_, keyPress := message.(tea.KeyPressMsg)
	if model.onHome() {
		if keyPress && m.onHome() {
			model.logoAt = placed
		} else {
			model.logoAt = findLogo(model.homeScreen())
		}
	}
	_, refresh := message.(logoRefreshMsg)
	_, resized := message.(tea.WindowSizeMsg)
	commands := []tea.Cmd{cmd}
	switch at := model.logoAt; {
	case at == logoRect{}:
		if placed != (logoRect{}) {
			commands = append(commands, tea.Raw(styles.HideLogo()))
		}
	case at != placed || refresh:
		commands = append(commands, tea.Raw(styles.PlaceLogo(at.x, at.y, at.cols, at.rows)))
	}
	if resized {
		// ponytail: the frame a resize triggers erases the screen after the
		// raw output already queued, so the logo is placed again once that
		// frame is drawn; a slower renderer than logoFrameDelay would lose it.
		commands = append(commands, tea.Tick(logoFrameDelay, func(time.Time) tea.Msg { return logoRefreshMsg{} }))
	}
	return model, tea.Batch(commands...)
}

// onHome reports whether the home screen, not a flow or the guard, is showing.
func (m Model) onHome() bool { return m.active() == nil && m.guard.state != guardOpen }

// findLogo locates the cells styles.Logo reserved in a rendered screen: from
// the first LogoCell, as wide as its run and as tall as the lines holding
// that run; zero when the screen reserves none.
func findLogo(content string) logoRect {
	lines := strings.Split(content, model.Newline)
	cell := string(styles.LogoCell)
	for y, line := range lines {
		plain := ansi.Strip(line)
		start := strings.Index(plain, cell)
		if start < 0 {
			continue
		}
		run := plain[start:]
		cols := utf8.RuneCountInString(run) - utf8.RuneCountInString(strings.TrimLeft(run, cell))
		rows := 1
		for y+rows < len(lines) && strings.Contains(ansi.Strip(lines[y+rows]), strings.Repeat(cell, cols)) {
			rows++
		}
		return logoRect{x: ansi.StringWidth(plain[:start]), y: y, cols: cols, rows: rows}
	}
	return logoRect{}
}

// exitProgram ends the program. A logo image is freed first and the program
// ends a frame later, because raw output still queued when it stops is never
// sent.
func exitProgram() tea.Cmd {
	if !styles.ImageLogo() {
		return tea.Quit
	}
	return tea.Sequence(tea.Raw(styles.ForgetLogo()), tea.Tick(logoFrameDelay, func(time.Time) tea.Msg { return tea.Quit() }))
}

func (m Model) update(message tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := message.(tea.KeyPressMsg); ok && m.guard.state == guardOpen {
		return m.updateGuard(key)
	}
	if paste, ok := message.(tea.PasteMsg); ok {
		return m.paste(paste)
	}
	return m.dispatch(message)
}

// dispatch routes a message to the controller's own handling or, failing that, to the active flow.
func (m Model) dispatch(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case runtime.ActionRequest, runtime.ActionProgressMsg, runtime.ActionResultMsg, runtime.CancelRequest:
		return m.updateAction(message)
	case terminateMsg:
		return m.terminate()
	case ui.BackMsg:
		return m.leave(false)
	case install.OpenModelsMsg:
		return m, m.applyRoute(eventReplaceModels)
	case diagnostics.OpenRepairMsg:
		return m, m.applyRoute(eventRepair)
	case drift.OpenUpgradeMsg:
		return m, m.applyRoute(eventUpgrade)
	case tea.WindowSizeMsg:
		return m.resize(message)
	case tea.ColorProfileMsg:
		// The program's detected profile, not env hints, selects the palette.
		// NO_COLOR and TERM=dumb still force monochrome: the profile parser
		// reads NO_COLOR as a boolean, so NO_COLOR=0 would otherwise color.
		mode := theme.ModeFor(message.Profile)
		if theme.DetectMode() == theme.ModeMono {
			mode = theme.ModeMono
		}
		theme.SetMode(mode)
		return m, nil
	case tea.KeyPressMsg:
		if next, cmd, handled := m.globalKey(message); handled {
			return next, cmd
		}
	}

	if m.active() == nil {
		return m.updateMenu(message)
	}
	next, command := m.active().Update(message)
	m.stack[len(m.stack)-1].model = next
	return m, command
}

func (m Model) paste(message tea.PasteMsg) (tea.Model, tea.Cmd) {
	if m.guard.state == guardOpen {
		return m, nil
	}
	return m.forward(message)
}
func (m Model) forward(message tea.Msg) (tea.Model, tea.Cmd) {
	if m.active() == nil {
		return m.updateMenu(message)
	}
	next, command := m.active().Update(message)
	m.stack[len(m.stack)-1].model = next
	return m, command
}

func (m Model) resize(message tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width, m.height = message.Width, message.Height
	for i, open := range m.stack {
		m.stack[i].model, _ = open.model.Update(message)
	}
	return m, nil
}

// globalKey handles the chords every flow shares: ctrl+c cancels a running
// action or leaves, and ctrl+b goes back.
func (m Model) globalKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	if m.active() == nil {
		return m, nil, false
	}
	var next tea.Model
	var cmd tea.Cmd
	switch key.String() {
	case keys.CtrlC:
		if m.flowRun().Busy() {
			next, cmd = m.cancel()
		} else {
			next, cmd = m.leave(true)
		}
	case keys.Enter:
		// While an action runs, Cancel is the only (focused) action.
		if !m.flowRun().Busy() {
			return m, nil, false
		}
		next, cmd = m.cancel()
	case keys.CtrlB:
		next, cmd = m.leave(false)
	default:
		return m, nil, false
	}
	return next, cmd, true
}

// terminateMsg is the process asked to end (SIGTERM, SIGINT) while an action
// ran, delivered through Update so the action is cancelled cooperatively.
type terminateMsg struct{}

// RouteTermination is the program's event filter. It turns an end request that arrives while an action runs into
// terminateMsg, so the program never exits under a running action. Other end
// requests, including the program's own exit, pass through.
func RouteTermination(model tea.Model, message tea.Msg) tea.Msg {
	switch message.(type) {
	case tea.QuitMsg, tea.InterruptMsg:
		if app, ok := model.(Model); ok && app.flowRun().Busy() {
			return terminateMsg{}
		}
	}
	return message
}

// terminate cancels the running action once and exits when it has stopped.
func (m Model) terminate() (tea.Model, tea.Cmd) {
	if !m.flowRun().Busy() {
		return m, exitProgram()
	}
	m.terminating = true
	return m.cancel()
}

// leave pops the active flow (or quits) unless it holds unapplied changes,
// in which case the guard asks first. Nothing navigates while an action runs.
func (m Model) leave(quit bool) (tea.Model, tea.Cmd) {
	if m.flowRun().Busy() {
		return m, nil
	}
	if flow, ok := m.active().(ui.Dirtier); ok && flow.Dirty() {
		m.guard.header = flow.Header()
		event := eventGuardBack
		if quit {
			event = eventGuardQuit
		}
		return m, m.applyGuard(event)
	}
	return m, m.discard(quit)
}

func (m *Model) discard(quit bool) tea.Cmd {
	if quit {
		return exitProgram()
	}
	return m.applyRoute(eventClose)
}

// cancel turns ctrl+c during an action into one cooperative cancellation
// request; repeated presses add nothing.
func (m Model) cancel() (tea.Model, tea.Cmd) {
	run := m.flowRun()
	if run.CancelRequested {
		return m, nil
	}
	next, cmd := m.active().Update(runtime.CancelRequest{ID: run.Request.ID})
	m.stack[len(m.stack)-1].model = next
	if m.actionCancel != nil {
		m.actionCancel()
		m.actionCancel = nil
	}
	return m, cmd
}

func (m Model) updateGuard(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case keys.Up, keys.VimUp, keys.Left, keys.VimLeft:
		m.guard.cursor = ui.MoveCursor(m.guard.cursor, len(guardActions), -1)
	case keys.Down, keys.VimDown, keys.Right, keys.VimRight:
		m.guard.cursor = ui.MoveCursor(m.guard.cursor, len(guardActions), 1)
	case keys.Esc:
		return m, m.applyGuard(eventGuardKeep)
	case keys.Enter:
		if guardActions[m.guard.cursor] == guardActionDiscard {
			return m, m.applyGuard(eventGuardDiscard)
		}
		return m, m.applyGuard(eventGuardKeep)
	}
	return m, nil
}

// guardView renders the pending-change overlay.
func (m Model) guardView() string {
	// Keeping is the safe default; discarding loses edits, so it reads as danger.
	actions := ui.ActionsOf(guardLabels, guardActions...)
	for index, action := range guardActions {
		actions[index].Danger = action == guardActionDiscard
	}
	footer := ui.FooterActions(actions, m.guard.cursor, true)
	return ui.Shell(ui.Frame{Header: ui.Header{Task: m.guard.header.Task, Step: m.guard.header.Task + theme.Icon.Separator + texts.GuardUnappliedWord}, Body: theme.Label.Render(texts.GuardDiscardBody), Footer: footer, Width: m.width, Height: m.height})
}

func (m Model) updateAction(message tea.Msg) (tea.Model, tea.Cmd) {
	var actionCommand tea.Cmd
	switch message := message.(type) {
	case runtime.ActionRequest:
		// The executor owns the running context; the active flow owns the
		// busy state and receives the request it emitted.
		ctx, cancel := context.WithCancel(context.Background())
		m.actionCancel = cancel
		progress := func(event setup.DeploymentProgress) {
			if m.sendProgress != nil {
				m.sendProgress(runtime.ActionProgressMsg{Request: message, Progress: event})
			}
		}
		cmds := []tea.Cmd{m.adapter.Command(ctx, message, progress)}
		if theme.Animation() {
			// First animation frame for the flow's busy marker; the flow
			// chains further frames itself via runtime.Run.Tick while busy.
			// A zero TickMsg is a valid first tick: no ID means no owner to
			// reject (bubbles/spinner semantics).
			cmds = append(cmds, func() tea.Msg { return spinner.TickMsg{} })
		}
		actionCommand = tea.Batch(cmds...)
	case runtime.ActionResultMsg:
		// A result this model did not request never ends the running one:
		// only the matching ID releases its context.
		if message.Request.ID == m.flowRun().Request.ID && m.actionCancel != nil {
			m.actionCancel() // release the finished action's context
			m.actionCancel = nil
		}
	}
	if m.active() == nil {
		return m, actionCommand
	}
	nextFlow, flowCommand := m.active().Update(message)
	m.stack[len(m.stack)-1].model = nextFlow
	if m.terminating && !m.flowRun().Busy() {
		return m, tea.Batch(actionCommand, flowCommand, exitProgram())
	}
	return m, tea.Batch(actionCommand, flowCommand)
}

// updateMenu drives the home menu.
func (m Model) updateMenu(message tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := message.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	items := loadHome(m.root).items
	count := len(items) + 1
	m.cursor = min(m.cursor, count-1)
	switch key.String() {
	case keys.Up, keys.VimUp:
		m.cursor = (m.cursor + count - 1) % count
	case keys.Down, keys.VimDown:
		m.cursor = (m.cursor + 1) % count
	case keys.Quit, keys.CtrlC:
		return m, exitProgram()
	case keys.Enter:
		if m.cursor == len(items) {
			return m, exitProgram()
		}
		item := items[m.cursor]
		return m, m.applyRoute(openEvent(item.route))
	}
	return m, nil
}

// View renders the menu or the active lifecycle flow.
func (m Model) View() tea.View {
	if m.guard.state == guardOpen {
		return m.declare(m.guardView())
	}
	if active := m.active(); active != nil {
		v := active.View()
		v.AltScreen = true
		v.MouseMode = tea.MouseModeNone
		v.ReportFocus = false
		m.paintCanvas(&v)
		return v
	}
	return m.declare(m.homeScreen())
}

// homeScreen renders the main menu from the controller's home state.
func (m Model) homeScreen() string {
	return ui.Shell(ui.Frame{Body: m.menuBody(), Width: m.width, Height: m.height, Home: true})
}

// declare stamps the controller-owned terminal fields onto a content view.
func (m Model) declare(content string) tea.View {
	v := tea.NewView(content)
	v.AltScreen = true
	m.paintCanvas(&v)
	return v
}

// paintCanvas sets the terminal backgrounds through the view.
func (Model) paintCanvas(v *tea.View) {
	if theme.Mono() {
		return
	}
	v.BackgroundColor = theme.Canvas
	v.ForegroundColor = theme.TextPrimary
}

// homeLogoMaxRows caps the home logo at about twice the menu block's height,
// so the mark accompanies the menu instead of dwarfing it.
const homeLogoMaxRows = 16

// homeGapMin is the narrowest gap between the logo and the menu in the
// side-by-side home; the gap grows with the logo (a quarter of its width) so
// the composition stays balanced at every size.
const homeGapMin = 4

// menuBody composes the home (PR-UX-2A): the largest fitting logo beside the
// menu, or stacked above it when narrow, with the block centered. A terminal
// too small for any variant shows the menu alone.
func (m Model) menuBody() string {
	items := []ui.Item{}
	for _, item := range m.home.items {
		items = append(items, ui.Item{Label: item.label, Description: item.description})
	}
	items = append(items, ui.Item{Label: texts.MenuQuit, Description: texts.MenuQuitDesc})
	menu := ui.Menu(items, min(m.cursor, len(items)-1))
	menuWidth, menuHeight := lipgloss.Width(menu), lipgloss.Height(menu)

	inner, rows := ui.InnerWidth(m.width), ui.HomeRows(m.height)
	// The logo may use the rows the incomplete-operation notice leaves, up
	// to homeLogoMaxRows.
	notice, available := m.incompleteNotice(), rows
	if notice != model.Empty {
		// Wrapped to the panel, so a long recovery command is never cut.
		notice = lipgloss.NewStyle().Width(min(lipgloss.Width(notice), inner)).Render(notice)
		available -= lipgloss.Height(notice) + 1
	}
	// Side by side, the logo and its gap (a quarter of the logo's width)
	// share whatever width the menu leaves: w + w/4 <= inner - menuWidth.
	// Stacked, the logo takes the rows above the menu. The layout drawing
	// the larger logo wins; side by side on a tie.
	block := menu
	side := styles.Logo(min((inner-menuWidth)*4/5, inner-menuWidth-homeGapMin), min(available, homeLogoMaxRows))
	stacked := styles.Logo(inner, min(available-menuHeight-1, homeLogoMaxRows))
	switch {
	case side != model.Empty && lipgloss.Height(side) >= lipgloss.Height(stacked):
		gap := strings.Repeat(model.Space, max(homeGapMin, lipgloss.Width(side)/4))
		block = lipgloss.JoinHorizontal(lipgloss.Center, side, gap, menu)
	case stacked != model.Empty:
		block = lipgloss.JoinVertical(lipgloss.Center, stacked, model.Empty, menu)
	}
	if notice != model.Empty {
		block = lipgloss.JoinVertical(lipgloss.Center, notice, model.Empty, block)
	}
	return lipgloss.Place(inner, rows, lipgloss.Center, lipgloss.Center, block)
}

// incompleteNotice warns that a mutating operation ended abruptly.
func (m Model) incompleteNotice() string {
	if m.home.notice == nil {
		return model.Empty
	}
	return ui.Status(ui.StateWarning, m.home.notice[0]) + model.Newline + theme.Label.Render(m.home.notice[1])
}
