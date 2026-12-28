// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package verify_test

import (
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/verify"
)

func TestOrchestratorCheck(t *testing.T) {
	for _, tc := range []struct {
		name        string
		agents      string // body of /api/agent; empty means the fake OpenCode fails every route
		want        verify.State
		explanation string
	}{
		{name: "primary", agents: `{"data":[{"id":"takt","mode":"primary","hidden":false}]}`, want: verify.Verified},
		{name: "all", agents: `{"data":[{"id":"build","mode":"primary"},{"id":"takt","mode":"all"}]}`, want: verify.Verified},
		{name: "subagent only", agents: `{"data":[{"id":"takt","mode":"subagent"}]}`, want: verify.NotVerified},
		{name: "hidden primary", agents: `{"data":[{"id":"takt","mode":"primary","hidden":true}]}`, want: verify.NotVerified},
		{name: "hidden all", agents: `{"data":[{"id":"takt","mode":"all","hidden":true}]}`, want: verify.NotVerified},
		{name: "other agents only", agents: `{"data":[{"id":"build","mode":"primary"}]}`, want: verify.NotVerified},
		{name: "empty inventory", agents: `{"data":[]}`, want: verify.NotVerified},
		{name: "V1 text is not inventory", agents: "takt (primary)\n", want: verify.NotVerifiable, explanation: opencodeapi.ErrInvalidResponse.Error()},
		{name: "invalid entry after orchestrator", agents: `{"data":[{"id":"takt","mode":"primary"},{"name":"NoID"}]}`, want: verify.NotVerifiable, explanation: "/api/agent entry 1: agent entry has no id"},
		{name: "invalid model reference", agents: `{"data":[{"id":"takt","mode":"primary","model":{"id":"orphan"}}]}`, want: verify.NotVerifiable, explanation: "model ref is missing providerID or id"},
		{name: "unavailable", want: verify.NotVerifiable, explanation: opencodeapi.ErrUnavailable.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var responses map[string]string
			if tc.agents != "" {
				responses = map[string]string{"/api/agent": tc.agents}
			}
			got := checkByID(t, collectInventory(t, responses), "orchestrator:opencode:takt")
			if got.State != tc.want {
				t.Fatalf("State = %q, want %q (%s)", got.State, tc.want, got.Explanation)
			}
			if got.Explanation == "" || !strings.Contains(got.Explanation, tc.explanation) {
				t.Fatalf("Explanation = %q, want nonempty and containing %q", got.Explanation, tc.explanation)
			}
		})
	}
}
