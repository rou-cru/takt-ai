package uninstall_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/uninstall"
)

var (
	enterKey = tea.KeyPressMsg{Code: tea.KeyEnter}
	tabKey   = tea.KeyPressMsg{Code: tea.KeyTab}
)

// installedRootWithModifiedFile installs a real root then edits one
// Takt-managed file, so the uninstall preview finds it as user-edited and
// StateModified asks what to do with it. The edited file is the first managed
// path in sorted order, so every run edits the same one.
func installedRootWithModifiedFile(t *testing.T) (string, string) {
	t.Helper()
	install := func(root string) error {
		_, err := (lifecycle.Runtime{Model: testutil.FakeModel(t)}).Run(context.Background(), "install", root, setuputil.TestPlanRequest())
		return err
	}
	return testutil.InstalledRootWithEdit(t, install, func(root string) string { return testutil.ManagedPaths(t, root)[0] })
}

func TestUninstallFullFlowKeepModifiedFile(t *testing.T) {
	// The uninstall deletes the memory directory: this test must never reach the user's.
	t.Setenv(memory.EnvDir, filepath.Join(t.TempDir(), "absent"))
	root, edited := installedRootWithModifiedFile(t)
	m := uninstall.New(root)
	if m.State() != uninstall.StateModified {
		t.Fatalf("State() = %v, want StateModified", m.State())
	}
	if got := testutil.ViewText(m); !strings.Contains(got, edited) {
		t.Fatalf("modified View() = %q, want it to list %q", got, edited)
	}

	// Decide the one modified file: Enter on row 0 (Keep mine).
	next, _ := m.Update(enterKey)
	m = testutil.As[uninstall.Model](t, next)
	if !m.Dirty() {
		t.Fatal("Dirty() after deciding a retention choice = false, want true")
	}

	// The only file is decided, so the flow advances to the memory question.
	if m.State() != uninstall.StateMemory {
		t.Fatalf("State() after deciding the modified file = %v, want StateMemory", m.State())
	}

	// Retain is preselected: Enter chooses it and advances to review.
	next, _ = m.Update(enterKey)
	m = testutil.As[uninstall.Model](t, next)
	if m.State() != uninstall.StateReview {
		t.Fatalf("State() after the memory question = %v, want StateReview", m.State())
	}
	if got := testutil.ViewText(m); !strings.Contains(got, "Uninstall") {
		t.Errorf("review View() = %q, want it to mention the uninstall action", got)
	}

	// Focus starts on Back; the destructive action needs a deliberate move.
	moved, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m = testutil.As[uninstall.Model](t, moved)
	restoring, cmd := m.Update(enterKey)
	m = testutil.As[uninstall.Model](t, restoring)
	if cmd == nil {
		t.Fatal("confirming the uninstall produced no command")
	}
	if !m.Run().Busy() {
		t.Fatal("model is not busy after starting the uninstall action")
	}

	requestMsg := cmd()
	request, ok := requestMsg.(runtime.ActionRequest)
	if !ok {
		t.Fatalf("uninstall command message = %#v, want runtime.ActionRequest", requestMsg)
	}
	if request.Action != runtime.ActionUninstall {
		t.Fatalf("request.Action = %v, want ActionUninstall", request.Action)
	}
	if len(request.RetainPaths) != 1 || request.RetainPaths[0] != edited {
		t.Fatalf("request.RetainPaths = %v, want [%q] (kept)", request.RetainPaths, edited)
	}
	if !request.RetainMemory {
		t.Fatal("request.RetainMemory = false, want the default to retain")
	}

	resultMsg, ok := (runtime.Adapter{}).Command(context.Background(), request)().(runtime.ActionResultMsg)
	if !ok || resultMsg.Err != nil {
		t.Fatalf("command message = %#v, want a successful runtime.ActionResultMsg", resultMsg)
	}
	next, _ = m.Update(resultMsg)
	m = testutil.As[uninstall.Model](t, next)
	if m.State() != uninstall.StateResult {
		t.Fatalf("State() after the result = %v, want StateResult", m.State())
	}
	if m.Run().Busy() {
		t.Error("model is still busy after the result was consumed")
	}
	if got := testutil.ViewText(m); got == "" {
		t.Error("result View() is empty")
	}
	if setup.IsInstalled(root) {
		t.Error("IsInstalled() after a completed uninstall = true, want false")
	}
}

func TestUninstallReviewBackReturnsToMemory(t *testing.T) {
	root := testutil.InstalledRoot(t, setuputil.TestPlanRequest())
	m := uninstall.New(root)
	if m.State() != uninstall.StateMemory {
		t.Fatalf("State() with nothing on disk = %v, want StateMemory (no modified files to ask about)", m.State())
	}

	next, _ := m.Update(tabKey)
	m = testutil.As[uninstall.Model](t, next)
	next, _ = m.Update(enterKey)
	m = testutil.As[uninstall.Model](t, next)
	if m.State() != uninstall.StateReview {
		t.Fatalf("State() = %v, want StateReview", m.State())
	}

	// Footer starts on actionBack, never on the destructive action.
	next, cmd := m.Update(enterKey)
	m = testutil.As[uninstall.Model](t, next)
	if cmd != nil {
		t.Error("Back from review returned a command, want a plain state change")
	}
	if m.State() != uninstall.StateMemory {
		t.Fatalf("State() after Back from review = %v, want StateMemory", m.State())
	}
}

func TestUninstallNotInstalledGuard(t *testing.T) {
	m := uninstall.New(t.TempDir())
	if m.State() != uninstall.StateNotInstalled {
		t.Fatalf("State() on a fresh root = %v, want StateNotInstalled", m.State())
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd == nil {
		t.Fatal("Esc on the not-installed screen produced no command")
	}
}
