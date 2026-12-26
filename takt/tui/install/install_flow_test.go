package install_test

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/install"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

var (
	enterKey = tea.KeyPressMsg{Code: tea.KeyEnter}
)

// nonJSONManagedPath selects a non-mergeable artifact from the path-sorted
// install plan. The ownership manifest also contains runtime binaries, which
// are not part of the plan checked for installation conflicts.
func nonJSONManagedPath(t *testing.T) string {
	t.Helper()
	plans := setuputil.TargetPlans(t, setuputil.TestPlanRequest())
	for _, plan := range plans {
		for _, artifact := range plan.Artifacts {
			if !strings.HasSuffix(artifact.Path, ".json") {
				return artifact.Path
			}
		}
	}
	t.Fatal("no non-JSON artifact found in the install plan")
	return ""
}

func TestInstallConflictFlow(t *testing.T) {
	const userContent = "pre-existing user content that will not match"
	conflictPath := nonJSONManagedPath(t)

	root := t.TempDir()
	full := filepath.Join(root, filepath.FromSlash(conflictPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(full, []byte(userContent), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	// The flow prepares the default plan on open and lands on the decision
	// the pre-existing file needs.
	m := open(t, install.New(root))
	if m.Step() != install.StepConflicts {
		t.Fatalf("Step() on open = %v, want StepConflicts (check that %q is really a conflict)", m.Step(), conflictPath)
	}
	if got := testutil.ViewText(m); !strings.Contains(got, conflictPath) {
		t.Fatalf("conflicts View() = %q, want it to name %q", got, conflictPath)
	}

	// Choose "restore Takt's version" for the one conflict (row 1): Down
	// moves onto it and Enter records it; as the last file, it advances.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = testutil.As[install.Model](t, next)
	next, _ = m.Update(enterKey)
	m = testutil.As[install.Model](t, next)
	if m.Step() != install.StepReview {
		t.Fatalf("Step() after resolving the conflict = %v, want StepReview", m.Step())
	}

	// Footer starts on the commit action; confirm it.
	restoring, cmd := m.Update(enterKey)
	m = testutil.As[install.Model](t, restoring)
	if cmd == nil {
		t.Fatal("confirming the review produced no command")
	}
	if !m.Run().Busy() {
		t.Fatal("model is not busy after starting the install action")
	}

	requestMsg := cmd()
	request, ok := requestMsg.(runtime.ActionRequest)
	if !ok {
		t.Fatalf("install command message = %#v, want runtime.ActionRequest", requestMsg)
	}
	if request.Action != runtime.ActionInstall {
		t.Fatalf("request.Action = %v, want ActionInstall", request.Action)
	}
	if contains(request.PreservePaths, conflictPath) {
		t.Fatalf("request.PreservePaths = %v, want it to exclude %q: choosing restore means Takt's version overwrites it, nothing is preserved", request.PreservePaths, conflictPath)
	}

	resultMsg, ok := runtime.NewAdapterFor(lifecycle.Runtime{Model: testutil.FakeModel(t), Archify: testutil.FakeArchify(t)}).Command(context.Background(), request)().(runtime.ActionResultMsg)
	if !ok || resultMsg.Err != nil {
		t.Fatalf("install command message = %#v, want a successful runtime.ActionResultMsg", resultMsg)
	}
	backup := path.Join(setup.BackupDir, conflictPath)
	if !slices.Contains(resultMsg.Result.BackedUp, setup.Backup{Path: conflictPath, Copy: backup}) {
		t.Fatalf("result.BackedUp = %v, want %q copied to %q", resultMsg.Result.BackedUp, conflictPath, backup)
	}
	next, _ = m.Update(resultMsg)
	m = testutil.As[install.Model](t, next)
	if m.Step() != install.StepResult {
		t.Fatalf("Step() after the result = %v, want StepResult", m.Step())
	}
	if m.Run().Busy() {
		t.Error("model is still busy after the result was consumed")
	}
	// Replacing the pre-existing file is never silent: the summary names it
	// and where its earlier content was copied.
	if got := testutil.ViewText(m); !strings.Contains(got, conflictPath) || !strings.Contains(got, setup.BackupDir) {
		t.Errorf("result View() = %q, want it to name the backed-up %q and %q", got, conflictPath, setup.BackupDir)
	}
	if !setup.IsInstalled(root) {
		t.Error("IsInstalled() after a completed install = false, want true")
	}
	if replaced, err := os.ReadFile(full); err != nil || strings.Contains(string(replaced), userContent) {
		t.Errorf("installed %s = %q, %v; want Takt's version in place of the user's", conflictPath, replaced, err)
	}
	if kept, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(backup))); err != nil || string(kept) != userContent {
		t.Errorf("backup %s = %q, %v; want the user's content", backup, kept, err)
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func TestInRootSymlinkSkillAllowsKeepAndBlocksRestore(t *testing.T) {
	conflictPath := nonJSONManagedPath(t)
	root := t.TempDir()
	target := filepath.Join(root, "real-skill.md")
	if err := os.WriteFile(target, []byte("custom skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, filepath.FromSlash(conflictPath))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	m := open(t, install.New(root))
	if m.Step() != install.StepConflicts {
		t.Fatalf("Step() = %v, want StepConflicts for symlinked path %q", m.Step(), conflictPath)
	}

	// Selecting "restore Takt's version" (Down + Enter) blocks advancing and shows the symlink error.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	current, ok := next.(install.Model)
	if !ok {
		t.Fatalf("Update returned %T, want install.Model", next)
	}
	next, _ = current.Update(enterKey)
	blocked := testutil.As[install.Model](t, next)
	if blocked.Step() != install.StepConflicts {
		t.Fatalf("Step() = %v, want StepConflicts when restoring symlinked path", blocked.Step())
	}
	if view := testutil.ViewText(blocked); !testutil.Shows(view, "contains a symlink") {
		t.Fatalf("conflicts view missing symlink block message:\n%s", view)
	}

	// Switching back to Keep (Up + Enter) unblocks advancing to StepReview.
	next, _ = blocked.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	unblocked, ok := next.(install.Model)
	if !ok {
		t.Fatalf("Update returned %T, want install.Model", next)
	}
	next, _ = unblocked.Update(enterKey)
	reviewed, ok := next.(install.Model)
	if !ok || reviewed.Step() != install.StepReview {
		t.Fatalf("Step() = %v, want StepReview when keeping symlinked path", next)
	}
}
