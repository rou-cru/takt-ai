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
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// AssignScope atomically reserves explicit exclusive ownership for a target
// before its VFS session starts. The catalog must grant the instance bind and
// write; role alone never authorizes an assignment. Overlapping another claim,
// of this root or another, refuses before anything is captured; a refusal over
// another root's work names ReassignScope as its exit.
func (f *FS) AssignScope(identity Identity, scope []string) (key BindingKey, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return model.Empty, err
	}
	defer f.finishLocked(&err)
	if !completeIdentity(identity) {
		return model.Empty, errIncompleteIdentity
	}
	// A claim carries no attempt and no holder until its target adopts it.
	identity.AttemptID, identity.HostSession = model.Empty, model.Empty
	if key, held, err := f.heldBindingLocked(identity, scope); held || err != nil {
		return key, err
	}
	if identity.Specialist == model.Empty || len(scope) == 0 {
		return model.Empty, fmt.Errorf(texts.VFSAssignmentIncompleteFmt, ErrIdentity)
	}
	grants, _, grantErr := instanceVFSCapabilities(identity.Specialist)
	if grantErr != nil {
		return model.Empty, grantErr
	}
	if slices.Contains(grants, model.VFSCapabilityVerify) {
		return model.Empty, fmt.Errorf(texts.VFSVerifierGateScopeFmt, ErrScopeDenied, identity.Specialist)
	}
	// Assigning the claim a unit already holds changes nothing; a different
	// scope for it is a reassignment, which names the work it keeps.

	identity.Prelaunch = true
	if identity, err = f.bindableIdentity(identity, scope); err != nil {
		return model.Empty, err
	}
	// Assignment refusals are denial observations, not unresolved in-flight
	// conflicts. Validate the complete request before capturing or claiming paths.
	// Read every base before claiming anything, including invalid paths.
	if _, err = f.captureBasesLocked(scope); err != nil {
		return model.Empty, err
	}
	if err = f.admitScopeReadsLocked(identity, scope); err != nil {
		return model.Empty, err
	}
	if err = f.refuseHeldPathsLocked(identity, scope); err != nil {
		return model.Empty, err
	}
	return f.claimLocked(identity, scope)
}

// refuseHeldPathsLocked refuses a request mixing free paths with any held path
// whole, before anything is captured. A path held by another root also names
// the exit that releases it.
func (f *FS) refuseHeldPathsLocked(identity Identity, scope []string) error {
	for _, path := range scope {
		for claimed, owner := range f.owners {
			if !strings.EqualFold(path, claimed) {
				continue
			}
			if f.bindings[owner].SessionID == identity.SessionID {
				return f.collisionError(identity, path, owner)
			}
			return fmt.Errorf(texts.VFSWrapGuidanceFmt, f.collisionError(identity, path, owner), f.releaseExitLocked(identity.SessionID, owner, f.bindings[owner]))
		}
	}
	return nil
}

// captureBasesLocked reads the physical base of every scoped path, refusing at
// the first invalid one.
func (f *FS) captureBasesLocked(scope []string) (map[string]baseFile, error) {
	bases := make(map[string]baseFile, len(scope))
	for _, p := range scope {
		var err error
		if bases[p], err = f.physical(p); err != nil {
			return nil, err
		}
	}
	return bases, nil
}

// admitScopeReadsLocked admits identity's declared reads and refuses a scope
// that overlaps what other units are reading.
func (f *FS) admitScopeReadsLocked(identity Identity, scope []string) error {
	if err := f.admitReadsLocked(identity); err != nil {
		return err
	}
	return f.guardReadersLocked(identity, scope)
}

// claimLocked captures the base of every scoped path and registers identity as
// its exclusive owner under a fresh key.
func (f *FS) claimLocked(identity Identity, scope []string) (BindingKey, error) {
	if err := f.guardInspectionClaimLocked(identity, model.Empty, scope); err != nil {
		return model.Empty, err
	}
	bases, err := f.captureBasesLocked(scope)
	if err != nil {
		return model.Empty, err
	}
	key := BindingKey(fmt.Sprintf(hexIDFmt, randomID()))
	f.bindings[key] = identity
	f.ensureDelta(key).bases = bases
	for _, p := range scope {
		f.owners[p] = key
	}
	return key, nil
}

