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

// Package texts is the single canonical source (STR-1) for human-facing
// Application copy across the TUI, CLI, setup, lifecycle, verification,
// and doctor surfaces.
package texts

const (
	// Brand is the formal product name shown in headers and operational copy.
	Brand = "Takt AI"
	// OpenCodeLabel is the harness display name; prose keeps the raw identifier.
	OpenCodeLabel = "OpenCode"
	// ArchifyLabel is the Archify capability display name.
	ArchifyLabel = "Archify"
	// CodeGraphLabel is the CodeGraph capability display name.
	CodeGraphLabel = "CodeGraph"
	// Context7Label is the Context7 capability display name.
	Context7Label = "Context7"

	// ListSeparator joins inline summary tokens.
	ListSeparator = " · "
)
