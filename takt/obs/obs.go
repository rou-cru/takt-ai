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

// Package obs keeps one local event stream and control record so sessions stay observable without network or memory coupling.
package obs

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// ─── Envelope ────────────────────────────────────────────────────────────────

// SourcePlane names where an event came from so mixed signals stay separable.
type SourcePlane string

// Source planes are the closed set of event origins.
const (
	// PlaneVFS marks file-system signals, separate so storage activity never looks like chat.
	PlaneVFS SourcePlane = "takt.vfs"
	// PlaneOrchestration marks dispatch and unit transitions, separate so scheduling never looks like storage.
	PlaneOrchestration SourcePlane = "takt.orchestration"
	// PlanePlatform marks platform-native tool activity, separate so runtime signals stay distinguishable from Takt-native ones.
	PlanePlatform SourcePlane = "takt.platform"
	// PlaneLifecycle marks install and garbage-collection findings, separate so maintenance never looks like execution.
	PlaneLifecycle SourcePlane = "takt.lifecycle"
	// PlaneHarness marks harness-derived measurements, separate so agent claims never mix with deterministic signals.
	PlaneHarness SourcePlane = "takt.harness"
	// PlaneControl marks the control plane's own effects, so post-action state is observable apart from what triggered it.
	PlaneControl SourcePlane = "takt.control"
)

// EventClass names what an event means so consumers can filter without parsing payloads.
type EventClass string

// Event classes are the closed set of meanings; the control classes record
// actions taken, one class per action.
const (
	// EventVFSDelta marks file staging actions, so file progress stays visible content-free.
	EventVFSDelta EventClass = "vfs_delta"
	// EventCollision marks write conflicts, so competing agents stay visible to the scheduler.
	EventCollision EventClass = "vfs_collision"
	// EventDispatch marks dispatch decisions, so scheduling progress stays visible content-free.
	EventDispatch EventClass = "dispatch"
	// EventUnitLifecycle marks work-unit transitions, so progress is measurable without reading reports.
	EventUnitLifecycle EventClass = "unit_lifecycle"
	// EventToolActivity marks platform tool use, so liveness is observable without tool arguments.
	// Its work_unit_id correlation and call_id attribute identify the tool execution
	// it records, which is one action of that unit's recovery budget (PR-OBS-PRG-2).
	// inner_calls marks a script that ran that many calls, each recorded by its own event.
	EventToolActivity EventClass = "tool_activity"
	// EventStreamLiveness marks the state of a capture stream, so a lost stream is never read as an empty or completed session.
	EventStreamLiveness EventClass = "stream_liveness"
	// EventModelUsage records provider-reported token and cost usage without model content.
	EventModelUsage EventClass = "model_usage"
	// EventGCFindingUnapplied marks a finding left unapplied, so lingering artifacts stay visible.
	EventGCFindingUnapplied EventClass = "gc_finding_unapplied"
	// EventProblemRate marks a harness-derived problem rate, so stability is measured from deterministic signals.
	EventProblemRate EventClass = "problem_rate"
	// EventCycleReedit marks a file edited again after a cycle consolidated it, so the reversion stays attributed.
	EventCycleReedit EventClass = "cycle_reedit"
	// EventControlThrottle marks a THROTTLE action taken, so its effect reaches later evaluation.
	EventControlThrottle EventClass = "control_throttle"
	// EventControlContain marks a CONTAIN action taken, so its effect reaches later evaluation.
	EventControlContain EventClass = "control_contain"
	// EventControlRollback marks a ROLLBACK action taken, so its effect reaches later evaluation.
	EventControlRollback EventClass = "control_rollback"
	// EventControlGate marks a GATE action taken, so its effect reaches later evaluation.
	EventControlGate EventClass = "control_gate"
	// EventControlEscalate marks an ESCALATE action taken, so its effect reaches later evaluation.
	EventControlEscalate EventClass = "control_escalate"
)

