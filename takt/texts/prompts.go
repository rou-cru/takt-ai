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

// Harness prompt registry load failures.
const (
	PromptsLoadPanicFmt       = "load embedded Takt harness prompts: %s"
	PromptsReadDirFmt         = "read prompts dir: %w"
	PromptsReadFileFmt        = "read %s: %w"
	PromptsNoFiles            = "no prompt YAML files found"
	PromptsParseFileFmt       = "parse %s: %w"
	PromptsFileEmptyFmt       = "%s: file declares no entries or tools"
	PromptsDuplicateToolFmt   = "%s: duplicate tool spec %q"
	PromptsDuplicateIDFmt     = "duplicate prompt id %q"
	PromptsParseUIFmt         = "parse UI texts: %w"
	PromptsUINoEntries        = "UI texts declare no entries"
	PromptsInvalidIDFmt       = "invalid prompt id %q"
	PromptsInvalidSurfaceFmt  = "prompt %q: invalid surface %q"
	PromptsInvalidOwnerFmt    = "prompt %q: invalid owner %q"
	PromptsEmptyTextFmt       = "prompt %q: empty text"
	PromptsInvalidToolNameFmt = "invalid tool name %q"
	PromptsToolOwnerFmt       = "tool %q: invalid owner %q"
	PromptsToolEmptyFmt       = "tool %q: must declare description or params"
	PromptsToolParamEmptyFmt  = "tool %q: param %q has empty name or description"
)

// Prompt metadata and placeholder validation failures; the label names the entry or tool.
const (
	PromptsToolLabel            = "tool "
	PromptsToolParamLabel       = ".param."
	PromptsAudienceEmptyFmt     = "%s: audience must not be empty"
	PromptsAudienceBlankFmt     = "%s: blank audience entry"
	PromptsCorrelatesEmptyFmt   = "%s: correlates_with must not be empty"
	PromptsCorrelatesInvalidFmt = "%s: invalid correlates_with path %q"
	PromptsVarInvalidFmt        = "%s: invalid var name %q"
	PromptsVarDuplicateFmt      = "%s: duplicate var %q"
	PromptsPlaceholderUndeclFmt = "%s: undeclared placeholder {{%s}}"
	PromptsVarUnusedFmt         = "%s: declared var %q is not used"
	PromptsVarUnexpectedFmt     = "%s: unexpected variable %q"
	PromptsVarMissingFmt        = "%s: missing variable %q"
)

// Prompt render failures.
const (
	PromptsUnknownIDFmt            = "unknown prompt id %q"
	PromptsRenderPanicFmt          = "render prompt %s: %s"
	PromptsUnknownToolFmt          = "unknown tool %q"
	PromptsToolNoDescriptionFmt    = "tool %q has no description"
	PromptsToolNoParamFmt          = "tool %q has no param %q"
	PromptsRenderToolParamPanicFmt = "render tool param %s.%s: %s"
)
