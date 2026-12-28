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
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

const (
	// testSession is the session every helper identity belongs to.
	testSession = "s"
	// escapingPath leaves the workspace, so no scope or invariant may name it.
	escapingPath = "../escape"
	// unknownInstance is a specialist name the catalog does not declare.
	unknownInstance = "no-such-specialist"
	// noGrantInstance is a catalog instance that declares an explicit empty grant list.
	noGrantInstance = "pm"
	// unsupportedAction is an operation type the dispatcher does not implement.
	unsupportedAction vfs.OperationType = "bogus"
	// reassignCall and authorKeyInput are what a refused repeat claim tells the
	// agent to continue with.
	reassignCall   = "claim_assign"
	authorKeyInput = "author_key"
	// diskFileMode and diskDirMode are the modes of what the tests place in the workspace.
	diskFileMode os.FileMode = 0o644
	diskDirMode  os.FileMode = 0o755
	// privateStoreMode is the mode of the workspace-local store directory.
	privateStoreMode os.FileMode = 0o700
)

func ident(agent, unit, specialist string) vfs.Identity {
	return vfs.Identity{SessionID: testSession, WorkUnitID: unit, AgentID: vfs.AgentID(agent), Specialist: specialist}
}

// newStore opens a store over a fresh workspace and returns it with both directories.
func newStore(t *testing.T) (f *vfs.FS, root, state string) {
	t.Helper()
	if os.Getenv(model.EnvStateDir) == "" {
		t.Setenv(model.EnvStateDir, filepath.Join(t.TempDir(), "state-root"))
	}
	root = t.TempDir()
	state = filepath.Join(t.TempDir(), "private")
	f, err := vfs.Open(root, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f, root, state
}

// bind opens attempt 1 of a unit for agent. A verifier is preassigned to the
// author of its unit, who is bound first when the unit has none.
func bind(t *testing.T, f *vfs.FS, agent, unit, specialist string, scope ...string) vfs.BindingKey {
	t.Helper()
	identity := vfs.Identity{SessionID: testSession, WorkUnitID: unit, AttemptID: "1", AgentID: vfs.AgentID(agent), Specialist: specialist}
	if vfs.RequireVFSCapability(specialist, model.VFSCapabilityVerify) == nil {
		author := authorOf(f, unit, identity.AgentID)
		if author == "" {
			var err error
			author, err = f.Bind(vfs.Identity{SessionID: testSession, WorkUnitID: unit, AttemptID: "1", AgentID: vfs.AgentID("author-" + agent), Specialist: "dev"}, []string{"author-" + unit + ".go"})
			if err != nil {
				t.Fatal(err)
			}
		}
		key, err := f.AssignVerifier(identity, author)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	key, err := f.Bind(identity, scope)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// authorOf is the key of the claim another agent of unit holds paths under.
func authorOf(f *vfs.FS, unit string, judge vfs.AgentID) vfs.BindingKey {
	for _, claim := range f.OwnershipClaims(testSession) {
		if claim.WorkUnitID == unit && claim.AgentID != judge && len(claim.Scope) > 0 {
			return claim.Key
		}
	}
	return ""
}

// applyCase is one operation: the binding key, its call identity and expected
// revision, the action, and the target path and content.
type applyCase struct {
	Key     vfs.BindingKey
	CallID  string
	Rev     uint64
	Action  vfs.OperationType
	Path    string
	Content string
}

func apply(t *testing.T, f *vfs.FS, c applyCase) vfs.OperationResult {
	t.Helper()
	r, err := f.Apply(vfs.Operation{Key: c.Key, CallID: c.CallID, ExpectedRevision: c.Rev, Action: c.Action, Path: c.Path, Content: []byte(c.Content)})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func claimOf(f *vfs.FS, key vfs.BindingKey) (vfs.OwnershipClaim, bool) {
	for _, claim := range f.OwnershipClaims(testSession) {
		if claim.Key == key {
			return claim, true
		}
	}
	return vfs.OwnershipClaim{}, false
}

// ownerOf is the key holding path, empty when nobody does.
func ownerOf(f *vfs.FS, path string) vfs.BindingKey {
	for _, claim := range f.OwnershipClaims(testSession) {
		if slices.Contains(claim.Scope, path) {
			return claim.Key
		}
	}
	return ""
}

func scopeOf(f *vfs.FS, key vfs.BindingKey) []string {
	claim, _ := claimOf(f, key)
	return claim.Scope
}

// gateOf is the claim of the verifier gate preassigned to author.
func gateOf(f *vfs.FS, author vfs.BindingKey) (vfs.OwnershipClaim, bool) {
	for _, claim := range f.OwnershipClaims(testSession) {
		if claim.AuthorKey == author {
			return claim, true
		}
	}
	return vfs.OwnershipClaim{}, false
}

// stagedContent is the content key has staged for path; false when it holds
// nothing there or a deletion.
func stagedContent(f *vfs.FS, key vfs.BindingKey, path string) (string, bool) {
	content := f.InspectDelta(key).Files[path]
	if content == nil {
		return "", false
	}
	return *content, true
}

// refused fails unless err is want. An identity refusal must also state its
// cause, so it never reads as the bare sentinel.
func refused(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s = %v; want %v", what, err, want)
		return
	}
	if errors.Is(want, vfs.ErrIdentity) && err.Error() == vfs.ErrIdentity.Error() {
		t.Errorf("%s = %v; an identity refusal states its cause", what, err)
	}
}

// refusedNaming is refused for a denial that also names the calls the agent
// continues with.
func refusedNaming(t *testing.T, what string, err, want error, calls ...string) {
	t.Helper()
	refused(t, what, err, want)
	for _, call := range calls {
		if err == nil || !strings.Contains(err.Error(), call) {
			t.Errorf("%s = %v; the denial should name %q", what, err, call)
		}
	}
}

func reassign(t *testing.T, f *vfs.FS, identity vfs.Identity, key vfs.BindingKey, scope ...string) {
	t.Helper()
	if _, err := f.ReassignScope(identity, key, scope); err != nil {
		t.Fatalf("ReassignScope() = %v", err)
	}
}

func TestBindRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		identity vfs.Identity
		scope    []string
		want     error
	}{
		"unknown specialist":            {ident("a", "u", unknownInstance), []string{"a.go"}, vfs.ErrIdentity},
		"verifier without preassign":    {ident("v", "u", "verify"), nil, vfs.ErrScopeDenied},
		"incomplete identity":           {vfs.Identity{SessionID: testSession, AgentID: "a", Specialist: "dev"}, []string{"a.go"}, vfs.ErrIdentity},
		"specialist without bind grant": {ident("a", "u", noGrantInstance), nil, vfs.ErrScopeDenied},
		"scope escapes workspace":       {ident("a", "u", "dev"), []string{escapingPath}, vfs.ErrInvalidPath},
		"invariant escapes workspace": {
			vfs.Identity{SessionID: testSession, WorkUnitID: "u", AgentID: "a", Specialist: "dev", Invariants: vfs.InvariantSet{escapingPath}},
			[]string{"a.go"}, vfs.ErrIdentity},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := newStore(t)
			_, err := f.Bind(tc.identity, tc.scope)
			refused(t, "Bind()", err, tc.want)
			if len(f.OwnershipClaims(testSession)) != 0 {
				t.Fatal("a refused bind left a claim behind")
			}
		})
	}
}

// Claiming again as the same agent of the same attempt is how an agent learns
// the key it already holds; a different scope is a reassignment, which the
// denial sends to the orchestrator.
func TestRepeatedClaimReturnsTheHeldKeyOrNamesTheReassignment(t *testing.T) {
	for name, tc := range map[string]struct {
		claim func(*vfs.FS, []string) (vfs.BindingKey, error)
		want  []string
	}{
		"Bind": {
			claim: func(f *vfs.FS, scope []string) (vfs.BindingKey, error) { return f.Bind(ident("a", "u", "dev"), scope) },
			want:  []string{"vfs_bind", "a.go"},
		},
		"AssignScope": {
			claim: func(f *vfs.FS, scope []string) (vfs.BindingKey, error) {
				return f.AssignScope(ident("a", "u", "dev"), scope)
			},
			want: []string{reassignCall, authorKeyInput},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := newStore(t)
			key, err := tc.claim(f, []string{"a.go"})
			if err != nil {
				t.Fatal(err)
			}
			if again, err := tc.claim(f, []string{"a.go"}); err != nil || again != key {
				t.Fatalf("same scope again = %q, %v; want the held key %q", again, err, key)
			}
			_, err = tc.claim(f, []string{"b.go"})
			refusedNaming(t, "another scope", err, vfs.ErrScopeDenied, tc.want...)
			if claims := f.OwnershipClaims(testSession); len(claims) != 1 || !slices.Equal(claims[0].Scope, []string{"a.go"}) {
				t.Fatalf("claims = %+v; want only the first scope", claims)
			}
			if owner := ownerOf(f, "b.go"); owner != "" {
				t.Fatalf("the refused claim took b.go for %q", owner)
			}
		})
	}
}

func TestAssignScopeRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		identity vfs.Identity
		scope    []string
		want     error
	}{
		"empty scope":         {ident("a", "u", "dev"), nil, vfs.ErrIdentity},
		"no specialist":       {ident("a", "u", ""), []string{"a.go"}, vfs.ErrIdentity},
		"incomplete identity": {vfs.Identity{SessionID: testSession, AgentID: "a", Specialist: "dev"}, []string{"a.go"}, vfs.ErrIdentity},
		"unknown specialist":  {ident("a", "u", unknownInstance), []string{"a.go"}, vfs.ErrIdentity},
		"verifier target":     {ident("v", "u", "verify"), []string{"a.go"}, vfs.ErrScopeDenied},
		"invalid path":        {ident("a", "u", "dev"), []string{escapingPath}, vfs.ErrInvalidPath},
		"case-folded claim":   {ident("b", "u2", "dev"), []string{"A.GO"}, vfs.ErrCollision},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := newStore(t)
			notified := 0
			f.OnCollision(func(vfs.CollisionEvent) { notified++ })
			if _, err := f.AssignScope(ident("holder", "held", "dev"), []string{"a.go"}); err != nil {
				t.Fatal(err)
			}
			_, err := f.AssignScope(tc.identity, tc.scope)
			refused(t, "AssignScope()", err, tc.want)
			if len(f.OwnershipClaims(testSession)) != 1 {
				t.Fatalf("claims = %+v; want only the holder's", f.OwnershipClaims(testSession))
			}
			if notified != 0 {
				t.Fatalf("a refused assignment notified %d collisions", notified)
			}
		})
	}
}

func TestAdoptionRefusesMismatchedAssignment(t *testing.T) {
	f, _, _ := newStore(t)
	key, err := f.AssignScope(ident("dev-a", "u", "dev"), []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		mutate func(*vfs.Identity)
		scope  []string
	}{
		"another specialist":  {func(i *vfs.Identity) { i.Specialist = "fix" }, nil},
		"another invariants":  {func(i *vfs.Identity) { i.Invariants = vfs.InvariantSet{"spec.md"} }, nil},
		"another gate author": {func(i *vfs.Identity) { i.GateAuthorKey = "someone" }, nil},
		"another scope":       {func(*vfs.Identity) {}, []string{"other.go"}},
	} {
		identity := ident("dev-a", "u", "dev")
		tc.mutate(&identity)
		_, err := f.Bind(identity, tc.scope)
		refused(t, name+": Bind()", err, vfs.ErrScopeDenied)
	}
	if claims := f.OwnershipClaims(testSession); len(claims) != 1 || !claims[0].Pending {
		t.Fatalf("a refused adoption changed the assignment: %+v", claims)
	}
	// The exact assignment, with the scope it reserved restated, is adopted.
	if adopted, err := f.Bind(ident("dev-a", "u", "dev"), []string{"a.go"}); err != nil || adopted != key {
		t.Fatalf("adopt = %q, %v; want %q", adopted, err, key)
	}
	if claims := f.OwnershipClaims(testSession); len(claims) != 1 || claims[0].Pending || !claims[0].Active {
		t.Fatalf("adopted claim = %+v; want active, not pending", claims)
	}
}

// The orchestrator can hand a key to any catalog specialist or change what a
// gate judges after assigning it, so adoption checks the grants and links the
// assignment needs when its target arrives, and a refusal keeps the assignment.
func TestAdoptionChecksTheGrantsTheAssignmentNeeds(t *testing.T) {
	for name, specialist := range map[string]string{
		"target without bind grant":  noGrantInstance,
		"target without write grant": "verify",
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := newStore(t)
			key := bind(t, f, "target", "tu", "dev", "t.go")
			handed := ident("target", "tu", specialist)
			reassign(t, f, handed, key, "t.go")
			_, err := f.Bind(handed, nil)
			refused(t, "Bind()", err, vfs.ErrScopeDenied)
			if claim, _ := claimOf(f, key); !claim.Pending {
				t.Fatal("a refused adoption consumed the assignment")
			}
		})
	}

	const authorCycle = "author-cycle"
	for name, tc := range map[string]struct {
		change func(t *testing.T, f *vfs.FS, author vfs.BindingKey)
		want   error
	}{
		"gate judging itself": {func(t *testing.T, f *vfs.FS, author vfs.BindingKey) {
			reassign(t, f, ident("v", "elsewhere", "dev"), author, "auth.go")
		}, vfs.ErrIdentity},
		"gate whose author cannot write": {func(t *testing.T, f *vfs.FS, author vfs.BindingKey) {
			reassign(t, f, ident("auth", "u", "verify"), author, "auth.go")
		}, vfs.ErrScopeDenied},
		"gate against another invariant set": {func(t *testing.T, f *vfs.FS, author vfs.BindingKey) {
			changed := ident("auth", "u", "dev")
			changed.Invariants = vfs.InvariantSet{"invariants.md"}
			reassign(t, f, changed, author, "auth.go")
		}, vfs.ErrIdentity},
		"gate whose author is gone": {func(t *testing.T, f *vfs.FS, _ vfs.BindingKey) {
			if err := f.DropCycleStaging(authorCycle); err != nil {
				t.Fatal(err)
			}
		}, vfs.ErrIdentity},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := newStore(t)
			author, err := f.Bind(vfs.Identity{SessionID: testSession, WorkUnitID: "u", AttemptID: "1", AgentID: "auth", Specialist: "dev", CycleID: authorCycle}, []string{"auth.go"})
			if err != nil {
				t.Fatal(err)
			}
			gate := ident("v", "u", "verify")
			gate.AttemptID = "1"
			if _, err := f.AssignVerifier(gate, author); err != nil {
				t.Fatal(err)
			}
			tc.change(t, f, author)
			gate.GateAuthorKey = author
			_, err = f.Bind(gate, nil)
			refused(t, "Bind()", err, tc.want)
			if claim, ok := gateOf(f, author); !ok || !claim.Pending {
				t.Fatalf("gate claim = %+v, %v; a refused adoption must keep the assignment", claim, ok)
			}
		})
	}
}

func TestAssignVerifierRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		identity func(author vfs.BindingKey) (vfs.Identity, vfs.BindingKey)
		want     error
	}{
		"incomplete identity": {func(a vfs.BindingKey) (vfs.Identity, vfs.BindingKey) {
			return vfs.Identity{SessionID: testSession, Specialist: "verify"}, a
		}, vfs.ErrIdentity},
		"no specialist": {func(a vfs.BindingKey) (vfs.Identity, vfs.BindingKey) { return ident("v", "u", ""), a }, vfs.ErrIdentity},
		"no author key": {func(vfs.BindingKey) (vfs.Identity, vfs.BindingKey) { return ident("v", "u", "verify"), "" }, vfs.ErrIdentity},
		"unknown specialist": {func(a vfs.BindingKey) (vfs.Identity, vfs.BindingKey) {
			return ident("v", "u", unknownInstance), a
		}, vfs.ErrIdentity},
		"instance cannot verify": {func(a vfs.BindingKey) (vfs.Identity, vfs.BindingKey) { return ident("v", "u", "dev"), a }, vfs.ErrScopeDenied},
		"author not bound": {func(vfs.BindingKey) (vfs.Identity, vfs.BindingKey) {
			return ident("v", "u", "verify"), "ghost"
		}, vfs.ErrIdentity},
		"author is the verifier": {func(a vfs.BindingKey) (vfs.Identity, vfs.BindingKey) {
			return ident("author", "u", "verify"), a
		}, vfs.ErrIdentity},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := newStore(t)
			author := bind(t, f, "author", "u", "dev", "a.go")
			identity, authorKey := tc.identity(author)
			_, err := f.AssignVerifier(identity, authorKey)
			refused(t, "AssignVerifier()", err, tc.want)
		})
	}
	// A delegated gate carries no attempt while pending, so assigning the same
	// judge again over the same author supersedes the earlier gate.
	t.Run("same verifier twice", func(t *testing.T) {
		f, _, _ := newStore(t)
		author := bind(t, f, "author", "u", "dev", "a.go")
		first, err := f.AssignVerifier(ident("v", "u", "verify"), author)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.AssignVerifier(ident("v", "u", "verify"), author); err != nil {
			t.Fatal(err)
		}
		if earlier, _ := f.BindingIdentity(first); !earlier.Superseded || earlier.Prelaunch {
			t.Fatalf("earlier gate = %+v; want it superseded", earlier)
		}
	})
}

