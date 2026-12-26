package install_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/install"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// The flow opens on the prepared plan: review, with its commit focused.
func TestFlowStartsOnReviewAndEscLeaves(t *testing.T) {
	m := open(t, install.New(t.TempDir()))
	if m.Step() != install.StepReview {
		t.Fatalf("step = %v, want review", m.Step())
	}
	_, command := m.Update(testutil.Key("esc"))
	if command == nil {
		t.Fatal("esc on the first step must leave the flow")
	}
	if _, ok := command().(ui.BackMsg); !ok {
		t.Fatal("esc on the first step must emit BackMsg")
	}
}

// Until its plan arrives the flow says so, ignores every key but Back, and
// Back leaves.
func TestPreparingWaitsForThePlanAndBackLeaves(t *testing.T) {
	m := install.New(t.TempDir())
	if m.Init() == nil || !testutil.Shows(view(t, m), texts.InstallPreparing) {
		t.Fatalf("a flow waiting for its plan must start the preview and say so:\n%s", view(t, m))
	}
	if got, cmd := m.Update(testutil.Key("enter")); cmd != nil || testutil.As[install.Model](t, got).Run().Busy() {
		t.Fatal("a key other than Back acted before the plan arrived")
	}
	_, command := m.Update(testutil.Key("esc"))
	if command == nil {
		t.Fatal("esc while preparing must leave the flow")
	}
	if _, ok := command().(ui.BackMsg); !ok {
		t.Fatal("esc while preparing must emit BackMsg")
	}
}

// A plan that answers an earlier preview never replaces the one awaited, and
// leaving stops the preview that still runs.
func TestPlanOfAnEarlierPreviewIsIgnored(t *testing.T) {
	m := press(t, open(t, install.New(t.TempDir())), "left", "enter")
	next, earlier := press1(t, m, "enter")
	stale := earlier()
	m = press(t, settle(t, next, earlier), "left", "enter")
	next, current := press1(t, m, "enter")
	m = update(t, next, stale)
	if !testutil.Shows(view(t, m), texts.InstallPreparing) {
		t.Fatalf("the answer to an earlier preview ended the wait:\n%s", view(t, m))
	}
	if m = settle(t, m, current); m.Step() != install.StepReview || testutil.Shows(view(t, m), texts.InstallPreparing) {
		t.Fatalf("step = %v, want the review once its own plan arrived", m.Step())
	}
}

func TestLeavingCancelsThePreview(t *testing.T) {
	m := install.New(t.TempDir())
	preview := m.Init()
	next, _ := m.Update(testutil.Key("esc"))
	m = update(t, testutil.As[install.Model](t, next), preview())
	if !testutil.Shows(view(t, m), context.Canceled.Error()) {
		t.Fatalf("the preview kept running after the flow was left:\n%s", view(t, m))
	}
}

// Personalize opens the checklist; Enter there returns to review.
func TestPersonalizeOpensComponentsAndEnterReviews(t *testing.T) {
	m := reviewModel(t, t.TempDir())
	if next := press(t, m, "left", "enter"); next.Step() != install.StepComponents {
		t.Fatalf("Personalize: step = %v, want components", next.Step())
	} else if back := press(t, next, "enter"); back.Step() != install.StepReview {
		t.Fatalf("Enter on components: step = %v, want review", back.Step())
	}
}

func TestResultStatesAndActions(t *testing.T) {
	notReady := &verify.Report{Checks: []verify.CheckResult{{ID: "context7", State: verify.NotVerifiable, Explanation: "offline"}}}
	for _, test := range []struct {
		name   string
		result runtime.ActionResult
		err    error
	}{
		{name: "success", result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a"}}}, Verify: notReady}},
		{name: "failure", err: errors.New("disk full")},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, request := busyModel(t, t.TempDir())
			m = update(t, m, runtime.ActionResultMsg{Request: request, Result: test.result, Err: test.err})
			if m.Step() != install.StepResult {
				t.Fatalf("step %v, want result", m.Step())
			}
			if _, command := m.Update(testutil.Key("esc")); command == nil {
				t.Fatal("esc on result must go back")
			} else if _, ok := command().(ui.BackMsg); !ok {
				t.Fatal("esc on result must emit BackMsg")
			}
		})
	}
}

