// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

package codegraph

import (
	filemerge "github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/model"
)

// ServerKey is the MCP server key injection writes, so codegraph is addressed
// by one name across configuration and checks.
const ServerKey = "codegraph"

// Inject registers codegraph as a local stdio server at the resolved absolute
// binary, so the MCP entry does not depend on the agent's PATH; last holds
// the fields Takt recorded for the entry, nil when none.
func Inject(homeDir, command string, last []byte) (model.InjectionResult, error) {
	return filemerge.InjectMCPServer(model.OpenCodeConfigPath(homeDir), ServerKey, mcpCommand(command), last)
}

// Restore writes Takt's codegraph MCP server fields even where the user changed
// them, preserving any extra keys the user added to the entry; last holds the
// fields Takt recorded for the entry, nil when none.
func Restore(homeDir, command string, last []byte) (model.InjectionResult, error) {
	return filemerge.RestoreMCPServer(model.OpenCodeConfigPath(homeDir), ServerKey, mcpCommand(command), last)
}

func mcpCommand(command string) []string {
	return []string{command, CommandServe, mcpFlag}
}
