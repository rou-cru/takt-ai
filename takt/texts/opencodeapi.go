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

// OpenCode API adapter sentinels: the typed failures consumers branch on.
const (
	OpenCodeAPIBinaryMissing   = "opencode binary not found"
	OpenCodeAPIUnavailable     = "opencode API is not available"
	OpenCodeAPIVersionTooOld   = "opencode version is too old for Takt"
	OpenCodeAPIInvalidResponse = "opencode API returned an unexpected response"
)

// OpenCode CLI invocation and response failures.
const (
	OpenCodeAPILookupFmt         = "looking up %q: %w"
	OpenCodeAPICreateCaptureFmt  = "create stdout capture: %w"
	OpenCodeAPIReadCaptureFmt    = "read stdout capture: %w"
	OpenCodeAPICallFailedFmt     = "%w: opencode %s: %s"
	OpenCodeAPIInfoNoVersionFmt  = "%w: /api/info has no version field"
	OpenCodeAPIDefaultModelFmt   = "%w: /api/model/default: %s"
	OpenCodeAPIListEntryFmt      = "%w: %s entry %d: %s"
	OpenCodeAPIVersionTooOldFmt  = "%w: server reports %q but Takt needs " + OpenCodeLabel + " %s or newer"
	OpenCodeAPIModelsProbeFmt    = "%w: model routes probe failed: %s"
	OpenCodeAPINoVersionFmt      = "no version found in %q"
	OpenCodeAPIEmptyBodyFmt      = "%w: empty response body"
	OpenCodeAPIServerIdentityFmt = "%w: cannot confirm " + OpenCodeLabel + " server identity (plugin pid %d, API pid %d)"
	OpenCodeAPIServerHostFmt     = "%w: cannot confirm " + OpenCodeLabel + " server host %q"
	OpenCodeAPIMissingJobListFmt = "%w: missing " + OpenCodeLabel + " job list"
	OpenCodeAPIIncompleteJobFmt  = "%w: incomplete " + OpenCodeLabel + " running job"
	OpenCodeAPIDelegationPairFmt = "%w: missing distinct delegation sessions"
)

// OpenCode API wire validation failures.
const (
	OpenCodeAPIModelIncompleteFmt     = "model %q is missing providerID or id"
	OpenCodeAPIModelNegativeLimitsFmt = "model %s/%s has negative limits (context=%d output=%d)"
	OpenCodeAPIModelPromotionFmt      = "model %s/%s has an invalid promotion (factor=%v until=%q)"
	OpenCodeAPIProviderNoID           = "provider is missing id"
	OpenCodeAPIMCPNoName              = "mcp server entry has no name"
	OpenCodeAPIMCPUnknownStateFmt     = "mcp server %q reports unknown state %q"
	OpenCodeAPIModelRefIncomplete     = "model ref is missing providerID or id"
	OpenCodeAPIAgentNoID              = "agent entry has no id"
	OpenCodeAPIAgentFmt               = "agent %q: %w"
	OpenCodeAPISkillNoID              = "skill entry has no id"
	OpenCodeAPIPluginUnknownStatusFmt = "plugin reports unknown status %q"
)