// allowedAttributes is exhaustive: every class has a closed, scalar-only
// attribute contract. Unknown classes fail before anything reaches storage.
var allowedAttributes = map[EventClass][]string{
	EventVFSDelta:           {AttrOperation},
	EventCollision:          {AttrOwningAgent, AttrPath},
	EventDispatch:           {AttrDecision, AttrSpecialist, AttrDispatchID, AttrReasonCode, AttrParallelism},
	EventUnitLifecycle:      {AttrTransition, AttrFromState, AttrToState, AttrSpecialist, AttrReasonCode},
	EventToolActivity:       {AttrPlatform, AttrTool, AttrCallID, AttrPhase, AttrOutcome, AttrDurationMS, AttrInnerCalls, AttrPath, AttrPathHash},
	EventStreamLiveness:     {AttrStream, AttrState},
	EventModelUsage:         {AttrProvider, AttrModel, AttrMessageID, AttrUsageEventID, AttrInputTokens, AttrOutputTokens, AttrReasoningTokens, AttrCacheReadTokens, AttrCacheWriteTokens, AttrCostUSD},
	EventGCFindingUnapplied: {AttrFindingKind, AttrTarget, AttrCount, AttrCycleID, AttrMandateClass},
	EventProblemRate:        {AttrSignal, AttrCount, AttrDenominator, AttrRate},
	EventCycleReedit:        {AttrCycleID, AttrMandateClass, AttrPathHash},
	EventControlThrottle:    {AttrPolicyRef, AttrTriggeringCondition},
	EventControlContain:     {AttrPolicyRef, AttrTriggeringCondition},
	EventControlRollback:    {AttrPolicyRef, AttrTriggeringCondition},
	EventControlGate:        {AttrPolicyRef, AttrTriggeringCondition},
	EventControlEscalate:    {AttrPolicyRef, AttrTriggeringCondition},
}

// Stream liveness states are the closed set a capture stream can report, so a loss is named, never inferred.
const (
	// StreamEOF marks a stream that ended on its own.
	StreamEOF = "eof"
	// StreamInactive marks a stream that stopped producing while still connected.
	StreamInactive = "inactive"
	// StreamDisconnected marks a stream whose connection dropped.
	StreamDisconnected = "disconnected"
	// StreamClosed marks a stream closed on purpose.
	StreamClosed = "closed"
)

// streamStates lists every state a stream_liveness event may carry.
var streamStates = []string{StreamEOF, StreamInactive, StreamDisconnected, StreamClosed}

// wireNames keys the source planes, event classes, stream states and the
// harness authority by the name the plugins read each under.
var wireNames = map[string]string{
	"plane_vfs":           string(PlaneVFS),
	"plane_orchestration": string(PlaneOrchestration),
	"plane_platform":      string(PlanePlatform),
	"plane_lifecycle":     string(PlaneLifecycle),
	"plane_harness":       string(PlaneHarness),
	"plane_control":       string(PlaneControl),

	"event_vfs_delta":            string(EventVFSDelta),
	"event_vfs_collision":        string(EventCollision),
	"event_dispatch":             string(EventDispatch),
	"event_unit_lifecycle":       string(EventUnitLifecycle),
	"event_tool_activity":        string(EventToolActivity),
	"event_stream_liveness":      string(EventStreamLiveness),
	"event_model_usage":          string(EventModelUsage),
	"event_gc_finding_unapplied": string(EventGCFindingUnapplied),
	"event_problem_rate":         string(EventProblemRate),
	"event_cycle_reedit":         string(EventCycleReedit),
	"event_control_throttle":     string(EventControlThrottle),
	"event_control_contain":      string(EventControlContain),
	"event_control_rollback":     string(EventControlRollback),
	"event_control_gate":         string(EventControlGate),
	"event_control_escalate":     string(EventControlEscalate),

	"stream_eof":          StreamEOF,
	"stream_inactive":     StreamInactive,
	"stream_disconnected": StreamDisconnected,
	"stream_closed":       StreamClosed,

	"harness": HarnessAuthority,
}

// WireNames returns the observability vocabulary injected into the plugins
// that emit events: source planes, event classes, stream states and the
// harness authority.
func WireNames() map[string]string {
	return maps.Clone(wireNames)
}

// CorrelationIDs links one event to its session and work so scattered signals stay joinable.
type CorrelationIDs struct {
	// SessionID links the event to its run, so multi-session logs never mix.
	SessionID string `json:"session_id,omitempty"`
	// WorkUnitID links the event to its task, so per-task progress stays separable.
	WorkUnitID string `json:"work_unit_id,omitempty"`
	// AttemptID links the event to its attempt, so retries of one unit stay separable.
	AttemptID string `json:"attempt_id,omitempty"`
	// JournalEntryRef points at storage evidence without copying it, so envelopes stay content-free.
	JournalEntryRef string `json:"journal_entry_ref,omitempty"`
}

