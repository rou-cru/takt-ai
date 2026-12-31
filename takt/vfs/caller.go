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
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// The commands in this file serve a Caller: each resolves, under the store
// lock, which binding the caller holds, authorizes against it and acts in the
// same transaction. No binding identity, attempt or judged state is accepted
// from the caller.

var (
	// errNoHeldBinding refuses an author operation from a delegation holding no
	// author binding.
	errNoHeldBinding = fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptNoHeldBinding, nil))
	// errSeveralHeld refuses an operation that names no key while the
	// delegation holds more than one author binding.
	errSeveralHeld = fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptSeveralHeldBindings, nil))
	// errReadAgain refuses a verdict over a state the gate did not read.
	errReadAgain = fmt.Errorf(texts.ErrorDetailFmt, ErrInvalidVerdict, prompts.Default().MustRender(promptVerdictReadAgain, nil))
	// errNotThisSession refuses consolidating, discarding or releasing a key no
	// binding has.
	errNotThisSession = fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptUnknownAuthorKey, nil))
	// errOrchestratorOnly refuses consolidation or discard by any other agent.
	errOrchestratorOnly = fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptOrchestratorOnly, nil))
	// errStaleAcceptance refuses an acceptance given for another staged state.
	errStaleAcceptance = fmt.Errorf(texts.ErrorDetailFmt, ErrStaleRevision, prompts.Default().MustRender(promptStaleAcceptance, nil))
	// ErrNoAdmission is returned when a delegated unit binds or is given a gate
	// without an admitted delegation in the execution history.
	ErrNoAdmission = errors.New(texts.VFSNoAdmission)
)

// errGateKey refuses closing a verifier gate's key in place of its author's.
func errGateKey(key, author BindingKey) error {
	return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptGateKeyNotAuthor, map[string]string{
		prompts.VarKey:    string(key),
		prompts.VarAuthor: string(author),
	}))
}

// errOtherRoot refuses closing work another root session staged, naming the
// claim_assign that continues it in the caller's root.
func errOtherRoot(key BindingKey, b Identity, staged []string) error {
	return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptOtherRootSession, map[string]string{
		prompts.VarKey:        string(key),
		prompts.VarSessionID:  b.SessionID,
		prompts.VarUnit:       b.WorkUnitID,
		prompts.VarSpecialist: b.Specialist,
		prompts.VarStaged:     strings.Join(staged, model.ListSeparator),
	}))
}

func errKeyNotHeld(key BindingKey) error {
	return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptKeyNotHeld, map[string]string{
		prompts.VarKey: string(key),
	}))
}

// errForeignAuthor answers a read of another author's staged work with the
// memory entries the caller's own unit consumes, by ID.
func errForeignAuthor(key BindingKey, invariants InvariantSet) error {
	var ids []string
	for _, invariant := range invariants {
		if id, ok := strings.CutPrefix(invariant, memoryInvariantPrefix); ok {
			ids = append(ids, model.MemoryEntryRefMarker+id)
		}
	}
	if len(ids) > 0 {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptForeignAuthorWithInputs, map[string]string{
			prompts.VarKey:      string(key),
			prompts.VarEntries:  strings.Join(ids, model.ListSeparator),
			prompts.VarReadTool: model.MemoryCodeModeToolPath(model.MemoryToolRead),
		}))
	}
	return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptForeignAuthorNoInputs, map[string]string{
		prompts.VarKey: string(key),
	}))
}

// errStagedRead answers a native read of staged work the caller's unit reads:
// the physical file is not that work, so vfs_read serves it.
func errStagedRead(path string) error {
	return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptStagedReadUseVFS, map[string]string{
		prompts.VarPath: path,
	}))
}

func errNotYourGate(key BindingKey, gates []BindingKey) error {
	authors := make([]string, len(gates))
	for i, gate := range gates {
		authors[i] = string(gate)
	}
	return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptNotYourGate, map[string]string{
		prompts.VarKey:   string(key),
		prompts.VarGates: strings.Join(authors, model.ListSeparator),
	}))
}

func errUnadmitted(unit string) error {
	return fmt.Errorf(texts.ErrorDetailFmt, ErrNoAdmission, prompts.Default().MustRender(promptUnadmittedDelegation, map[string]string{
		prompts.VarUnit: unit,
	}))
}

