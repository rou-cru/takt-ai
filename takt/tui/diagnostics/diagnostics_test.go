// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package diagnostics_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/diagnostics"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// installedModel returns a diagnostics screen over a root that holds an installation, so it starts collecting.
func installedModel(t *testing.T) diagnostics.Model {
	t.Helper()
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	return diagnostics.New(root)
}

// collected answers the model's own collection with report: it asks Init for
// the request the screen waits for and replies under its ID.
func collected(t *testing.T, model diagnostics.Model, report verify.Report) diagnostics.ReportMsg {
	t.Helper()
	pending, ok := model.Init()().(diagnostics.ReportMsg)
	if !ok {
		t.Fatal("Init() did not collect a report")
	}
	return diagnostics.ReportMsg{ID: pending.ID, Report: report}
}

func diagHeader(step string) ui.Header { return ui.Header{Task: texts.MenuDiagnostics, Step: step} }

func renderDiagnostics(t *testing.T, model diagnostics.Model) string {
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 400, Height: 60})
	return ansi.Strip(testutil.As[diagnostics.Model](t, updated).View().Content)
}

func requireBackOnEscape(t *testing.T, model diagnostics.Model) {
	t.Helper()
	_, command := model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if command == nil {
		t.Fatal("Escape returned no navigation command")
	}
	if _, ok := command().(ui.BackMsg); !ok {
		t.Fatal("Escape did not request BackMsg")
	}
}

func TestNotInstalledDiagnosticsSkipsCollectionAndReturnsToMenu(t *testing.T) {
	model := diagnostics.New(t.TempDir())
	if model.Init() != nil {
		t.Fatal("Init() should skip collection when nothing is installed")
	}
	if got := model.Header(); got != diagHeader(texts.StepChecking) {
		t.Fatalf("Header() = %v, want %v", got, diagHeader(texts.StepChecking))
	}
	if got := renderDiagnostics(t, model); !strings.Contains(got, setup.NotInstalledMessage) {
		t.Fatalf("View() = %q, want not-installed message", got)
	}
	requireBackOnEscape(t, model)
}

func TestDiagnosticsCollectingAndReportViews(t *testing.T) {
	model := installedModel(t)
	if model.Init() == nil {
		t.Fatal("Init() should start collection while installed-state checks are pending")
	}
	if got := renderDiagnostics(t, model); !strings.Contains(got, texts.DiagBusy) {
		t.Fatalf("collecting View() = %q, want pending status", got)
	}

	empty := verify.Report{FinalNote: "No capabilities were reported."}
	updated, command := model.Update(collected(t, model, empty))
	model = testutil.As[diagnostics.Model](t, updated)
	if command != nil {
		t.Fatalf("Update(report) returned a command %v", command)
	}
	if got := model.Header(); got != diagHeader(texts.StepCapabilities) {
		t.Fatalf("Header() = %v, want %v", got, diagHeader(texts.StepCapabilities))
	}
	if got := renderDiagnostics(t, model); !strings.Contains(got, texts.DiagNone) || !strings.Contains(got, empty.FinalNote) {
		t.Fatalf("empty report View() = %q, want empty-report warning and final note", got)
	}

	populated := verify.Report{
		Checks: []verify.CheckResult{
			{ID: "mcp:opencode:takt_memory", State: verify.NotVerified, Explanation: "absent from installed configuration"},
			{ID: "memory:service", State: verify.NotVerified, Explanation: "memory service is not running"},
		},
	}
	updated, _ = model.Update(collected(t, model, populated))
	model = testutil.As[diagnostics.Model](t, updated)
	got := renderDiagnostics(t, model)
	for _, want := range []string{"Memory", "Memory service", "absent from installed configuration", "memory service is not running"} {
		if !strings.Contains(got, want) {
			t.Fatalf("populated report View() = %q, want %q", got, want)
		}
	}
	if strings.Contains(got, "mcp:opencode") || strings.Contains(got, "memory:service") {
		t.Fatalf("populated report View() = %q, must name capabilities, never check IDs", got)
	}
	requireBackOnEscape(t, model)
}

func TestDiagnosticsKeepsStateOnResizeAndUnrelatedMessages(t *testing.T) {
	model := installedModel(t)
	updated, command := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if command != nil {
		t.Fatalf("resize returned a command %v", command)
	}
	model = testutil.As[diagnostics.Model](t, updated)
	updated, command = model.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	model, ok := updated.(diagnostics.Model)
	if !ok {
		t.Fatalf("Update returned %T, want diagnostics.Model", updated)
	}
	if command != nil || model.Header() != diagHeader(texts.StepChecking) {
		t.Fatal("unrelated input changed state or emitted a command")
	}
	if got := renderDiagnostics(t, model); !strings.Contains(got, texts.DiagBusy) {
		t.Fatalf("View() = %q, want the screen still collecting", got)
	}
}

// A failed capability offers Repair first; it asks to open the configure flow.
func TestFailedReportOffersRepair(t *testing.T) {
	failed := verify.Report{Checks: []verify.CheckResult{{ID: "mcp:opencode:takt_memory", State: verify.NotVerified, Explanation: "absent"}}}
	installed := installedModel(t)
	updated, _ := installed.Update(collected(t, installed, failed))
	model := testutil.As[diagnostics.Model](t, updated)
	if got := renderDiagnostics(t, model); !strings.Contains(got, texts.ActionRepair) {
		t.Fatalf("failed report must offer Repair:\n%s", got)
	}
	_, command := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if command == nil {
		t.Fatal("Repair returned no command")
	}
	if _, ok := command().(diagnostics.OpenRepairMsg); !ok {
		t.Fatal("Repair must ask to open the configure flow")
	}
	again := installedModel(t)
	passed, _ := again.Update(collected(t, again, verify.Report{Ready: true, Checks: []verify.CheckResult{{ID: "mcp:opencode:takt_memory", State: verify.Verified}}}))
	passedModel, ok := passed.(diagnostics.Model)
	if !ok {
		t.Fatalf("Update returned %T, want diagnostics.Model", passed)
	}
	if got := renderDiagnostics(t, passedModel); strings.Contains(got, texts.ActionRepair) {
		t.Fatalf("a passing report must not offer Repair:\n%s", got)
	}
}

// A report that answers another collection is ignored: the screen keeps
// waiting for its own.
func TestReportOfAnotherCollectionIsIgnored(t *testing.T) {
	model := installedModel(t)
	stale := collected(t, model, verify.Report{FinalNote: "stale"})
	stale.ID++
	updated, _ := model.Update(stale)
	if got := testutil.As[diagnostics.Model](t, updated); got.Header() != diagHeader(texts.StepChecking) || strings.Contains(renderDiagnostics(t, got), "stale") {
		t.Fatalf("a report of another collection was shown:\n%s", renderDiagnostics(t, got))
	}
}
