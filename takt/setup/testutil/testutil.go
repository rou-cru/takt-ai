// Package testutil provides shared test helpers for setup and CLI test suites.
package testutil

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
)

// TestPlanRequest builds an OpenCode setup.PlanRequest. It is shared between
// takt/setup and takt/cli test suites to avoid duplicating the same builder
// in two packages.
func TestPlanRequest() setup.PlanRequest {
	return setup.PlanRequest{}
}

// TargetPlans resolves request's components and builds its target plans.
func TargetPlans(t testing.TB, request setup.PlanRequest) []setup.TargetPlan {
	t.Helper()
	components, _, err := setup.ResolveComponents(request.Components)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := setup.BuildTargetPlans(request, components)
	if err != nil {
		t.Fatal(err)
	}
	return plans
}

// Object returns the JSON object reached from parent by following keys, failing
// the test when a step is missing or is not an object.
func Object(t testing.TB, parent map[string]any, keys ...string) map[string]any {
	t.Helper()
	current := parent
	for _, key := range keys {
		next, ok := current[key].(map[string]any)
		if !ok {
			t.Fatalf("%q is %T, want a JSON object", key, current[key])
		}
		current = next
	}
	return current
}