// heldLocked lists, in key order, the bindings c holds: its author bindings, or
// its gates (superseded ones included only when asked).
func (f *FS) heldLocked(c Caller, gates, superseded bool) []BindingKey {
	var held []BindingKey
	for _, key := range slices.Sorted(maps.Keys(f.bindings)) {
		b := f.bindings[key]
		if c.holds(b) && (b.GateAuthorKey != model.Empty) == gates && (superseded || !b.Superseded) {
			held = append(held, key)
		}
	}
	return held
}

// heldAuthorLocked resolves c's author binding: named is honored only when c
// holds it, and an empty name takes the single binding c holds.
func (f *FS) heldAuthorLocked(c Caller, named BindingKey) (BindingKey, error) {
	authors := f.heldLocked(c, false, false)
	switch {
	case named != model.Empty && slices.Contains(authors, named):
		return named, nil
	case named != model.Empty && len(authors) == 1 && f.bindings[named].AgentID != model.Empty:
		// Another author's staged work: the way forward is this unit's own inputs.
		return model.Empty, errForeignAuthor(named, f.bindings[authors[0]].Invariants)
	case named != model.Empty:
		return model.Empty, errKeyNotHeld(named)
	case len(authors) == 0:
		return model.Empty, errNoHeldBinding
	case len(authors) > 1:
		return model.Empty, errSeveralHeld
	}
	return authors[0], nil
}

// heldGateLocked resolves the gate c reads through: the gate over named, or
// else the gate whose author owns path, or else the first gate.
func (f *FS) heldGateLocked(c Caller, named BindingKey, path string) (BindingKey, error) {
	gates := f.heldLocked(c, true, false)
	judged := make([]BindingKey, len(gates))
	for i, gate := range gates {
		judged[i] = f.bindings[gate].GateAuthorKey
	}
	if named != model.Empty {
		if i := slices.Index(judged, named); i >= 0 {
			return gates[i], nil
		}
		return model.Empty, errNotYourGate(named, judged)
	}
	if i := slices.Index(judged, f.owners[path]); i >= 0 && f.owners[path] != model.Empty {
		return gates[i], nil
	}
	return gates[0], nil
}

// resolveLocked returns the binding key c acts through and the staged view it
// reads or writes. A read by a caller holding gates goes through a gate,
// unless it names c's own author binding.
func (f *FS) resolveLocked(c Caller, named BindingKey, path string, read bool) (key, view BindingKey, err error) {
	c, err = f.currentCallerLocked(c, false)
	if err != nil {
		return model.Empty, model.Empty, err
	}
	if read && len(f.heldLocked(c, true, false)) > 0 && (named == model.Empty || !slices.Contains(f.heldLocked(c, false, false), named)) {
		key, err = f.heldGateLocked(c, named, path)
		if err != nil {
			return model.Empty, model.Empty, err
		}
		return key, f.bindings[key].GateAuthorKey, nil
	}
	if read && RequireVFSCapability(string(c.Agent), model.VFSCapabilityVerify) == nil && RequireVFSCapability(string(c.Agent), model.VFSCapabilityBind) != nil {
		return model.Empty, model.Empty, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptVerifierNoGates, nil))
	}
	key, err = f.heldAuthorLocked(c, named)
	return key, key, err
}

// BindResult is what a bind issued: the key, the attempt and invariant-set
// version it belongs to, and the staged state it continues when it holds any.
type BindResult struct {
	Key               BindingKey
	AttemptID         string
	InvariantsVersion string
	Staged            bool
	Revision          uint64
	DeltaHash         string
}

// BindAs binds c's delegated unit by adopting its prelaunch claim for c's host
// session, answering the binding c already holds, taking over an unheld binding
// of the admitted attempt, or claiming scope afresh. A unit without an in-flight
// admission is refused.
func (f *FS) BindAs(c Caller, scope []string, invariants InvariantSet) (result BindResult, err error) {
	return f.BindNamedAs(c, model.Empty, scope, invariants)
}

