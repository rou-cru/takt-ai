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

package vfs_test

import (
	"github.com/rou-cru/takt-ai/takt/vfs"
	"testing"
)

// TestCycleAttributionSealedAndDurable seals the cycle and mandate class of a
// bound dispatch on every entry it produces, on both stamping paths (binding
// stamp and correlation), leaves other dispatches unattributed, and keeps both
// across close and reopen.
func TestCycleAttributionSealedAndDurable(t *testing.T) {
	f, root, state := newStore(t)
	key, e := f.Bind(vfs.Identity{SessionID: "s", WorkUnitID: "unit", AttemptID: "1", AgentID: "maint", Specialist: "dev", InvariantsHash: "frozen-invariants", CycleID: "cycle-7", MandateClass: "dead-code"}, []string{"a.txt"})
	if e != nil {
		t.Fatal(e)
	}
	r := apply(t, f, applyCase{key, "create", 0, vfs.OpCreate, "a.txt", "x"})
	r = apply(t, f, applyCase{key, "patch", r.Revision, vfs.OpPatch, "a.txt", "y"})
	if _, e = f.Apply(vfs.Operation{key, "denied", 0, vfs.OpCreate, "not-owned", nil}); e == nil {
		t.Fatal("out-of-scope create allowed")
	}
	gate(t, f, key, r)
	if e = f.ConsolidateCheckpoint(key, "cp", r.Revision, false); e != nil {
		t.Fatal(e)
	}
	check := func(f *vfs.FS) {
		t.Helper()
		var flushed, other int
		for _, en := range f.JournalPage("s", "unit", -1, 500) {
			if en.Agent == "maint" {
				if en.CycleID != "cycle-7" || en.MandateClass != "dead-code" {
					t.Errorf("entry %s %s not attributed: %+v", en.Ref(), en.Operation, en)
				}
				if en.Operation == vfs.OpFlush {
					flushed++
				}
			} else {
				other++
				if en.CycleID != "" || en.MandateClass != "" {
					t.Errorf("entry of %q attributed: %+v", en.Agent, en)
				}
			}
		}
		if flushed != 1 || other == 0 {
			t.Errorf("flush entries %d, other-agent entries %d; want 1 and some", flushed, other)
		}
	}
	check(f)
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	f, e = vfs.Open(root, state)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Errorf("close filesystem: %v", err)
		}
	})
	check(f)
	if id, ok := f.BindingIdentity(key); !ok || id.CycleID != "cycle-7" || id.MandateClass != "dead-code" {
		t.Fatalf("binding lost attribution: %+v %v", id, ok)
	}
}
