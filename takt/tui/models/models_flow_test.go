package models_test

import (
	"context"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/models"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

var (
	enterKey = tea.KeyPressMsg{Code: tea.KeyEnter}
	tabKey   = tea.KeyPressMsg{Code: tea.KeyTab}
	downKey  = tea.KeyPressMsg{Code: tea.KeyDown}
)

func withFakeOpenCodeModels(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	testutil.WriteFakeTool(t, bin, "opencode", testutil.FakeOpenCodeModelsScript)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestModelsPasteFiltersPickerWhileOpen(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	if _, err := (lifecycle.Runtime{Model: testutil.FakeModel(t)}).Run(context.Background(), "install", root, request); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}

	withFakeOpenCodeModels(t)
	m := models.New(root)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() returned a nil command for an installed root")
	}
	next, _ := m.Update(cmd())
	m = testutil.As[models.Model](t, next)

	// Open the model list for the first specialist, then paste a filter.
	next, _ = m.Update(enterKey)
	m = testutil.As[models.Model](t, next)
	next, _ = m.Update(tea.PasteMsg{Content: "pickle"})
	m = testutil.As[models.Model](t, next)
	if got := testutil.ViewText(m); !strings.Contains(got, "big-pickle") {
		t.Fatalf("picker View() after paste = %q, want it to still list the matching model", got)
	}
}

func TestModelsReassignFlow(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	if _, err := (lifecycle.Runtime{Model: testutil.FakeModel(t)}).Run(context.Background(), "install", root, request); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}

	withFakeOpenCodeModels(t)
	m := sized(models.New(root))
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() returned a nil command for an installed root")
	}
	next, _ := m.Update(cmd())
	m = testutil.As[models.Model](t, next)

	if m.Dirty() {
		t.Fatal("Dirty() before any selection = true, want false")
	}

	// Open the model list for the first specialist (cursor 0, focus body).
	next, _ = m.Update(enterKey)
	m = testutil.As[models.Model](t, next)
	if got := testutil.ViewText(m); !strings.Contains(got, "big-pickle") {
		t.Fatalf("model list View() = %q, want it to list the discovered models", got)
	}

	// Move to the second model choice (index 1: the inherit label occupies
	// index 0), then confirm it.
	next, _ = m.Update(downKey)
	m = testutil.As[models.Model](t, next)
	next, _ = m.Update(enterKey)
	m = testutil.As[models.Model](t, next)

	if !m.Dirty() {
		t.Fatal("Dirty() after choosing a real model = false, want true")
	}

	// Move focus to the footer's Apply action and confirm.
	next, _ = m.Update(tabKey)
	m = testutil.As[models.Model](t, next)
	restoring, cmd := m.Update(enterKey)
	m = testutil.As[models.Model](t, restoring)
	if cmd == nil {
		t.Fatal("confirming the reassignment produced no command")
	}
	if !m.Run().Busy() {
		t.Fatal("model is not busy after starting the reassignment action")
	}

	requestMsg := cmd()
	actionRequest, ok := requestMsg.(runtime.ActionRequest)
	if !ok {
		t.Fatalf("reassignment command message = %#v, want runtime.ActionRequest", requestMsg)
	}
	if actionRequest.Action != runtime.ActionReassignModels || len(actionRequest.ReassignOverrides) == 0 {
		t.Fatalf("request = %+v, want ActionReassignModels with at least one override", actionRequest)
	}

	resultMsg, ok := (runtime.Adapter{}).Command(context.Background(), actionRequest)().(runtime.ActionResultMsg)
	if !ok || resultMsg.Err != nil {
		t.Fatalf("command message = %#v, want a successful runtime.ActionResultMsg", resultMsg)
	}
	next, _ = m.Update(resultMsg)
	m = testutil.As[models.Model](t, next)

	if m.Run().Busy() {
		t.Error("model is still busy after the result was consumed")
	}
	if got := testutil.ViewText(m); got == "" {
		t.Error("result View() is empty")
	}
}

func TestModelsUnavailableWithoutInstall(t *testing.T) {
	m := models.New(t.TempDir())
	if got := testutil.ViewText(m); !strings.Contains(got, strings.TrimSpace(texts.ModelsLoadFail)) {
		t.Errorf("View() on an uninstalled root = %q, want the load-failure message", got)
	}
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	_ = testutil.As[models.Model](t, next)
	if cmd == nil {
		t.Fatal("Esc on the unavailable screen produced no command")
	}
	if _, ok := cmd().(ui.BackMsg); !ok {
		t.Fatal("Esc on the unavailable screen did not request BackMsg")
	}
}
