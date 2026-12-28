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

package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// interlocutorRole resolves agent's catalog role, so a switch checks the
// catalog rather than trusting the requested agent name.
func interlocutorRole(agent string) (model.RoleClass, error) {
	content, e := catalog.LoadNativeContent()
	if e != nil {
		return model.Empty, fmt.Errorf(texts.DispatchLoadCrewCatalogFmt, e)
	}
	entry, ok := content[agent]
	if !ok {
		return model.Empty, errors.New(prompts.Default().MustRender(refusalUnknownCrewMember, map[string]string{
			prompts.VarAgent: strconv.Quote(agent),
		}))
	}
	return entry.Role, nil
}

// switchRefusal is the one place the switch checks live: the history cause
// that records the refusal and the refusal itself, both empty when the switch
// is allowed. Keeping both together means a denial and its cause can never
// disagree.
func switchRefusal(h *history.History, root, targetAgent string) (string, error) {
	role, roleErr := interlocutorRole(targetAgent)
	switch {
	case roleErr != nil || !role.HoldsInterface():
		return history.CauseInterlocutorRole, errors.New(prompts.Default().MustRender(refusalInterlocutorWrongRole, map[string]string{
			prompts.VarAgent: strconv.Quote(targetAgent),
		}))
	case h.Project().Budgets(root).InterlocutorHolder != model.Empty:
		held := h.Project().Budgets(root)
		return history.CauseInterlocutorHeld, errors.New(prompts.Default().MustRender(refusalInterlocutorAlreadyHeld, map[string]string{
			prompts.VarAgent:   held.InterlocutorAgent,
			prompts.VarSession: held.InterlocutorHolder,
		}))
	}
	return model.Empty, nil
}

// ValidateSwitch runs, read-only, the checks Switch runs before it binds and
// records: the role of targetAgent and the active holder of root (PR-HAR-23).
func ValidateSwitch(h *history.History, root, targetAgent string) error {
	_, err := switchRefusal(h, root, targetAgent)
	return err
}

// Switch registers a new temporary interlocutor-stack holder for root. Only a
// targetAgent resolving to model.RoleDirectInterlocutor is eligible (IR-1), and
// a root with an active holder refuses a second one (IR-19: no chaining). A
// refusal is recorded and never calls bind; once the checks pass, a failing
// bind fails the switch and records nothing.
func Switch(h *history.History, journalRef, root, childSession, targetAgent string, bind func() error) error {
	entry := history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindInterlocutorSwitched,
		SessionID: root, HolderSession: childSession,
		Agent: targetAgent, Cause: history.CauseUncaptured,
		JournalRef: journalRef,
	}
	cause, refusal := switchRefusal(h, root, targetAgent)
	if refusal != nil {
		entry.Author, entry.Kind, entry.Cause = history.AuthorHarness, history.KindDenied, cause
		return errors.Join(h.Append(entry), refusal)
	}
	if err := bind(); err != nil {
		return err
	}
	return h.Append(entry)
}

// errNotHolder refuses a handoff from a session that does not hold the interface.
var errNotHolder = errors.New(prompts.Default().MustRender(refusalInterlocutorNotHolder, nil))

// Handoff ends the current temporary holder's turn and returns the
// interface to root. Only the session that is currently the holder may call
// this (IR-24: the convening agent never emits it). result is one of
// "Standard", "EarlyHandoff", "TechFault", "Outraged" (IR-23).
func Handoff(h *history.History, journalRef, root, callerSession, result string) error {
	entry := history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindInterlocutorHandoff,
		SessionID: root, HolderSession: callerSession,
		Result: result, Cause: history.CauseUncaptured, JournalRef: journalRef,
	}
	var e error
	if callerSession != h.Project().Budgets(root).InterlocutorHolder {
		entry.Author, entry.Kind, entry.Cause = history.AuthorHarness, history.KindDenied, history.CauseInterlocutorHolder
		e = errNotHolder
	}
	return errors.Join(h.Append(entry), e)
}

// authorityOf is the authority an act carries for its declared origin: the
// user's order when the user directed it, none otherwise (PR-DAG-MUT-5).
func authorityOf(origin string) history.Authority {
	if origin == OriginUser {
		return history.AuthorityUser
	}
	return model.Empty
}