// Envelope carries one normalized event without content so telemetry stays safe to keep and share.
type Envelope struct {
	// WallTimestamp holds wall-clock time, so cross-system correlation stays possible.
	WallTimestamp time.Time `json:"wall_timestamp"`
	// Source names the origin plane, so mixed signals stay separable.
	Source SourcePlane `json:"source"`
	// Authority names the actor, so every event has a clear owner.
	Authority string `json:"authority"`
	// EventClass names the meaning, so filtering needs no payload parsing.
	EventClass EventClass `json:"event_class"`
	// Correlations links session and work, so queries can join across the stream.
	Correlations CorrelationIDs `json:"correlations"`
	// Attributes holds redacted details, content-free so secrets never land on the bus.
	Attributes map[string]any `json:"attributes,omitempty"`
}

// ErrContentForbidden fails validation when content slips in, so leaks surface immediately.
var ErrContentForbidden = errors.New(texts.ObsContentForbidden)

// forbiddenAttributeKeys blocks risky keys as defense-in-depth so one missed caller cannot leak content.
var forbiddenAttributeKeys = map[string]bool{
	"content":      true,
	"file_content": true,
	"prompt":       true,
	"response":     true,
	"secret":       true,
	"credential":   true,
	"token":        true,
	"password":     true,
	"api_key":      true,
}

// Validate rejects content leaks and missing owners so bad events fail before reaching the stream.
func (e *Envelope) Validate() error {
	if e.Authority == model.Empty {
		return errors.New(texts.ObsAuthorityRequired)
	}
	for k := range e.Attributes {
		if forbiddenAttributeKeys[k] {
			return fmt.Errorf(texts.ObsAttributeForbiddenFmt, ErrContentForbidden, k)
		}
	}
	switch e.Source {
	case PlaneVFS, PlaneOrchestration, PlanePlatform, PlaneLifecycle, PlaneHarness, PlaneControl:
	default:
		return fmt.Errorf(texts.ObsUnknownPlaneFmt, e.Source)
	}
	allowed, ok := allowedAttributes[e.EventClass]
	if !ok {
		return fmt.Errorf(texts.ObsUnknownClassFmt, e.EventClass)
	}
	for k, v := range e.Attributes {
		if !slices.Contains(allowed, k) {
			return fmt.Errorf(texts.ObsAttributeNotAllowedFmt, k, e.EventClass)
		}
		// Scalars only: a nested value would smuggle content past the key check.
		switch v.(type) {
		case string, bool, int, int32, int64, uint, uint32, uint64, float32, float64:
		default:
			return fmt.Errorf(texts.ObsAttributeNotScalarFmt, k, e.EventClass)
		}
	}
	if e.EventClass == EventStreamLiveness {
		if _, ok := e.Attributes[AttrStream].(string); !ok {
			return errors.New(texts.ObsStreamAttributeRequired)
		}
		if state, ok := e.Attributes[AttrState].(string); !ok || !slices.Contains(streamStates, state) {
			return fmt.Errorf(texts.ObsStreamStateFmt, e.Attributes[AttrState], streamStates)
		}
	}
	return nil
}

// NewEnvelope builds a pre-stamped envelope so callers cannot forget timestamps.
func NewEnvelope(source SourcePlane, agent string) Envelope {
	return Envelope{
		WallTimestamp: time.Now(),
		Source:        source,
		Authority:     agent,
	}
}

// ─── Control Actions ─────────────────────────────────────────────────────────

// ActionClass names one control response ordered by intrusiveness so escalation stays predictable.
type ActionClass string

// Ordered by intrusion, least to most, per PR-OBS-CTL-1: OBSERVE, THROTTLE,
// CONTAIN, ROLLBACK, GATE, ESCALATE. THROTTLE/CONTAIN/ROLLBACK's decision
// logic belongs to takt/gc, not this package; here they are only named and
// validated so the taxonomy is complete and the effect event below is ready
// for that package to call.
const (
	// ActionObserve keeps the default watch posture, needed so normal events cost nothing.
	ActionObserve ActionClass = "OBSERVE"
	// ActionThrottle slows an agent's pace, so pressure eases before it needs containment.
	ActionThrottle ActionClass = "THROTTLE"
	// ActionContain narrows an agent's scope, so a misbehaving agent can't widen the blast radius.
	ActionContain ActionClass = "CONTAIN"
	// ActionRollback reverts staged VFS deltas only — never the real filesystem (PR-OBS-CTL-3).
	ActionRollback ActionClass = "ROLLBACK"
	// ActionGate holds work for approval, needed so budget or permission widening never happens unattended.
	ActionGate ActionClass = "GATE"
	// ActionEscalate hands an unresolved condition to the interface holder, so course problems reach a human.
	ActionEscalate ActionClass = "ESCALATE"
)

