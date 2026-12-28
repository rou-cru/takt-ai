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

package vfs

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Sentinel errors for operation-level rejections.
var (
	// ErrStaleRevision is returned when the caller's expected revision no longer matches staged state.
	ErrStaleRevision = errors.New(texts.VFSStaleRevision)
	// ErrIdentity is returned when an operation lacks a valid binding or identity.
	ErrIdentity = errors.New(texts.VFSInvalidIdentity)
	// ErrDuplicateCall is returned when a call ID is reused.
	ErrDuplicateCall = errors.New(texts.VFSCallConsumed)
	// ErrNothingStaged is returned when consolidation names work that has no staged change.
	ErrNothingStaged = errors.New(texts.VFSNothingStaged)
	// ErrStagedWork is returned when a claim to release still holds staged work: a
	// delta without an owner could never be consolidated.
	ErrStagedWork = errors.New(prompts.Default().MustRender(promptStagedWork, nil))
)

// Operation carries adapter-controlled identity and a revision from the last result.
type Operation struct {
	Key              BindingKey
	CallID           string
	ExpectedRevision uint64
	Action           OperationType
	Path             string
	Content          []byte
}

// OperationResult carries what the operation produced and the revision and
// delta hash a caller needs for its next call; OutdatedPaths tells a gate
// which earlier reads the author's change invalidated.
type OperationResult struct {
	Content   []byte
	Revision  uint64
	DeltaHash string
	// OutdatedPaths lists, for a gate read, the paths the gate read under an
	// earlier state of its author's staged work.
	OutdatedPaths []string
	// Reverted lists, for a shell completion, the changes outside the
	// author's scope that were reverted while its claimed changes were kept.
	Reverted []string
}

// denyUnjournaledLocked records agent's op as denied when it failed with err
// without leaving a journal entry since start, so every refused operation is
// accounted for exactly once.
func (f *FS) denyUnjournaledLocked(start int, err error, agent BindingKey, op OperationType) {
	if err != nil && len(f.journal) == start {
		f.appendJournalLocked(JournalEntry{Key: agent, Operation: op, Outcome: outcomeDenied})
	}
}

// correlateLocked stamps journal entries from start with key's identity.
func (f *FS) correlateLocked(start int, key, view BindingKey, call string) {
	id := f.bindings[key]
	d := f.staged[view]
	if d == nil {
		d = f.staged[key]
	}
	for i := start; i < len(f.journal); i++ {
		e := &f.journal[i]
		stamp(e, id)
		e.CallID = call
		if d != nil {
			e.Revision = d.revision
		}
	}
}

// consumeCallLocked marks call as used in session, so a replay of the same
// request cannot repeat its effect; the refusal names the fresh call to
// issue.
func (f *FS) consumeCallLocked(session, call string) error {
	key := session + keySeparator + call
	if f.calls[key] {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrDuplicateCall, prompts.Default().MustRender(promptCallConsumed, map[string]string{prompts.VarCall: strconv.Quote(call)}))
	}
	f.calls[key] = true
	return nil
}

// Apply validates identity, revision and replay, then persists the result.
func (f *FS) Apply(op Operation) (OperationResult, error) { return f.apply(op, op.Key) }

func (f *FS) apply(op Operation, view BindingKey) (result OperationResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return result, err
	}
	return f.applyLocked(op, view, true)
}

// applyLocked admits and performs op through view's staged state. A trusted
// in-process caller states the revision it expects; a resolved caller applies
// at the current revision under the lock, so it never supplies a revision it
// could choose.
func (f *FS) applyLocked(op Operation, view BindingKey, checkRevision bool) (result OperationResult, err error) {
	start := len(f.journal)
	defer func() {
		f.denyUnjournaledLocked(start, err, op.Key, op.Action)
		f.correlateLocked(start, op.Key, view, op.CallID)
		f.finishLocked(&err)
		if err != nil {
			result.Content = nil
		}
	}()
	identity, err := f.admitLocked(op, view, checkRevision)
	if err != nil {
		return result, err
	}
	result.Content, err = f.dispatchLocked(op, view, identity)
	result.Revision = f.revisionOf(view)
	result.DeltaHash = f.deltaHashLocked(view)
	return result, err
}