// Abort ends the temporary holder's turn for childSession without
// negotiation. origin must be exactly "user" or "harness" (IR-24: never the
// convening agent nor the temporary holder itself). An empty childSession
// aborts whoever currently holds root, resolved here under the caller's lock.
func Abort(h *history.History, journalRef, root, childSession, reason, origin string) error {
	entry := history.Entry{
		Author: history.AuthorHarness, Kind: history.KindInterlocutorAborted,
		SessionID: root, HolderSession: childSession,
		Result: model.IPCHandoffAborted, Cause: history.CauseUncaptured, JournalRef: journalRef,
		Authority: authorityOf(origin),
	}
	var e error
	holder := h.Project().Budgets(root).InterlocutorHolder
	if childSession == model.Empty {
		childSession = holder
		entry.HolderSession = holder
	}
	switch {
	case origin != OriginUser && origin != OriginHarness:
		entry.Kind, entry.Cause = history.KindDenied, history.CauseInterlocutorOrigin
		e = errors.New(prompts.Default().MustRender(refusalInterlocutorAbortOrigin, map[string]string{
			prompts.VarOrigin: strconv.Quote(origin),
		}))
	case holder == model.Empty:
		entry.Kind, entry.Cause = history.KindDenied, history.CauseInterlocutorHolder
		e = errors.New(prompts.Default().MustRender(refusalInterlocutorAbortNoneActive, nil))
	case holder != childSession:
		entry.Kind, entry.Cause = history.KindDenied, history.CauseInterlocutorHolder
		e = errors.New(prompts.Default().MustRender(refusalInterlocutorAbortWrongHolder, map[string]string{
			prompts.VarSession: childSession,
		}))
	}
	return errors.Join(h.Append(entry), e)
}

// CurrentAgent returns the specialist holding root's interlocutor role, read
// from its owner; empty when no switch is active, so the answer can never
// come from a cached holder.
func CurrentAgent(h *history.History, root string) string {
	return h.Project().Budgets(root).InterlocutorAgent
}

// CurrentHolder returns the session holding root's interlocutor role, read
// from its owner; empty when no switch is active, so the answer can never
// come from a cached holder.
func CurrentHolder(h *history.History, root string) string {
	return h.Project().Budgets(root).InterlocutorHolder
}

// handoffResults is the closed set of IR-23 handoff results; a result outside
// it is refused, so every recorded handoff states a negotiated outcome.
// model.IPCHandoffStandard delivers the holder's work; every other result
// closes early, so only it requires delivered memory IDs.
var handoffResults = []string{model.IPCHandoffStandard, model.IPCHandoffEarlyHandoff, model.IPCHandoffTechFault, model.IPCHandoffOutraged}

// validArtifactRef reports whether ref is syntactically resolvable
// (PR-HAR-25): an entry reference "#<positive integer>" or a non-empty path
// that does not start with "#". The two forms keep an entry reference from
// being mistaken for a path.
func validArtifactRef(ref string) bool {
	if id, ok := strings.CutPrefix(ref, model.MemoryEntryRefMarker); ok {
		n, err := strconv.ParseUint(id, 10, 63)
		return err == nil && n > 0
	}
	return ref != model.Empty
}

// HandoffOutcome is the negotiated result a handoff envelope carries: the
// IR-23 result, any additional context, extra filesystem artifacts, and the
// memory entry IDs the holder recorded for delivered results.
type HandoffOutcome struct {
	Result            string
	AdditionalContext string
	ExtraArtifacts    []string
	ResultIDs         []int64
}

// Envelope is the IR-22 output envelope: exactly these four fields. Memory is
// the delivered, validated entry IDs; a synthesized abort leaves it empty.
type Envelope struct {
	Result            string   `json:"result"`
	AdditionalContext string   `json:"additional_context"`
	ExtraArtifacts    []string `json:"extra_artifacts"`
	Memory            []int64  `json:"memory"`
}

// MemoryCheck validates entry IDs against a rule through the memory service's
// one validator; the function shape is the seam that keeps delivery
// validation on that single validator.
type MemoryCheck func(ctx context.Context, ids []int64, rule memory.Rule) (memory.DescribeResult, error)

// DeliveryRefusal words a refused delivery: the cause and the continuation
// that makes a delivery valid (PR-HAR-24). Naming the call keeps the refusal
// actionable, so a refused delivery is corrected rather than abandoned.
func DeliveryRefusal(cause error, retry string) error {
	return wrappedRefusal{
		msg: prompts.Default().MustRender(refusalDeliveryRetry, map[string]string{
			prompts.VarCause:      cause.Error(),
			prompts.VarRetry:      retry,
			prompts.VarRecordTool: model.MemoryCodeModeToolPath(model.MemoryToolRecord),
		}),
		err: cause,
	}
}

