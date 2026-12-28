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

// Package vfs implements the Virtual File System, the transactional execution layer for agent file operations.
package vfs

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// OperationType classifies a journal entry; the set is closed, so a reader
// can switch on it and a new kind is a visible change to the journal
// contract.
type OperationType string

// Operation types are the closed set of journal entries, so every effect the
// VFS records has one name and no untyped entry reaches the journal.
const (
	// OpRead records a read against the merged VFS view.
	OpRead OperationType = model.IPCOpRead
	// OpCreate records a new file creation in staging.
	OpCreate OperationType = model.IPCOpCreate
	// OpPatch records an in-place content update in staging.
	OpPatch OperationType = "patch"
	// OpDelete records a staged deletion.
	OpDelete OperationType = model.IPCOpDelete
	// OpFlush records the physical consolidation of staged state.
	OpFlush OperationType = "flush"
	// OpRollback records the discard of a virtual transaction delta.
	OpRollback OperationType = "rollback"
	// OpVerdict records an independent verifier's verdict on a staged delta,
	// or its refusal.
	OpVerdict OperationType = "verdict"
	// OpRecovery records the restoration or interruption of staged state
	// after a failure.
	OpRecovery OperationType = "recovery"
)

// AgentID identifies the actor behind a VFS operation, as the host delivers it.
// It names who acts; it never keys a binding (see BindingKey).
type AgentID string

// BindingKey identifies one binding: a claim, an author's staged work or a
// verifier gate. FS mints it when the binding is created; bindings, ownership,
// staged deltas and the journal's correlation are keyed by it, and a claim's
// author key is the BindingKey of the author's binding.
type BindingKey string

// Sentinel errors of FS operations; callers distinguish refusals with
// errors.Is, so each error states one cause they can act on.
var (
	// ErrCollision is returned when an agent touches a file owned by another
	// concurrently active agent. It refuses only that operation.
	ErrCollision = errors.New(texts.VFSCollision)

	// ErrVerificationRequired is returned when consolidation is attempted without
	// a passing verification verdict.
	ErrVerificationRequired = errors.New(texts.VFSVerificationRequired)

	// ErrFailingVerdict is returned when consolidation is attempted over a
	// current failing verdict without the user's explicit acceptance. Verdicts
	// inform; this refusal only asks for that acceptance, and the staged work is
	// kept.
	ErrFailingVerdict = errors.New(texts.VFSFailingVerdict)

	// ErrSelfVerification is returned when the authoring agent attempts to
	// verify its own delta.
	ErrSelfVerification = errors.New(texts.VFSSelfVerification)

	// ErrFlushPartial is returned when consolidation fails mid-write. The staged
	// state is preserved for recovery.
	ErrFlushPartial = errors.New(texts.VFSFlushPartial)

	// ErrUnknownCycle is returned when a cycle has no consolidated state
	// retained: it consolidated nothing, or it was already completed or
	// discarded.
	ErrUnknownCycle = errors.New(texts.VFSUnknownCycle)

	// ErrCycleDiverged is returned when a path no longer holds what the cycle
	// consolidated, so restoring it would overwrite a later write.
	ErrCycleDiverged = errors.New(texts.VFSCycleDiverged)
)

