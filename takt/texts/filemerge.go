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

// JSON field merge failures.
const (
	FileMergeReadLastFieldsFmt     = "read previously applied fields: %w"
	FileMergeReadNextFieldsFmt     = "read fields to apply: %w"
	FileMergeWriteFieldsFmt        = "write applied fields: %w"
	FileMergeReadProjectedFmt      = "read projected fields: %w"
	FileMergeReadReleasedFmt       = "read released fields: %w"
	FileMergeReadPriorFmt          = "read prior content: %w"
	FileMergeEditNoHolderFmt       = "edit %s: no object holds %q"
	FileMergeEditParentNotObjFmt   = "edit %s: its parent is not an object"
	FileMergeReadOpenCodeConfigFmt = "read opencode config %q: %w"
	FileMergeMCPConfigFmt          = "merge opencode %s mcp config: %w"
)

// Invalid JSON reasons; a rejected root is named by its kind, never its content.
const (
	FileMergeInvalidJSONFmt   = "invalid JSON at line %d, column %d: %s"
	FileMergeTrailingData     = "data after the top-level value"
	FileMergeRootNotObjectFmt = "root is %s, not an object"
	FileMergeDuplicateKeyFmt  = "duplicate object key %q"
	FileMergeKindNull         = "null"
	FileMergeKindArray        = "an array"
	FileMergeKindString       = "a string"
	FileMergeKindBoolean      = "a boolean"
	FileMergeKindNumber       = "a number"
)

// Atomic file write and read failures.
const (
	FileMergeOpenParentFmt        = "open parent directory %q: %w"
	FileMergeSyncParentFmt        = "sync parent directory %q: %w"
	FileMergeContentTooLargeFmt   = "content of %d bytes for %q exceeds the %d bytes a managed file may hold"
	FileMergeReadExistingFmt      = "read existing file %q: %w"
	FileMergeStageTempFmt         = "stage temp file for %q: %w"
	FileMergeReplaceFmt           = "replace %q atomically: %w"
	FileMergeSyncParentForFmt     = "sync parent directory for %q: %w"
	FileMergeSymlinkRefusedFmt    = "refusing to read symlink %q"
	FileMergeNotRegularFmt        = "refusing to read %q: not a regular file"
	FileMergeFileTooLargeFmt      = "file %q exceeds max atomic compare size %d bytes"
	FileMergeCreateParentsFmt     = "create parent directories for %q: %w"
	FileMergeStatParentFmt        = "stat parent directory for %q: %w"
	FileMergeResolveParentFmt     = "resolving symlink parent %q for %q: %w"
	FileMergeStatSymlinkTargetFmt = "stat symlink target %q for %q: %w"
	FileMergeParentNotDirFmt      = "parent path %q for %q is not a directory"
	FileMergeRelaxParentFmt       = "relax parent directory permissions for %q: %w"
)
