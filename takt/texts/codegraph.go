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

// CodeGraph managed install and version probe errors.
const (
	CodeGraphPrepareInstallDirFmt = "prepare codegraph install dir: %w"
	CodeGraphNpmInstallFmt        = "install codegraph %s with npm: %w: %s"
	CodeGraphNotUsableFmt         = "codegraph %s not usable after npm install at %s"
	CodeGraphWriteProjectFmt      = "write codegraph %s: %w"
	CodeGraphVersionFailedFmt     = "codegraph version command failed: %w"
	CodeGraphVersionEmpty         = "codegraph version returned empty output"
)

// CodeGraph workspace index errors.
const (
	CodeGraphBinaryRequired      = "codegraph binary is required"
	CodeGraphWorkspaceRequired   = "workspace directory is required"
	CodeGraphCompareHomeFmt      = "compare CodeGraph workspace with home directory: %w"
	CodeGraphHomeRefusedFmt      = "refusing to initialize CodeGraph in home directory %s; open a specific project directory"
	CodeGraphCheckIndexFmt       = "check CodeGraph index for %s: %w: %s"
	CodeGraphInitIndexFmt        = "initialize CodeGraph index for %s: %w: %s"
	CodeGraphVerifyIndexFmt      = "verify CodeGraph index for %s: %w: %s"
	CodeGraphStillUninitFmt      = "verify CodeGraph index for %s: CodeGraph still reports the workspace as not initialized"
	CodeGraphResolveWorkspaceFmt = "resolve CodeGraph workspace: %w"
	CodeGraphEnsureIndexUsage    = "usage: takt-ai codegraph ensure-index"
)