// JournalEntry records a single VFS operation.
type JournalEntry struct {
	Role       model.RoleClass `json:"role,omitempty"`
	SessionID  string          `json:"session_id,omitempty"`
	WorkUnitID string          `json:"work_unit_id,omitempty"`
	AttemptID  string          `json:"attempt_id,omitempty"`
	// CycleID and MandateClass name the maintenance cycle and the mandate class
	// it declared; empty for entries outside maintenance.
	CycleID      string `json:"cycle_id,omitempty"`
	MandateClass string `json:"mandate_class,omitempty"`
	CallID       string `json:"call_id,omitempty"`
	Revision     uint64 `json:"revision,omitempty"`
	Outcome      string `json:"outcome,omitempty"`
	// Seq is the entry's position in the append-only journal, starting at 0.
	// It is the stable reference telemetry cites instead of copying the entry.
	Seq int `json:"seq"`
	// Timestamp is the wall-clock time the operation was recorded.
	Timestamp time.Time `json:"timestamp"`
	// Agent is the authoring agent identifier/role, stamped from the binding
	// Key names when the entry is appended.
	Agent AgentID `json:"agent"`
	// Key is the binding the operation ran through. It is input to the append
	// and is never recorded.
	Key BindingKey `json:"-"`
	// Path is the target file path, relative to workspace root, slash-separated.
	Path string `json:"path"`
	// Operation is the operation type.
	Operation OperationType `json:"operation"`
	// BeforeHash is the SHA-256 hex of the file's content before the operation,
	// or empty string for creates.
	BeforeHash string `json:"before_hash,omitempty"`
	// AfterHash is the SHA-256 hex of the file's content after the operation,
	// or empty string for deletes or rollbacks.
	AfterHash string `json:"after_hash,omitempty"`
	// ReeditOfCycleID and ReeditOfMandateClass name the earlier maintenance
	// cycle (and its mandate class) that last consolidated Path, when this
	// entry writes over work that cycle already closed (PR-MNT-31). Both are
	// empty when Path was never consolidated. Computed at append time, under
	// the same lock that later stamps CycleID/MandateClass for this entry's
	// own cycle, so a journal handler never has to call back into the FS.
	ReeditOfCycleID      string `json:"reedit_of_cycle_id,omitempty"`
	ReeditOfMandateClass string `json:"reedit_of_mandate_class,omitempty"`
}

// Ref returns the entry's stable reference for telemetry.
func (e JournalEntry) Ref() string { return journalRefPrefix + strconv.Itoa(e.Seq) }

// VerificationVerdict is one gate's verdict on an exact staged state. It
// carries the revision, delta hash, invariant set and the author's unit and
// attempt, so a verdict on other work can never be read as governing the
// current one.
type VerificationVerdict struct {
	VerifierRole model.RoleClass
	Revision     uint64
	DeltaHash    string
	// Invariants is the applicable invariant set the delta was judged against,
	// and InvariantsHash its version at that moment (PR-VFS-CSL-7).
	Invariants     InvariantSet
	InvariantsHash string
	// Pass indicates the staged delta passed the reference invariants.
	Pass bool
	// Finding records the verifier's rationale. Required when Pass is false.
	Finding string
	// VerifierID identifies the verification specialist. Must differ from the
	// authoring agent.
	VerifierID AgentID
	// WorkUnitID and AttemptID are the author's unit and attempt the verdict
	// evaluated (PR-VFS-CSL-7): a verdict on another attempt never governs
	// the current one.
	WorkUnitID string
	AttemptID  string
}

// CollisionEvent is the observation a refused cross-agent write emits; it
// names both dispatch identities so telemetry can show who met whom, and it
// blocks nothing.
type CollisionEvent struct {
	SessionID  string `json:"session_id,omitempty"`
	AttemptID  string `json:"attempt_id,omitempty"`
	WorkUnitID string `json:"work_unit_id,omitempty"`
	// AttemptingAgent attempted the conflicting mutation.
	AttemptingAgent AgentID
	// OwningAgent currently holds exclusive ownership.
	OwningAgent AgentID
	// Path is the file the conflict was detected on.
	Path string
	// Timestamp is when the collision was detected.
	Timestamp time.Time
}

// CollisionError is a refused ownership request. It carries the requested
// path and both dispatch identities, so the caller can continue the existing
// work or narrow its scope, and errors.Is still reports ErrCollision.
type CollisionError struct {
	RequestedPath  string  `json:"requested_path"`
	TargetAgent    AgentID `json:"target_agent"`
	TargetInstance string  `json:"target_instance"`
	TargetSession  string  `json:"target_session"`
	TargetUnit     string  `json:"target_unit"`
	OwnerAgent     AgentID `json:"owner_agent"`
	OwnerSession   string  `json:"owner_session"`
	OwnerUnit      string  `json:"owner_unit"`
}

