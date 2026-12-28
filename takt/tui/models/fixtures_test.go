package models_test

import (
	"os"
	"testing"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/tui/models"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// fixtureRoot is never created: the unavailable fixture must not depend on the machine.
const fixtureRoot = "/takt-fixture-home"

// fixtureOf renders the screen build returns at the fixture size.
func fixtureOf(build func(width, height int) models.Model) func(width, height int) string {
	return func(width, height int) string {
		return testutil.Sized(build(width, height), width, height).View().Content
	}
}

// withUnavailableOpenCode makes OpenCode fail every request.
func withUnavailableOpenCode(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	testutil.WriteFakeTool(t, bin, "opencode", "#!/bin/sh\necho unavailable >&2\nexit 1\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// discovered answers the screen's own model discovery.
func discovered(t *testing.T, m models.Model) models.Model {
	next, _ := m.Update(m.Init()())
	return testutil.As[models.Model](t, next)
}

func TestFixtureUnavailable(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func(int, int) models.Model { return models.New(fixtureRoot) }))
}

func TestFixtureLoading(t *testing.T) {
	withFakeOpenCodeModels(t)
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	testutil.RequireFixtures(t, fixtureOf(func(width, height int) models.Model {
		return testutil.Press(t, testutil.Sized(models.New(root), width, height), "enter")
	}))
}

func TestFixtureAssignments(t *testing.T) {
	withFakeOpenCodeModels(t)
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	testutil.RequireFixtures(t, fixtureOf(func(width, height int) models.Model {
		return discovered(t, testutil.Sized(models.New(root), width, height))
	}))
}

// The model list shows its detail beside it on a wide terminal and the list alone on a narrow one.
func TestFixtureModelList(t *testing.T) {
	withFakeOpenCodeModels(t)
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	testutil.RequireFixtures(t, fixtureOf(func(width, height int) models.Model {
		return testutil.Press(t, discovered(t, testutil.Sized(models.New(root), width, height)), "enter")
	}))
}

// Enter on the first model chooses it on a wide terminal and opens its detail
// as a nested view on a narrow one.
func TestFixtureFirstModelEntered(t *testing.T) {
	withFakeOpenCodeModels(t)
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	testutil.RequireFixtures(t, fixtureOf(func(width, height int) models.Model {
		return testutil.Press(t, discovered(t, testutil.Sized(models.New(root), width, height)), "enter", "enter")
	}))
}

func TestFixtureModelListUnavailable(t *testing.T) {
	withUnavailableOpenCode(t)
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	testutil.RequireFixtures(t, fixtureOf(func(width, height int) models.Model {
		return testutil.Press(t, discovered(t, testutil.Sized(models.New(root), width, height)), "enter")
	}))
}

func TestFixtureResult(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func(width, height int) models.Model {
		m, request := busyModel(t)
		return testutil.Press(t, m, runtime.ActionResultMsg{Request: request, Result: runtime.ActionResult{
			LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{".config/opencode/opencode.json"}}},
		}})
	}))
}