// One verifier unit judging several authors holds one gate per author; each
// gate must be adoptable under the single attempt its delegation is admitted as.
func TestEveryGateOfOneVerifierUnitAdoptsTheAdmittedAttempt(t *testing.T) {
	f, _, _ := newStore(t)
	authors := []vfs.BindingKey{bind(t, f, "author1", "u1", "dev", "a.go"), bind(t, f, "author2", "u2", "dev", "b.go")}
	for _, author := range authors {
		if _, err := f.AssignVerifier(ident("v", "vu", "verify"), author); err != nil {
			t.Fatal(err)
		}
	}
	for _, author := range authors {
		gate := ident("v", "vu", "verify")
		gate.AttemptID, gate.GateAuthorKey = "1", author
		if _, err := f.Bind(gate, nil); err != nil {
			t.Fatalf("gate for %s: %v", author, err)
		}
	}
}

func TestRevokeOwnershipNeverLeavesAnOwnerlessDelta(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go", "b.go")
	if err := f.RevokeOwnership(key); err != nil {
		t.Fatalf("release without staged work = %v", err)
	}
	for _, path := range []string{"a.go", "b.go"} {
		if owner := ownerOf(f, path); owner != "" {
			t.Fatalf("release kept %s for %q", path, owner)
		}
	}
	key = bind(t, f, "retry", "u2", "dev", "c.go")
	apply(t, f, applyCase{key, "create", 0, vfs.OpCreate, "c.go", "work in progress"})
	if claims := f.OwnershipClaims(testSession); len(claims) != 1 || !claims[0].Staged {
		t.Fatalf("claims = %+v; want one marked staged", claims)
	}
	refused(t, "release with staged work", f.RevokeOwnership(key), vfs.ErrStagedWork)
	if content, _ := stagedContent(f, key, "c.go"); ownerOf(f, "c.go") != key || content != "work in progress" {
		t.Fatal("a refused release changed the claim or its delta")
	}
}

func TestRevokeOwnershipRefusesUnknownKey(t *testing.T) {
	f, _, _ := newStore(t)
	refused(t, "RevokeOwnership(ghost)", f.RevokeOwnership("ghost"), vfs.ErrIdentity)
}

func TestReassignScopeKeepsTheStagedDelta(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go", "spare.go")
	staged := apply(t, f, applyCase{key, "create", 0, vfs.OpCreate, "a.go", "partial"})
	peer := bind(t, f, "peer", "other", "dev", "p.go")
	retry := vfs.Identity{SessionID: testSession, WorkUnitID: "u", AgentID: "author", Specialist: "dev"}
	for name, tc := range map[string]struct {
		identity vfs.Identity
		key      vfs.BindingKey
		scope    []string
		want     error
	}{
		"collides on added path": {retry, key, []string{"a.go", "p.go"}, vfs.ErrCollision},
		"unknown specialist": {
			vfs.Identity{SessionID: testSession, WorkUnitID: "u", AgentID: "author", Specialist: "ghost"}, key, []string{"a.go"}, vfs.ErrIdentity},
		"unknown key": {retry, "ghost", []string{"a.go"}, vfs.ErrIdentity},
	} {
		_, err := f.ReassignScope(tc.identity, tc.key, tc.scope)
		refused(t, name+": ReassignScope()", err, tc.want)
	}
	if ownerOf(f, "spare.go") != key || ownerOf(f, "p.go") != peer {
		t.Fatal("a refused reassignment changed ownership")
	}
	reassign(t, f, retry, key, "a.go", "b.go")
	// The claim awaits adoption with no attempt: the history issues the next one.
	if held, _ := f.BindingIdentity(key); !held.Prelaunch || held.AttemptID != "" || held.HostSession != "" {
		t.Fatalf("binding = %+v; want a prelaunch claim with no attempt and no holder", held)
	}
	if got := scopeOf(f, key); !slices.Equal(got, []string{"a.go", "b.go"}) {
		t.Fatalf("scope = %v; want the new scope owned and the unused spare.go released", got)
	}
	view := f.InspectDelta(key)
	if content, _ := stagedContent(f, key, "a.go"); content != "partial" || view.Revision != staged.Revision {
		t.Fatalf("delta = %+v; want the staged content and revision kept", view)
	}
}

func TestReassignScopeHandsOverPartOfTheStagedDelta(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go", "b.go")
	apply(t, f, applyCase{key, "a", 0, vfs.OpCreate, "a.go", "A"})
	apply(t, f, applyCase{key, "b", 1, vfs.OpCreate, "b.go", "B"})
	first, err := f.ReassignScope(ident("fix-a", "fix-a", "fix"), key, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.ReassignScope(ident("fix-b", "fix-b", "fix"), key, []string{"b.go"})
	if err != nil {
		t.Fatal(err)
	}
	if first == key || first == second {
		t.Fatalf("keys = %q, %q from %q; want each part held under its own key", first, second, key)
	}
	for path, holder := range map[string]vfs.BindingKey{"a.go": first, "b.go": second} {
		if content, _ := stagedContent(f, holder, path); ownerOf(f, path) != holder || content != strings.ToUpper(strings.TrimSuffix(path, ".go")) {
			t.Fatalf("%s: owner %q content %q; want it held by %q with its staged content", path, ownerOf(f, path), content, holder)
		}
	}
	for _, holder := range []vfs.BindingKey{first, second} {
		if err := f.ConsolidateCheckpoint(holder, "cp", f.InspectDelta(holder).Revision, false); err != nil {
			t.Fatalf("ConsolidateCheckpoint(%q) = %v", holder, err)
		}
	}
}

func TestReassignScopeHandOverRefusalsLeaveTheWorkWhereItIs(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "x.go"), []byte("x"), diskFileMode); err != nil {
		t.Fatal(err)
	}
	key := bind(t, f, "author", "u", "dev", "a.go", "b.go")
	apply(t, f, applyCase{key, "a", 0, vfs.OpCreate, "a.go", "A"})
	apply(t, f, applyCase{key, "b", 1, vfs.OpCreate, "b.go", "B"})
	peer := bind(t, f, "peer", "other", "dev", "p.go")
	restore := unreadable(t, root, "x.go")
	defer restore()
	complete := ident("fix", "fix-u", "fix")
	for name, tc := range map[string]struct {
		identity vfs.Identity
		scope    []string
	}{
		"added path owned by a peer":     {complete, []string{"a.go", "p.go"}},
		"added path outside the root":    {complete, []string{"a.go", "../outside.go"}},
		"identity without a unit":        {vfs.Identity{SessionID: testSession, AgentID: "fix", Specialist: "fix"}, []string{"a.go"}},
		"added path that cannot be read": {complete, []string{"a.go", "x.go"}},
		"in place without a unit":        {vfs.Identity{SessionID: testSession, AgentID: "fix", Specialist: "fix"}, []string{"a.go", "b.go"}},
	} {
		if next, err := f.ReassignScope(tc.identity, key, tc.scope); err == nil {
			t.Errorf("%s: ReassignScope() = %q; want a refusal", name, next)
		}
	}
	if got := scopeOf(f, key); !slices.Equal(slices.Sorted(slices.Values(got)), []string{"a.go", "b.go"}) || ownerOf(f, "p.go") != peer {
		t.Fatalf("scope = %v, p.go owner %q; want a refused hand-over to change no ownership", got, ownerOf(f, "p.go"))
	}
	if _, staged := stagedContent(f, key, "a.go"); !staged {
		t.Fatal("a refused hand-over moved the staged content")
	}
}