func TestRetryReturnsToReviewWithChoices(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	m = update(t, m, runtime.ActionResultMsg{Request: request, Err: errors.New("boom")})
	m = press(t, m, "enter")
	if m.Step() != install.StepReview {
		t.Fatalf("retry: step %v", m.Step())
	}
	if again := testutil.ActionRequest(t, commit(t, m)); again.ID == request.ID || !reflect.DeepEqual(again.Components, request.Components) {
		t.Fatalf("retry request = %#v", again)
	}
}

func TestResultActionsEmitNavigation(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	m = update(t, m, runtime.ActionResultMsg{Request: request})
	for _, test := range []struct {
		rights int
		want   tea.Msg
	}{{0, install.OpenModelsMsg{}}, {1, ui.BackMsg{}}, {2, tea.QuitMsg{}}} {
		next := m
		for range test.rights {
			next = press(t, next, "right")
		}
		_, command := next.Update(testutil.Key("enter"))
		if command == nil || reflect.TypeOf(command()) != reflect.TypeOf(test.want) {
			t.Fatalf("action %d emitted wrong message", test.rights)
		}
	}
}

func TestStaleResultIgnoredAndCancelRequestShown(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	m = update(t, m, runtime.CancelRequest{ID: request.ID + 1})
	if m.Run().CancelRequested {
		t.Fatal("cancel for another request was accepted")
	}
	m = update(t, m, runtime.CancelRequest{ID: request.ID})
	if !m.Run().CancelRequested {
		t.Fatal("cancel for the running request was not recorded")
	}
	stale := request
	stale.ID++
	if update(t, m, runtime.ActionResultMsg{Request: stale}).Step() == install.StepResult {
		t.Fatal("stale result accepted")
	}
	if update(t, m, runtime.ActionResultMsg{Request: runtime.ActionRequest{ID: request.ID, Action: runtime.ActionSync}}).Step() == install.StepResult {
		t.Fatal("result for another action accepted")
	}
	m = update(t, m, runtime.ActionResultMsg{Request: request})
	if m.Step() != install.StepResult || m.Run().Busy() {
		t.Fatal("pending result not accepted")
	}
}

func TestInstallProgressShowsPhasesBarAndCurrentFile(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	for _, event := range []setup.DeploymentProgress{
		{Message: "Checking OpenCode connection"},
		{Message: "Applying installation files", Path: "agents/alpha.md", Completed: 1, Total: 3},
		{Message: "Applying installation files", Path: "agents/beta.md", Completed: 2, Total: 3},
	} {
		m = update(t, m, runtime.ActionProgressMsg{Request: request, Progress: event})
	}
	shown := view(t, m)
	for _, want := range []string{"✓ Checking OpenCode connection", "Applying installation files", "agents/beta.md", texts.ActionCancel} {
		if !strings.Contains(shown, want) {
			t.Errorf("busy screen missing %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "agents/alpha.md") {
		t.Errorf("busy screen lists finished files instead of the current one:\n%s", shown)
	}
	if !strings.Contains(shown, "67%") {
		t.Errorf("progress bar did not reflect 2 of 3 artifacts:\n%s", shown)
	}
	stale := request
	stale.ID++
	m = update(t, m, runtime.ActionProgressMsg{Request: stale, Progress: setup.DeploymentProgress{Path: "stale.md", Completed: 3, Total: 3}})
	if strings.Contains(view(t, m), "stale.md") {
		t.Fatal("progress for a different request appeared in the install screen")
	}
}

func TestInstallResultSurfacesIncompleteOptionalWork(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	m = update(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{
		LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Incomplete: []string{"memory model: download interrupted"}}},
	}})
	shown := view(t, m)
	for _, text := range []string{texts.IncompleteWorkTitle, "download interrupted"} {
		if !strings.Contains(shown, text) {
			t.Errorf("install result omitted incomplete work %q:\n%s", text, shown)
		}
	}
}