// BindNamedAs is BindAs for a caller that names the binding it expects. A name
// that is neither held by c nor assigned to it is refused before anything is
// adopted or claimed.
func (f *FS) BindNamedAs(c Caller, named BindingKey, scope []string, invariants InvariantSet) (result BindResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return result, err
	}
	defer f.finishLocked(&err)
	c, err = f.currentCallerLocked(c, true)
	if err != nil {
		return result, err
	}
	attempt := c.AttemptID
	identity := Identity{SessionID: c.SessionID, WorkUnitID: c.WorkUnitID, AttemptID: attempt, AgentID: c.Agent,
		Specialist: string(c.Agent), Invariants: invariants, HostSession: c.HostSession}
	if named != model.Empty && !f.ownBindingLocked(c, named, identity) {
		return result, errKeyNotHeld(named)
	}
	key, err := f.bindHeldLocked(c, identity, scope)
	if err != nil {
		return result, err
	}
	bound := f.bindings[key]
	result = BindResult{Key: key, AttemptID: bound.AttemptID, InvariantsVersion: bound.InvariantsHash}
	if f.stagedLocked(key) {
		result.Staged, result.Revision, result.DeltaHash = true, f.revisionOf(key), f.deltaHashLocked(key)
	}
	return result, nil
}

// ownBindingLocked reports whether key is the author binding a bind by c
// answers with: the assignment addressed to identity, or else one c holds.
func (f *FS) ownBindingLocked(c Caller, key BindingKey, identity Identity) bool {
	for _, assigned := range f.bindings {
		if assigned.addressedTo(identity) {
			return f.bindings[key].addressedTo(identity)
		}
	}
	return slices.Contains(f.heldLocked(c, false, true), key)
}

func (f *FS) bindHeldLocked(c Caller, identity Identity, scope []string) (BindingKey, error) {
	if key, adopted, err := f.adoptPrelaunchLocked(identity, scope); adopted || err != nil {
		return key, err
	}
	for _, key := range slices.Sorted(maps.Keys(f.bindings)) {
		b := f.bindings[key]
		if !c.holds(b) || b.GateAuthorKey != model.Empty {
			continue
		}
		if len(scope) > 0 && !sameScope(f.ownedScopeLocked(key), scope) {
			return model.Empty, fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptHeldWithOtherScope, map[string]string{
				prompts.VarKey:   strconv.Quote(string(key)),
				prompts.VarScope: strings.Join(f.ownedScopeLocked(key), model.ListSeparator),
			}))
		}
		return key, nil
	}
	return f.bindLocked(identity, scope)
}

// AdoptedGate is one gate a judge holds or was offered: its key, the author
// it judges, the author's scope, and why adoption failed when it did, so the
// caller can act on each gate separately.
type AdoptedGate struct {
	Key       BindingKey `json:"key"`
	AuthorKey BindingKey `json:"author_key"`
	Scope     []string   `json:"scope"`
	Error     string     `json:"error,omitempty"`
}

// AdoptGates moves every pending gate of the caller's root, unit and agent
// into the caller's host session, so a restarted judge attaches verdicts
// through the gate the orchestrator issued instead of a stale one. Gates that
// cannot be adopted are listed with the reason.
func (f *FS) AdoptGates(c Caller) (gates []AdoptedGate, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return nil, err
	}
	defer f.finishLocked(&err)
	c, err = f.currentCallerLocked(c, true)
	if err != nil {
		return nil, err
	}
	attempt := c.AttemptID
	gates = []AdoptedGate{}
	for _, key := range slices.Sorted(maps.Keys(f.bindings)) {
		gate := f.bindings[key]
		if gate.GateAuthorKey == model.Empty || gate.Superseded || gate.SessionID != c.SessionID || gate.AgentID != c.Agent {
			continue
		}
		entry := AdoptedGate{Key: key, AuthorKey: gate.GateAuthorKey, Scope: f.scopeLocked(gate.GateAuthorKey)}
		if !gate.Prelaunch {
			if c.holds(gate) {
				gates = append(gates, entry)
			}
			continue
		}
		if gate.WorkUnitID != c.WorkUnitID {
			continue
		}
		if adoptErr := f.adoptGateLocked(key, c, attempt); adoptErr != nil {
			entry.Error = adoptErr.Error()
		}
		gates = append(gates, entry)
	}
	return gates, nil
}

func (f *FS) adoptGateLocked(key BindingKey, c Caller, attempt string) error {
	gate := f.bindings[key]
	if gate.CycleID == model.Empty {
		if attempt == model.Empty || gate.AttemptID != model.Empty && gate.AttemptID != attempt {
			return errUnadmitted(c.WorkUnitID)
		}
		gate.AttemptID = attempt
	}
	if err := f.requireAdoptionGrantsLocked(gate); err != nil {
		return err
	}
	gate.Prelaunch, gate.HostSession = false, c.HostSession
	f.bindings[key] = gate
	return nil
}