// Error renders the refused path and both dispatch identities and names the
// calls that free the path, so the caller can correct the claim instead of
// guessing.
func (e *CollisionError) Error() string {
	return fmt.Sprintf(texts.VFSCollisionFmt, ErrCollision, prompts.Default().MustRender(promptCollision, map[string]string{
		prompts.VarPath:           strconv.Quote(e.RequestedPath),
		prompts.VarTargetAgent:    strconv.Quote(string(e.TargetAgent)),
		prompts.VarTargetInstance: strconv.Quote(e.TargetInstance),
		prompts.VarTargetSession:  strconv.Quote(e.TargetSession),
		prompts.VarTargetUnit:     strconv.Quote(e.TargetUnit),
		prompts.VarOwnerAgent:     strconv.Quote(string(e.OwnerAgent)),
		prompts.VarOwnerSession:   strconv.Quote(e.OwnerSession),
		prompts.VarOwnerUnit:      strconv.Quote(e.OwnerUnit),
	}))
}

// Unwrap preserves errors.Is(err, ErrCollision) for typed refusals.
func (e *CollisionError) Unwrap() error { return ErrCollision }

// OwnershipClaim is one binding's currently held scope. Pending means the
// orchestrator assigned it before the target bound; Active means it belongs to
// the requested current session and has been adopted by the target.
type OwnershipClaim struct {
	Key            BindingKey `json:"key"`
	AgentID        AgentID    `json:"agent_id"`
	TargetInstance string     `json:"target_instance"`
	RootSessionID  string     `json:"root_session_id"`
	WorkUnitID     string     `json:"work_unit_id"`
	Scope          []string   `json:"scope"`
	// Reads are the selectors the assignment stated beyond its scope.
	Reads []string `json:"reads,omitempty"`
	// AuthorKey names the staged work a verifier gate judges; empty for authors.
	AuthorKey BindingKey `json:"author_key,omitempty"`
	Active    bool       `json:"active"`
	Pending   bool       `json:"pending"`
	// Staged is true while the claim holds staged work, which a release refuses.
	Staged bool `json:"staged,omitempty"`
	// Verdicts lists the current verdict of each judge of this staged work.
	Verdicts []VerdictSummary `json:"verdicts,omitempty"`
}

// VerdictSummary is one judge's current verdict as the orchestrator reads it;
// it folds the judge's gates into the agent instance, so the orchestrator
// sees one current verdict per judge.
type VerdictSummary struct {
	// VerifierKey names the judge: its agent instance, not one of its gates.
	VerifierKey AgentID `json:"verifier_key"`
	Pass        bool    `json:"pass"`
	Finding     string  `json:"finding,omitempty"`
}

// agentDelta tracks staged mutations and verification state for a single agent.
type agentDelta struct {
	// files maps relative slash-path → staged content. A nil value means the
	// path is staged for deletion; a staged empty file holds a non-nil empty
	// slice, so nil is never ambiguous.
	files    map[string][]byte
	revision uint64
	bases    map[string]baseFile
	// pendingBases records the latest physical base observed during
	// ReassignScope for already-staged paths. It replaces bases[path] only once
	// the reassigned author actually re-stages path, so routine reassignments
	// never silence ErrBaseChanged and overwrite external edits.
	pendingBases map[string]baseFile
	// verdicts holds each judge's attached verification result, keyed by the
	// judge's agent instance; a judge's later verdict replaces only its own,
	// whichever of its delegations attached it.
	verdicts map[AgentID]*VerificationVerdict
}

// reanchorBase updates path's recorded physical base when reassigning or
// handing over scope. Unstaged paths update bases immediately; staged paths keep
// their original base until re-staged and hold current in pendingBases when it
// drifted.
func (d *agentDelta) reanchorBase(path string, current baseFile) {
	if _, staged := d.files[path]; !staged {
		d.bases[path] = current
		delete(d.pendingBases, path)
		return
	}
	original, hasBase := d.bases[path]
	if !hasBase {
		d.bases[path] = current
		delete(d.pendingBases, path)
		return
	}
	if !sameFile(original, current) {
		if d.pendingBases == nil {
			d.pendingBases = make(map[string]baseFile)
		}
		d.pendingBases[path] = current
		return
	}
	delete(d.pendingBases, path)
}

