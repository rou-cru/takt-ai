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

package texts

import "strings"

// Integration display names shown in installation review summaries.
const (
	IntegrationDAGPanel = "DAG panel"
	IntegrationMemory   = "memory"
	IntegrationVFS      = "VFS"
)

var integrationLabels = map[string]string{
	"tui.tsx":        IntegrationDAGPanel,
	"takt-memory.ts": IntegrationMemory,
	"takt-vfs.ts":    IntegrationVFS,
}

// IntegrationLabel returns the human-facing label for a deployed plugin file,
// falling back to the raw filename for unknown plugins.
func IntegrationLabel(baseName string) string {
	if label, ok := integrationLabels[baseName]; ok {
		return label
	}
	return baseName
}

// Capability display names for verification checks (shared across TUI and CLI).
const (
	CapabilityInstallation = "Installation"
	CapabilityMemory       = "Memory"
	CapabilityMemorySvc    = "Memory service"
	CapabilityCodeNav      = "Code navigation"
	CapabilityLibraryDocs  = "Library docs"
	CapabilityOrchestrator = "Takt AI orchestrator"
	CapabilityAgents       = "OpenCode agents"
	CapabilityDefaultModel = "Default model"
	CapabilitySkills       = "Skills"
	CapabilityPlugins      = "Plugins"
	CapabilityReload       = "OpenCode reload"
)

var capabilityNames = map[string]string{
	"installation":    CapabilityInstallation,
	"mcp:takt_memory": CapabilityMemory,
	"memory":          CapabilityMemorySvc,
	"mcp:codegraph":   CapabilityCodeNav,
	"mcp:context7":    CapabilityLibraryDocs,
	"orchestrator":    CapabilityOrchestrator,
	"agents":          CapabilityAgents,
	"model":           CapabilityDefaultModel,
	"skills":          CapabilitySkills,
	"plugins":         CapabilityPlugins,
	"reload":          CapabilityReload,
}

// Verification check ID tokens: segments are colon-separated and MCP checks key on their server name.
const (
	checkIDSeparator = ":"
	checkIDMCPPrefix = "mcp"
)

// CapabilityName resolves a verification check ID such as
// "mcp:opencode:takt_memory" or "agents:opencode" to a human-readable name.
func CapabilityName(id string) string {
	parts := strings.Split(id, checkIDSeparator)
	key := parts[0]
	if key == checkIDMCPPrefix && len(parts) > 1 {
		key += checkIDSeparator + parts[len(parts)-1]
	}
	if name, ok := capabilityNames[key]; ok {
		return name
	}
	return id
}
