package diagnostics_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/tui/diagnostics"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// fixtureRoot is never created: fixtures must not depend on the machine.
const fixtureRoot = "/takt-fixture-home"

// reportFixture renders the diagnostics screen once report has been collected.
func reportFixture(t *testing.T, report verify.Report) func(width, height int) string {
	return func(width, height int) string {
		model := installedModel(t)
		next, _ := model.Update(collected(t, model, report))
		return testutil.Sized(testutil.As[diagnostics.Model](t, next), width, height).View().Content
	}
}

func TestFixtureNotInstalled(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		return testutil.Sized(diagnostics.New(fixtureRoot), width, height).View().Content
	})
}

func TestFixtureChecking(t *testing.T) {
	testutil.RequireFixtures(t, func(width, height int) string {
		return testutil.Sized(installedModel(t), width, height).View().Content
	})
}

// A failed capability offers Repair first; unchecked ones read as unconfirmed.
func TestFixtureFailedReport(t *testing.T) {
	testutil.RequireFixtures(t, reportFixture(t, verify.Report{Checks: []verify.CheckResult{
		{ID: "mcp:opencode:takt_memory", State: verify.Verified},
		{ID: "mcp:opencode:codegraph", State: verify.NotVerified, Explanation: "OpenCode reports the MCP server failed to start."},
		{ID: "skills:opencode:takt", State: verify.NotVerifiable, Explanation: "Cannot query native OpenCode skills."},
	}}))
}

func TestFixtureVerifiedReport(t *testing.T) {
	testutil.RequireFixtures(t, reportFixture(t, verify.Report{Ready: true, FinalNote: "Checks cover what OpenCode states, not what agents do with it.", Checks: []verify.CheckResult{
		{ID: "mcp:opencode:takt_memory", State: verify.Verified},
		{ID: "mcp:opencode:codegraph", State: verify.Verified},
	}}))
}

func TestFixtureEmptyReport(t *testing.T) {
	testutil.RequireFixtures(t, reportFixture(t, verify.Report{FinalNote: "Nothing installed can be checked."}))
}
