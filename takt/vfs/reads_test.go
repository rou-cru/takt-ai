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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// reader assigns unit a claim over scope with reads, admits it and binds it.
func reader(t *testing.T, f *vfs.FS, state, unit string, reads []string, scope ...string) (vfs.BindingKey, error) {
	t.Helper()
	identity := vfs.Identity{SessionID: testSession, WorkUnitID: unit, AgentID: "dev", Specialist: "dev", Reads: reads}
	if _, err := f.AssignScope(identity, scope); err != nil {
		return "", err
	}
	ensureAdmitted(t, f, state, testSession, unit, "dev")
	bound, err := f.BindAs(callerOf(testSession, "dev", unit), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return bound.Key, nil
}

func readOf(f *vfs.FS, key vfs.BindingKey, call, path string) (string, error) {
	res, err := f.Apply(vfs.Operation{Key: key, CallID: call, Action: vfs.OpRead, Path: path})
	return string(res.Content), err
}

// Work no one runs any more holds a mutex nobody owns in practice: stating
// reads lifts it for the reader, who sees the staged work, and the claim stays.
func TestReadsLiftTheMutexOfWorkNoOneRuns(t *testing.T) {
	f, _, state := newStore(t)
	_, author := delegate(t, f, state, testSession, "dev", "code", "a.go")
	apply(t, f, applyCase{author, "w", 0, vfs.OpCreate, "a.go", "package a"})
	settle(t, state, testSession, "code", history.FirstAttempt)

	docs, err := reader(t, f, state, "docs", []string{vfs.ReadAll}, "doc.md")
	if err != nil {
		t.Fatalf("reads over orphan work = %v; want admitted", err)
	}
	if got, err := readOf(f, docs, "r", "a.go"); err != nil || got != "package a" {
		t.Fatalf("lifted read = %q, %v; want the orphan's staged content", got, err)
	}
	if claims := f.OwnershipClaims(testSession); len(claims) != 2 {
		t.Fatalf("claims = %d; want the orphan's claim kept beside the reader's", len(claims))
	}
}

// A native read of staged work the unit reads names that path for vfs_read:
// the physical file is not the work the unit reads.
func TestNativeReadOfStagedWorkTheUnitReadsNamesThePath(t *testing.T) {
	f, _, state := newStore(t)
	_, author := delegate(t, f, state, testSession, "dev", "code", "a.go")
	apply(t, f, applyCase{author, "w", 0, vfs.OpCreate, "a.go", "package a"})
	settle(t, state, testSession, "code", history.FirstAttempt)
	if _, err := reader(t, f, state, "docs", []string{vfs.ReadAll}, "doc.md"); err != nil {
		t.Fatal(err)
	}
	err := f.StartNativeInspection(callerOf(testSession, "dev", "docs"), "native", "read", "a.go")
	if !errors.Is(err, vfs.ErrIdentity) || !strings.Contains(err.Error(), "a.go") {
		t.Fatalf("native read of read staged work = %v; want a refusal naming a.go", err)
	}
}

// Work in flight keeps its mutex: an explicit read over it is refused to the
// orchestrator, and free reads everything that is not in flight.
func TestReadsRefuseWorkInFlightAndFreeSkipsIt(t *testing.T) {
	f, _, state := newStore(t)
	delegate(t, f, state, testSession, "dev", "code", "a.go")

	for _, reads := range [][]string{{vfs.ReadAll}, {"a.go"}, {"*.go"}} {
		_, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "docs", AgentID: "dev", Specialist: "dev", Reads: reads}, []string{"doc.md"})
		refusedNaming(t, "reads over work in flight", err, vfs.ErrCollision, "wait", "narrow", vfs.ReadFree)
	}
	docs, err := reader(t, f, state, "docs", []string{vfs.ReadFree}, "doc.md")
	if err != nil {
		t.Fatalf("free reads = %v; want admitted beside work in flight", err)
	}
	_, err = readOf(f, docs, "r", "a.go")
	refused(t, "free read of a path in flight", err, vfs.ErrCollision)
}

// The same mutex holds the other way: nothing claims what a reader in flight
// covers until it delivers.
func TestReaderInFlightExcludesNewClaims(t *testing.T) {
	f, _, state := newStore(t)
	if _, err := reader(t, f, state, "docs", []string{"src/**"}, "doc.md"); err != nil {
		t.Fatal(err)
	}
	_, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "code", AgentID: "dev", Specialist: "dev"}, []string{"src/a.go"})
	refusedNaming(t, "claim over what a reader covers", err, vfs.ErrCollision, "wait", "narrow")
	if _, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "other", AgentID: "dev", Specialist: "dev"}, []string{"lib/b.go"}); err != nil {
		t.Fatalf("claim outside the reads = %v; want admitted", err)
	}
	settle(t, state, testSession, "docs", history.FirstAttempt)
	if _, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "code", AgentID: "dev", Specialist: "dev"}, []string{"src/a.go"}); err != nil {
		t.Fatalf("claim after the reader delivered = %v; want admitted", err)
	}
}

// A free reader in flight still holds every path against new claims: the
// mutex keeps its documented reach while its own attempt runs.
func TestFreeReaderInFlightExcludesNewClaims(t *testing.T) {
	f, _, state := newStore(t)
	if _, err := reader(t, f, state, "docs", []string{vfs.ReadFree}, "doc.md"); err != nil {
		t.Fatal(err)
	}
	_, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "code", AgentID: "dev", Specialist: "dev"}, []string{"lib/b.go"})
	refusedNaming(t, "claim under a free reader in flight", err, vfs.ErrCollision, "wait", "narrow")
}

