package vfs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

func TestAuthorNativeInspectionsRespectOwnershipAndNativeRoles(t *testing.T) {
	f, root, state := newStore(t)
	for _, path := range []string{"impl.go", "tests.go"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(path+" base"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	implementer, implKey := delegate(t, f, state, testSession, "dev", "impl", "impl.go")
	write(t, f, implementer, "write-impl", "impl.go", "implementation staged")
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	if err := f.StartNativeInspection(author, "foreign", "read", "impl.go"); err == nil {
		t.Fatal("foreign physical read admitted")
	}
	if err := f.StartNativeInspection(author, "own", "read", "tests.go"); err != nil {
		t.Fatal(err)
	}
	if err := f.EndNativeInspection(author, "own"); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []vfs.AgentID{"verify", "qa", "mutation", "quality", "explorer", vfs.OrchestratorInstance} {
		c := vfs.Caller{SessionID: testSession, HostSession: "native-" + string(agent), Agent: agent}
		if err := f.StartNativeInspection(c, "native-"+string(agent), "read", "impl.go"); err != nil {
			t.Fatalf("%s native read: %v", agent, err)
		}
		if len(f.NativeInspections()) != 0 {
			t.Fatalf("%s was isolated", agent)
		}
	}
	reviewer, _ := judge(t, f, state, testSession, "verify", "gate", implKey)
	if got := readAs(t, f, reviewer, "read-gate", "impl.go", implKey); string(got.Content) != "implementation staged" {
		t.Fatalf("gate read = %q", got.Content)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	if err := f.StartNativeInspection(author, "alias", "read", filepath.Join(alias, "impl.go")); err == nil {
		t.Fatal("workspace alias bypassed ownership")
	}
	if err := f.DiscardAs(orchestrator(testSession), implKey); err != nil {
		t.Fatal(err)
	}
	if err := f.StartNativeInspection(author, "released", "read", "impl.go"); err != nil {
		t.Fatalf("released read: %v", err)
	}
	if err := f.EndNativeInspection(author, "released"); err != nil {
		t.Fatal(err)
	}
}
