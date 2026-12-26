package models_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/models"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

const (
	testWidth  = 120
	testHeight = 40
)

var pickerHeader = ui.Header{Task: texts.MenuAssignModels, Step: texts.ModelsAgentsStep}

// sized applies a window size so View renders a full frame.
func sized(m models.Model) models.Model { return testutil.Sized(m, testWidth, testHeight) }

func plain(m models.Model) string { return ansi.Strip(sized(m).View().Content) }

// displayName is the catalog's user-facing name for a specialist instance.
func displayName(t *testing.T, instance string) string {
	t.Helper()
	loaded, err := catalog.LoadPackages()
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range loaded.Agents {
		if name, ok := def.DisplayNames[instance]; ok {
			return name
		}
	}
	t.Fatalf("catalog has no specialist %q", instance)
	return ""
}

// loadedModel opens the picker over a recorded installation once the fake
// OpenCode models have been discovered.
func loadedModel(t *testing.T) models.Model {
	t.Helper()
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	withFakeOpenCodeModels(t)
	m := models.New(root)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() returned a nil command for an installed root")
	}
	next, _ := sized(m).Update(cmd())
	return testutil.As[models.Model](t, next)
}

// focusAgent moves the assignment list's cursor onto a specialist's row.
func focusAgent(t *testing.T, m models.Model, instance string) models.Model {
	t.Helper()
	display := displayName(t, instance)
	for range 100 {
		for _, line := range strings.Split(plain(m), "\n") {
			if row, ok := strings.CutPrefix(strings.Trim(line, " │"), ">"); ok && strings.HasPrefix(strings.TrimSpace(row), display+" ") {
				return m
			}
		}
		next, _ := m.Update(downKey)
		m = testutil.As[models.Model](t, next)
	}
	t.Fatalf("specialist %q is not in the assignment list", instance)
	return m
}

// assign gives a specialist the first model of the provider tab rights to the
// right of the one the list opens on.
func assign(t *testing.T, m models.Model, instance string, rights int) models.Model {
	t.Helper()
	next, _ := focusAgent(t, m, instance).Update(enterKey)
	for range rights {
		next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	}
	next, _ = next.Update(enterKey)
	return testutil.As[models.Model](t, next)
}

// busyModel assigns two specialists and starts the reassignment, leaving the
// screen busy with that request in flight.
func busyModel(t *testing.T) (models.Model, runtime.ActionRequest) {
	t.Helper()
	m := assign(t, assign(t, loadedModel(t), "analyst", 0), "dev", 1)
	next, _ := m.Update(tabKey)
	next, cmd := next.Update(enterKey)
	m = testutil.As[models.Model](t, next)
	if !m.Run().Busy() {
		t.Fatal("the screen is not busy after applying the assignments")
	}
	return m, testutil.ActionRequest(t, cmd)
}

// resultModel places the screen on its result step with the given outcome.
func resultModel(t *testing.T, result runtime.ActionResult, err error) models.Model {
	t.Helper()
	m, request := busyModel(t)
	next, _ := m.Update(runtime.ActionResultMsg{Request: request, Result: result, Err: err})
	m = testutil.As[models.Model](t, next)
	if want := (ui.Header{Task: texts.MenuAssignModels, Step: texts.StepResult}); m.Header() != want {
		t.Fatalf("Header() = %v, want the result step %v", m.Header(), want)
	}
	return m
}

func TestUnavailableScreenOffersOnlyBack(t *testing.T) {
	m := models.New(t.TempDir())

	if m.Init() != nil {
		t.Error("Init() on an unavailable screen started model discovery")
	}
	if got, want := m.Header(), (ui.Header{Task: texts.MenuAssignModels}); got != want {
		t.Errorf("Header() = %v, want %v", got, want)
	}
	if got := plain(m); !strings.Contains(got, strings.TrimSpace(texts.ModelsLoadFail)) {
		t.Errorf("View() = %q, want the load-failure message", got)
	}
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEnter}, {Code: tea.KeyEscape}} {
		_, cmd := m.Update(key)
		if cmd == nil {
			t.Fatalf("key %v produced no command", key)
		}
		if _, ok := cmd().(ui.BackMsg); !ok {
			t.Errorf("key %v did not request BackMsg", key)
		}
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}); cmd != nil {
		t.Error("an unrelated key produced a command on the unavailable screen")
	}
}

