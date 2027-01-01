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

package obs

// Event attribute keys, the closed vocabulary allowedAttributes admits per class.
const (
	AttrOperation           = "operation"
	AttrOwningAgent         = "owning_agent"
	AttrPath                = "path"
	AttrDecision            = "decision"
	AttrSpecialist          = "specialist"
	AttrDispatchID          = "dispatch_id"
	AttrReasonCode          = "reason_code"
	AttrParallelism         = "parallelism"
	AttrTransition          = "transition"
	AttrFromState           = "from_state"
	AttrToState             = "to_state"
	AttrPlatform            = "platform"
	AttrTool                = "tool"
	AttrCallID              = "call_id"
	AttrPhase               = "phase"
	AttrOutcome             = "outcome"
	AttrDurationMS          = "duration_ms"
	AttrInnerCalls          = "inner_calls"
	AttrPathHash            = "path_hash"
	AttrStream              = "stream"
	AttrState               = "state"
	AttrProvider            = "provider"
	AttrModel               = "model"
	AttrMessageID           = "message_id"
	AttrUsageEventID        = "usage_event_id"
	AttrInputTokens         = "input_tokens"
	AttrOutputTokens        = "output_tokens"
	AttrReasoningTokens     = "reasoning_tokens"
	AttrCacheReadTokens     = "cache_read_tokens"
	AttrCacheWriteTokens    = "cache_write_tokens"
	AttrCostUSD             = "cost_usd"
	AttrFindingKind         = "finding_kind"
	AttrTarget              = "target"
	AttrCount               = "count"
	AttrCycleID             = "cycle_id"
	AttrMandateClass        = "mandate_class"
	AttrSignal              = "signal"
	AttrDenominator         = "denominator"
	AttrRate                = "rate"
	AttrPolicyRef           = "policy_ref"
	AttrTriggeringCondition = "triggering_condition"
)

// Event store statements.
const (
	sqlTableExists            = `SELECT name FROM sqlite_master WHERE type='table' AND name=?`
	sqlEventTotals            = `SELECT COUNT(*), MAX(written_at) FROM events`
	sqlControlBusDegradations = `SELECT COUNT(*) FROM events WHERE session_id = (SELECT session_id FROM events ORDER BY id DESC LIMIT 1)
		AND event_class = ? AND json_extract(attributes, '$.stream') = ? AND json_extract(attributes, '$.state') = ?`
	sqlInsertEvent = `INSERT INTO events (session_id, written_at, wall_timestamp, source, acting_agent,
		event_class, work_unit_id, attempt_id, journal_entry_ref, attributes) VALUES (?,?,?,?,?,?,?,?,?,?)`
	sqlSelectEvents   = `SELECT ` + eventRowColumns + ` FROM events WHERE session_id=? AND id>?`
	sqlAndBeforeID    = ` AND id<=?`
	sqlAndEventClass  = ` AND event_class=?`
	sqlOrderByIDLimit = ` ORDER BY id LIMIT ?`
	sqlHead           = `SELECT COALESCE(MAX(id), 0) FROM events`
	sqlInsertAction   = `INSERT INTO control_actions (session_id, written_at, action_class, triggering_condition, policy_ref,
		acting_agent, work_unit_id, attempt_id, journal_entry_ref) VALUES (?,?,?,?,?,?,?,?,?)`
)
