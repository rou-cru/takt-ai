package models_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/models"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

func TestOpenCodeTargetLoadsModelsAndSurfacesFailures(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			assertOpenCodeDiscoveryOutcome(t, fail)
		})
	}
}

// assertOpenCodeDiscoveryOutcome stubs the opencode binary to either report
// its models or fail, then drives the screen through init, load and selection,
// checking the loading state and final view match fail.
func assertOpenCodeDiscoveryOutcome(t *testing.T, fail bool) {
	t.Helper()
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	bin := t.TempDir()
	script := testutil.FakeOpenCodeModelsScript
	if fail {
		script = "#!/bin/sh\necho unavailable >&2\nexit 1\n"
	}
	testutil.WriteFakeTool(t, bin, "opencode", script)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := models.New(root)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("discovery was not started")
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = testutil.As[models.Model](t, next)
	if got := plain(m); !strings.Contains(got, fmt.Sprintf(texts.PickerLoadingFmt, texts.OpenCodeLabel)) {
		t.Fatalf("View() before discovery finished = %q, want the loading notice", got)
	}
	next, _ = m.Update(cmd())
	m = testutil.As[models.Model](t, next)
	want := "big-pickle"
	if fail {
		want = "unavailable"
	}
	got := plain(m)
	if strings.Contains(got, fmt.Sprintf(texts.PickerLoadingFmt, texts.OpenCodeLabel)) || !strings.Contains(got, want) {
		t.Fatalf("View() after discovery = %q, want %q and no loading notice", got, want)
	}
}
