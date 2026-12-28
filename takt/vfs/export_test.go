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
	"os"
	"time"
)

// Accessors the black-box tests inspect the store through; production reads
// these facts only inside the locked commands that act on them.

// SetWorkspaceLockWait shortens the bounded wait on the workspace lock and
// returns the function that restores it.
func SetWorkspaceLockWait(wait time.Duration) (restore func()) {
	previous := workspaceLockWait
	workspaceLockWait = wait
	return func() { workspaceLockWait = previous }
}

// PendingGate returns the unadopted, current gate identity's judge already
// holds over authorKey in the same unit and attempt; an empty attempt matches
// any reservation.
func (f *FS) PendingGate(identity Identity, authorKey BindingKey) (BindingKey, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.pendingGateLocked(identity, authorKey)
}

// ReadAs reads through the staged view of the author a verifier judges, so the
// gate assesses exactly the delta its verdict will cover. op.ExpectedRevision
// is the author's revision; any other caller or action is refused.
func (f *FS) ReadAs(op Operation, author BindingKey) (OperationResult, error) {
	if op.Action != OpRead {
		return OperationResult{}, fmt.Errorf("%w: another author's staged view is read-only", ErrIdentity)
	}
	return f.apply(op, author)
}

// SetFailpoint installs fault injection at the store's durable flush
// boundaries; nil removes it.
func (f *FS) SetFailpoint(fn func(string) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failpoint = fn
}

// HasVerdict reports whether key's staged work carries any verdict.
func (f *FS) HasVerdict(key BindingKey) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	d, ok := f.staged[key]
	return ok && len(d.verdicts) > 0
}

// ReadUnderGate reads path as agent through the same locked gate
// Apply(OpRead) passes, without the binding bookkeeping: the readiness check
// before and the store-failure check after.
func (f *FS) ReadUnderGate(agent BindingKey, path string) (data []byte, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return nil, err
	}
	defer func() {
		f.finishLocked(&err)
		if err != nil {
			data = nil
		}
	}()
	return f.readLockedAs(agent, path, false)
}

// UnresolvedCollisions counts the collisions recorded as unresolved work.
func (f *FS) UnresolvedCollisions() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.collisions)
}

// StoredState is the store's persisted state record.
type StoredState = storedState

// Interrupted lists the retained interrupted-closure evidence by its id.
func (f *FS) Interrupted() map[string]interruptedEvidence {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return maps.Clone(f.interrupted)
}

// SeedConsolidatedCycle marks key's binding as cycle's collector and records
// that cycle's consolidation of path from before to after, both with mode.
func (f *FS) SeedConsolidatedCycle(cycle string, key BindingKey, path string, before, after []byte, mode os.FileMode) {
	f.mu.Lock()
	defer f.mu.Unlock()
	identity := f.bindings[key]
	identity.CycleID = cycle
	f.bindings[key] = identity
	f.cycles[cycle] = &cycleSnapshot{Agent: key, Items: map[string]recoveryItem{path: {Path: path,
		Before: baseFile{Present: true, Content: before, Mode: mode}, After: baseFile{Present: true, Content: after, Mode: mode}}}}
}

// Held counts the owned paths and the bindings the store holds.
func (f *FS) Held() (owners, bindings int) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.owners), len(f.bindings)
}