// FS governs all in-flight agent work for one session.
type FS struct {
	mu sync.RWMutex

	// rootDir is the physical workspace root (absolute).
	rootDir       string
	root          *os.Root
	db            *sql.DB
	workspaceLock *os.File
	fault         error
	persisted     int
	bindings      map[BindingKey]Identity
	calls         map[string]bool
	recovery      *recoveryManifest
	interrupted   map[string]interruptedEvidence
	// cycles maps a maintenance cycle id to what its consolidations overwrote,
	// so the cycle stays discardable until it closes.
	cycles map[string]*cycleSnapshot
	// failpoint is test-only fault injection at durable flush boundaries.
	failpoint func(string) error
	// stateDir is the private state directory, shared with the execution
	// history, which is read only through this handle while it holds the
	// workspace lock.
	stateDir    string
	maintenance json.RawMessage
	// shellCalls maps a prepared shell call to what it was planned against.
	shellCalls map[string]shellCall

	// staged maps agentID → agentDelta.
	staged map[BindingKey]*agentDelta

	// owners maps slash-path → owning agent (exclusive write ownership).
	owners map[string]BindingKey

	// collisions holds events until synchronous notification; they block nothing.
	collisions []CollisionEvent

	// journal is the append-only action journal.
	journal []JournalEntry

	// collisionHandler is called on every collision, in order, while the FS
	// lock is held.
	collisionHandler func(CollisionEvent)

	// journalHandler is called on every appended journal entry, in order,
	// while the FS lock is held.
	journalHandler func(JournalEntry)
}

// newFS creates a VFS for the workspace at rootDir. rootDir must exist.
// It is the shared bootstrap for Open; there is no standalone in-memory
// entry point.
func newFS(rootDir string) (*FS, error) {
	abs, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf(texts.VFSResolveRootFmt, err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf(texts.VFSRootMissingFmt, err)
	}
	return &FS{
		rootDir:     abs,
		root:        root,
		bindings:    make(map[BindingKey]Identity),
		calls:       make(map[string]bool),
		staged:      make(map[BindingKey]*agentDelta),
		owners:      make(map[string]BindingKey),
		cycles:      make(map[string]*cycleSnapshot),
		interrupted: make(map[string]interruptedEvidence),
		shellCalls:  make(map[string]shellCall),
	}, nil
}

// OnCollision registers a handler called for every emitted collision event;
// the handler runs synchronously under the FS lock and must not call back
// into the FS.
func (f *FS) OnCollision(fn func(CollisionEvent)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.collisionHandler = fn
}

// OnJournal registers a handler called for every journal entry appended, in
// order and under the same lock and re-entrancy rules as OnCollision.
func (f *FS) OnJournal(fn func(JournalEntry)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.journalHandler = fn
}

// stageLocked stages content for path; nil content stages a deletion.
func (f *FS) stageLocked(agent BindingKey, path string, content []byte) error {
	identity, ok := f.bindings[agent]
	if !ok {
		return errNoBinding(agent)
	}
	capability := model.VFSCapabilityWrite
	if content == nil {
		capability = model.VFSCapabilityDelete
	}
	if err := RequireVFSCapability(identity.Specialist, capability); err != nil {
		return err
	}
	rel := filepath.ToSlash(path)
	if err := f.validatePath(rel); err != nil {
		return err
	}
	if err := f.checkOwnership(agent, rel); err != nil {
		return err
	}

	if err := f.captureBaseLocked(agent, rel); err != nil {
		return err
	}
	before, existed, err := f.readMergedLocked(agent, rel)
	if err != nil {
		return err
	}
	d := f.ensureDelta(agent)
	if pending, ok := d.pendingBases[rel]; ok {
		d.bases[rel] = pending
		delete(d.pendingBases, rel)
	}
	d.revision++
	d.verdicts = nil

	var staged []byte
	op, after := OpDelete, model.Empty
	if content != nil {
		staged = append([]byte{}, content...)
		op, after = OpCreate, hashOf(staged, true)
		if existed {
			op = OpPatch
		}
	}
	d.files[rel] = staged

	f.appendJournalLocked(JournalEntry{
		Key:        agent,
		Path:       rel,
		Operation:  op,
		BeforeHash: hashOf(before, existed),
		AfterHash:  after,
	})
	return nil
}