func TestBusyScreenIgnoresKeysAndTracksCancelAndSpinner(t *testing.T) {
	m, request := busyModel(t)

	if got := ansi.Strip(m.View().Content); !strings.Contains(got, texts.ModelsBusy) {
		t.Errorf("busy View() = %q, want %q", got, texts.ModelsBusy)
	}
	next, cmd := m.Update(enterKey)
	if cmd != nil || !testutil.As[models.Model](t, next).Run().Busy() {
		t.Error("a key while busy changed state or produced a command")
	}

	next, _ = m.Update(runtime.CancelRequest{ID: request.ID})
	m = testutil.As[models.Model](t, next)
	if !m.Run().CancelRequested {
		t.Error("CancelRequest for the running request did not mark cancellation")
	}
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "ancel") {
		t.Errorf("busy View() after cancel = %q, want a cancelling notice", got)
	}
}

func TestUnrelatedMessagesAndStaleResultsAreIgnored(t *testing.T) {
	m := loadedModel(t)
	before := plain(m)
	if next, cmd := m.Update(struct{}{}); cmd != nil || plain(testutil.As[models.Model](t, next)) != before {
		t.Error("an unknown message changed the screen")
	}
	stale := runtime.ActionResultMsg{Request: runtime.ActionRequest{ID: runtime.NextID(), Action: runtime.ActionReassignModels}}
	if next, _ := m.Update(stale); testutil.As[models.Model](t, next).Header() != pickerHeader {
		t.Error("a result with no running request moved the screen to its result step")
	}
	// Paste outside the picker step must not reach the picker.
	m = resultModel(t, runtime.ActionResult{}, nil)
	before = plain(m)
	if next, cmd := m.Update(tea.PasteMsg{Content: "x"}); cmd != nil || plain(testutil.As[models.Model](t, next)) != before {
		t.Error("paste on the result step changed the screen")
	}
}

func TestPickerEscapeAsksToLeave(t *testing.T) {
	_, cmd := loadedModel(t).Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd == nil {
		t.Fatal("Esc on the picker produced no command")
	}
	if _, ok := cmd().(ui.BackMsg); !ok {
		t.Error("Esc on the picker did not request BackMsg")
	}
}

func TestResultMessageMovesRunningPickerToResult(t *testing.T) {
	m := resultModel(t, runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a.md"}}}}, nil)
	if m.Run().Busy() {
		t.Fatal("the result step is still busy")
	}
}

func TestResultScreenBodies(t *testing.T) {
	tests := []struct {
		name   string
		result runtime.ActionResult
		err    error
		want   []string
		absent []string
	}{
		{
			name:   "cancelled before any change",
			result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{Outcome: lifecycle.OutcomeCancelledNothingApplied}},
			want:   []string{texts.CancelledNone, texts.ModelsAssignAgain, texts.ActionAssignAnother, texts.ActionBackToMenu},
			absent: []string{texts.ActionKeepCurrent},
		},
		{
			name:   "cancelled after partial changes keeps current state",
			result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a.md"}, NotApplied: []string{"b"}}, Outcome: lifecycle.OutcomeCancelledPartial}},
			want:   []string{"a.md", texts.ModelsAssignAgain, texts.ActionKeepCurrent},
			absent: []string{texts.ActionBackToMenu},
		},
		{
			name:   "failure names the harness and the cause",
			result: runtime.ActionResult{},
			err:    errors.New("disk full"),
			want:   []string{texts.ModelsAssignFail + texts.OpenCodeLabel + ": disk full", "keep their new model"},
		},
		{
			name:   "nothing needed changing",
			result: runtime.ActionResult{},
			want:   []string{texts.ModelsNoChanges},
		},
		{
			name:   "success lists each agent's new model and when it applies",
			result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{".config/opencode/opencode.json"}}}, CancelRequested: true},
			want:   []string{ui.Plural(2, texts.ModelsAssignedOne, texts.ModelsAssignedFmt), "analyst", "big-pickle", "dev", "other-model", fmt.Sprintf(texts.TakeEffectFmt, texts.OpenCodeLabel), texts.LateCancel},
			absent: []string{".config/opencode/opencode.json"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := plain(resultModel(t, tt.result, tt.err))
			for _, want := range tt.want {
				// The success body names agents by their catalog display name.
				if want == "analyst" || want == "dev" {
					want = displayName(t, want)
				}
				if !strings.Contains(got, want) {
					t.Errorf("View() = %q, want it to contain %q", got, want)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(got, absent) {
					t.Errorf("View() = %q, must not contain %q", got, absent)
				}
			}
		})
	}
}

