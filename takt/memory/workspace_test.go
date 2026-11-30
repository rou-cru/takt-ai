package memory_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rou-cru/takt-ai/takt/memory"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestWorkspaceKey(t *testing.T) {
	root := shortDir(t)
	remote := filepath.Join(root, "checkout")
	orgA := filepath.Join(root, "org-a")
	orgB := filepath.Join(root, "org-b")
	nested := filepath.Join(root, "nested")
	plainRemote := filepath.Join(root, "plain-remote")
	emptyRemote := filepath.Join(root, "empty-remote")
	topLevel := filepath.Join(root, "Top-Level")
	plain := filepath.Join(root, "Plain_Dir")
	for _, d := range []string{remote, orgA, orgB, nested, plainRemote, emptyRemote, filepath.Join(topLevel, "sub"), plain} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, remote, "init", "-q")
	runGit(t, remote, "remote", "add", "origin", "git@github.com:Org/My_Repo.git")
	runGit(t, orgA, "init", "-q")
	runGit(t, orgA, "remote", "add", "origin", "https://github.com/orgA/foo.git")
	runGit(t, orgB, "init", "-q")
	runGit(t, orgB, "remote", "add", "origin", "https://github.com/orgB/foo.git")
	runGit(t, nested, "init", "-q")
	runGit(t, nested, "remote", "add", "origin", "ssh://git@gitlab.example.com:2222/group/sub/Service.git")
	runGit(t, plainRemote, "init", "-q")
	runGit(t, plainRemote, "remote", "add", "origin", "/srv/git/Plain_Repo.git")
	runGit(t, emptyRemote, "init", "-q")
	runGit(t, emptyRemote, "remote", "add", "origin", "   ")
	runGit(t, topLevel, "init", "-q")

	cases := []struct{ name, dir, want string }{
		{"git remote", remote, "org/my_repo"},
		{"https remote orgA", orgA, "orga/foo"},
		{"https remote orgB", orgB, "orgb/foo"},
		{"ssh nested remote", nested, "group/sub/service"},
		{"plain path remote", plainRemote, "plain_repo"},
		{"empty remote falls back", emptyRemote, "empty-remote"},
		{"repository top level", filepath.Join(topLevel, "sub"), "top-level"},
		{"plain directory", plain, "plain_dir"},
		{"root directory", string(filepath.Separator), "unknown"},
	}
	for _, c := range cases {
		if got := memory.WorkspaceKey(context.Background(), c.dir); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
