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

// Workspace state location errors.
const (
	ModelStateDirInsideWorkspaceFmt = "state directory %s must be outside workspace %s (set %s to an external path)"
)

// Relative path validation errors.
const (
	ModelRelPathEmpty       = "path is empty"
	ModelRelPathBackslash   = "path must use slash separators"
	ModelRelPathParentDir   = "path must not contain '..'"
	ModelRelPathNotRelative = "path must be relative"
)

// Role class validation errors.
const (
	ModelRoleClassMissingFmt = "%s: missing role class; a specialist without a declared class cannot be dispatched"
	ModelRoleClassUnknownFmt = "%s: unknown role class %q; must be one of %v"
)
