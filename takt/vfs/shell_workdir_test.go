package vfs_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

func writeTree(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, rel := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(rel+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// runIn runs command from workdir as c and settles the call.
func runIn(t *testing.T, f *vfs.FS, c vfs.Caller, id, command, workdir string) (stdout string, status int) {
	t.Helper()
	plan, err := f.PrepareShellIn(c, id, command, workdir)
	if err != nil {
		t.Fatalf("PrepareShellIn(%s, %q) = %v", id, workdir, err)
	}
	status, stdout, stderr, err := execPlan(t, plan)
	if err != nil {
		t.Fatalf("%s: exec = %v: %s", id, err, stderr)
	}
	if _, err := f.CompleteShell(c, id); err != nil {
		t.Fatalf("%s: CompleteShell = %v", id, err)
	}
	return strings.TrimSpace(stdout), status
}

// TestShellStartsInWorkdir covers the three shells a specialist can get, on
// the host and inside a sandbox: where a command starts never depends on it.
func TestShellStartsInWorkdir(t *testing.T) {
	for _, boundary := range []string{model.BoundaryHost, model.BoundarySandbox} {
		t.Run(boundary, func(t *testing.T) {
			t.Setenv(model.EnvBoundary, boundary)
			f, root, state := newStore(t)
			writeTree(t, root, "web/src/a.txt", "node_modules/pkg/index.js", "docs/.ssh/id_rsa", "plain.txt")
			nested := filepath.Join(root, "nested")
			if err := os.MkdirAll(nested, 0o700); err != nil {
				t.Fatal(err)
			}
			initGitWorkspace(t, nested)
			hostTemp := filepath.Join(os.TempDir(), model.OpenCodeTempDirName)
			if err := os.MkdirAll(hostTemp, 0o700); err != nil {
				t.Fatal(err)
			}

			author, key := delegate(t, f, state, testSession, "dev", "unit", "web/src/a.txt")
			callers := map[string]vfs.Caller{
				"staged":   author,
				"outbox":   {SessionID: testSession, HostSession: "analyst-host", Agent: "analyst"},
				"readonly": {SessionID: testSession, HostSession: testSession, Agent: vfs.OrchestratorInstance},
			}
			for name, c := range callers {
				for _, tc := range []struct{ id, workdir, command, want string }{
					{"relative", "web/src", "cat a.txt", "web/src/a.txt"},
					{"absolute", filepath.Join(root, "web", "src"), "cat a.txt", "web/src/a.txt"},
					{"root", ".", "cat plain.txt", "plain.txt"},
					{"dependency", "node_modules/pkg", "cat index.js", "node_modules/pkg/index.js"},
					{"host-temp", hostTemp, "pwd -P", canonical(t, hostTemp)},
					{"nested-git", "nested", "git log --format=%s -1", "init"},
				} {
					if got, status := runIn(t, f, c, name+tc.id, tc.command, tc.workdir); status != 0 || got != tc.want {
						t.Errorf("%s/%s = %q (%d); want %q", name, tc.id, got, status, tc.want)
					}
				}
				// pwd names a view the next call replaces; it stays usable.
				view, _ := runIn(t, f, c, name+"pwd", "pwd", "web")
				if got, status := runIn(t, f, c, name+"again", "cat src/a.txt", view); status != 0 || got != "web/src/a.txt" {
					t.Errorf("%s: workdir from an earlier pwd = %q (%d)", name, got, status)
				}
				for workdir, want := range map[string]error{"docs/.ssh": vfs.ErrScopeDenied, "missing": vfs.ErrInvalidPath, "plain.txt": vfs.ErrInvalidPath} {
					if _, err := f.PrepareShellIn(c, name+"no"+workdir, "pwd", workdir); !errors.Is(err, want) {
						t.Errorf("%s: PrepareShellIn(%q) = %v; want %v", name, workdir, err, want)
					} else if errors.Is(want, vfs.ErrInvalidPath) && !strings.Contains(err.Error(), "repeat the call without workdir") {
						t.Errorf("%s: refusal %q names no continuation", name, err)
					}
				}
			}

			// A code-index query runs in the author's unstaged shell.
			staged, _ := runIn(t, f, author, "beforeindex", "pwd", "web")
			plan, err := f.PrepareShellIn(author, "index", "codegraph status", staged)
			if err != nil || plan.Capture || plan.Cwd != filepath.Join(canonical(t, root), "web") {
				t.Errorf("codegraph from a staged pwd starts in %q (capture %v), %v", plan.Cwd, plan.Capture, err)
			}
			if _, err := f.CompleteShell(author, "index"); err != nil {
				t.Errorf("CompleteShell(index) = %v", err)
			}

			if _, status := runIn(t, f, author, "write", "printf new > a.txt", "web/src"); status != 0 {
				t.Fatalf("staged write status = %d", status)
			}
			if got, _ := stagedContent(f, key, "web/src/a.txt"); got != "new" {
				t.Errorf("staged content = %q; want new", got)
			}
		})
	}
}

// Starting outside the workspace opens nothing: a read there answers as it does
// by absolute path from the workspace, and writes stay denied.
func TestShellWorkdirGrantsNoAccess(t *testing.T) {
	f, root, state := newStore(t)
	writeTree(t, root, "a.txt")
	outside, err := os.MkdirTemp(filepath.Dir(root), "outside")
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, outside, "private.txt")
	author, _ := delegate(t, f, state, testSession, "dev", "unit", "a.txt")
	wantOut, wantStatus := runIn(t, f, author, "absolute", "cat '"+filepath.Join(outside, "private.txt")+"'", "")
	if got, status := runIn(t, f, author, "peek", "cat private.txt", outside); got != wantOut || status != wantStatus {
		t.Fatalf("read from outside = %q (%d); by absolute path = %q (%d)", got, status, wantOut, wantStatus)
	}
	if _, status := runIn(t, f, author, "plant", "echo x > planted.txt", outside); status == 0 {
		t.Fatal("write outside the workspace succeeded")
	}
	if _, err := os.Stat(filepath.Join(outside, "planted.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("command wrote outside the workspace: %v", err)
	}
}

func TestOutboxReachableFromWorkdir(t *testing.T) {
	f, root, _ := newStore(t)
	writeTree(t, root, "web/src/a.txt")
	c := vfs.Caller{SessionID: testSession, HostSession: "analyst-host", Agent: "analyst"}
	if _, status := runIn(t, f, c, "publish", "printf art > ../../.takt-outbox/art.png", "web/src"); status != 0 {
		t.Fatalf("status = %d", status)
	}
	if got, err := os.ReadFile(filepath.Join(root, model.OutboxDirName, "art.png")); err != nil || string(got) != "art" {
		t.Fatalf("published = %q, %v", got, err)
	}
}

// uv keeps its default of creating a missing environment and only leaves alone
// one the shell cannot write.
func TestUVSyncFollowsEnvironmentWritability(t *testing.T) {
	f, root, state := newStore(t)
	writeTree(t, root, "a.txt", "svc/.venv/pyvenv.cfg", "svc/pkg/b.py", "new/c.py", "env/python-env/pyvenv.cfg")
	for link, target := range map[string]string{"env/.venv": "python-env", "new/broken/.venv": "gone"} {
		link = filepath.Join(root, filepath.FromSlash(link))
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	author, _ := delegate(t, f, state, testSession, "dev", "unit", "a.txt")
	reader := vfs.Caller{SessionID: testSession, HostSession: testSession, Agent: vfs.OrchestratorInstance}
	for _, tc := range []struct {
		id, workdir, want string
		c                 vfs.Caller
	}{
		{"staged-linked", "svc/pkg", "1", author},
		{"staged-missing", "new", "", author},
		{"staged-writable-link", "env", "", author},
		{"staged-broken-link", "new/broken", "1", author},
		{"readonly-link", "env", "1", reader},
		{"staged-root", "", "", author},
		{"readonly-existing", "svc", "1", reader},
	} {
		if got, _ := runIn(t, f, tc.c, tc.id, `printf %s "$UV_NO_SYNC"`, tc.workdir); got != tc.want {
			t.Errorf("%s: UV_NO_SYNC = %q; want %q", tc.id, got, tc.want)
		}
	}
}

// A refused name leaves the assignment as it was, so the corrected call binds.
func TestBindNamedRefusesForeignKeyBeforeAdopting(t *testing.T) {
	f, _, state := newStore(t)
	_, foreign := delegate(t, f, state, testSession, "test", "other", "other.go")
	pending, err := f.AssignScope(vfs.Identity{SessionID: testSession, WorkUnitID: "unit", AgentID: "dev", Specialist: "dev"}, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	ensureAdmitted(t, f, state, testSession, "unit", "dev")
	c := callerOf(testSession, "dev", "unit")

	for _, named := range []vfs.BindingKey{foreign, "made-up"} {
		if _, err := f.BindNamedAs(c, named, []string{"a.txt"}, nil); !errors.Is(err, vfs.ErrIdentity) || !strings.Contains(err.Error(), "without author_key") {
			t.Fatalf("BindNamedAs(%s) = %v; want refusal naming the retry", named, err)
		}
		if id, ok := f.BindingIdentity(pending); !ok || !id.Prelaunch {
			t.Fatalf("refused bind adopted the assignment: %+v", id)
		}
	}
	for _, named := range []vfs.BindingKey{"", pending, pending} {
		if bound, err := f.BindNamedAs(c, named, []string{"a.txt"}, nil); err != nil || bound.Key != pending {
			t.Fatalf("BindNamedAs(%q) = %+v, %v; want %s", named, bound, err, pending)
		}
	}
	if _, err := f.BindNamedAs(c, foreign, nil, nil); !errors.Is(err, vfs.ErrIdentity) {
		t.Fatalf("held caller naming a foreign key = %v", err)
	}
}

func TestCodegraphRefusalNamesUnscopedQuery(t *testing.T) {
	f, _, state := newStore(t)
	delegate(t, f, state, testSession, "dev", "impl", "impl.go")
	author, _ := delegate(t, f, state, testSession, "test", "tests", "tests.go")
	err := f.StartNativeInspection(author, "query", "codegraph_explore", "")
	if !errors.Is(err, vfs.ErrScopeDenied) || !strings.Contains(err.Error(), "no verifiable scope") {
		t.Fatalf("StartNativeInspection = %v", err)
	}
}

func TestSafeEnvKeepsNodeResolution(t *testing.T) {
	env := vfs.BuildSafeEnv([]string{"NODE_PATH=/n", "PLAYWRIGHT_MODULE=/p"}, "/h", "/s")
	for _, want := range []string{"NODE_PATH=/n", "PLAYWRIGHT_MODULE=/p"} {
		if !slices.Contains(env, want) {
			t.Errorf("BuildSafeEnv lacks %s", want)
		}
	}
}
