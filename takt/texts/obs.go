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

// Obs ingest CLI usage and input errors.
const (
	ObsUsage                 = "usage: takt-ai obs ingest --workspace <dir> < event.json"
	ObsFlagWorkspaceUsage    = "existing workspace directory holding the event store"
	ObsWorkspaceRequired     = "obs: --workspace is required; no positional arguments"
	ObsWorkspaceNotDirFmt    = "obs: workspace %q is not an existing directory"
	ObsInvalidInputFmt       = "obs: invalid input: %w"
	ObsClassNotIngestibleFmt = "obs: event_class %q cannot be ingested (dispatch, unit_lifecycle, tool_activity, model_usage, stream_liveness)"
	ObsSourceMismatchFmt     = "obs: source %q does not match class %q (want %q)"
)

// Obs envelope and control record validation.
const (
	ObsContentForbidden        = "obs: envelope must not carry file contents, prompts, responses, or secrets"
	ObsAuthorityRequired       = "obs: envelope Authority is required"
	ObsAttributeForbiddenFmt   = "%w: attribute %q is forbidden"
	ObsUnknownPlaneFmt         = "obs: unknown source plane %q"
	ObsUnknownClassFmt         = "obs: unknown event class %q"
	ObsAttributeNotAllowedFmt  = "obs: attribute %q is not allowed for class %q"
	ObsAttributeNotScalarFmt   = "obs: attribute %q of class %q must be a scalar"
	ObsStreamAttributeRequired = "obs: stream_liveness needs the attribute \"stream\""
	ObsStreamStateFmt          = "obs: stream_liveness state %v must be one of %v"
	ObsUnknownActionFmt        = "obs: unknown action class %q"
	ObsControlRecordIncomplete = "obs: control record needs TriggeringCondition, PolicyRef and ActingAgent"
	ObsNoStoreForDegrade       = "obs: no event store is attached to record the degradation"
	ObsNoControlEffectFmt      = "obs: %q has no control effect event"
)

// Obs event store safety, writes, and integrity.
const (
	ObsUnsafeStore           = "telemetry store is not a private regular file"
	ObsUnsafeNotDirFmt       = "%w: %s is not a directory"
	ObsUnsafeWritableFmt     = "%w: %s is group- or world-writable"
	ObsEventSessionRequired  = "obs: event Correlations.SessionID is required"
	ObsActionSessionRequired = "obs: action Correlations.SessionID is required"
	ObsIntegrityFailedFmt    = "obs: event store failed its integrity check: %s"
	ObsMissingTableFmt       = "obs: event store has no %q table: %w"
)

// Session telemetry degradation, reported on stderr.
const (
	SessionIDRequired              = "session: sessionID is required"
	SessionTelemetryUnavailableFmt = "session: telemetry unavailable: %v; governed operations and the durable VFS journal remain active"
	SessionLivenessNotRecordedFmt  = "; liveness event not recorded: %v"
)