func TestReassignScopeHandOverMovesOwnedPathsWithoutStagedContent(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go", "b.go", "idle.go")
	apply(t, f, applyCase{key, "a", 0, vfs.OpCreate, "a.go", "A"})
	apply(t, f, applyCase{key, "b", 1, vfs.OpCreate, "b.go", "B"})
	next, err := f.ReassignScope(ident("fix", "fix-u", "fix"), key, []string{"a.go", "idle.go", "unowned.go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"a.go", "idle.go", "unowned.go"} {
		if ownerOf(f, path) != next {
			t.Errorf("%s owner = %q; want the new key %q", path, ownerOf(f, path), next)
		}
	}
	if ownerOf(f, "b.go") != key {
		t.Errorf("b.go owner = %q; want the path left out to stay with %q", ownerOf(f, "b.go"), key)
	}
	if _, staged := stagedContent(f, next, "idle.go"); staged {
		t.Error("idle.go has staged content under the new key; it was never written")
	}
}

func TestReassignScopeHandOverLeavesTheSourceVerdictStale(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go", "b.go")
	apply(t, f, applyCase{key, "a", 0, vfs.OpCreate, "a.go", "A"})
	staged := apply(t, f, applyCase{key, "b", 1, vfs.OpCreate, "b.go", "B"})
	judge := bind(t, f, "judge", "u", "verify")
	if err := f.Verify(judge, key, "ok", staged.Revision, staged.DeltaHash, true, "holds"); err != nil {
		t.Fatal(err)
	}
	if claim, _ := claimOf(f, key); len(claim.Verdicts) != 1 {
		t.Fatalf("verdicts = %+v; want the judge's verdict current before the hand-over", claim.Verdicts)
	}
	if _, err := f.ReassignScope(ident("fix", "fix-u", "fix"), key, []string{"a.go"}); err != nil {
		t.Fatal(err)
	}
	if claim, _ := claimOf(f, key); len(claim.Verdicts) != 0 {
		t.Fatalf("verdicts = %+v; want a verdict over the whole delta not to describe what is left", claim.Verdicts)
	}
}

func TestReassignScopeClearsTheVerdictOfTheOldRevision(t *testing.T) {
	r := newVerdictRig(t)
	if err := r.f.Verify(r.verifier, r.author, "reject", r.staged.Revision, r.staged.DeltaHash, false, "needs work"); err != nil {
		t.Fatal(err)
	}
	if err := r.f.ConsolidateCheckpoint(r.author, "cp", r.staged.Revision, false); !errors.Is(err, vfs.ErrFailingVerdict) {
		t.Fatalf("ConsolidateCheckpoint() = %v; want the failing verdict to ask for acceptance", err)
	}
	reassign(t, r.f, ident("author", "u", "dev"), r.author, "a.go")
	if err := r.f.ConsolidateCheckpoint(r.author, "cp", r.staged.Revision, false); err != nil {
		t.Fatalf("ConsolidateCheckpoint() after the reassignment = %v; want the old verdict cleared", err)
	}
}

// An in-place reassignment onto an agent and unit that already hold a pending
// claim is refused, so adoption never has two assignments to choose from.
func TestReassignScopeRefusesATargetHoldingAPendingClaim(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go")
	target := ident("target", "tu", "dev")
	if _, err := f.AssignScope(target, []string{"t.go"}); err != nil {
		t.Fatalf("AssignScope() = %v", err)
	}
	if next, err := f.ReassignScope(target, key, []string{"a.go"}); !errors.Is(err, vfs.ErrIdentity) {
		t.Fatalf("ReassignScope() = %q, %v; want %v", next, err, vfs.ErrIdentity)
	}
}

func TestReassignScopeHandsTheWorkToAnotherSpecialist(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go")
	staged := apply(t, f, applyCase{key, "create", 0, vfs.OpCreate, "a.go", "partial"})
	fix := vfs.Identity{SessionID: "later", WorkUnitID: "fix-u", AgentID: "fixer", Specialist: "fix"}
	reassign(t, f, fix, key, "a.go", "b.go")
	held, _ := f.BindingIdentity(key)
	if held.SessionID != "later" || held.WorkUnitID != "fix-u" || held.AgentID != "fixer" || held.Specialist != "fix" || !held.Prelaunch {
		t.Fatalf("binding = %+v; want the work handed to fix as a prelaunch claim", held)
	}
	if content, _ := stagedContent(f, key, "a.go"); content != "partial" || f.InspectDelta(key).Revision != staged.Revision {
		t.Fatalf("delta = %+v; want the staged content and revision kept", f.InspectDelta(key))
	}
	adopted, err := f.Bind(fix, []string{"a.go", "b.go"})
	if err != nil || adopted != key {
		t.Fatalf("Bind() = %v, %v; want the handed-over key %v", adopted, err, key)
	}
	if claim, _ := claimOf(f, key); !claim.Staged || f.InspectDelta(key).Revision != staged.Revision {
		t.Fatalf("staged = %v at revision %d; want the kept revision %d", claim.Staged, f.InspectDelta(key).Revision, staged.Revision)
	}
	// A verifier assigned after the handover judges the new owner's work in its session.
	gate := vfs.Identity{SessionID: "later", WorkUnitID: "verify-u", AttemptID: "1", AgentID: "verify", Specialist: "verify"}
	if _, err := f.AssignVerifier(gate, key); err != nil {
		t.Fatalf("AssignVerifier() after the handover = %v", err)
	}
}

func TestCatalogLookups(t *testing.T) {
	if role, err := vfs.SpecialistRole("dev"); err != nil || role != model.RoleExecution {
		t.Fatalf("SpecialistRole(dev) = %q, %v", role, err)
	}
	// The coordinator is not a dispatchable specialist, so it has no role here.
	_, err := vfs.SpecialistRole(vfs.OrchestratorInstance)
	refused(t, "SpecialistRole("+vfs.OrchestratorInstance+")", err, vfs.ErrIdentity)
	_, err = vfs.SpecialistRole(unknownInstance)
	refused(t, "SpecialistRole(unknown)", err, vfs.ErrIdentity)
	if err := vfs.RequireVFSCapability("dev", model.VFSCapabilityRead); err != nil {
		t.Fatalf("dev read grant: %v", err)
	}
	refused(t, "explicitly empty grant list", vfs.RequireVFSCapability(noGrantInstance, model.VFSCapabilityRead), vfs.ErrScopeDenied)
	refused(t, "unknown instance", vfs.RequireVFSCapability(unknownInstance, model.VFSCapabilityRead), vfs.ErrIdentity)
}

func TestUnknownKeyHasNoDelta(t *testing.T) {
	f, _, _ := newStore(t)
	idle := bind(t, f, "idle", "u", "dev", "a.go")
	emptyHash := f.InspectDelta(idle).Hash
	if _, held := claimOf(f, "ghost"); held {
		t.Fatal("ghost holds a claim; want none")
	}
	if view := f.InspectDelta("ghost"); view.Revision != 0 || view.Hash != emptyHash || len(view.Files) != 0 {
		t.Fatalf("InspectDelta(ghost) = %+v; want an empty view", view)
	}
}

func TestApplyRefusals(t *testing.T) {
	f, _, _ := newStore(t)
	key := bind(t, f, "author", "u", "dev", "a.go")
	created := apply(t, f, applyCase{key, "create", 0, vfs.OpCreate, "a.go", "v1"})
	// The work of a unit is handed to a specialist that holds no VFS grants.
	handed := bind(t, f, "handed", "hu", "dev", "handed.go")
	reassign(t, f, ident("handed", "hu", noGrantInstance), handed, "handed.go")

	for name, tc := range map[string]struct {
		op    vfs.Operation
		want  error
		names []string
	}{
		"unknown key":          {vfs.Operation{Key: "ghost", CallID: "c1", Action: vfs.OpRead, Path: "a.go"}, vfs.ErrIdentity, []string{"no active binding"}},
		"empty call id":        {vfs.Operation{Key: key, Action: vfs.OpRead, Path: "a.go", ExpectedRevision: created.Revision}, vfs.ErrIdentity, nil},
		"stale revision":       {vfs.Operation{Key: key, CallID: "c2", Action: vfs.OpRead, Path: "a.go", ExpectedRevision: created.Revision + 1}, vfs.ErrStaleRevision, nil},
		"replayed call":        {vfs.Operation{Key: key, CallID: "create", Action: vfs.OpRead, Path: "a.go", ExpectedRevision: created.Revision}, vfs.ErrDuplicateCall, nil},
		"read without grant":   {vfs.Operation{Key: handed, CallID: "c3", Action: vfs.OpRead, Path: "handed.go"}, vfs.ErrScopeDenied, nil},
		"write without grant":  {vfs.Operation{Key: handed, CallID: "c4", Action: vfs.OpCreate, Path: "handed.go"}, vfs.ErrScopeDenied, nil},
		"delete without grant": {vfs.Operation{Key: handed, CallID: "c5", Action: vfs.OpDelete, Path: "handed.go"}, vfs.ErrScopeDenied, nil},
		"path outside scope": {vfs.Operation{Key: key, CallID: "c6", Action: vfs.OpCreate, Path: "elsewhere.go", ExpectedRevision: created.Revision},
			vfs.ErrScopeDenied, []string{"assigned paths", "elsewhere.go"}},
		"path escapes": {vfs.Operation{Key: key, CallID: "c7", Action: vfs.OpCreate, Path: escapingPath, ExpectedRevision: created.Revision}, vfs.ErrInvalidPath, nil},
	} {
		_, err := f.Apply(tc.op)
		refusedNaming(t, name+": Apply()", err, tc.want, tc.names...)
	}
	if _, err := f.Apply(vfs.Operation{Key: key, CallID: "c8", Action: unsupportedAction, ExpectedRevision: created.Revision}); err == nil {
		t.Error("an unsupported action was accepted")
	}
	denied := 0
	for _, e := range f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		if e.Outcome == "denied" {
			denied++
		}
	}
	if denied == 0 {
		t.Fatal("refused operations left no denied journal entry")
	}
	if got := f.InspectDelta(key); got.Revision != created.Revision {
		t.Fatalf("refused operations moved the revision to %d", got.Revision)
	}
}