// A reader released before adoption runs nothing, even once its unit runs
// again under a narrower claim: its stale reads hold no path.
func TestReleasedReaderDoesNotHoldItsUnitsNewClaim(t *testing.T) {
	f, _, state := newStore(t)
	wide, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "core", AgentID: "dev", Specialist: "dev", Reads: []string{vfs.ReadFree}}, []string{"core/a.go"})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.RevokeOwnership(wide); err != nil {
		t.Fatal(err)
	}
	if _, err = reader(t, f, state, "core", []string{"core/**"}, "core/a.go"); err != nil {
		t.Fatalf("narrower claim after the release = %v; want admitted", err)
	}
	if _, err = f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "plugin", AgentID: "dev", Specialist: "dev"}, []string{"plugin/x.ts"}); err != nil {
		t.Fatalf("claim outside the running reads = %v; want admitted despite the released free reads", err)
	}
}

// A reader of an earlier attempt runs nothing once its unit runs a later
// attempt under another claim: only the running attempt's reads hold paths.
func TestEarlierAttemptReaderDoesNotHoldItsUnit(t *testing.T) {
	f, _, state := newStore(t)
	if _, err := reader(t, f, state, "core", []string{vfs.ReadFree}, "core/a.go"); err != nil {
		t.Fatal(err)
	}
	settle(t, state, testSession, "core", history.FirstAttempt)
	if _, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "core", AgentID: "dev", Specialist: "dev", Reads: []string{"core/**"}}, []string{"core/b.go"}); err != nil {
		t.Fatal(err)
	}
	admit(t, state, testSession, "core", "2")
	if _, err := f.BindAs(callerOf(testSession, "dev", "core"), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "plugin", AgentID: "dev", Specialist: "dev"}, []string{"plugin/x.ts"}); err != nil {
		t.Fatalf("claim outside the running reads = %v; want admitted despite the earlier attempt's free reads", err)
	}
	_, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "other", AgentID: "dev", Specialist: "dev"}, []string{"core/c.go"})
	refused(t, "claim inside the running attempt's reads", err, vfs.ErrCollision)
}

func TestReadsRejectUnknownSelectors(t *testing.T) {
	for _, bad := range []string{"", "/abs", "../x", "*.", "*.a/b", "dir//"} {
		if err := vfs.ValidateReads([]string{bad}); err == nil {
			t.Errorf("ValidateReads(%q) = nil; want a refusal", bad)
		}
	}
	for _, good := range []string{"all", "free", "src/", "src/**", "*.md", "a/b.go"} {
		if err := vfs.ValidateReads([]string{good}); err != nil {
			t.Errorf("ValidateReads(%q) = %v", good, err)
		}
	}
}

// The claim list is a copy: a caller editing the reads it was handed does not
// change the selectors the store grants reads by.
func TestOwnershipClaimsReadsAreACopy(t *testing.T) {
	f, _, state := newStore(t)
	_, author := delegate(t, f, state, testSession, "dev", "code", "a.go")
	apply(t, f, applyCase{author, "w", 0, vfs.OpCreate, "a.go", "package a"})
	settle(t, state, testSession, "code", history.FirstAttempt)
	docs, err := reader(t, f, state, "docs", []string{"a.go"}, "doc.md")
	if err != nil {
		t.Fatal(err)
	}
	var edited bool
	for _, claim := range f.OwnershipClaims(testSession) {
		if claim.Key == docs {
			if len(claim.Reads) != 1 || claim.Reads[0] != "a.go" {
				t.Fatalf("claim reads = %v; want [a.go]", claim.Reads)
			}
			claim.Reads[0] = "elsewhere.go"
			edited = true
		}
	}
	if !edited {
		t.Fatal("the reader's claim is not listed")
	}
	for _, claim := range f.OwnershipClaims(testSession) {
		if claim.Key == docs && claim.Reads[0] != "a.go" {
			t.Fatalf("claim reads = %v after a caller edit; want [a.go]", claim.Reads)
		}
	}
	if got, err := readOf(f, docs, "r", "a.go"); err != nil || got != "package a" {
		t.Fatalf("read after a caller edit = %q, %v; want the granted staged content", got, err)
	}
}

// A path no claim holds reads as the physical file. The base a claim captured
// belongs to the claim, so it stops serving reads once the claim is released.
func TestReleasedPathReadsAsThePhysicalFile(t *testing.T) {
	f, root, state := newStore(t)
	onDisk := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	onDisk("claimed")
	_, key := delegate(t, f, state, testSession, "dev", "code", "a.go")
	onDisk("changed on disk")
	if got, err := readOf(f, key, "owned", "a.go"); err != nil || got != "claimed" {
		t.Fatalf("owned read = %q, %v; want the base captured at claim time", got, err)
	}
	if err := f.RevokeOwnership(key); err != nil {
		t.Fatal(err)
	}
	if got, err := readOf(f, key, "released", "a.go"); err != nil || got != "changed on disk" {
		t.Fatalf("released read = %q, %v; want the physical file", got, err)
	}
}

func TestPrelaunchReaderCollisionReportsAwaitingLaunch(t *testing.T) {
	f, _, _ := newStore(t)
	if _, err := f.AssignScope(vfs.Identity{
		SessionID: testSession, WorkUnitID: "reader-u", AgentID: "dev", Specialist: "dev",
		Reads: []string{"src/**"},
	}, []string{"doc.md"}); err != nil {
		t.Fatal(err)
	}
	_, err := f.AssignScope(vfs.Identity{
		SessionID: testSession, WorkUnitID: "writer-u", AgentID: "dev", Specialist: "dev",
	}, []string{"src/a.go"})
	refusedNaming(t, "claim over prelaunch reader", err, vfs.ErrCollision, "in flight or awaiting launch")
}
