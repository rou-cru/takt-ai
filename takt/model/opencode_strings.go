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

package model

// OpenCodeBinary is the OpenCode CLI's executable name, looked up on PATH.
const OpenCodeBinary = "opencode"

// OpenCode native tools, which also name its permission actions.
const (
	OpenCodeToolRead = "read"
	OpenCodeToolEdit = "edit"
	OpenCodeToolGrep = "grep"
	OpenCodeToolGlob = "glob"
)

// MCPTypeLocal is the OpenCode MCP server type that runs a local command.
const MCPTypeLocal = "local"

// Takt plugin tools.
const (
	ToolDispatchHandoff = "dispatch_handoff"
	ToolDeliverResult   = "deliver_result"
)