func TestConfigurePersonalizesAndAppliesOnce(t *testing.T) {
	root := testutil.InstalledRoot(t, setup.PlanRequest{Components: []string{}})
	m := open(t, install.New(root))
	if m.Step() != install.StepReview || m.Header() != (ui.Header{Task: texts.MenuConfigure, Step: texts.StepReview}) || m.Dirty() {
		t.Fatalf("step %v header %v dirty %v", m.Step(), m.Header(), m.Dirty())
	}
	m = press(t, m, "left", "enter") // Personalize
	if v := view(t, m); m.Step() != install.StepComponents || !strings.Contains(v, theme.Icon.CheckboxOff+" Context7") {
		t.Fatalf("installed selections not preloaded:\n%s", v)
	}
	if press(t, press(t, m, "space"), "space").Dirty() {
		t.Fatal("reverted edit still dirty")
	}
	m = press(t, m, "space")
	if !m.Dirty() {
		t.Fatal("edit not dirty")
	}
	m = press(t, m, "enter")
	if m.Step() != install.StepReview || !strings.Contains(view(t, m), texts.ActionApplyChanges) {
		t.Fatalf("configure review:\n%s", view(t, m))
	}
	request := testutil.ActionRequest(t, commit(t, m))
	if !slices.Equal(request.Components, []string{"context7"}) {
		t.Fatalf("components = %v", request.Components)
	}
	_, command := open(t, install.New(root)).Update(testutil.Key("esc"))
	if command == nil {
		t.Fatal("configure esc must leave the flow")
	}
	if _, ok := command().(ui.BackMsg); !ok {
		t.Fatal("configure esc must emit BackMsg")
	}
}

// commit presses Enter on a review focused on its commit action.
func commit(t *testing.T, m install.Model) tea.Cmd {
	t.Helper()
	if m.Step() != install.StepReview {
		t.Fatalf("step = %v, want review", m.Step())
	}
	_, command := m.Update(testutil.Key("enter"))
	return command
}

func reviewModel(t *testing.T, root string) install.Model {
	t.Helper()
	m := open(t, install.New(root))
	if m.Step() != install.StepReview {
		t.Fatalf("step = %v, want review", m.Step())
	}
	return m
}

func busyModel(t *testing.T, root string) (install.Model, runtime.ActionRequest) {
	t.Helper()
	next, command := reviewModel(t, root).Update(testutil.Key("enter"))
	return testutil.As[install.Model](t, next), testutil.ActionRequest(t, command)
}

// open is a flow with the plan the shell has it prepare by running Init.
func open(t *testing.T, m install.Model) install.Model {
	t.Helper()
	return settle(t, m, m.Init())
}

// settle runs cmd and hands the message it answers to m, until no command
// is left: the shell's loop for the asynchronous plan.
func settle(t *testing.T, m install.Model, cmd tea.Cmd) install.Model {
	t.Helper()
	for cmd != nil {
		var next tea.Model
		next, cmd = m.Update(cmd())
		m = testutil.As[install.Model](t, next)
	}
	return m
}

// press1 presses the keys and returns the model with the command the last one
// emitted, left unrun.
func press1(t *testing.T, m install.Model, keys ...string) (install.Model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, name := range keys {
		var next tea.Model
		next, cmd = m.Update(testutil.Key(name))
		m = testutil.As[install.Model](t, next)
	}
	return m, cmd
}

// press presses the keys, settling the plan a key asks for.
func press(t *testing.T, m install.Model, keys ...string) install.Model {
	t.Helper()
	for _, name := range keys {
		next, cmd := press1(t, m, name)
		m = settle(t, next, cmd)
	}
	return m
}