func TestReadAsRefusals(t *testing.T) {
	f, _, _ := newStore(t)
	author := bind(t, f, "author", "u", "dev", "a.go")
	created := apply(t, f, applyCase{author, "create", 0, vfs.OpCreate, "a.go", "staged"})
	verifier := bind(t, f, "judge", "u", "verify")
	stranger := bind(t, f, "stranger", "u2", "dev", "b.go")
	read := func(key vfs.BindingKey, call string) vfs.Operation {
		return vfs.Operation{Key: key, CallID: call, ExpectedRevision: created.Revision, Action: vfs.OpRead, Path: "a.go"}
	}
	_, err := f.ReadAs(vfs.Operation{Key: verifier, CallID: "w", Action: vfs.OpCreate, Path: "a.go"}, author)
	refused(t, "ReadAs with a write action", err, vfs.ErrIdentity)
	_, err = f.ReadAs(read(verifier, "ghost-view"), "ghost")
	refused(t, "ReadAs of an unbound view", err, vfs.ErrIdentity)
	_, err = f.ReadAs(read(stranger, "no-verify"), author)
	refused(t, "ReadAs by an instance without verify", err, vfs.ErrScopeDenied)
	_, err = f.ReadAs(read(verifier, "unlinked"), stranger)
	refused(t, "ReadAs of an author the gate is not linked to", err, vfs.ErrIdentity)
	got, err := f.ReadAs(read(verifier, "linked"), author)
	if err != nil || string(got.Content) != "staged" {
		t.Errorf("ReadAs of the linked author = %q, %v; want the staged content", got.Content, err)
	}
}

func TestDeletionIsStagedAndReadsAsAbsent(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "d.txt"), []byte("on disk"), diskFileMode); err != nil {
		t.Fatal(err)
	}
	key := bind(t, f, "author", "u", "dev", "d.txt")
	read := apply(t, f, applyCase{key, "read", 0, vfs.OpRead, "d.txt", ""})
	if string(read.Content) != "on disk" {
		t.Fatalf("read = %q; want the base content", read.Content)
	}
	deleted := apply(t, f, applyCase{key, "delete", read.Revision, vfs.OpDelete, "d.txt", ""})
	if deleted.Revision != read.Revision+1 {
		t.Fatalf("delete revision = %d; want %d", deleted.Revision, read.Revision+1)
	}
	if _, err := f.Apply(vfs.Operation{Key: key, CallID: "again", ExpectedRevision: deleted.Revision, Action: vfs.OpRead, Path: "d.txt"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read of a staged deletion = %v; want not-exist", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "d.txt")); err != nil || string(data) != "on disk" {
		t.Fatalf("staging a deletion touched the disk: %q, %v", data, err)
	}
	var outcomes []string
	for _, e := range f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		outcomes = append(outcomes, string(e.Operation)+":"+e.Outcome)
	}
	if !slices.Contains(outcomes, "read:not_found") {
		t.Fatalf("journal = %v; want the not_found read recorded", outcomes)
	}
}

// A refused foreign access, whether an operation or a claim, is observed and
// leaves nothing behind: the agent's own work stages and consolidates.
func TestRefusedForeignAccessNeverBlocksConsolidation(t *testing.T) {
	f, root, _ := newStore(t)
	var seen []vfs.CollisionEvent
	f.OnCollision(func(e vfs.CollisionEvent) { seen = append(seen, e) })
	bind(t, f, "owner", "u1", "dev", "a.go")
	intruder := bind(t, f, "intruder", "u2", "dev", "b.go")

	_, err := f.Apply(vfs.Operation{Key: intruder, CallID: "peek", Action: vfs.OpRead, Path: "a.go"})
	refused(t, "foreign read", err, vfs.ErrCollision)
	_, err = f.Apply(vfs.Operation{Key: intruder, CallID: "grab", Action: vfs.OpCreate, Path: "a.go", Content: []byte("x")})
	refused(t, "foreign write", err, vfs.ErrCollision)
	if len(seen) != 2 || seen[0].Path != "a.go" || seen[0].AttemptingAgent != "intruder" || seen[0].OwningAgent != "owner" {
		t.Fatalf("collision handler saw %+v", seen)
	}

	staged := apply(t, f, applyCase{intruder, "own", 0, vfs.OpCreate, "b.go", "ok"})
	_, err = f.Bind(ident("loser", "u2", "dev"), []string{"a.go"})
	refused(t, "Bind() over a foreign path", err, vfs.ErrCollision)
	if len(seen) != 3 {
		t.Fatalf("collision handler saw %d events; want the rejected bind observed too", len(seen))
	}

	if err := f.ConsolidateCheckpoint(intruder, "own", staged.Revision, false); err != nil {
		t.Fatalf("ConsolidateCheckpoint() after refused foreign access = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "b.go")); err != nil || string(data) != "ok" {
		t.Fatalf("consolidated file = %q, %v; want the intruder's own work", data, err)
	}
}

// verdictRig is an author with one staged file and a linked verifier gate.
type verdictRig struct {
	f        *vfs.FS
	root     string
	author   vfs.BindingKey
	verifier vfs.BindingKey
	staged   vfs.OperationResult
}

// newVerdictRig stages an author's work under the invariant documents given,
// which exist in the workspace.
func newVerdictRig(t *testing.T, invariants ...string) verdictRig {
	t.Helper()
	f, root, _ := newStore(t)
	for _, document := range invariants {
		if err := os.WriteFile(filepath.Join(root, document), []byte("the governing goal"), diskFileMode); err != nil {
			t.Fatal(err)
		}
	}
	author, err := f.Bind(vfs.Identity{SessionID: testSession, WorkUnitID: "u", AttemptID: "1", AgentID: "author", Specialist: "dev", Invariants: invariants}, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	staged := apply(t, f, applyCase{author, "create", 0, vfs.OpCreate, "a.go", "v1"})
	return verdictRig{f, root, author, bind(t, f, "judge", "u", "verify"), staged}
}

// unreadable replaces a regular workspace document with a directory, so
// reading it fails; restore puts the document back.
func unreadable(t *testing.T, root, name string) (restore func()) {
	t.Helper()
	path := filepath.Join(root, name)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, diskDirMode); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, diskFileMode); err != nil {
			t.Fatal(err)
		}
	}
}

// A refused verdict is never attached: the failing verdicts below would block
// the consolidation that follows them if any had been.
func TestVerifyRefusals(t *testing.T) {
	r := newVerdictRig(t)
	rev, hash := r.staged.Revision, r.staged.DeltaHash
	const finding = "does not meet the contract"
	for name, tc := range map[string]struct {
		call func() error
		want error
	}{
		"empty call id":           {func() error { return r.f.Verify(r.verifier, r.author, "", rev, hash, false, finding) }, vfs.ErrIdentity},
		"unknown verifier":        {func() error { return r.f.Verify("ghost", r.author, "v1", rev, hash, false, finding) }, vfs.ErrIdentity},
		"unknown author":          {func() error { return r.f.Verify(r.verifier, "ghost", "v2", rev, hash, false, finding) }, vfs.ErrIdentity},
		"caller lacks verify":     {func() error { return r.f.Verify(r.author, r.author, "v3", rev, hash, false, finding) }, vfs.ErrScopeDenied},
		"stale revision":          {func() error { return r.f.Verify(r.verifier, r.author, "v4", rev+1, hash, false, finding) }, vfs.ErrInvalidVerdict},
		"wrong delta hash":        {func() error { return r.f.Verify(r.verifier, r.author, "v5", rev, "deadbeef", false, finding) }, vfs.ErrInvalidVerdict},
		"failure without finding": {func() error { return r.f.Verify(r.verifier, r.author, "v6", rev, hash, false, "  ") }, vfs.ErrInvalidVerdict},
	} {
		refused(t, name+": Verify()", tc.call(), tc.want)
	}
	if err := r.f.ConsolidateCheckpoint(r.author, "cp", rev, false); err != nil {
		t.Fatalf("ConsolidateCheckpoint() = %v; a refused verdict was attached to the delta", err)
	}
}