// readLockedAs checks workspace ownership for ordinary reads. ReadAs reaches
// this helper only after admitLocked has authorized the verifier's staged view.
func (f *FS) readLockedAs(agent BindingKey, path string, authorizedStagedView bool) ([]byte, error) {
	rel := filepath.ToSlash(path)
	if err := f.validatePath(rel); err != nil {
		f.appendJournalLocked(JournalEntry{Key: agent, Path: rel, Operation: OpRead, Outcome: outcomeFailed})
		return nil, err
	}
	source := agent
	if !authorizedStagedView {
		identity, ok := f.bindings[agent]
		if !ok {
			return nil, errNoBinding(agent)
		}
		if err := RequireVFSCapability(identity.Specialist, model.VFSCapabilityRead); err != nil {
			return nil, err
		}
		// A path no claim holds reads as the physical file, as the native read
		// tools serve it; reads govern only what other units hold.
		view, granted := f.readViewLocked(agent, rel)
		if _, owned := f.owners[rel]; !granted && owned {
			if err := f.checkOwnership(agent, rel); err != nil {
				f.appendJournalLocked(JournalEntry{Key: agent, Path: rel, Operation: OpRead, Outcome: outcomeDenied})
				return nil, err
			}
		}
		source = view
	}

	content, ok, err := f.readMergedLocked(source, rel)
	if err != nil {
		f.appendJournalLocked(JournalEntry{Key: agent, Path: rel, Operation: OpRead, Outcome: outcomeFailed})
		return nil, err
	}
	if !ok {
		f.appendJournalLocked(JournalEntry{Key: agent, Path: rel, Operation: OpRead, Outcome: outcomeNotFound})
		return nil, os.ErrNotExist
	}

	f.appendJournalLocked(JournalEntry{
		Key:       agent,
		Path:      rel,
		Operation: OpRead,
		AfterHash: hashOf(content, true),
	})
	return slices.Clone(content), nil
}

func (f *FS) consolidateLocked(agent BindingKey) error {
	d, ok := f.staged[agent]
	if !ok {
		return nil // nothing to consolidate — idempotent
	}
	for path := range d.files {
		if f.owners[path] != agent {
			return ErrScopeDenied
		}
	}

	// Only a maintenance cycle's work is gated by its verdict; for ordinary
	// work verdicts inform and ConsolidateCheckpoint asks for acceptance.
	if f.verdictRequiredLocked(agent) {
		if err := f.maintenanceGateLocked(agent); err != nil {
			return err
		}
	}

	if err := f.materializeLocked(agent, d); err != nil {
		return err
	}

	delete(f.staged, agent)
	f.releaseOwnershipLocked(agent)
	f.dropAuthorRootLocked(agent)
	return nil
}

// maintenanceGateLocked lets a maintenance cycle's work through only on
// current verdicts that all pass. A verdict that no longer describes the work
// or its invariant set is evidence of nothing: it neither passes nor refuses.
func (f *FS) maintenanceGateLocked(agent BindingKey) error {
	current := f.currentVerdictsLocked(agent)
	if len(current) == 0 {
		if len(f.staged[agent].verdicts) > 0 {
			return fmt.Errorf(texts.ErrorDetailFmt, ErrInvalidVerdict, prompts.Default().MustRender(promptStaleVerdict, nil))
		}
		return ErrVerificationRequired
	}
	for _, v := range current {
		if !v.Pass {
			return fmt.Errorf(texts.VFSFailingFindingFmt, ErrVerificationRequired, v.Finding)
		}
	}
	return nil
}

