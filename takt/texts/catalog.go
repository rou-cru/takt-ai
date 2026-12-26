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

// Admission policy parsing and placeholder resolution errors.
const (
	CatalogPolicyYAMLFmt           = "admission policy YAML: %w"
	CatalogPolicyLimitFmt          = "admission policy: %s is %d, a limit must be positive; set a positive value for %s in admission_policy.yaml"
	CatalogPolicyUnresolvedNearFmt = "unresolved policy placeholder near %q"
)

// Capabilities manifest validation errors and the reason a selection drops a component.
const (
	CatalogCapabilitiesYAMLFmt        = "capabilities YAML: %w"
	CatalogCapabilitiesNone           = "capabilities: no components"
	CatalogCapabilityMissingIDFmt     = "capabilities entry %d: missing id"
	CatalogCapabilityDuplicateIDFmt   = "capabilities entry %d: duplicate id %q"
	CatalogCapabilityMissingNameFmt   = "capabilities entry %q: missing name"
	CatalogCapabilityMissingDescFmt   = "capabilities entry %q: missing description"
	CatalogCapabilityUnknownDepFmt    = "capabilities entry %q depends on unknown component %q"
	CatalogCapabilitiesNoneSelectable = "capabilities: no selectable components"
	CatalogCapabilityRequiresFmt      = "requires %s, which is not selected"
)

// Catalog file and skill package validation errors.
const (
	CatalogFileNotRegularFmt      = "catalog file %q is not regular"
	CatalogInvalidPathFmt         = "invalid catalog path %q"
	CatalogMissingFileFmt         = "missing or empty catalog file %q"
	CatalogSkillNoFrontmatterFmt  = "missing skill frontmatter %q"
	CatalogInvalidSkillPackageFmt = "invalid skill package %q"
	CatalogInvalidSkillIDFmt      = "invalid skill identity %q"
	CatalogSkillUnknownCompFmt    = "skill %q references unknown component %q"
	CatalogSkillCoreCompFmt       = "skill %q references core component %q"
)

// Agent definition validation and composition errors.
const (
	CatalogUnexpectedAgentFileFmt  = "unexpected agent file %q"
	CatalogInvalidAgentDefFmt      = "invalid or duplicate agent definition %q"
	CatalogInvalidAgentInstanceFmt = "invalid or duplicate agent instance %q"
	CatalogAgentUnknownGroupFmt    = "agent %q: unknown group %q"
	CatalogAgentUndeclaredNameFmt  = "agent %q display names declare undeclared instance %q"
	CatalogInstanceEmptyNameFmt    = "agent instance %q: empty display name"
	CatalogInstanceMissingNameFmt  = "agent instance %q: missing display name"
	CatalogAgentUndeclaredVFSFmt   = "agent %q VFS capabilities declare undeclared instance %q"
	CatalogInstanceVFSNotListFmt   = "agent instance %q: VFS capabilities must be an explicit list (use [] for no VFS access)"
	CatalogInstanceVFSMissingFmt   = "agent instance %q: missing explicit VFS capability"
	CatalogInstanceVFSRoleFmt      = "agent instance %q: role class %s may not hold VFS capability %q; it may hold only %v"
	CatalogInstanceVFSUnknownFmt   = "agent instance %q: unknown VFS capability %q"
	CatalogInstanceVFSDuplicateFmt = "agent instance %q: duplicate VFS capability %q"
	CatalogAgentMissingSkillFmt    = "agent %q references missing skill %q"
	CatalogAgentNoOperationsFmt    = "agent %q requires operations"
	CatalogAgentEscapesFmt         = "agent %q escapes its package: %q"
	CatalogReadContextFmt          = "read context file %q for agent %q: %w"
)