// CallerOperation is one read, write or deletion; AuthorKey optionally names
// the binding or, for a judge, the author it reads.
type CallerOperation struct {
	CallID    string
	Action    OperationType
	Path      string
	Content   []byte
	AuthorKey BindingKey
}

// Operate performs one operation through the binding the caller holds at the
// current revision, resolving the binding and authorizing the action under
// the same lock so no caller-supplied identity can act. A gate read also
// records the author state it judged.
func (f *FS) Operate(c Caller, op CallerOperation) (result OperationResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return result, err
	}
	switch op.Action {
	case OpRead, OpCreate, OpPatch, OpDelete:
	case OpShell, OpFlush, OpRollback, OpVerdict, OpRecovery:
		// Journaled by their own paths, never requested through Operate.
		fallthrough
	default:
		return result, fmt.Errorf(texts.VFSUnsupportedOperationFmt, ErrIdentity, op.Action)
	}
	key, view, err := f.resolveLocked(c, op.AuthorKey, op.Path, op.Action == OpRead)
	if err != nil {
		return result, err
	}
	if err = f.guardMaintenanceLocked(model.IPCVFSOp, string(op.Action), op.Path, key); err != nil {
		return result, err
	}
	revision, hash := f.revisionOf(view), f.deltaHashLocked(view)
	result, err = f.applyLocked(Operation{Key: key, CallID: op.CallID, Action: op.Action, Path: op.Path, Content: op.Content}, view, false)
	if err != nil || view == key {
		return result, err
	}
	result.OutdatedPaths = f.recordJudgedLocked(key, revision, hash, op.Path)
	f.finishLocked(&err)
	return result, err
}

// recordJudgedLocked records gate's read of path at its author's revision and
// hash and returns the paths read under an earlier author state, so the gate
// knows which earlier reads the change invalidated.
func (f *FS) recordJudgedLocked(key BindingKey, revision uint64, hash, path string) []string {
	gate := f.bindings[key]
	moved := gate.JudgedHash != hash || gate.JudgedRevision != revision
	var outdated []string
	if moved {
		outdated = slices.DeleteFunc(slices.Clone(gate.JudgedPaths), func(p string) bool { return p == path })
		gate.JudgedPaths = []string{path}
	} else if !slices.Contains(gate.JudgedPaths, path) {
		gate.JudgedPaths = append(gate.JudgedPaths, path)
	}
	gate.JudgedRevision, gate.JudgedHash = revision, hash
	f.bindings[key] = gate
	return outdated
}

// VerifyAs attaches c's verdict over author through the gate c holds over it,
// at the author state that gate last read. A gate that never read, or whose
// author changed since, is refused.
func (f *FS) VerifyAs(c Caller, callID string, author BindingKey, pass bool, finding string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	c, err = f.currentCallerLocked(c, false)
	if err != nil {
		return err
	}
	var gate BindingKey
	var judged []BindingKey
	for _, key := range f.heldLocked(c, true, true) {
		b := f.bindings[key]
		judged = append(judged, b.GateAuthorKey)
		if b.GateAuthorKey == author && (gate == model.Empty || !b.Superseded) {
			gate = key
		}
	}
	if gate == model.Empty {
		return errNotYourGate(author, judged)
	}
	if err = f.guardMaintenanceLocked(model.IPCVFSVerify, model.Empty, model.Empty, gate); err != nil {
		return err
	}
	return f.verifyJudgedLocked(gate, author, callID, pass, finding)
}

// verifyJudgedLocked attaches gate's verdict over author at the author state
// the gate last read; a gate that never read, or whose author changed since,
// is refused.
func (f *FS) verifyJudgedLocked(gate, author BindingKey, callID string, pass bool, finding string) error {
	g := f.bindings[gate]
	if g.JudgedHash == model.Empty || g.JudgedRevision != f.revisionOf(author) || g.JudgedHash != f.deltaHashLocked(author) {
		return errReadAgain
	}
	return f.verifyLocked(gate, author, callID, g.JudgedRevision, g.JudgedHash, pass, finding)
}