func TestResultScreenNavigation(t *testing.T) {
	right := tea.KeyPressMsg{Code: tea.KeyRight}

	t.Run("right then confirm goes back to the menu", func(t *testing.T) {
		m := resultModel(t, runtime.ActionResult{}, nil)
		next, cmd := m.Update(right)
		m = testutil.As[models.Model](t, next)
		if cmd != nil {
			t.Fatal("moving to Back to menu produced a command")
		}
		_, cmd = m.Update(enterKey)
		if cmd == nil {
			t.Fatal("confirming Back to menu produced no command")
		}
		if _, ok := cmd().(ui.BackMsg); !ok {
			t.Error("confirming Back to menu did not request BackMsg")
		}
	})

	t.Run("confirm on Assign another reopens the picker and rediscovers", func(t *testing.T) {
		m := resultModel(t, runtime.ActionResult{}, nil)
		next, cmd := m.Update(enterKey)
		m = testutil.As[models.Model](t, next)
		if m.Header() != pickerHeader || cmd == nil {
			t.Fatalf("Header() = %v cmd = %v, want the picker with a discovery command", m.Header(), cmd != nil)
		}
		next, _ = m.Update(enterKey)
		if got := plain(testutil.As[models.Model](t, next)); !strings.Contains(got, fmt.Sprintf(texts.PickerLoadingFmt, texts.OpenCodeLabel)) {
			t.Errorf("View() = %q, want the models loading", got)
		}
		next, _ = next.Update(cmd())
		if got := plain(testutil.As[models.Model](t, next)); !strings.Contains(got, "big-pickle") {
			t.Errorf("View() = %q, want the rediscovered models", got)
		}
	})

	t.Run("escape requests back", func(t *testing.T) {
		m := resultModel(t, runtime.ActionResult{}, nil)
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		if cmd == nil {
			t.Fatal("Esc on the result step produced no command")
		}
		if _, ok := cmd().(ui.BackMsg); !ok {
			t.Error("Esc on the result step did not request BackMsg")
		}
	})
}

// A model listing that answers another screen's request is ignored: the picker
// keeps loading until its own arrives (PR-TUI-21).
func TestDiscoveryOfAnotherScreenIsIgnored(t *testing.T) {
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	withFakeOpenCodeModels(t)
	m := sized(models.New(root))
	other := models.New(root).Init()()
	next, _ := m.Update(other)
	next, _ = next.Update(enterKey)
	if got := plain(testutil.As[models.Model](t, next)); !strings.Contains(got, fmt.Sprintf(texts.PickerLoadingFmt, texts.OpenCodeLabel)) {
		t.Fatalf("a listing for another screen was applied:\n%s", got)
	}
	next, _ = next.Update(m.Init()())
	if got := plain(testutil.As[models.Model](t, next)); strings.Contains(got, fmt.Sprintf(texts.PickerLoadingFmt, texts.OpenCodeLabel)) || !strings.Contains(got, "big-pickle") {
		t.Fatalf("the screen's own listing was not applied:\n%s", got)
	}
}