// controlEffectEvents maps each intrusive ActionClass to the EventClass
// PublishControlEffectEvent emits for it, so every action beyond OBSERVE
// produces the typed event PR-OBS-CTL-5 requires.
var controlEffectEvents = map[ActionClass]EventClass{
	ActionThrottle: EventControlThrottle,
	ActionContain:  EventControlContain,
	ActionRollback: EventControlRollback,
	ActionGate:     EventControlGate,
	ActionEscalate: EventControlEscalate,
}

// PolicyObserve is the policy reference of the automatic watch record, so every action names a policy.
const PolicyObserve = "bus.observe"

// ControlRecord keeps one decision with its reason so later review can audit what happened.
type ControlRecord struct {
	// ActionClass names the decision, so audits can filter by response type.
	ActionClass ActionClass `json:"action_class"`
	// TriggeringCondition explains why, so decisions stay explainable.
	TriggeringCondition string `json:"triggering_condition"`
	// PolicyRef names the policy that selected the action, so decisions trace back to their rule.
	PolicyRef string `json:"policy_ref"`
	// ActingAgent names who was involved, so responsibility stays clear.
	ActingAgent string `json:"acting_agent"`
	// Correlations links session, work and journal entry, so decisions stay joinable to events and file operations.
	Correlations CorrelationIDs `json:"correlations"`
}

// Validate rejects incomplete decisions so every recorded action stays auditable.
func (r *ControlRecord) Validate() error {
	switch r.ActionClass {
	case ActionObserve, ActionThrottle, ActionContain, ActionRollback, ActionGate, ActionEscalate:
	default:
		return fmt.Errorf(texts.ObsUnknownActionFmt, r.ActionClass)
	}
	if r.TriggeringCondition == model.Empty || r.PolicyRef == model.Empty || r.ActingAgent == model.Empty {
		return errors.New(texts.ObsControlRecordIncomplete)
	}
	return nil
}

// ─── Internal Control Bus ─────────────────────────────────────────────────────

// Bus keeps one ordered stream plus decisions so control stays deterministic and local.
type Bus struct {
	// mu guards the store, so concurrent sensors cannot reorder events.
	mu sync.Mutex

	// store persists what the bus publishes, so signals outlive the process; nil keeps the bus memory-only.
	store *Store

	// sessionID ties events together, so multi-session logs never mix.
	sessionID string
}

// NewBus creates one bus per session so events never leak across runs.
func NewBus(sessionID string) *Bus {
	return &Bus{sessionID: sessionID}
}

// AttachStore persists everything published from now on, so a bus outlives its process.
func (b *Bus) AttachStore(s *Store) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.store = s
}

// Publish appends one validated event plus its watch record so nothing enters silently.
func (b *Bus) Publish(e Envelope) error {
	if err := e.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.publishLocked(e)
}

// publishLocked writes the event and its watch record so nothing enters without an audit trail.
func (b *Bus) publishLocked(e Envelope) error {
	if e.Correlations.SessionID == model.Empty {
		e.Correlations.SessionID = b.sessionID
	}
	watch := ControlRecord{
		ActionClass:         ActionObserve,
		TriggeringCondition: string(e.EventClass),
		PolicyRef:           PolicyObserve,
		ActingAgent:         e.Authority,
		Correlations:        e.Correlations,
	}
	if b.store == nil {
		return nil
	}
	return b.store.appendObserved(e, watch)
}

// HarnessAuthority is the acting agent of records the harness itself raises.
const HarnessAuthority = "harness"

// ControlBusStream names the control bus in its own stream_liveness events, so
// a degraded bus is told apart from a lost capture stream.
const ControlBusStream = "control_bus"

