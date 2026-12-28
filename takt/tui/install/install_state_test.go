package install_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/install"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
	"github.com/rou-cru/takt-ai/takt/verify"
)

const (
	// otherModel is the model assigned to some agents so the review has to group by model.
	otherModel = "openai/gpt-6-luna"
	// uncertainPlugin is a managed artifact whose pre-existing content makes an uncertain conflict.
	uncertainPlugin = ".config/opencode/plugins/takt-dag/tui.tsx"
	// shortWindowHeight is short enough that the review needs scrolling.
	shortWindowHeight = 20
)

// seedFile writes content at the root-relative path.
func seedFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// conflictRoot holds an incompatible config (invalid JSON) and an uncertain plugin file.
func conflictRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	seedFile(t, root, opencode.ConfigPath(), "{not json")
	seedFile(t, root, uncertainPlugin, "user edit")
	return root
}

// keptUncertainRoot holds only the uncertain plugin file.
func keptUncertainRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	seedFile(t, root, uncertainPlugin, "user edit")
	return root
}

func shows(t *testing.T, m install.Model, wants ...string) {
	t.Helper()
	got := view(t, m)
	for _, want := range wants {
		if !testutil.Shows(got, want) {
			t.Errorf("view missing %q:\n%s", want, got)
		}
	}
}

func TestComponentChecklistTogglesAndMakesFlowDirty(t *testing.T) {
	m := press(t, reviewModel(t, t.TempDir()), "left", "enter")
	shows(t, m, texts.ComponentsIntro, "Context7")

	m = press(t, m, "space")
	if !m.Dirty() {
		t.Fatal("Dirty() after a toggle = false")
	}
	if m = press(t, m, "space"); m.Dirty() {
		t.Error("Dirty() after toggling back = true, want the baseline restored")
	}
	// The checklist keeps focus on its rows whatever key moves it.
	for _, k := range []string{"up", "down", "tab"} {
		if m = press(t, m, k); m.Step() != install.StepComponents {
			t.Fatalf("step = %v after %s, want the checklist", m.Step(), k)
		}
		shows(t, m, "Context7")
	}
}

func TestPageKeyScrollsAndBusyIgnoresKeys(t *testing.T) {
	withoutOpenCode(t)
	m := reviewModel(t, t.TempDir())
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: shortWindowHeight})
	before := m.View().Content
	if m = update(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown}); m.View().Content == before {
		t.Error("PgDn did not scroll")
	}

	m, _ = busyModel(t, t.TempDir())
	if got, cmd := m.Update(testutil.Key("enter")); cmd != nil || testutil.As[install.Model](t, got).Step() != install.StepReview {
		t.Error("a key while busy changed the flow")
	}
	shows(t, m, texts.BusyInstallation)

	m, _ = func() (install.Model, tea.Cmd) {
		next, cmd := open(t, install.New(testutil.InstalledRoot(t, setup.PlanRequest{}))).Update(testutil.Key("enter"))
		return testutil.As[install.Model](t, next), cmd
	}()
	shows(t, m, texts.BusyConfiguration)
	if got := m.Header().Step; got != texts.StepApplying {
		t.Errorf("Header().Step while configuring and busy = %q, want %q", got, texts.StepApplying)
	}
}

