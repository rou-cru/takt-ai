package install_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/tui/install"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// fixtureRoot is never created: fixtures must not depend on the machine.
const fixtureRoot = "/takt-fixture-home"

var sized = testutil.Sized[install.Model]

func TestFixtureReview(t *testing.T) {
	withoutOpenCode(t)
	testutil.RequireFixtures(t, func(width, height int) string {
		return sized(open(t, install.New(fixtureRoot)), width, height).View().Content
	})
}

// The wait for the plan, before the review has anything to show.
func TestFixturePreparing(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		return sized(install.New(fixtureRoot), width, height).View().Content
	})
}

func TestFixtureComponents(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		return sized(press(t, open(t, install.New(fixtureRoot)), "left", "enter"), width, height).View().Content
	})
}

// An incompatible and an uncertain file, each waiting for its decision.
func TestFixtureConflicts(t *testing.T) {
	root := conflictRoot(t)
	testutil.RequireFixtures(t, func(width, height int) string {
		return sized(open(t, install.New(root)), width, height).View().Content
	})
}

func TestFixtureBusy(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		m, _ := busyModel(t, fixtureRoot)
		return sized(m, width, height).View().Content
	})
}

func TestFixtureResult(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		next, cmd := open(t, install.New(fixtureRoot)).Update(testutil.Key("enter"))
		m := testutil.As[install.Model](t, next)
		next, _ = m.Update(runtime.ActionResultMsg{Request: testutil.ActionRequest(t, cmd), Result: runtime.ActionResult{
			LifecycleResult: lifecycle.LifecycleResult{DeploymentResult: setup.DeploymentResult{Changed: []string{".config/opencode/opencode.json"}}},
			Verify: &verify.Report{Checks: []verify.CheckResult{
				{ID: "mcp:opencode:takt_memory", State: verify.Verified, Explanation: "OpenCode API reports the MCP server connected."},
				{ID: "skills:opencode:takt", State: verify.NotVerifiable, Explanation: "Cannot query native OpenCode skills."},
			}},
		}})
		return sized(testutil.As[install.Model](t, next), width, height).View().Content
	})
}