func TestVerifyRefusesSelfVerification(t *testing.T) {
	r := newVerdictRig(t)
	// The orchestrator hands the author's work to the agent holding its gate.
	reassign(t, r.f, ident("judge", "handover", "dev"), r.author, "a.go")
	err := r.f.Verify(r.verifier, r.author, "self", r.staged.Revision, r.staged.DeltaHash, true, "")
	refused(t, "Verify()", err, vfs.ErrSelfVerification)
}

// A verdict pins the invariant documents as they read at the moment it is
// recorded and again when its work consolidates.
func TestUnreadableInvariantDocumentsRefuseTheVerdictAndItsConsolidation(t *testing.T) {
	const document = "invariants.md"
	t.Run("verdict", func(t *testing.T) {
		r := newVerdictRig(t, document)
		restore := unreadable(t, r.root, document)
		err := r.f.Verify(r.verifier, r.author, "inv", r.staged.Revision, r.staged.DeltaHash, false, "does not meet the contract")
		refused(t, "Verify()", err, vfs.ErrIdentity)
		restore()
		if err := r.f.ConsolidateCheckpoint(r.author, "cp", r.staged.Revision, false); err != nil {
			t.Fatalf("ConsolidateCheckpoint() = %v; a verdict was attached although its invariants could not be pinned", err)
		}
	})
	t.Run("consolidation", func(t *testing.T) {
		r := newVerdictRig(t, document)
		if err := r.f.Verify(r.verifier, r.author, "reject", r.staged.Revision, r.staged.DeltaHash, false, "does not meet the contract"); err != nil {
			t.Fatal(err)
		}
		restore := unreadable(t, r.root, document)
		// A verdict whose invariants cannot be read cannot be shown to be current.
		if err := r.f.ConsolidateCheckpoint(r.author, "cp", r.staged.Revision, false); err != nil {
			t.Fatalf("ConsolidateCheckpoint() = %v; an unverifiable verdict must not ask for acceptance", err)
		}
		restore()
	})
}

func TestFailingVerdictAsksForAcceptanceWithItsFinding(t *testing.T) {
	r := newVerdictRig(t)
	const finding = "missing edge case"
	if err := r.f.Verify(r.verifier, r.author, "reject", r.staged.Revision, r.staged.DeltaHash, false, finding); err != nil {
		t.Fatal(err)
	}
	err := r.f.ConsolidateCheckpoint(r.author, "cp", r.staged.Revision, false)
	// The finding is how the orchestrator learns what to correct.
	if !errors.Is(err, vfs.ErrFailingVerdict) || !strings.Contains(err.Error(), finding) {
		t.Fatalf("ConsolidateCheckpoint() = %v; want ErrFailingVerdict carrying %q", err, finding)
	}
	if err := r.f.ConsolidateCheckpoint(r.author, "cp", r.staged.Revision, true); err != nil {
		t.Fatalf("ConsolidateCheckpoint() with the user's acceptance = %v", err)
	}
	for _, e := range r.f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		entry, marshalErr := json.Marshal(e)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if strings.Contains(string(entry), finding) {
			t.Fatalf("the finding leaked into the content-free journal: %s", entry)
		}
	}
}

// Judges report side by side, each named by its agent instance: each keeps its
// own verdict, a judge's new verdict replaces only its own, and the
// orchestrator reads every current one.
func TestEachJudgeKeepsItsOwnVerdict(t *testing.T) {
	r := newVerdictRig(t)
	other := bind(t, r.f, "judge-b", "u", "verify")
	rev, hash := r.staged.Revision, r.staged.DeltaHash
	if err := r.f.Verify(r.verifier, r.author, "a1", rev, hash, false, "misses the edge case"); err != nil {
		t.Fatal(err)
	}
	if err := r.f.Verify(other, r.author, "b1", rev, hash, true, ""); err != nil {
		t.Fatal(err)
	}
	reported := func() map[vfs.AgentID]vfs.VerdictSummary {
		for _, claim := range r.f.OwnershipClaims(testSession) {
			if claim.Key == r.author {
				byJudge := map[vfs.AgentID]vfs.VerdictSummary{}
				for _, v := range claim.Verdicts {
					byJudge[v.VerifierKey] = v
				}
				return byJudge
			}
		}
		t.Fatal("author claim not listed")
		return nil
	}
	got := reported()
	if len(got) != 2 || got["judge"].Pass || got["judge"].Finding != "misses the edge case" || !got["judge-b"].Pass {
		t.Fatalf("verdicts = %+v; want judge A failing with its finding and judge B passing, side by side", got)
	}
	if err := r.f.Verify(other, r.author, "b2", rev, hash, false, "also fails"); err != nil {
		t.Fatal(err)
	}
	got = reported()
	if len(got) != 2 || got["judge"].Finding != "misses the edge case" || got["judge-b"].Pass {
		t.Fatalf("verdicts = %+v; want only judge B's verdict replaced", got)
	}
	err := r.f.ConsolidateCheckpoint(r.author, "cp", rev, false)
	if !errors.Is(err, vfs.ErrFailingVerdict) || !strings.Contains(err.Error(), "misses the edge case") || !strings.Contains(err.Error(), "also fails") {
		t.Fatalf("ConsolidateCheckpoint() = %v; want every failing finding listed", err)
	}
	if r.f.InspectDelta(r.author).Revision != rev {
		t.Fatal("a verdict or its refusal changed the staged work")
	}
}

// A passing verdict from one judge never hides another judge's failure, and a
// new change to the work leaves every earlier verdict stale.
func TestVerdictsNeverHideEachOtherAndGoStaleTogether(t *testing.T) {
	r := newVerdictRig(t)
	other := bind(t, r.f, "judge-b", "u", "verify")
	rev, hash := r.staged.Revision, r.staged.DeltaHash
	if err := r.f.Verify(other, r.author, "b1", rev, hash, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := r.f.Verify(r.verifier, r.author, "a1", rev, hash, false, "fails"); err != nil {
		t.Fatal(err)
	}
	if err := r.f.ConsolidateCheckpoint(r.author, "cp", rev, false); !errors.Is(err, vfs.ErrFailingVerdict) {
		t.Fatalf("ConsolidateCheckpoint() = %v; a pass must not hide the other judge's failure", err)
	}
	next := apply(t, r.f, applyCase{r.author, "edit", rev, vfs.OpPatch, "a.go", "v2"})
	if err := r.f.ConsolidateCheckpoint(r.author, "cp", next.Revision, false); err != nil {
		t.Fatalf("ConsolidateCheckpoint() after a change = %v; earlier verdicts are stale", err)
	}
}

func TestConsolidateCheckpointRefusals(t *testing.T) {
	r := newVerdictRig(t)
	rev := r.staged.Revision
	for name, tc := range map[string]struct {
		key        vfs.BindingKey
		checkpoint string
		revision   uint64
		want       error
	}{
		"unknown key":           {"ghost", "cp", rev, vfs.ErrIdentity},
		"stale revision":        {r.author, "cp", rev + 1, vfs.ErrStaleRevision},
		"binding without delta": {r.verifier, "cp", 0, vfs.ErrNothingStaged},
	} {
		refused(t, name+": ConsolidateCheckpoint()", r.f.ConsolidateCheckpoint(tc.key, tc.checkpoint, tc.revision, false), tc.want)
	}
}

// Without a gate, ordinary delegated work consolidates on its ownership and
// revision alone; the claim is released and a blank label is accepted.
func TestConsolidateCheckpointWithoutAGate(t *testing.T) {
	r := newVerdictRig(t)
	if err := r.f.ConsolidateCheckpoint(r.author, "  ", r.staged.Revision, false); err != nil {
		t.Fatalf("authorized consolidation without a gate and with a blank label = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(r.root, "a.go")); err != nil || string(data) != "v1" {
		t.Fatalf("consolidated file = %q, %v", data, err)
	}
	if claim, ok := claimOf(r.f, r.author); ok && len(claim.Scope) != 0 {
		t.Fatal("consolidation retained the author's ownership")
	}
	refused(t, "consolidating again", r.f.ConsolidateCheckpoint(r.author, "again", r.staged.Revision, false), vfs.ErrNothingStaged)
}

func TestAssignScopeAcrossRoots(t *testing.T) {
	// crossRoot leaves "old-unit" holding staged work and an unused path in an
	// earlier root, next to a peer in the same root and a claim in the new one,
	// then reopens the store from disk.
	type rig struct {
		f               *vfs.FS
		old, peer, same vfs.BindingKey
		next            vfs.Identity
	}
	crossRoot := func(t *testing.T) rig {
		f, root, state := newStore(t)
		old := bind(t, f, "old", "old-unit", "dev", "index.html", "extra.html")
		apply(t, f, applyCase{old, "create", 0, vfs.OpCreate, "index.html", "previous"})
		peer := bind(t, f, "peer", "peer-unit", "dev", "peer.html")
		same, err := f.AssignScope(vfs.Identity{SessionID: "new-root", WorkUnitID: "same-unit", AgentID: "same", Specialist: "dev"}, []string{"same.html"})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := vfs.Open(root, state)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reopened.Close() })
		return rig{reopened, old, peer, same, vfs.Identity{SessionID: "new-root", WorkUnitID: "new-unit", AgentID: "new", Specialist: "dev"}}
	}

	for name, tc := range map[string]struct {
		extra string
		want  error
	}{
		"invalid path":        {escapingPath, vfs.ErrInvalidPath},
		"same root collision": {"same.html", vfs.ErrCollision},
	} {
		t.Run(name, func(t *testing.T) {
			r := crossRoot(t)
			_, err := r.f.AssignScope(r.next, []string{"index.html", tc.extra})
			refused(t, "AssignScope()", err, tc.want)
			if claim, _ := claimOf(r.f, r.old); ownerOf(r.f, "index.html") != r.old || !claim.Staged || ownerOf(r.f, "extra.html") != r.old {
				t.Fatal("refusal discarded old claim")
			}
		})
	}

	t.Run("continue", func(t *testing.T) {
		r := crossRoot(t)
		reassign(t, r.f, r.next, r.old, "index.html")
		if content, _ := stagedContent(r.f, r.old, "index.html"); content != "previous" {
			t.Fatal("continuation lost staging")
		}
	})
}