func TestConflictsScreenBlocksUntilIncompatibleFileIsRestored(t *testing.T) {
	m := open(t, install.New(conflictRoot(t)))
	if m.Step() != install.StepConflicts {
		t.Fatalf("step = %v, want the file decisions", m.Step())
	}
	shows(t, m,
		texts.ConflictsIntro, opencode.ConfigPath(), texts.ConflictKnown, texts.ConflictAlternative,
		uncertainPlugin, texts.ConflictUncertain, texts.ConflictRecommend,
		fmt.Sprintf(texts.KeepCannotWorkFmt, opencode.ConfigPath(), ""))

	// Enter on each file keeps it and moves on; on the last file it would
	// advance, but the kept incompatible file holds the flow here.
	if m = press(t, m, "enter", "enter"); m.Step() != install.StepConflicts {
		t.Fatalf("step = %v, want the flow held while the incompatible file is kept", m.Step())
	}

	// Restore Takt for the incompatible file (second row of the first file).
	m = press(t, m, "up", "enter")
	if !m.Dirty() {
		t.Error("Dirty() after restoring = false")
	}
	if !strings.Contains(view(t, m), theme.Icon.Chosen+texts.RestoreTakt) {
		t.Errorf("the restored file's choice is not visible once focus moved:\n%s", view(t, m))
	}
	// Choosing Keep again clears it.
	if m = press(t, m, "up", "up", "enter"); m.Dirty() {
		t.Error("Dirty() after Keep, want the restore cleared")
	}
	// Restore it again, then Enter on the last file advances to review.
	if m = press(t, m, "up", "enter", "enter"); m.Step() != install.StepReview {
		t.Fatalf("step = %v, want review once the blocker is restored", m.Step())
	}
	if m = press(t, m, "esc"); m.Step() != install.StepConflicts {
		t.Errorf("step = %v, want Esc on review to return to conflicts", m.Step())
	}
	// Conflicts are the flow's first step here, so Back leaves the flow.
	if _, cmd := m.Update(testutil.Key("esc")); cmd == nil {
		t.Error("Esc on the first step must leave the flow")
	} else if _, ok := cmd().(ui.BackMsg); !ok {
		t.Error("Esc on the first step must request BackMsg")
	}
}

func TestReviewListsEveryChangeCategory(t *testing.T) {
	root := testutil.InstalledRoot(t, setup.PlanRequest{
		OpenCodeModelOverrides: map[string]model.ModelAssignment{"dev": {Model: otherModel}, "fix": {Model: otherModel}},
	})
	seedFile(t, root, uncertainPlugin, "user edit")
	seedFile(t, root, opencode.ConfigPath(), `{"user":true}`)
	m := open(t, install.New(root))
	if m.Step() != install.StepConflicts {
		t.Fatalf("step = %v, want the file decision first", m.Step())
	}
	m = press(t, m, "enter") // keep my version of the uncertain file
	if m.Step() != install.StepReview {
		t.Fatalf("step = %v, want review", m.Step())
	}
	shows(t, m,
		fmt.Sprintf(texts.ReviewApplyFmt, "~/"+model.OpenCodeConfigDir), texts.ReviewScope, texts.GroupInstalls, texts.GroupDisk,
		fmt.Sprintf(texts.AgentModelsFmt, 2, otherModel), texts.InheritedModel,
		"MCP servers", "codegraph", "integrations", "updated",
		"opencode.json", texts.ConfigMerged,
		"tui.tsx"+texts.YourVersionKept, texts.FieldKept, texts.FieldUncertain,
		texts.ActionApplyChanges)
}

func TestReviewWithPlanErrorOffersOnlyPersonalize(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(uncertainPlugin)), 0o755); err != nil {
		t.Fatal(err)
	}
	m := open(t, install.New(root))
	if m.Step() != install.StepReview {
		t.Fatalf("step = %v, want review", m.Step())
	}
	shows(t, m, texts.CannotPrepareIntro, texts.NothingChangedRetry, texts.ActionPersonalize)
	if testutil.Shows(view(t, m), texts.ActionInstall) {
		t.Error("an unresolvable plan still offers Install")
	}
	// Personalize goes to the component checklist; Back returns to review.
	if m = press(t, m, "enter"); m.Step() != install.StepComponents {
		t.Fatalf("step = %v, want the components checklist", m.Step())
	}
	if m = press(t, m, "esc"); m.Step() != install.StepReview {
		t.Errorf("step = %v, want review", m.Step())
	}
	if _, cmd := open(t, install.New(root)).Update(testutil.Key("esc")); cmd == nil {
		t.Error("Esc on a failed review must leave the flow")
	} else if _, ok := cmd().(ui.BackMsg); !ok {
		t.Error("Esc on a failed review must request BackMsg")
	}
}