// verdictRequiredLocked reports whether agent's work must pass a verdict before
// it consolidates: only a maintenance cycle's, which no orchestrator reviews.
// Ordinary delegated work is gated by its delivery contract, not by VFS.
func (f *FS) verdictRequiredLocked(agent BindingKey) bool {
	return f.bindings[agent].CycleID != model.Empty
}

// ─── internal helpers ─────────────────────────────────────────────────────────

// ensureDelta returns the agentDelta for agent, creating it if absent.
func (f *FS) ensureDelta(agent BindingKey) *agentDelta {
	d, ok := f.staged[agent]
	if !ok {
		d = &agentDelta{files: make(map[string][]byte), bases: make(map[string]baseFile)}
		f.staged[agent] = d
	}
	return d
}

// releaseOwnershipLocked drops every ownership claim held by agent, so the
// paths become claimable again the moment the agent's work ends.
func (f *FS) releaseOwnershipLocked(agent BindingKey) {
	maps.DeleteFunc(f.owners, func(_ string, owner BindingKey) bool {
		return owner == agent
	})
}

// stamp copies id's identity fields onto e.
func stamp(e *JournalEntry, id Identity) {
	e.Agent = id.AgentID
	e.Role = id.Role
	e.SessionID = id.SessionID
	e.WorkUnitID = id.WorkUnitID
	e.AttemptID = id.AttemptID
	e.CycleID = id.CycleID
	e.MandateClass = id.MandateClass
}

// appendJournalLocked stamps entry with its sequence number and appends it to the journal.
func (f *FS) appendJournalLocked(entry JournalEntry) {
	if id, ok := f.bindings[entry.Key]; ok {
		stamp(&entry, id)
		if d := f.staged[entry.Key]; d != nil {
			entry.Revision = d.revision
		}
	}
	if cycleID, mandateClass, ok := f.consolidatedByLocked(entry.Path); ok {
		entry.ReeditOfCycleID, entry.ReeditOfMandateClass = cycleID, mandateClass
	}
	entry.Seq = len(f.journal)
	entry.Timestamp = time.Now()
	f.journal = append(f.journal, entry)
}

// checkOwnership returns ErrCollision if rel is owned by a different agent. The
// collision is recorded for observation only; it never blocks later operations.
func (f *FS) checkOwnership(agent BindingKey, rel string) error {
	existing, owned := f.owners[rel]
	if !owned {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptPathOutsideScope, map[string]string{
			prompts.VarPath: strconv.Quote(rel),
		}))
	}
	if existing == agent {
		return nil
	}
	id := f.bindings[agent]
	f.collisions = append(f.collisions, CollisionEvent{
		SessionID: id.SessionID, AttemptID: id.AttemptID, WorkUnitID: id.WorkUnitID,
		AttemptingAgent: id.AgentID,
		OwningAgent:     f.bindings[existing].AgentID,
		Path:            rel,
		Timestamp:       time.Now(),
	})
	return fmt.Errorf(texts.ErrorQuotedFmt, ErrCollision, rel)
}

// readMergedLocked resolves rel as seen by agent: staging over physical disk.
// A captured base serves reads only while agent still owns rel; a released path
// reads as the physical file, and the base stays in the delta for recovery.
func (f *FS) readMergedLocked(agent BindingKey, rel string) ([]byte, bool, error) {
	if d, ok := f.staged[agent]; ok {
		if content, staged := d.files[rel]; staged {
			return content, content != nil, nil // nil = staged delete
		}
		if base, ok := d.bases[rel]; ok && f.owners[rel] == agent {
			return base.Content, base.Present, nil
		}
	}
	base, err := f.physical(rel)
	if err != nil {
		return nil, false, err
	}
	return base.Content, base.Present, nil
}

// hashOf returns the hex SHA-256 of content and empty for absent content, so
// a deletion is distinguishable from an empty file in the journal and in
// recovery comparisons.
func hashOf(content []byte, present bool) string {
	if !present {
		return model.Empty
	}
	h := sha256.Sum256(content)
	return hex.EncodeToString(h[:])
}