// Degrade records that the control plane lost signal (PR-OBS-BUS-5): a
// disconnected control_bus liveness event, which StoreHealth counts as
// unmonitored execution. The fallback posture is the static deterministic
// budgets defined elsewhere. It fails when the event itself cannot be recorded.
func (b *Bus) Degrade() error {
	env := NewEnvelope(PlaneControl, HarnessAuthority)
	env.EventClass = EventStreamLiveness
	env.Attributes = map[string]any{AttrStream: ControlBusStream, AttrState: StreamDisconnected}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.store == nil {
		return errors.New(texts.ObsNoStoreForDegrade)
	}
	return b.publishLocked(env)
}

// SessionID returns the session identifier for this bus instance.
func (b *Bus) SessionID() string { return b.sessionID }

// ─── Convenience: publish a Takt-native signal ───────────────────────────────

// PublishVFSEvent constructs and publishes an envelope referencing a VFS
// journal entry by ref, describing it through attributes without content.
func PublishVFSEvent(bus *Bus, agent, journalRef, workUnitID string, attributes map[string]any) error {
	env := NewEnvelope(PlaneVFS, agent)
	env.EventClass = EventVFSDelta
	env.Correlations = CorrelationIDs{
		SessionID:       bus.SessionID(),
		WorkUnitID:      workUnitID,
		JournalEntryRef: journalRef,
	}
	env.Attributes = attributes
	return bus.Publish(env)
}

// PublishCollisionEvent publishes a cross-agent write collision intercepted
// by the VFS.
func PublishCollisionEvent(bus *Bus, attemptingAgent, owningAgent, path, workUnitID string) error {
	env := NewEnvelope(PlaneVFS, attemptingAgent)
	env.EventClass = EventCollision
	env.Correlations = CorrelationIDs{
		SessionID:  bus.SessionID(),
		WorkUnitID: workUnitID,
	}
	env.Attributes = map[string]any{
		AttrOwningAgent: owningAgent,
		AttrPath:        path,
	}
	return bus.Publish(env)
}

// PublishCycleReeditEvent publishes the PR-MNT-31 event for a path a maintenance
// cycle already consolidated that is edited again, attributing the reversion to
// that cycle and its mandate class instead of leaving it unattributed.
func PublishCycleReeditEvent(bus *Bus, agent, cycleID, mandateClass, pathHash, workUnitID string) error {
	env := NewEnvelope(PlaneVFS, agent)
	env.EventClass = EventCycleReedit
	env.Correlations = CorrelationIDs{
		SessionID:  bus.SessionID(),
		WorkUnitID: workUnitID,
	}
	env.Attributes = map[string]any{
		AttrCycleID:      cycleID,
		AttrMandateClass: mandateClass,
		AttrPathHash:     pathHash,
	}
	return bus.Publish(env)
}

// PublishProblemRateEvent publishes the PR-MNT-9 derivation: the raw signal count and the recorded-work
// denominator it was divided by travel with the rate, so a level change can be checked against both
// (PR-MNT-11) and a replay of the same interval reproduces them.
func PublishProblemRateEvent(bus *Bus, agent, signal string, count, denominator int64, rate float64, workUnitID string) error {
	env := NewEnvelope(PlaneHarness, agent)
	env.EventClass = EventProblemRate
	env.Correlations = CorrelationIDs{
		SessionID:  bus.SessionID(),
		WorkUnitID: workUnitID,
	}
	env.Attributes = map[string]any{
		AttrSignal:      signal,
		AttrCount:       count,
		AttrDenominator: denominator,
		AttrRate:        rate,
	}
	return bus.Publish(env)
}

// PublishControlEffectEvent publishes the PR-OBS-CTL-5 event for every control
// action beyond OBSERVE (THROTTLE, CONTAIN, ROLLBACK, GATE, ESCALATE). Deciding
// when to act belongs to takt/gc; this only makes the chosen action observable
// on the bus.
func PublishControlEffectEvent(bus *Bus, action ActionClass, agent, policyRef, triggeringCondition, workUnitID string) error {
	class, ok := controlEffectEvents[action]
	if !ok {
		return fmt.Errorf(texts.ObsNoControlEffectFmt, action)
	}
	env := NewEnvelope(PlaneControl, agent)
	env.EventClass = class
	env.Correlations = CorrelationIDs{
		SessionID:  bus.SessionID(),
		WorkUnitID: workUnitID,
	}
	env.Attributes = map[string]any{
		AttrPolicyRef:           policyRef,
		AttrTriggeringCondition: triggeringCondition,
	}
	return bus.Publish(env)
}
