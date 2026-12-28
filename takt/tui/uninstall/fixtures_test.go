package uninstall_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/uninstall"
)

// fixtureRoot is never created: the not-installed fixture must not depend on the machine.
const fixtureRoot = "/takt-fixture-home"

// fixtureOf renders the screen build returns at the fixture size.
func fixtureOf(build func() uninstall.Model) func(width, height int) string {
	return func(width, height int) string { return testutil.Sized(build(), width, height).View().Content }
}

func TestFixtureNotInstalled(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func() uninstall.Model { return uninstall.New(fixtureRoot) }))
}

func TestFixtureMemoryQuestion(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func() uninstall.Model { return memoryScreen(t) }))
}

// relativeScreen opens the screen over an installation under a relative root
// in a fresh working directory, so the retained-directory path the screen shows
// does not depend on the machine. edit may change the installed files first.
func relativeScreen(t *testing.T, edit func(root string), keys ...string) uninstall.Model {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	const root = "takt-fixture-home"
	if _, err := (lifecycle.Runtime{Model: testutil.FakeModel(t)}).Run(context.Background(), "install", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	if edit != nil {
		edit(root)
	}
	screen := testutil.Press(t, uninstall.New(root), toMessages(keys)...)
	// Goldens are found relative to the package directory.
	t.Chdir(wd)
	return screen
}

func toMessages(names []string) []tea.Msg {
	messages := make([]tea.Msg, len(names))
	for index, name := range names {
		messages[index] = name
	}
	return messages
}

func TestFixtureModifiedFiles(t *testing.T) {
	screen := relativeScreen(t, func(root string) {
		manifest, err := setup.LoadOwnershipManifest(root)
		if err != nil {
			t.Fatal(err)
		}
		paths := slices.Sorted(maps.Keys(manifest.Entries))
		for _, path := range paths[:2] {
			full := filepath.Join(root, filepath.FromSlash(path))
			content, err := os.ReadFile(full)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, append(content, []byte("\n# edited\n")...), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	})
	testutil.RequireFixtures(t, fixtureOf(func() uninstall.Model { return screen }))
}

func TestFixtureReview(t *testing.T) {
	screen := relativeScreen(t, nil, "enter")
	testutil.RequireFixtures(t, fixtureOf(func() uninstall.Model { return screen }))
}

func TestFixtureResult(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func() uninstall.Model {
		m, request := busyReview(t)
		return testutil.Press(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{
			LifecycleResult: lifecycle.LifecycleResult{
				Uninstall: setup.UninstallResult{Removed: []string{".config/opencode/agents/takt.md", ".config/opencode/opencode.json"}},
			},
			Action: runtime.ActionUninstall,
		}})
	}))
}

// Cleanup that did not complete is listed, not hidden behind the success.
func TestFixtureIncompleteResult(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func() uninstall.Model {
		m, request := busyReview(t)
		return testutil.Press(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{
			LifecycleResult: lifecycle.LifecycleResult{
				Uninstall: setup.UninstallResult{
					Removed:    []string{".config/opencode/opencode.json"},
					Preserved:  []string{".config/opencode/agents/takt.md"},
					Incomplete: []setup.IncompleteItem{{Subject: ".config/opencode/agents/takt.md", Cause: "permission denied"}},
				},
			},
			Action: runtime.ActionUninstall,
		}})
	}))
}
