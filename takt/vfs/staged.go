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
	"encoding/json"
	"maps"
	"slices"
)

// stagedLocked reports whether key holds at least one staged change; a delta
// with no files counts as no work, so release and consolidation treat an
// emptied delta as done.
func (f *FS) stagedLocked(key BindingKey) bool {
	d := f.staged[key]
	return d != nil && len(d.files) > 0
}

func (f *FS) deltaHashLocked(key BindingKey) string {
	d := f.staged[key]
	if d == nil {
		return hashOf([]byte(emptyDeltaJSON), true)
	}
	// JSON map encoding orders keys and distinguishes nil deletion from empty.
	b, _ := json.Marshal(d.files)
	return hashOf(b, true)
}

// revisionOf is the staged revision of key and zero when it has no delta, so
// a caller's expected revision compares against one value whether or not the
// key staged work.
func (f *FS) revisionOf(key BindingKey) uint64 {
	if d := f.staged[key]; d != nil {
		return d.revision
	}
	return 0
}

// rollbackLocked discards key's staged delta and journals each dropped path
// before releasing the claim, so a discard is as visible as the writes it
// undoes.
func (f *FS) rollbackLocked(key BindingKey) {
	if d := f.staged[key]; d != nil {
		for _, p := range slices.Sorted(maps.Keys(d.files)) {
			f.appendJournalLocked(JournalEntry{Key: key, Path: p, Operation: OpRollback, BeforeHash: hashOf(d.files[p], d.files[p] != nil)})
		}
		d.files = map[string][]byte{}
		d.bases = map[string]baseFile{}
		d.pendingBases = nil
		d.verdicts = nil
		d.revision++
	}
	f.releaseOwnershipLocked(key)
	f.dropAuthorRootLocked(key)
}
