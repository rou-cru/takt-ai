package drift_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/tui/drift"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// fixtureRoot is never created: the not-installed fixture must not depend on the machine.
const fixtureRoot = "/takt-fixture-home"

// fixtureOf renders the screen build returns at the fixture size.
func fixtureOf(build func() drift.Model) func(width, height int) string {
	return func(width, height int) string { return testutil.Sized(build(), width, height).View().Content }
}

func TestFixtureNotInstalled(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func() drift.Model { return drift.New(fixtureRoot) }))
}

func TestFixtureChecking(t *testing.T) {
	root := testutil.InstalledRoot(t, setup.PlanRequest{})
	testutil.RequireFixtures(t, fixtureOf(func() drift.Model { return drift.New(root) }))
}

func TestFixtureCleanReport(t *testing.T) {
	root := cleanRoot(t).root
	testutil.RequireFixtures(t, fixtureOf(func() drift.Model { return scanned(t, root, setup.BuildVersion) }))
}

func TestFixtureDriftReport(t *testing.T) {
	root := driftedRoot(t).root
	testutil.RequireFixtures(t, fixtureOf(func() drift.Model { return scanned(t, root, setup.BuildVersion) }))
}

func TestFixtureSelect(t *testing.T) {
	root := driftedRoot(t).root
	testutil.RequireFixtures(t, fixtureOf(func() drift.Model {
		return testutil.Press(t, scanned(t, root, setup.BuildVersion), "enter", "space", "down")
	}))
}

func TestFixtureReview(t *testing.T) {
	testutil.RequireFixtures(t, fixtureOf(func() drift.Model {
		m, _ := reviewScreen(t)
		return m
	}))
}

func TestFixtureResult(t *testing.T) {
	f := driftedRoot(t)
	testutil.RequireFixtures(t, fixtureOf(func() drift.Model {
		return result(t, runtime.ActionResult{LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{f.missing, f.edited}}}}, nil)
	}))
}
