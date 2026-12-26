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

// OpenCode config rendering errors.
const (
	OpenCodeMarshalConfigFmt           = "marshal " + OpenCodeLabel + " config: %w"
	OpenCodeMarshalAutonomousConfigFmt = "marshal " + OpenCodeLabel + " autonomous config: %w"
	OpenCodeMarshalCLIConfigFmt        = "marshal " + OpenCodeLabel + " CLI config: %w"
	OpenCodeAgentIncompleteFmt         = OpenCodeLabel + " agent %q is incomplete"
	OpenCodeAgentNoVFSCapabilitiesFmt  = OpenCodeLabel + " agent %q has no explicit VFS capabilities"
	OpenCodeAgentDuplicateFmt          = "duplicate " + OpenCodeLabel + " agent %q"
)

// OpenCode plugin projection failures.
const (
	OpenCodeMarshalPlaceholderFmt = "marshal plugin placeholder value: %v"
	OpenCodePlaceholderCountFmt   = "plugin %s carries placeholder %s %d times, want once"
	OpenCodePluginUILoadPrefix    = "load embedded " + OpenCodeLabel + " plugin UI texts: "
)

// OpenCode API query errors.
const (
	OpenCodeModelsFmt    = "opencode models: %w"
	OpenCodeProvidersFmt = "opencode providers: %w"
)

// Embedded catalog invariants the OpenCode projection relies on.
const (
	OpenCodeCatalogLoadPrefix       = "load embedded Takt catalog: "
	OpenCodeCatalogNoRoleFmt        = "catalog: no agent with role %q"
	OpenCodeCatalogMemorySkillsFmt  = "catalog: agent %q declares memory skills %v, want exactly one besides %s"
	OpenCodeCatalogNoMemorySkillFmt = "catalog: no agent instance %q declares a memory skill"
	OpenCodeManagedPathInvalidFmt   = "invalid " + OpenCodeLabel + " managed path %s: %w"
	OpenCodeManagedPathDuplicateFmt = "duplicate " + OpenCodeLabel + " managed path %s"
)
