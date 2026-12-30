package vfs_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

func TestNativeInspectionReservesOnlyItsScopeDurably(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "tests"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tests", "a.go"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests/a.go")
	for _, tool := range []string{"read", "grep", "glob"} {
		t.Run(tool, func(t *testing.T) {
			resource := "tests"
			if tool == "read" {
				resource = "tests/a.go"
			}
			if err := f.StartNativeInspection(author, tool, tool, resource); err != nil {
				t.Fatal(err)
			}
			conflictPath := "tests/new.go"
			if tool == "read" {
				conflictPath = "tests/a.go"
			}
			if _, err := f.AssignScope(ident("dev", "blocked-"+tool, "dev"), []string{conflictPath}); err == nil {
				t.Fatal("intersecting claim admitted")
			}
			if _, err := f.AssignScope(ident("dev", "disjoint-"+tool, "dev"), []string{"src/" + tool + ".go"}); err != nil {
				t.Fatal(err)
			}
			if err := f.ReleaseShell(author, tool); err == nil {
				t.Fatal("shell released native reservation")
			}
			if err := f.EndNativeInspection(author, tool); err != nil {
				t.Fatal(err)
			}
			if err := f.EndNativeInspection(author, tool); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := f.StartNativeInspection(author, "persist", "read", "tests/a.go"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := vfs.Open(root, state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := reopened.CancelPreparedDelegation(testSession, "tests", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.AssignScope(ident("dev", "blocked", "dev"), []string{"tests/a.go"}); err == nil {
		t.Fatal("restart released reservation")
	}
	if err := reopened.EndNativeInspection(author, "persist"); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.AssignScope(ident("dev", "unblocked", "dev"), []string{"another.go"}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeInspectionScopesAndAliases(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "impl.go"), []byte("native"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _ = delegate(t, f, state, testSession, "dev", "impl", "src/impl.go")
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ tool, path string }{
		{"read", "src/impl.go"}, {"read", "src"}, {"read", filepath.Join(alias, "src", "impl.go")},
		{"grep", "src"}, {"glob", ""}, {"codegraph_explore", "tests"},
	} {
		if err := f.StartNativeInspection(author, "denied", tt.tool, tt.path); err == nil {
			t.Fatalf("allowed %s %s", tt.tool, tt.path)
		}
	}
	for _, agent := range []vfs.AgentID{"verify", "qa", vfs.OrchestratorInstance} {
		if err := f.StartNativeInspection(vfs.Caller{Agent: agent}, "native", "read", "src"); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.StartNativeInspection(author, "own", "read", "tests.go"); err != nil {
		t.Fatal(err)
	}
	if err := f.EndNativeInspection(author, "own"); err != nil {
		t.Fatal(err)
	}
}

func TestNativeInspectionRefusesSecretsAndNonCanonicalPaths(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	if err := os.MkdirAll(filepath.Join(fakeHome, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".ssh", "id_rsa"), []byte("key"), 0600); err != nil {
		t.Fatal(err)
	}
	f, root, state := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "secrets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secrets", "deploy.key"), []byte(syntheticGitHubToken()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs", "settings.env.d"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "settings.env.d", "readme.md"), []byte("guide\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "settings.env.d", ".env.local"), []byte(syntheticGitHubToken()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs", ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	for _, tt := range []struct {
		tool, path string
		want       error
	}{
		{"grep", "~/.ssh", vfs.ErrScopeDenied},
		{"read", "~/.ssh/id_rsa", vfs.ErrScopeDenied},
		{"read", "secrets/deploy.key", vfs.ErrScopeDenied},
		{"read", "docs/settings.env.d/.env.local", vfs.ErrScopeDenied},
		{"grep", "docs/.ssh", vfs.ErrScopeDenied},
		{"read", ".takt-ai/shell-0123456789abcdef/projection/tests.go", vfs.ErrScopeDenied},
		{"grep", ".takt-ai", vfs.ErrScopeDenied},
		{"read", "cafe\u0301.go", vfs.ErrInvalidPath},
	} {
		if err := f.StartNativeInspection(author, "secret", tt.tool, tt.path); !errors.Is(err, tt.want) {
			t.Fatalf("%s %q = %v, want %v", tt.tool, tt.path, err, tt.want)
		}
	}
	for _, tt := range []struct{ call, tool, path string }{
		{"env-dir-grep", "grep", "docs/settings.env.d"},
		{"env-dir-glob", "glob", "docs/settings.env.d"},
		{"env-dir-read", "read", "docs/settings.env.d/readme.md"},
	} {
		if err := f.StartNativeInspection(author, tt.call, tt.tool, tt.path); err != nil {
			t.Fatalf("%s %q = %v, want nil", tt.tool, tt.path, err)
		}
		if err := f.EndNativeInspection(author, tt.call); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCodeGraphShellInspectionBlocksConcurrentClaims(t *testing.T) {
	f, _, state := newStore(t)
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	plan, err := f.PrepareShell(author, "graph", "codegraph explore src")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ContinueShell(author, "graph", "start"); err != nil {
		t.Fatal(err)
	}
	calls := f.NativeInspections()
	if len(calls) != 1 || calls[0].CallID != "graph" || calls[0].ToolCallID != "" {
		t.Fatalf("call registry = %+v", calls)
	}
	if _, err := f.AssignScope(ident("dev", "new", "dev"), []string{"src/new.go"}); err == nil {
		t.Fatal("CodeGraph workspace reservation did not defer claim")
	}
	if _, err := f.CompleteShell(author, "graph"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AssignScope(ident("dev", "new2", "dev"), []string{"src/new.go"}); err != nil {
		t.Fatal(err)
	}
	_ = plan
}

func TestCodeGraphShellInspectionEndsWithShellRelease(t *testing.T) {
	f, _, state := newStore(t)
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	if _, err := f.PrepareShell(author, "graph-2", "codegraph explore src"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ContinueShell(author, "graph-2", "start"); err != nil {
		t.Fatal(err)
	}
	if err := f.ReleaseShell(author, "graph-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AssignScope(ident("dev", "new", "dev"), []string{"src/other.go"}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeInspectionRefusesUnidentifiedOrRepeatedCalls(t *testing.T) {
	f, _, state := newStore(t)
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	for _, tt := range []struct {
		call, tool string
		want       error
	}{
		{"", "read", vfs.ErrIdentity},
		{"write", "write", vfs.ErrIdentity},
	} {
		if err := f.StartNativeInspection(author, tt.call, tt.tool, "tests.go"); !errors.Is(err, tt.want) {
			t.Fatalf("call %q tool %q = %v, want %v", tt.call, tt.tool, err, tt.want)
		}
	}
	if err := f.StartNativeInspection(author, "once", "read", "tests.go"); err != nil {
		t.Fatal(err)
	}
	if err := f.StartNativeInspection(author, "once", "read", "tests.go"); !errors.Is(err, vfs.ErrDuplicateCall) {
		t.Fatalf("repeated call = %v, want ErrDuplicateCall", err)
	}
	// Only the caller that reserved a call releases it.
	impostor := author
	impostor.Agent = "dev"
	if err := f.EndNativeInspection(impostor, "once"); !errors.Is(err, vfs.ErrIdentity) {
		t.Fatalf("foreign release = %v, want ErrIdentity", err)
	}
	if err := f.EndNativeInspection(author, "once"); err != nil {
		t.Fatal(err)
	}
	// A read with no path conservatively reserves the whole workspace.
	if err := f.StartNativeInspection(author, "unrooted", "read", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AssignScope(ident("dev", "under-unrooted", "dev"), []string{"lib/any.go"}); err == nil {
		t.Fatal("a pathless read left the workspace claimable")
	}
	if err := f.EndNativeInspection(author, "unrooted"); err != nil {
		t.Fatal(err)
	}
	// A path outside the workspace reserves nothing in it.
	outside := filepath.Join(t.TempDir(), "notes.txt")
	if err := f.StartNativeInspection(author, "outside", "read", outside); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AssignScope(ident("dev", "after-outside", "dev"), []string{"src/any.go"}); err != nil {
		t.Fatalf("an outside read blocked a workspace claim: %v", err)
	}
}

func TestCodeGraphShellQueryDefersWhileForeignAuthorsHoldFiles(t *testing.T) {
	f, _, state := newStore(t)
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	// An ordinary shell call is not a native inspection.
	if _, err := f.PrepareShell(author, "plain", "ls", "host-plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PrepareShell(author, "graph", "codegraph explore src", "host-graph"); err != nil {
		t.Fatal(err)
	}
	calls := f.NativeInspections()
	if len(calls) != 1 || calls[0].CallID != "graph" || calls[0].ToolCallID != "host-graph" {
		t.Fatalf("call registry = %+v; want only the CodeGraph query under its host call id", calls)
	}
	_, _ = delegate(t, f, state, testSession, "dev", "impl", "src/impl.go")
	if _, err := f.PrepareShell(author, "graph-2", "codegraph explore src"); !errors.Is(err, vfs.ErrScopeDenied) {
		t.Fatalf("query beside a foreign claim = %v, want ErrScopeDenied", err)
	}
}

// TestVFSPathsRefuseSecrets checks that secret-named paths cannot be claimed,
// while templates and non-secret files with historically blocked names stay claimable.
func TestVFSPathsRefuseSecrets(t *testing.T) {
	f, root, _ := newStore(t)
	preexisting := map[string]string{
		".env":             syntheticGitHubToken(),
		"cmd/.env.local":   syntheticGitHubToken(),
		"deploy/tls.key":   syntheticPrivateKey(),
		"secrets/prod.key": syntheticGitHubToken(),
		// A template name does not reopen a file inside a credential store.
		"repo/.aws/token.env.example": syntheticGitHubToken(),
	}
	for rel, content := range preexisting {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for rel := range preexisting {
		_, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "u", AgentID: "dev", Specialist: "dev"}, []string{rel})
		if !errors.Is(err, vfs.ErrScopeDenied) {
			t.Errorf("AssignScope(%q) = %v, want %v", rel, err, vfs.ErrScopeDenied)
		}
	}
	// Templates and non-secret files stay claimable.
	for i, rel := range []string{".env.example", "config.env.example", "certifi/cacert.pem", "credentials.json"} {
		unit := "allowed-" + string(rune('a'+i))
		if _, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: unit, AgentID: "dev", Specialist: "dev"}, []string{rel}); err != nil {
			t.Errorf("AssignScope(%q) = %v, want nil", rel, err)
		}
	}
}

func TestGuardNativeEditForOutboxAndClaims(t *testing.T) {
	f, root, state := newStore(t)
	dev, _ := delegate(t, f, state, testSession, "dev", "unit", "src/app.go")
	if err := os.MkdirAll(filepath.Join(root, ".takt-outbox"), 0o700); err != nil {
		t.Fatal(err)
	}
	// VFS authors cannot use native edit anywhere, including inside .takt-outbox/.
	for _, denied := range []string{
		"",
		"~",
		".takt-outbox",
		".takt-outbox/hero.png",
		filepath.Join(root, ".takt-outbox", "sub", "clip.mp4"),
		".TAKT-OUTBOX/hero.png",
		"src/app.go",
		"README.md",
		".takt-outbox/../src/app.go",
		".takt-outbox/.env",
	} {
		err := f.GuardNativeEditFor(dev, []string{denied})
		if err == nil || !strings.Contains(err.Error(), "vfs_write/vfs_delete") || !strings.Contains(err.Error(), ".takt-outbox/") {
			t.Errorf("GuardNativeEditFor(dev, %q) = %v; want actionable refusal", denied, err)
		}
	}
	// Orchestrator keeps native edit on unclaimed paths (including .takt-outbox/) and remains blocked on claimed paths.
	orch := orchestrator(testSession)
	for _, allowed := range []string{"README.md", ".takt-outbox/hero.png"} {
		if err := f.GuardNativeEditFor(orch, []string{allowed}); err != nil {
			t.Errorf("GuardNativeEditFor(orch, %q) = %v; want nil", allowed, err)
		}
	}
	if err := f.GuardNativeEditFor(orch, []string{"src/app.go"}); err == nil {
		t.Error("GuardNativeEditFor(orch, claimed) = nil; want refusal")
	}
	// Native inspection can still read .takt-outbox/ assets for review/verification.
	if err := os.WriteFile(filepath.Join(root, ".takt-outbox", "hero.png"), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.StartNativeInspection(dev, "read-outbox", "read", ".takt-outbox/hero.png"); err != nil {
		t.Errorf("StartNativeInspection(read .takt-outbox/hero.png) = %v; want nil", err)
	}
}

func TestCodeGraphNativeInspectionReportsScopeDeniedPrompt(t *testing.T) {
	f, _, state := newStore(t)
	_, _ = delegate(t, f, state, testSession, "dev", "impl", "src/impl.go")
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	err := f.StartNativeInspection(author, "cg-collide", "codegraph_explore", "")
	if !errors.Is(err, vfs.ErrScopeDenied) {
		t.Fatalf("StartNativeInspection(codegraph_explore) = %v; want ErrScopeDenied", err)
	}
	if !strings.Contains(err.Error(), "local code query has no verifiable scope") {
		t.Fatalf("StartNativeInspection(codegraph_explore) error = %q; want unscoped code query guidance", err.Error())
	}
}