// ValidateDelivery checks the entry IDs a session delivers: written by that exact
// session and current. A completed delivery without IDs is refused.
func ValidateDelivery(ctx context.Context, check MemoryCheck, session string, ids []int64) error {
	if len(ids) == 0 {
		return errors.New(prompts.Default().MustRender(refusalDeliveryEmpty, nil))
	}
	_, e := check(ctx, ids, memory.Rule{WrittenBy: session})
	return e
}

// ValidateHandoff runs the checks a handoff must pass before it is recorded and
// the user asked (PR-HAR-23): only the holder hands off; a result lies within
// its enumeration and every extra artifact resolves (PR-HAR-25); a completed
// result carries valid IDs, while an early close needs none but still has its
// declared IDs checked (PR-HAR-24).
func ValidateHandoff(ctx context.Context, h *history.History, check MemoryCheck, root, callerSession string, outcome HandoffOutcome) error {
	b := h.Project().Budgets(root)
	if callerSession != b.InterlocutorHolder {
		return errNotHolder
	}
	if !slices.Contains(handoffResults, outcome.Result) {
		return errors.New(prompts.Default().MustRender(refusalHandoffInvalidResult, map[string]string{
			prompts.VarResult: strconv.Quote(outcome.Result),
			prompts.VarValid:  strings.Join(handoffResults, model.ListSeparator),
			prompts.VarRetry:  model.ToolDispatchHandoff,
		}))
	}
	for _, ref := range outcome.ExtraArtifacts {
		if !validArtifactRef(ref) {
			return errors.New(prompts.Default().MustRender(refusalHandoffInvalidArtifact, map[string]string{
				prompts.VarRef:    strconv.Quote(ref),
				prompts.VarPrefix: strconv.Quote(model.MemoryEntryRefMarker),
				prompts.VarRetry:  model.ToolDispatchHandoff,
			}))
		}
	}
	if outcome.Result != model.IPCHandoffStandard && len(outcome.ResultIDs) == 0 {
		return nil
	}
	if e := ValidateDelivery(ctx, check, callerSession, outcome.ResultIDs); e != nil {
		return DeliveryRefusal(e, model.ToolDispatchHandoff)
	}
	return nil
}

// BuildHandoffEnvelope requires memory IDs the holder itself recorded in this
// lent session for delivered results; extra filesystem artifacts are optional and do
// not establish a handoff.
func BuildHandoffEnvelope(ctx context.Context, h *history.History, journalRef string, check MemoryCheck, root, callerSession string, outcome HandoffOutcome) (Envelope, error) {
	if e := ValidateHandoff(ctx, h, check, root, callerSession, outcome); e != nil {
		// A caller that does not hold the turn is refused by Handoff, which records its denial.
		if errors.Is(e, errNotHolder) {
			return Envelope{}, Handoff(h, journalRef, root, callerSession, outcome.Result)
		}
		return Envelope{}, e
	}
	if e := Handoff(h, journalRef, root, callerSession, outcome.Result); e != nil {
		return Envelope{}, e
	}
	extra := outcome.ExtraArtifacts
	if extra == nil {
		extra = []string{}
	}
	delivered := outcome.ResultIDs
	if delivered == nil {
		delivered = []int64{}
	}
	return Envelope{Result: outcome.Result, AdditionalContext: outcome.AdditionalContext, ExtraArtifacts: extra, Memory: delivered}, nil
}

// BuildAbortEnvelope ends the temporary holder's turn (IR-24) and synthesizes
// its envelope: no negotiated result, the abort's evidence as additional
// context, and no memory entries. Synthesizing it here keeps an abort's wire
// shape identical to a negotiated handoff's. It also returns the aborted
// session.
func BuildAbortEnvelope(h *history.History, journalRef, root, childSession, reason, origin string) (Envelope, string, error) {
	aborted := h.Project().Budgets(root).InterlocutorHolder
	if childSession != model.Empty {
		aborted = childSession
	}
	if e := Abort(h, journalRef, root, childSession, reason, origin); e != nil {
		return Envelope{}, model.Empty, e
	}
	return Envelope{Result: model.IPCHandoffAborted, AdditionalContext: reason, ExtraArtifacts: []string{}, Memory: []int64{}}, aborted, nil
}