func TestInstallRequestPreservesKeptFilesAndRecordsAcceptedRisks(t *testing.T) {
	m := open(t, install.New(keptUncertainRoot(t)))
	m = press(t, m, "enter") // keep the uncertain file
	next, cmd := m.Update(testutil.Key("enter"))
	if !testutil.As[install.Model](t, next).Run().Busy() {
		t.Fatal("Install did not start the run")
	}
	request := testutil.ActionRequest(t, cmd)
	if request.Action != runtime.ActionInstall || !slices.Contains(request.PreservePaths, uncertainPlugin) {
		t.Fatalf("request = %+v, want install preserving the kept file", request)
	}
	if len(request.AcceptedRisks) != 1 || request.AcceptedRisks[0].Path != uncertainPlugin || request.AcceptedRisks[0].SHA256 == "" {
		t.Errorf("AcceptedRisks = %+v, want the uncertain kept file recorded", request.AcceptedRisks)
	}
}

func TestResultSuccessDetails(t *testing.T) {
	report := verify.Report{Ready: true}
	tests := []struct {
		name   string
		root   func(*testing.T) string
		keep   bool
		result runtime.ActionResult
		want   []string
		absent []string
	}{
		{
			name:   "install with preserved files and no verification",
			root:   keptUncertainRoot,
			keep:   true,
			result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a"}, Unchanged: []string{"b"}}, Uninstall: setup.UninstallResult{Preserved: []string{"c"}}}, CancelRequested: true},
			want: []string{fmt.Sprintf(texts.InstalledForFmt, texts.OpenCodeLabel), texts.LateCancel,
				fmt.Sprintf(texts.FilesChangedFmt, 1, 1) + fmt.Sprintf(texts.PreservedFmt, 1),
				texts.NotReady, fmt.Sprintf(texts.TakeEffectFmt, texts.OpenCodeLabel), "OpenCode tui.tsx"},
		},
		{
			name:   "configure with verified readiness and incomplete work",
			root:   func(t *testing.T) string { return testutil.InstalledRoot(t, setup.PlanRequest{}) },
			result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Incomplete: []string{"plugin-x: failed"}}}, Verify: &report},
			want:   []string{fmt.Sprintf(texts.UpdatedForFmt, texts.OpenCodeLabel), texts.IncompleteWorkIntro, texts.IncompleteWorkTitle, "plugin-x: failed"},
			absent: []string{texts.NotReady},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := open(t, install.New(tt.root(t)))
			if tt.keep {
				m = press(t, m, "enter")
			}
			m, cmd := func() (install.Model, tea.Cmd) {
				next, cmd := m.Update(testutil.Key("enter"))
				return testutil.As[install.Model](t, next), cmd
			}()
			m = update(t, m, runtime.ActionResultMsg{Request: testutil.ActionRequest(t, cmd), Result: tt.result})
			got := view(t, m)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("view missing %q:\n%s", want, got)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(got, absent) {
					t.Errorf("view must not contain %q:\n%s", absent, got)
				}
			}
		})
	}
}

func TestResultErrorNamesTheRightRetry(t *testing.T) {
	roots := map[string]func(*testing.T) string{
		texts.RetryInstall: func(t *testing.T) string { return t.TempDir() },
		texts.RetryApply:   func(t *testing.T) string { return testutil.InstalledRoot(t, setup.PlanRequest{}) },
	}
	for want, root := range roots {
		next, cmd := open(t, install.New(root(t))).Update(testutil.Key("enter"))
		m := update(t, testutil.As[install.Model](t, next), runtime.ActionResultMsg{Request: testutil.ActionRequest(t, cmd), Err: errors.New("disk full")})
		shows(t, m, "disk full", want, texts.ActionRetry)
	}
}

