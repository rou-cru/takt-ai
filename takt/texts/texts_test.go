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