// orchestratorKeyLocked authorizes the orchestrator's act over author, so
// consolidation and discard stay with the orchestrator of the author's root
// and never pass to a delegated agent or another session.
func (f *FS) orchestratorKeyLocked(c Caller, author BindingKey, capability model.VFSCapability) error {
	if c.HostSession != c.SessionID {
		return errOrchestratorOnly
	}
	if err := f.guardMaintenanceLocked(model.IPCVFSConsolidate, model.Empty, model.Empty, author); err != nil {
		return err
	}
	if c.Agent != OrchestratorInstance {
		return errOrchestratorOnly
	}
	if err := RequireVFSCapability(OrchestratorInstance, capability); err != nil {
		return err
	}
	return f.closableKeyLocked(c.SessionID, author)
}

// closableKeyLocked refuses an author key the orchestrator of session cannot
// close as it stands, naming what would make it closable.
func (f *FS) closableKeyLocked(session string, author BindingKey) error {
	b, ok := f.bindings[author]
	switch {
	case !ok:
		return errNotThisSession
	case b.GateAuthorKey != model.Empty:
		return errGateKey(author, b.GateAuthorKey)
	case b.SessionID != session:
		return errOtherRoot(author, b, f.stagedPathsLocked(author))
	}
	return nil
}

// stagedPathsLocked lists the paths key's staged work changes, sorted, so a
// refusal names exactly what the claim still holds.
func (f *FS) stagedPathsLocked(key BindingKey) []string {
	d := f.staged[key]
	if d == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(d.files))
}

// StagedState names one exact staged state of an author key, so the user's
// acceptance of a failing verdict covers the revision and delta it was given
// for and nothing later.
type StagedState struct {
	Revision  uint64
	DeltaHash string
}

// FailingVerdictError refuses a consolidation over a current failing verdict,
// naming the staged state it refused so the user's acceptance can cover
// exactly that state.
type FailingVerdictError struct {
	StagedState
	err error
}

func (e *FailingVerdictError) Error() string { return e.err.Error() }
func (e *FailingVerdictError) Unwrap() error { return e.err }

// ConsolidateAs consolidates author's staged work at its current revision for
// the orchestrator of its root and returns the journal position of the last
// entry it wrote. accepted carries the user's acceptance of a failing verdict,
// valid only for the staged state the refusal named.
func (f *FS) ConsolidateAs(c Caller, author BindingKey, checkpoint string, accepted *StagedState) (seq int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return 0, err
	}
	if err = f.orchestratorKeyLocked(c, author, model.VFSCapabilityConsolidate); err != nil {
		return 0, err
	}
	current := StagedState{Revision: f.revisionOf(author), DeltaHash: f.deltaHashLocked(author)}
	if accepted != nil && *accepted != current {
		return 0, errStaleAcceptance
	}
	err = f.consolidateCheckpointLocked(author, checkpoint, current.Revision, accepted != nil)
	if errors.Is(err, ErrFailingVerdict) {
		return 0, &FailingVerdictError{StagedState: current, err: err}
	}
	if err != nil {
		return 0, err
	}
	return len(f.journal) - 1, nil
}

// DiscardAs discards author's staged work for the orchestrator of its root,
// releasing the paths it owns.
func (f *FS) DiscardAs(c Caller, author BindingKey) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	if err = f.orchestratorKeyLocked(c, author, model.VFSCapabilityDiscard); err != nil {
		return err
	}
	start := len(f.journal)
	defer func() {
		f.correlateLocked(start, author, author, model.Empty)
		f.finishLocked(&err)
	}()
	f.rollbackLocked(author)
	return nil
}

// ReleaseClaim frees the paths claim key holds for session's orchestrator. A
// claim holding staged work, or whose unit inFlight still reports running, is
// refused: release needs effective termination. inFlight runs under the FS lock
// with the claim's own identity, and the refusal names the running dispatch.
func (f *FS) ReleaseClaim(session string, key BindingKey, inFlight func(Identity) (dispatch string, running bool)) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	defer f.finishLocked(&err)
	b, ok := f.bindings[key]
	if !ok {
		return errNotThisSession
	}
	if f.stagedLocked(key) {
		if b.SessionID != session {
			return errors.Join(ErrStagedWork, errOtherRoot(key, b, f.stagedPathsLocked(key)))
		}
	} else if dispatch, running := inFlight(b); running {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptReleaseStillRunning, map[string]string{
			prompts.VarUnit:     b.WorkUnitID,
			prompts.VarAgent:    string(b.AgentID),
			prompts.VarRoot:     b.SessionID,
			prompts.VarDispatch: dispatch,
			prompts.VarExit:     runningUnitExit(session, b),
		}))
	}
	return f.revokeLocked(key)
}
