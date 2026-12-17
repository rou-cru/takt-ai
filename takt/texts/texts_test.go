// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package texts_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/texts"
)

func TestCapabilityName(t *testing.T) {
	cases := map[string]string{
		"installation":             texts.CapabilityInstallation,
		"mcp:opencode:takt_memory": texts.CapabilityMemory,
		"memory":                   texts.CapabilityMemorySvc,
		"mcp:opencode:codegraph":   texts.CapabilityCodeNav,
		"mcp:opencode:context7":    texts.CapabilityLibraryDocs,
		"orchestrator:opencode":    texts.CapabilityOrchestrator,
		"agents:opencode":          texts.CapabilityAgents,
		"model:opencode":           texts.CapabilityDefaultModel,
		"skills:opencode":          texts.CapabilitySkills,
		"plugins:opencode":         texts.CapabilityPlugins,
		"reload:opencode":          texts.CapabilityReload,
		"unknown:check":            "unknown:check",
	}
	for id, want := range cases {
		if got := texts.CapabilityName(id); got != want {
			t.Errorf("CapabilityName(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestIntegrationLabel(t *testing.T) {
	cases := map[string]string{
		"tui.tsx":        texts.IntegrationDAGPanel,
		"takt-memory.ts": texts.IntegrationMemory,
		"takt-vfs.ts":    texts.IntegrationVFS,
		"custom.ts":      "custom.ts",
	}
	for file, want := range cases {
		if got := texts.IntegrationLabel(file); got != want {
			t.Errorf("IntegrationLabel(%q) = %q, want %q", file, got, want)
		}
	}
}

func TestDriftLabel(t *testing.T) {
	cases := []struct {
		reason          string
		wantLabel       string
		wantSeverity    string
		wantExplanation string
	}{
		{"missing", texts.DriftLabelMissing, texts.DriftSeverityDanger, texts.DriftExplanationMissing},
		{"takt-additions", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationTaktAdditions},
		{"user-edited", texts.DriftLabelModified, texts.DriftSeverityWarning, texts.DriftExplanationUserEdited},
		{"user-content", texts.DriftLabelUserContent, texts.DriftSeverityInfo, texts.ReasonUserContent},
		{"unknown", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting},
		{"", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting},
	}
	for _, tc := range cases {
		label, severity, explanation := texts.DriftLabel(tc.reason)
		if label != tc.wantLabel || severity != tc.wantSeverity || explanation != tc.wantExplanation {
			t.Errorf("DriftLabel(%q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.reason, label, severity, explanation, tc.wantLabel, tc.wantSeverity, tc.wantExplanation)
		}
	}
}

func TestOperationActionLabel(t *testing.T) {
	cases := map[string]string{
		"install":         texts.OperationActionInstall,
		"sync":            texts.OperationActionSync,
		"uninstall":       texts.OperationActionUninstall,
		"correct-drift":   texts.OperationActionCorrectDrift,
		"reassign-models": texts.OperationActionReassignModels,
		"unknown":         texts.OperationActionDefault,
		"":                texts.OperationActionDefault,
	}
	for action, want := range cases {
		if got := texts.OperationActionLabel(action); got != want {
			t.Errorf("OperationActionLabel(%q) = %q, want %q", action, got, want)
		}
	}
}
