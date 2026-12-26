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

// MemoryServerKey is the MCP server key clients register the memory service
// under; it is distinctive so it never replaces or collides with a user's
// server under a generic key such as "memory".
const MemoryServerKey = "takt_memory"

// MemoryPathAdmin names the admin route the service serves and clients call,
// so both sides share one string.
const MemoryPathAdmin = "/admin"

// Names of the six tools served identically on /crew and /external, the single source of tool names.
const (
	MemoryToolRecord          = "record"
	MemoryToolSearch          = "search"
	MemoryToolRead            = "read"
	MemoryToolSessions        = "sessions"
	MemoryToolContinueSession = "continue_session"
	MemoryToolCloseSession    = "close_session"
)

// Names of the /admin memory tools, so host integrations and the service
// refer to the same operations.
const (
	MemoryAdminBind     = "bind"
	MemoryAdminDescribe = "describe"
)

// MemoryEntryRefMarker prefixes a memory entry ID (#<id>), so a reference resolves as an entry instead of a path.
const MemoryEntryRefMarker = "#"

// memoryToolNameSeparator joins the server key and the tool in the name OpenCode exposes.
const memoryToolNameSeparator = "_"

// MemoryPrefixedToolName derives the name OpenCode exposes from the server
// key that registers it, so callers never assemble the prefix themselves.
func MemoryPrefixedToolName(tool string) string {
	return MemoryServerKey + memoryToolNameSeparator + tool
}