func update(t *testing.T, m install.Model, message tea.Msg) install.Model {
	t.Helper()
	updated, _ := m.Update(message)
	return testutil.As[install.Model](t, updated)
}

func view(t *testing.T, m install.Model) string {
	m = func() install.Model {
		next, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 80})
		return testutil.As[install.Model](t, next)
	}()
	return ansi.Strip(m.View().Content)
}

// A cancelled install reports what was applied and offers only the recovery
// that exists: keep the current state or review again. No rollback.
func TestCancelledResultsOfferNoRollback(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	partial := update(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{
		LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a.md"}, NotApplied: []string{"b.md", "c.md"}}, Outcome: lifecycle.OutcomeCancelledPartial, BackupDir: "/root/.takt-backups"},
		Action:          runtime.ActionInstall,
	}})
	if next := press(t, partial, "enter"); next.Step() != install.StepReview {
		t.Fatalf("Review again step = %v, want review", next.Step())
	}
}

// recordedVersion is the build an upgrade test records before upgrading.
const recordedVersion = "0.0.1"

// An upgrade opens on the review of the recorded choices, offers only the
// upgrade itself, installs those choices on confirm and reports the versions
// it moved between.
func TestUpgradeReviewsThenInstallsRecordedChoices(t *testing.T) {
	root := t.TempDir()
	build := setup.BuildVersion
	setup.BuildVersion = recordedVersion
	err := setup.RecordInstallation(root, setup.PlanRequest{Components: []string{}})
	setup.BuildVersion = build
	if err != nil {
		t.Fatal(err)
	}
	m := open(t, install.NewUpgrade(root))
	if m.Step() != install.StepReview || m.Run().Busy() {
		t.Fatalf("step = %v busy = %v, want the review before anything runs", m.Step(), m.Run().Busy())
	}
	if m.Header().Task != texts.MenuUpgrade || testutil.Shows(view(t, m), texts.ActionPersonalize) {
		t.Fatalf("header = %v, want the upgrade review without Personalize:\n%s", m.Header(), view(t, m))
	}
	next, command := m.Update(testutil.Key("enter"))
	request := testutil.ActionRequest(t, command)
	if request.Action != runtime.ActionInstall || len(request.Components) != 0 {
		t.Fatalf("request = %+v, want the install of the recorded choices", request)
	}
	m = testutil.As[install.Model](t, next)
	if !m.Run().Busy() {
		t.Fatal("confirming the review did not start the upgrade")
	}
	m = update(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{Action: runtime.ActionInstall}})
	if want := fmt.Sprintf(texts.UpgradedFmt, recordedVersion, setup.BuildVersion); !testutil.Shows(view(t, m), want) {
		t.Errorf("result missing %q:\n%s", want, view(t, m))
	}
}

// A file needing a decision comes first; restoring Takt's version keeps it out
// of the preserved paths of the upgrade the review then starts.
func TestUpgradeAsksAboutConflictsThenReviews(t *testing.T) {
	root := testutil.InstalledRoot(t, setup.PlanRequest{Components: []string{}})
	conflict := nonJSONManagedPath(t)
	full := filepath.Join(root, filepath.FromSlash(conflict))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("user content"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := open(t, install.NewUpgrade(root))
	if m.Step() != install.StepConflicts {
		t.Fatalf("step = %v, want the file decision before anything runs", m.Step())
	}
	m = press(t, m, "down") // restore Takt's version
	m = press(t, m, "enter")
	if m.Step() != install.StepReview || m.Run().Busy() {
		t.Fatalf("step = %v busy = %v, want the review after the decision", m.Step(), m.Run().Busy())
	}
	_, command := m.Update(testutil.Key("enter"))
	request := testutil.ActionRequest(t, command)
	if request.Action != runtime.ActionInstall || slices.Contains(request.PreservePaths, conflict) {
		t.Fatalf("request = %+v, want an upgrade restoring %q", request, conflict)
	}
}