// admitLocked runs the checks that precede any effect: a bound identity, a
// legitimate view, a fresh call and the caller's revision. The call is consumed even when a later check rejects it.
func (f *FS) admitLocked(op Operation, view BindingKey, checkRevision bool) (Identity, error) {
	identity, ok := f.bindings[op.Key]
	if !ok {
		return identity, errNoBinding(op.Key)
	}
	if op.CallID == model.Empty {
		return identity, fmt.Errorf(texts.VFSOperationNoCallFmt, ErrIdentity)
	}
	if view != op.Key {
		target, ok := f.bindings[view]
		if !ok {
			return identity, fmt.Errorf(texts.VFSViewNotAuthorFmt, ErrIdentity, view)
		}
		if op.Action != OpRead {
			return identity, fmt.Errorf(texts.VFSForeignViewReadOnlyFmt, ErrIdentity)
		}
		if err := RequireVFSCapability(identity.Specialist, model.VFSCapabilityVerify); err != nil {
			return identity, err
		}
		if !identity.verifies(view, target) {
			return identity, fmt.Errorf(texts.VFSGateNotAssignedViewFmt, ErrIdentity, view)
		}
	}
	if err := f.consumeCallLocked(identity.SessionID, op.CallID); err != nil {
		return identity, err
	}
	if current := f.revisionOf(view); checkRevision && current != op.ExpectedRevision {
		return identity, fmt.Errorf(texts.VFSCurrentRevisionFmt, ErrStaleRevision, current)
	}
	return identity, nil
}

// dispatchLocked performs an operation only when the bound catalog instance
// has its exact operation capability.
func (f *FS) dispatchLocked(op Operation, view BindingKey, identity Identity) ([]byte, error) {
	switch op.Action {
	case OpRead:
		if err := RequireVFSCapability(identity.Specialist, model.VFSCapabilityRead); err != nil {
			return nil, err
		}
		return f.readLockedAs(view, op.Path, view != op.Key)
	case OpCreate, OpPatch:
		content := op.Content
		if content == nil {
			content = []byte{} // nil content would stage a deletion
		}
		return nil, f.stageLocked(op.Key, op.Path, content)
	case OpDelete:
		return nil, f.stageLocked(op.Key, op.Path, nil)
	case OpRollback:
		// Discarding a delta is the orchestrator's backtracking decision
		// (PR-VFS-CSL-5), never the author's.
		if err := RequireVFSCapability(OrchestratorInstance, model.VFSCapabilityDiscard); err != nil {
			return nil, err
		}
		f.rollbackLocked(op.Key)
		return nil, nil
	case OpShell, OpFlush, OpVerdict, OpRecovery:
		// Journaled by their own paths, never dispatched as a plain operation.
		fallthrough
	default:
		return nil, errors.New(texts.VFSUnsupportedOperation)
	}
}

// ConsolidateCheckpoint consolidates an author's staged work for its
// coordinator. A current failing verdict refuses unless acceptFailing carries
// the user's explicit acceptance; a stale verdict is ignored; a maintenance
// cycle's current verdicts must all pass.
func (f *FS) ConsolidateCheckpoint(key BindingKey, checkpoint string, expected uint64, acceptFailing bool) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	return f.consolidateCheckpointLocked(key, checkpoint, expected, acceptFailing)
}

// consolidateCheckpointLocked consolidates key's staged work at the expected
// revision; a revision other than the staged one is refused, so a caller
// cannot consolidate work it did not read.
func (f *FS) consolidateCheckpointLocked(key BindingKey, checkpoint string, expected uint64, acceptFailing bool) (err error) {
	if strings.TrimSpace(checkpoint) == model.Empty {
		checkpoint = fmt.Sprintf(checkpointNameFmt, key, expected)
	}
	if _, ok := f.bindings[key]; !ok {
		return fmt.Errorf(texts.VFSUnknownAuthorKeyFmt, ErrIdentity, key)
	}
	d := f.staged[key]
	if d == nil || len(d.files) == 0 {
		return ErrNothingStaged
	}
	if d.revision != expected {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrStaleRevision, prompts.Default().MustRender(promptStagedRevisionMoved, map[string]string{
			prompts.VarRevision: strconv.FormatUint(d.revision, 10),
			prompts.VarExpected: strconv.FormatUint(expected, 10),
		}))
	}
	// A maintenance cycle's verdict gates in consolidateLocked; ordinary
	// work asks for acceptance only over a current failing verdict.
	if !f.verdictRequiredLocked(key) {
		if err = f.consolidationAcceptedLocked(key, acceptFailing); err != nil {
			return err
		}
	}
	start := len(f.journal)
	defer func() {
		f.correlateLocked(start, key, key, checkpointRefPrefix+hashOf([]byte(checkpoint), true))
		f.finishLocked(&err)
	}()
	return f.consolidateLocked(key)
}