// TestWorkspaceLocalStoreIsPrivate checks that the workspace-local store is created
// private (0700), cannot be claimed as workspace content, and imports no claims from
// a store kept elsewhere.
func TestWorkspaceLocalStoreIsPrivate(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	global := filepath.Join(home, ".local", "share", "takt-ai", "vfs", "old-store")
	previous, err := vfs.Open(root, global)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := previous.AssignScope(ident("old", "old", "dev"), []string{"index.html"}); err != nil {
		t.Fatal(err)
	}
	if err := previous.Close(); err != nil {
		t.Fatal(err)
	}
	stateRoot := t.TempDir()
	t.Setenv(model.EnvStateDir, stateRoot)
	if _, err := vfs.Open(root, filepath.Join(root, ".takt-ai", "vfs")); err == nil || !strings.Contains(err.Error(), "outside workspace") {
		t.Fatalf("vfs.Open inside workspace = %v; want outside workspace error", err)
	}
	state := filepath.Join(stateRoot, "local", "vfs")
	f, err := vfs.Open(root, state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for _, path := range []string{".takt-ai/vfs/state.db", ".takt-ai/other", ".TAKT-AI/vfs/new", ".takt-outbox/asset.png", ".TAKT-OUTBOX/asset.png"} {
		_, err := f.AssignScope(ident("a", "u", "dev"), []string{path})
		refused(t, "private path "+path, err, vfs.ErrInvalidPath)
	}
	info, err := os.Stat(state)
	if err != nil || info.Mode().Perm() != privateStoreMode {
		t.Fatalf("private store: %v %v", info, err)
	}
	if len(f.OwnershipClaims(testSession)) != 0 {
		t.Fatal("new local store imported claims")
	}
}

func TestOpenAcceptsGlobCharactersInPaths(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws[1]?*")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(base, "state?root[0]*")
	t.Setenv(model.EnvStateDir, stateRoot)
	state := filepath.Join(stateRoot, "vfs?dir[2]*")
	f, err := vfs.Open(ws, state)
	if err != nil {
		t.Fatalf("vfs.Open with glob characters = %v", err)
	}
	defer func() { _ = f.Close() }()
	c, key := delegate(t, f, state, testSession, "dev", "unit", "hello.txt")
	if _, err := f.Apply(vfs.Operation{Key: key, CallID: "c1", Action: vfs.OpCreate, Path: "hello.txt", Content: []byte("ok")}); err != nil {
		t.Fatal(err)
	}
	if got := readAs(t, f, c, "read", "hello.txt", ""); string(got.Content) != "ok" {
		t.Fatalf("read = %q, want ok", got.Content)
	}
}

// An admitted retry must adopt its own gate, even when the previous launch
// ended before adopting its assignment.
func TestVerifierRetryReplacesUnadoptedGate(t *testing.T) {
	f, _, _ := newStore(t)
	author := bind(t, f, "dev", "writer", "dev", "a.go")
	identity := vfs.Identity{SessionID: testSession, WorkUnitID: "review", AttemptID: "1", AgentID: "verify", Specialist: "verify"}
	old, err := f.AssignVerifier(identity, author)
	if err != nil {
		t.Fatal(err)
	}
	identity.AttemptID = "2"
	fresh, err := f.AssignVerifier(identity, author)
	if err != nil {
		t.Fatal(err)
	}
	if previous, _ := f.BindingIdentity(old); previous.Prelaunch {
		t.Fatal("previous gate remained pending")
	}
	identity.GateAuthorKey = author
	adopted, err := f.Bind(identity, nil)
	if err != nil || adopted != fresh {
		t.Fatalf("retry adopted %q, %v; want %q", adopted, err, fresh)
	}
}

// A memory invariant pins itself: its version needs no workspace document, and
// changes with the entries declared and their precedence order.
func TestMemoryInvariantsVersion(t *testing.T) {
	versionOf := func(set ...int64) string {
		t.Helper()
		f, _, _ := newStore(t)
		set2 := make(vfs.InvariantSet, 0, len(set))
		for _, id := range set {
			set2 = append(set2, vfs.MemoryInvariant(id))
		}
		key, err := f.Bind(vfs.Identity{SessionID: testSession, WorkUnitID: "u", AttemptID: "1", AgentID: "author", Specialist: "dev", Invariants: set2}, []string{"a.go"})
		if err != nil {
			t.Fatal(err)
		}
		identity, _ := f.BindingIdentity(key)
		return identity.InvariantsHash
	}
	base := versionOf(7, 8)
	if again := versionOf(7, 8); again != base {
		t.Errorf("the same entries gave versions %q and %q", base, again)
	}
	for name, other := range map[string]string{
		"another entry": versionOf(7, 9),
		"reordered":     versionOf(8, 7),
		"fewer entries": versionOf(7),
		"none":          versionOf(),
	} {
		if other == base {
			t.Errorf("%s kept version %q", name, base)
		}
	}
}

// An invariant that names no memory entry is refused at binding instead of
// being pinned as if it were one.
func TestMalformedMemoryInvariantIsRefused(t *testing.T) {
	for _, invariant := range []string{"takt_memory:", "takt_memory:abc", "takt_memory:0", "takt_memory:-3"} {
		f, _, _ := newStore(t)
		_, err := f.Bind(vfs.Identity{SessionID: testSession, WorkUnitID: "u", AttemptID: "1", AgentID: "author", Specialist: "dev", Invariants: vfs.InvariantSet{invariant}}, []string{"a.go"})
		if !errors.Is(err, vfs.ErrIdentity) {
			t.Errorf("Bind with %q error = %v, want ErrIdentity", invariant, err)
		}
	}
}

// A gate in a unit of its own, declaring nothing, is judged against the
// invariants its author was issued, so its verdict governs the author's work.
func TestVerifierGateInheritsTheAuthorsMemoryInvariants(t *testing.T) {
	f, _, _ := newStore(t)
	set := vfs.InvariantSet{vfs.MemoryInvariant(7), vfs.MemoryInvariant(8)}
	author, err := f.Bind(vfs.Identity{SessionID: testSession, WorkUnitID: "impl", AttemptID: "1", AgentID: "author", Specialist: "dev", Invariants: set}, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	staged := apply(t, f, applyCase{author, "create", 0, vfs.OpCreate, "a.go", "v1"})
	gate, err := f.AssignVerifier(ident("judge", "verify-impl", "verify"), author)
	if err != nil {
		t.Fatalf("AssignVerifier() = %v; a gate declaring no invariants must take its author's", err)
	}
	judged, _ := f.BindingIdentity(gate)
	authored, _ := f.BindingIdentity(author)
	if judged.InvariantsHash != authored.InvariantsHash {
		t.Fatalf("gate version %q; want the author's %q", judged.InvariantsHash, authored.InvariantsHash)
	}
	if err := f.Verify(gate, author, "v1", staged.Revision, staged.DeltaHash, true, ""); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	if err := f.ConsolidateCheckpoint(author, "cp", staged.Revision, false); err != nil {
		t.Fatalf("ConsolidateCheckpoint() = %v; the verdict was judged against the author's invariants", err)
	}
}

// rejudge re-delegates judge over author as a later attempt of unit and adopts
// the gate it is issued, as the plugin does when the verifier starts.
func rejudge(t *testing.T, f *vfs.FS, judge, unit, attempt string, author vfs.BindingKey) vfs.BindingKey {
	t.Helper()
	identity := vfs.Identity{SessionID: testSession, WorkUnitID: unit, AttemptID: attempt, AgentID: vfs.AgentID(judge), Specialist: "verify"}
	gate, err := f.AssignVerifier(identity, author)
	if err != nil {
		t.Fatal(err)
	}
	identity.GateAuthorKey = author
	if adopted, err := f.Bind(identity, nil); err != nil || adopted != gate {
		t.Fatalf("adopt = %q, %v; want %q", adopted, err, gate)
	}
	return gate
}

// A judge delegated again over unchanged work speaks with its latest verdict
// only: the failure it withdrew neither asks for acceptance nor is listed.
func TestARetriedJudgeReplacesItsOwnVerdict(t *testing.T) {
	r := newVerdictRig(t)
	rev, hash := r.staged.Revision, r.staged.DeltaHash
	if err := r.f.Verify(r.verifier, r.author, "first", rev, hash, false, "wrong"); err != nil {
		t.Fatal(err)
	}
	gate := rejudge(t, r.f, "judge", "u", "2", r.author)
	if err := r.f.Verify(gate, r.author, "second", rev, hash, true, ""); err != nil {
		t.Fatal(err)
	}
	claim, _ := claimOf(r.f, r.author)
	if len(claim.Verdicts) != 1 || claim.Verdicts[0].VerifierKey != "judge" || !claim.Verdicts[0].Pass {
		t.Fatalf("verdicts = %+v; want only the judge's latest, passing", claim.Verdicts)
	}
	if err := r.f.ConsolidateCheckpoint(r.author, "cp", rev, false); err != nil {
		t.Fatalf("ConsolidateCheckpoint() = %v; the judge withdrew its failure", err)
	}
}

// A gate a later delegation of the same judge replaced no longer judges, even
// one already adopted by a run that is still going, and is no longer listed.
func TestASupersededGateNoLongerJudges(t *testing.T) {
	r := newVerdictRig(t)
	rev, hash := r.staged.Revision, r.staged.DeltaHash
	gate := rejudge(t, r.f, "judge", "u", "2", r.author)
	err := r.f.Verify(r.verifier, r.author, "late", rev, hash, false, "stale run")
	if !errors.Is(err, vfs.ErrIdentity) || !strings.Contains(err.Error(), "replaced") {
		t.Fatalf("Verify() through the replaced gate = %v; want ErrIdentity naming the replacement", err)
	}
	if _, listed := claimOf(r.f, r.verifier); listed {
		t.Fatal("the replaced gate is still listed as a claim")
	}
	if _, listed := claimOf(r.f, gate); !listed {
		t.Fatal("the current gate is not listed")
	}
	if err := r.f.Verify(gate, r.author, "current", rev, hash, true, ""); err != nil {
		t.Fatalf("Verify() through the current gate = %v", err)
	}
}

// An author whose specialist ended before binding is delegated again: the
// admitted attempt adopts the assignment the earlier one left pending, with
// its key and scope, instead of being refused.
func TestARetriedAuthorAdoptsTheAssignmentItsEarlierAttemptLeft(t *testing.T) {
	f, _, _ := newStore(t)
	assigned := ident("dev", "u", "dev")
	key, err := f.AssignScope(assigned, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	retry := assigned
	retry.AttemptID = "2"
	adopted, err := f.Bind(retry, []string{"a.go"})
	if err != nil || adopted != key {
		t.Fatalf("Bind() of attempt 2 = %q, %v; want the pending assignment %q", adopted, err, key)
	}
	if bound, _ := f.BindingIdentity(key); bound.AttemptID != "2" || bound.Prelaunch {
		t.Fatalf("adopted binding = %+v; want attempt 2, adopted", bound)
	}
}

// A refused verdict does not spend its call: the same call attaches it once
// its cause is gone, and only then is a replay refused.
func TestARefusedVerdictCanBeAttachedAgainUnderItsCall(t *testing.T) {
	r := newVerdictRig(t)
	rev, hash := r.staged.Revision, r.staged.DeltaHash
	if err := r.f.Verify(r.verifier, r.author, "verdict", rev+1, hash, true, ""); !errors.Is(err, vfs.ErrInvalidVerdict) {
		t.Fatalf("Verify() at a wrong revision = %v; want ErrInvalidVerdict", err)
	}
	if err := r.f.Verify(r.verifier, r.author, "verdict", rev, hash, true, ""); err != nil {
		t.Fatalf("Verify() again under the same call = %v", err)
	}
	if err := r.f.Verify(r.verifier, r.author, "verdict", rev, hash, true, ""); !errors.Is(err, vfs.ErrDuplicateCall) {
		t.Fatalf("Verify() replay = %v; want ErrDuplicateCall", err)
	}
}

// A verdict's journal entry carries the revision of the author's work it
// judged, not the empty gate's own.
func TestAVerdictIsJournaledAtTheAuthorsRevision(t *testing.T) {
	r := newVerdictRig(t)
	next := apply(t, r.f, applyCase{r.author, "edit", r.staged.Revision, vfs.OpPatch, "a.go", "v2"})
	if err := r.f.Verify(r.verifier, r.author, "judged", next.Revision, next.DeltaHash, true, ""); err != nil {
		t.Fatal(err)
	}
	for _, e := range r.f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		if e.Operation == "verdict" && e.Revision != next.Revision {
			t.Fatalf("verdict journaled at revision %d; want the author's %d", e.Revision, next.Revision)
		}
	}
}

// A coordinator retrying its own step finds the gate it already reserved and
// nobody adopted yet; a second AssignVerifier for that judge stays refused.
func TestAPendingGateIsFoundAgain(t *testing.T) {
	f, _, _ := newStore(t)
	author := bind(t, f, "dev", "writer", "dev", "a.go")
	identity := vfs.Identity{SessionID: testSession, WorkUnitID: "writer/verify", AgentID: "verify", Specialist: "verify"}
	if _, found := f.PendingGate(identity, author); found {
		t.Fatal("a gate was found before any was reserved")
	}
	first, err := f.AssignVerifier(identity, author)
	if err != nil {
		t.Fatal(err)
	}
	if again, found := f.PendingGate(identity, author); !found || again != first {
		t.Fatalf("PendingGate() = %q, %v; want the reserved gate %q", again, found, first)
	}
	adopted := identity
	adopted.GateAuthorKey = author
	if _, err := f.Bind(adopted, nil); err != nil {
		t.Fatal(err)
	}
	if _, found := f.PendingGate(identity, author); found {
		t.Fatal("an adopted gate is still offered as pending")
	}
}

// An agent meeting its own earlier claim on its unit is told to continue that
// work, and no collision between agents is recorded.
func TestOwnEarlierClaimIsNoCollision(t *testing.T) {
	f, _, _ := newStore(t)
	first := vfs.Identity{SessionID: testSession, WorkUnitID: "u", AttemptID: "1", AgentID: "dev", Specialist: "dev"}
	if _, err := f.Bind(first, []string{"a.go"}); err != nil {
		t.Fatal(err)
	}
	collisions := 0
	f.OnCollision(func(vfs.CollisionEvent) { collisions++ })
	retry := first
	retry.AttemptID = "2"
	if _, err := f.Bind(retry, []string{"a.go"}); !errors.Is(err, vfs.ErrCollision) || !strings.Contains(err.Error(), "author_key") {
		t.Fatalf("Bind() over its own earlier claim = %v; want ErrCollision naming the author_key remedy", err)
	}
	other := vfs.Identity{SessionID: testSession, WorkUnitID: "other", AttemptID: "1", AgentID: "fix", Specialist: "fix"}
	if _, err := f.Bind(other, []string{"a.go"}); !errors.Is(err, vfs.ErrCollision) {
		t.Fatalf("Bind() by another agent = %v; want ErrCollision", err)
	}
	if collisions != 1 {
		t.Fatalf("collisions recorded = %d; want only the one between agents", collisions)
	}
}