// OwnershipClaims lists current claims in deterministic path order. A claim is
// Active only when adopted in currentSessionID; pending and prior-session
// ownership remain visible and are never expired automatically.
func (f *FS) OwnershipClaims(currentSessionID string) []OwnershipClaim {
	f.mu.RLock()
	defer f.mu.RUnlock()
	paths := make(map[BindingKey][]string)
	for path, key := range f.owners {
		paths[key] = append(paths[key], path)
	}
	// A verifier owns no paths: its gate stays listed while pending, and after
	// adoption while the author it judges still holds staged ownership.
	owning := maps.Clone(paths)
	for key, identity := range f.bindings {
		_, authorOwns := owning[identity.GateAuthorKey]
		if identity.Superseded {
			continue
		}
		if identity.Prelaunch || (identity.GateAuthorKey != model.Empty && authorOwns) {
			if _, exists := paths[key]; !exists {
				paths[key] = []string{}
			}
		}
	}
	keys := slices.Sorted(maps.Keys(paths))
	claims := make([]OwnershipClaim, 0, len(keys))
	for _, key := range keys {
		scope := paths[key]
		slices.Sort(scope)
		identity := f.bindings[key]
		claims = append(claims, OwnershipClaim{
			Key: key, AgentID: identity.AgentID, TargetInstance: identity.Specialist, RootSessionID: identity.SessionID,
			WorkUnitID: identity.WorkUnitID, Scope: scope, Reads: slices.Clone(identity.Reads), AuthorKey: identity.GateAuthorKey,
			Active:   identity.SessionID == currentSessionID && !identity.Prelaunch,
			Pending:  identity.Prelaunch,
			Staged:   f.stagedLocked(key),
			Verdicts: f.currentVerdictsLocked(key),
		})
	}
	return claims
}

// RevokeOwnership frees the paths a claim holds. The binding is kept so the
// unit's attempt count survives. A claim that holds staged work is refused
// rather than left as a delta nobody owns, which could never be consolidated.
func (f *FS) RevokeOwnership(key BindingKey) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	defer f.finishLocked(&err)
	return f.revokeLocked(key)
}

func (f *FS) revokeLocked(key BindingKey) error {
	identity, ok := f.bindings[key]
	if !ok {
		return fmt.Errorf(texts.VFSUnknownBindingKeyFmt, ErrIdentity, key)
	}
	if f.stagedLocked(key) {
		return fmt.Errorf(texts.ErrorSpacedFmt, ErrStagedWork, prompts.Default().MustRender(promptRevokeStagedWork, map[string]string{
			prompts.VarKey:    string(key),
			prompts.VarStaged: strings.Join(f.stagedPathsLocked(key), model.ListSeparator),
		}))
	}
	identity.Prelaunch, identity.HostSession = false, model.Empty
	f.bindings[key] = identity
	f.releaseOwnershipLocked(key)
	f.dropAuthorRootLocked(key)
	return nil
}

