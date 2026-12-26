package vfs_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

// setCycle stores a maintenance state with an active cycle, or none when
// cycle is empty.
func setCycle(t *testing.T, f *vfs.FS, cycle, phase string) {
	t.Helper()
	raw := `{}`
	if cycle != "" {
		raw = fmt.Sprintf(`{"cycle":{"plan":{"cycle_id":%q},"phase":%q}}`, cycle, phase)
	}
	if err := f.SetMaintenance([]byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenanceCycleNeverHoldsOrdinaryBinding(t *testing.T) {
	f, _ := openFS(t)
	setCycle(t, f, "c1", "baseline")
	if _, err := f.Bind(vfs.Identity{SessionID: "s", WorkUnitID: "wu", AttemptID: "1", AgentID: "dev", Specialist: "dev"}, []string{"a.go"}); err != nil {
		t.Fatalf("ordinary bind during a cycle = %v; want allowed", err)
	}
}

func TestMaintenanceGuardRejectsCorruptState(t *testing.T) {
	f, _, state := newStore(t)
	c, _ := delegate(t, f, state, testSession, "dev", "wu", "a.go")
	if err := f.SetMaintenance([]byte(`{"cycle":"invalid"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Operate(c, vfs.CallerOperation{CallID: "w", Action: vfs.OpCreate, Path: "a.go", Content: []byte("x")}); err == nil {
		t.Fatal("write over corrupt maintenance state = nil; want fail-closed")
	}
}

func TestMaintenanceGuardLeavesOrdinaryWorkAlone(t *testing.T) {
	f, _, state := newStore(t)
	c, _ := delegate(t, f, state, testSession, "dev", "wu", "a.go")
	setCycle(t, f, "c1", "baseline")
	if _, err := f.Operate(c, vfs.CallerOperation{CallID: "w", Action: vfs.OpCreate, Path: "a.go", Content: []byte("x")}); err != nil {
		t.Fatalf("ordinary write during a cycle = %v; want allowed", err)
	}
}

// cycleLanes prepares cycle c1's collector over in.go and its verifier gate,
// each held by the host session of its admitted delegation.
func cycleLanes(t *testing.T, f *vfs.FS, state string) (collector, verifier vfs.Caller, author vfs.BindingKey) {
	t.Helper()
	lane := func(agent, unit string) vfs.Identity {
		identity := laneIdentity(agent, unit, "1")
		identity.HostSession = hostOf(agent, unit)
		return identity
	}
	author, _, err := f.PrepareMaintenance(lane("simplify", "c1"), lane("verify", "c1/verify"), []string{"in.go"})
	if err != nil {
		t.Fatal(err)
	}
	ensureAdmitted(t, f, state, testSession, "c1", "simplify")
	ensureAdmitted(t, f, state, testSession, "c1/verify", "verify")
	verifier = callerOf(testSession, "verify", "c1/verify")
	if _, err := f.AdoptGates(verifier); err != nil {
		t.Fatal(err)
	}
	return callerOf(testSession, "simplify", "c1"), verifier, author
}

func TestMaintenanceGuardCycleRules(t *testing.T) {
	f, root, state := newStore(t)
	for _, name := range []string{"in.go", "elsewhere.go", "out.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("old"), newFileMode); err != nil {
			t.Fatal(err)
		}
	}
	collector, verifier, author := cycleLanes(t, f, state)
	setCycle(t, f, "c1", "collect")
	for continuation, closeCycle := range map[string]func() error{
		`gc coordinate --request with action "verdict"`: func() error { return f.VerifyAs(verifier, "v", author, true, "sound") },
		`"acceptance"`: func() error { _, err := f.ConsolidateAs(orchestrator(testSession), author, "", nil); return err },
	} {
		if err := closeCycle(); err == nil || !strings.Contains(err.Error(), continuation) {
			t.Fatalf("ordinary closure of a cycle change = %v; want refused naming %s", err, continuation)
		}
	}
	operate := func(call string, action vfs.OperationType, path string) error {
		_, err := f.Operate(collector, vfs.CallerOperation{CallID: call, Action: action, Path: path, Content: []byte("new")})
		return err
	}
	for _, tc := range []struct {
		name, phase string
		action      vfs.OperationType
		path        string
		ok          bool
	}{
		{"read context", "collect", vfs.OpRead, "elsewhere.go", true},
		{"patch authorized", "collect", vfs.OpPatch, "in.go", true},
		{"patch outside scope", "collect", vfs.OpPatch, "out.go", false},
		{"inspect baseline", "baseline", vfs.OpRead, "in.go", true},
		{"mutation outside collect", "baseline", vfs.OpPatch, "in.go", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setCycle(t, f, "c1", tc.phase)
			err := operate(tc.name, tc.action, tc.path)
			if tc.ok && err != nil || !tc.ok && (err == nil || !strings.HasPrefix(err.Error(), "gc:")) {
				t.Fatalf("operation = %v; want allowed %v", err, tc.ok)
			}
		})
	}
	setCycle(t, f, "other", "collect")
	if err := operate("foreign", vfs.OpRead, "in.go"); err == nil || !strings.HasPrefix(err.Error(), "gc:") {
		t.Fatalf("collector of a foreign cycle = %v; want refused by the guard", err)
	}
	setCycle(t, f, "", "")
	if err := operate("closed", vfs.OpRead, "in.go"); err == nil || !strings.HasPrefix(err.Error(), "gc:") {
		t.Fatalf("collector of a closed cycle = %v; want refused by the guard", err)
	}
}