// Leaving the result: Keep current state after a partial stop and Esc both
// return to the menu.
func TestResultLeavesTheFlowAfterPartialStopAndOnEsc(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	partial := update(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{Outcome: lifecycle.OutcomeCancelledPartial}}})
	for name, leave := range map[string]install.Model{
		"keep current state": press(t, partial, "right"),
		"esc":                partial,
	} {
		input := "enter"
		if name == "esc" {
			input = "esc"
		}
		_, cmd := leave.Update(testutil.Key(input))
		if _, ok := cmd().(ui.BackMsg); !ok {
			t.Errorf("%s did not emit BackMsg", name)
		}
	}
}

func TestUnrelatedKeysAndMessagesLeaveReviewAlone(t *testing.T) {
	m := reviewModel(t, t.TempDir())
	if got, cmd := m.Update(testutil.Key("x")); cmd != nil || testutil.As[install.Model](t, got).Step() != install.StepReview {
		t.Error("an unrelated key changed the review")
	}
	if got, cmd := m.Update(struct{}{}); cmd != nil || testutil.As[install.Model](t, got).Step() != install.StepReview {
		t.Error("an unknown message changed the review")
	}
}

// A failure after applied work shows what that work changed and left unfinished.
func TestFailedInstallShowsWhatWasAlreadyApplied(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	m = update(t, m, runtime.ActionResultMsg{Request: request, Err: errors.New("disk full"), Result: runtime.ActionResult{
		LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{
			Changed:    []string{"agents/alpha.md"},
			Incomplete: []string{"memory model: download interrupted"},
			BackedUp:   []setup.Backup{{Path: "opencode.json", Copy: ".takt-backups/opencode.json"}},
		}},
	}})
	shown := view(t, m)
	for _, want := range []string{"disk full", texts.OutcomeAppliedHead, "agents/alpha.md", texts.IncompleteWorkTitle, "download interrupted", ".takt-backups/opencode.json", texts.RetryInstall} {
		if !testutil.Shows(shown, want) {
			t.Errorf("failed result omitted %q:\n%s", want, shown)
		}
	}
}

// An installed record that no longer matches the catalog is reported, not
// replaced by an empty selection, and offers no commit.
func TestInstalledRecordOutsideTheCatalogIsShown(t *testing.T) {
	m := open(t, install.New(testutil.InstalledRoot(t, setup.PlanRequest{Components: []string{"no-such-component"}})))
	shown := view(t, m)
	if m.Step() != install.StepReview || !testutil.Shows(shown, texts.CannotPrepareIntro) || !testutil.Shows(shown, "no-such-component") {
		t.Fatalf("step %v, the invalid record was not shown:\n%s", m.Step(), shown)
	}
	for _, label := range []string{texts.ActionApplyChanges, texts.ActionInstall} {
		if testutil.Shows(shown, label) {
			t.Errorf("review offers %q over a record it could not read:\n%s", label, shown)
		}
	}
	if _, cmd := m.Update(testutil.Key("enter")); cmd != nil {
		t.Fatal("confirming an unreadable record started work")
	}
}

// Retrying an upgrade over an unreadable record reads it again: still
// unreadable, it stays reported and nothing runs; once readable, the upgrade
// takes its choices, never every component.
func TestUpgradeRetryRereadsTheRecord(t *testing.T) {
	root := testutil.InstalledRoot(t, setup.PlanRequest{Components: []string{"no-such-component"}})
	m := open(t, install.NewUpgrade(root))
	next, cmd := m.Update(testutil.Key("enter")) // Retry
	m = testutil.As[install.Model](t, next)
	if cmd != nil || !testutil.Shows(view(t, m), "no-such-component") {
		t.Fatalf("retry over an unreadable record started work or hid it:\n%s", view(t, m))
	}
	if err := setup.RecordInstallation(root, setup.PlanRequest{Components: []string{}}); err != nil {
		t.Fatal(err)
	}
	m = press(t, m, "enter") // Retry
	request := testutil.ActionRequest(t, commit(t, m))
	if len(request.Components) != 0 {
		t.Fatalf("upgrade components = %v, want the recorded none", request.Components)
	}
}