// ReassignScope hands the staged work of an existing author key to the unit,
// agent and specialist the request names, under a new exact scope. Paths left
// out of that scope stay with the old key, and only added paths are checked for
// collisions. The verdict, bound to the old revision, is cleared.
func (f *FS) ReassignScope(identity Identity, key BindingKey, scope []string) (next BindingKey, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return model.Empty, err
	}
	defer f.finishLocked(&err)
	// The key locates the staged work; whoever the request names takes it over.
	held, ok := f.bindings[key]
	if !ok || held.GateAuthorKey != model.Empty {
		return model.Empty, fmt.Errorf(texts.VFSNotAuthorKeyFmt, ErrIdentity, key)
	}
	role, err := SpecialistRole(identity.Specialist)
	if err != nil {
		return model.Empty, err
	}
	if len(scope) == 0 {
		return model.Empty, fmt.Errorf(texts.VFSReassignScopeEmptyFmt, ErrIdentity)
	}
	// Grants are the adoption's to check, but a target that is incomplete or
	// already holds a pending claim could never be told apart when it arrives.
	if !completeIdentity(identity) {
		return model.Empty, errIncompleteIdentity
	}
	identity.AttemptID, identity.HostSession, identity.Prelaunch = model.Empty, model.Empty, true
	if f.duplicateIdentity(identity, key) {
		return model.Empty, fmt.Errorf(texts.VFSAgentHoldsUnitFmt, ErrIdentity, identity.AgentID, identity.WorkUnitID)
	}
	if err := f.guardInspectionClaimLocked(identity, key, scope); err != nil {
		return model.Empty, err
	}
	if err := f.admitScopeReadsLocked(identity, scope); err != nil {
		return model.Empty, err
	}
	owned := f.ownedScopeLocked(key)
	added := slices.DeleteFunc(slices.Clone(scope), func(path string) bool { return slices.Contains(owned, path) })
	if f.stagedOutsideScopeLocked(key, scope) {
		return f.handOverLocked(identity, key, scope, added)
	}
	bases, err := f.captureBasesLocked(scope)
	if err != nil {
		return model.Empty, err
	}
	if err = f.checkClaimScope(identity, added); err != nil {
		return model.Empty, err
	}
	hash, err := f.invariantsVersionLocked(identity.Invariants)
	if err != nil {
		return model.Empty, err
	}
	d := f.ensureDelta(key)
	held.SessionID, held.WorkUnitID, held.AgentID, held.Specialist, held.Role = identity.SessionID, identity.WorkUnitID, identity.AgentID, identity.Specialist, role
	// The work awaits adoption again: no attempt until the history admits the
	// unit and its target binds, and no holder until then.
	held.AttemptID, held.Invariants, held.InvariantsHash, held.Prelaunch, held.HostSession = model.Empty, identity.Invariants, hash, true, model.Empty
	held.Reads = identity.Reads
	f.bindings[key] = held
	f.rehomeOwnershipLocked(key, d, owned, scope, bases)
	return key, nil
}

// rehomeOwnershipLocked moves key's ownership from the owned paths to scope.
// Paths left out forget their base, the others re-anchor to the current one,
// and the verdict bound to the old revision is cleared.
func (f *FS) rehomeOwnershipLocked(key BindingKey, d *agentDelta, owned, scope []string, bases map[string]baseFile) {
	f.releaseOwnershipLocked(key)
	for _, path := range scope {
		f.owners[path] = key
	}
	keep := pathSet(scope)
	for _, path := range owned {
		if !keep[path] {
			delete(d.bases, path)
			delete(d.pendingBases, path)
		}
	}
	for path, current := range bases {
		d.reanchorBase(path, current)
	}
	d.verdicts = nil
}

// stagedOutsideScopeLocked reports whether key holds staged work on a path the
// scope leaves out.
func (f *FS) stagedOutsideScopeLocked(key BindingKey, scope []string) bool {
	d := f.staged[key]
	if d == nil {
		return false
	}
	keep := pathSet(scope)
	for path := range d.files {
		if !keep[path] {
			return true
		}
	}
	return false
}

func (f *FS) checkClaimScope(identity Identity, scope []string) error {
	for _, requested := range scope {
		if err := f.validatePath(requested); err != nil {
			return err
		}
		for existingPath, ownerKey := range f.owners {
			if strings.EqualFold(requested, existingPath) {
				return f.collisionError(identity, requested, ownerKey)
			}
		}
	}
	return nil
}

func (f *FS) ownedScopeLocked(key BindingKey) []string {
	var scope []string
	for path, owner := range f.owners {
		if owner == key {
			scope = append(scope, path)
		}
	}
	return scope
}

func sameScope(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func (f *FS) collisionError(target Identity, path string, ownerKey BindingKey) error {
	owner := f.bindings[ownerKey]
	return &CollisionError{
		RequestedPath: path, TargetAgent: target.AgentID, TargetInstance: target.Specialist,
		TargetSession: target.SessionID, TargetUnit: target.WorkUnitID,
		OwnerAgent: owner.AgentID, OwnerSession: owner.SessionID, OwnerUnit: owner.WorkUnitID,
	}
}

func (f *FS) recordCollision(identity Identity, path string, ownerKey BindingKey) {
	f.collisions = append(f.collisions, CollisionEvent{SessionID: identity.SessionID, WorkUnitID: identity.WorkUnitID, AttemptID: identity.AttemptID, AttemptingAgent: identity.AgentID, OwningAgent: f.bindings[ownerKey].AgentID, Path: path, Timestamp: time.Now()})
}
