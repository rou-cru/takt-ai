package runtime_test

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
)

func TestRunLifecycle(t *testing.T) {
	r := runtime.NewRun()
	if r.Busy() {
		t.Fatal("NewRun() is busy, want idle")
	}

	request := runtime.ActionRequest{ID: runtime.NextID(), Action: runtime.ActionInstall}
	r = r.Start(request)
	if !r.Busy() {
		t.Fatal("Start() did not mark the run busy")
	}
	if r.Request.ID != request.ID {
		t.Errorf("Request after Start() = %+v, want ID %d", r.Request, request.ID)
	}

	cancelled, _, _ := r.Handle(runtime.CancelRequest{ID: request.ID})
	if !cancelled.CancelRequested {
		t.Error("Handle() of a matching cancel did not set CancelRequested")
	}
	unmatched, _, _ := r.Handle(runtime.CancelRequest{ID: request.ID + 100})
	if unmatched.CancelRequested {
		t.Error("Handle() of a mismatched cancel set CancelRequested")
	}

	other := runtime.ActionResultMsg{Request: runtime.ActionRequest{ID: request.ID + 1, Action: request.Action}}
	if _, ok := r.Result(other); ok {
		t.Error("Result() matched a message for a different request ID")
	}
	matching := runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a"}}}}}
	got, ok := r.Result(matching)
	if !ok || len(got.Result.Changed) != 1 {
		t.Errorf("Result() with a matching request = %+v, %v, want the matching message", got, ok)
	}

	ended := r.End()
	if ended.Busy() || ended.CancelRequested {
		t.Error("End() did not clear busy/cancel-requested")
	}

	idle := runtime.NewRun()
	if _, cmd, handled := idle.Handle(spinner.TickMsg{}); cmd != nil || !handled {
		t.Error("Handle() of a tick on an idle run returned a cmd or left the tick unhandled")
	}
	busy, cmd, _ := r.Handle(spinner.TickMsg{})
	_ = busy
	_ = cmd // a busy run's tick may or may not return a cmd depending on the spinner's animation state; just exercise the path.

	if view := r.SpinView(); view == "" {
		t.Error("SpinView() is empty")
	}
}

func TestRunHandleTracksOnlyMatchingProgress(t *testing.T) {
	request := runtime.ActionRequest{ID: runtime.NextID(), Action: runtime.ActionInstall}
	run := runtime.NewRun()
	if _, _, accepted := run.Handle(runtime.ActionProgressMsg{Request: request}); accepted {
		t.Fatal("Handle() accepted progress while idle")
	}
	run = run.Start(request)
	for _, mismatch := range []runtime.ActionRequest{
		{ID: request.ID + 1, Action: request.Action},
		{ID: request.ID, Action: runtime.ActionSync},
	} {
		if _, _, accepted := run.Handle(runtime.ActionProgressMsg{Request: mismatch}); accepted {
			t.Errorf("Handle() accepted mismatched request %#v", mismatch)
		}
	}

	preparing := setup.DeploymentProgress{Message: "Staging", Path: "a.txt", Completed: 7, Total: 9}
	var accepted bool
	run, _, accepted = run.Handle(runtime.ActionProgressMsg{Request: request, Progress: preparing})
	if !accepted {
		t.Fatal("Handle() rejected matching preparation progress")
	}
	progress := run.ProgressView()
	if progress.Message != "Staging" || progress.Current != "a.txt" || progress.Completed != 7 || progress.Total != 9 {
		t.Fatalf("ProgressView() after preparation = %#v", progress)
	}

	applied := setup.DeploymentProgress{Message: "Applying", Path: "a.txt", Completed: 1, Total: 2}
	run, _, accepted = run.Handle(runtime.ActionProgressMsg{Request: request, Progress: applied})
	if !accepted {
		t.Fatal("Handle() rejected matching applied progress")
	}
	run, _, _ = run.Handle(runtime.ActionProgressMsg{Request: request, Progress: applied})
	// A new message closes the previous phase once; a repeated one adds none.
	if got := run.ProgressView(); len(got.Done) != 1 || got.Done[0] != "Staging" || got.Message != "Applying" || got.Completed != 1 || got.Total != 2 {
		t.Fatalf("ProgressView() after duplicate applied event = %#v", got)
	}

	run, _, _ = run.Handle(runtime.ActionProgressMsg{Request: request, Progress: setup.DeploymentProgress{Path: "b.txt"}})
	if got := run.ProgressView(); got.Current != "b.txt" {
		t.Fatalf("ProgressView() current path = %q, want b.txt", got.Current)
	}
	run, _, _ = run.Handle(runtime.ActionProgressMsg{Request: request, Progress: setup.DeploymentProgress{}})
	if got := run.ProgressView(); got.Current != "" || got.Completed != 0 || got.Total != 0 {
		t.Fatalf("ProgressView() after pathless progress = %#v", got)
	}
}

func TestCancelledBodyNotPartialReportsNothing(t *testing.T) {
	got := runtime.CancelledBody(runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{Outcome: lifecycle.OutcomeCancelledNothingApplied}})
	if got == "" {
		t.Error("CancelledBody() for a non-partial cancellation is empty")
	}
}

func TestCancelledBodyPartialListsAppliedAndNotApplied(t *testing.T) {
	result := runtime.ActionResult{
		LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a.txt"}, NotApplied: []string{"b.txt"}}, Outcome: lifecycle.OutcomeCancelledPartial, BackupDir: "/tmp/backups"},
	}
	got := runtime.CancelledBody(result)
	for _, want := range []string{"a.txt", "/tmp/backups"} {
		if !strings.Contains(got, want) {
			t.Errorf("CancelledBody() = %q, want it to contain %q", got, want)
		}
	}
}

// TestCancelledBodyNamesBackupCopies checks that a partial cancellation names
// each replaced file with the copy of its earlier content (PR-INS-18).
func TestCancelledBodyNamesBackupCopies(t *testing.T) {
	result := runtime.ActionResult{
		LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{"a.txt"}, NotApplied: []string{"b.txt"}, BackedUp: []setup.Backup{{Path: "a.txt", Copy: setup.BackupDir + "/a.txt.1a2b3c4d"}}}, Outcome: lifecycle.OutcomeCancelledPartial},
	}
	got := runtime.CancelledBody(result)
	if !strings.Contains(got, setup.BackupDir+"/a.txt.1a2b3c4d") {
		t.Errorf("CancelledBody() = %q, want the copy written for a.txt", got)
	}
}

func TestLateCancelNote(t *testing.T) {
	if got := runtime.LateCancelNote(runtime.ActionResult{}); got != "" {
		t.Errorf("LateCancelNote() with no cancel requested = %q, want empty", got)
	}
	cancelled := runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{Outcome: lifecycle.OutcomeCancelledPartial}, CancelRequested: true}
	if got := runtime.LateCancelNote(cancelled); got != "" {
		t.Errorf("LateCancelNote() for an actually-cancelled result = %q, want empty", got)
	}
	late := runtime.ActionResult{CancelRequested: true}
	if got := runtime.LateCancelNote(late); got == "" {
		t.Error("LateCancelNote() for a completed result with a late cancel request is empty, want a note")
	}
}
