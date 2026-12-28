package setup_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

func TestDeployPreflightsEveryDestinationBeforeWriting(t *testing.T) {
	root := t.TempDir()
	blockedPath := filepath.Join(root, "blocked")
	if err := os.WriteFile(blockedPath, []byte("user file\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := setup.DeployContextProgress(context.Background(), root, []string{"a.txt", "blocked/b.txt"}, []setup.Artifact{
		{Path: "a.txt", Content: []byte("must not be deployed\n")},
		{Path: "blocked/b.txt", Content: []byte("must not be deployed\n")},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("DeployContextProgress() error = %v, want blocking parent error", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "a.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a.txt stat error = %v, want absent", statErr)
	}
	if got, readErr := os.ReadFile(blockedPath); readErr != nil || string(got) != "user file\n" {
		t.Fatalf("blocked content = %q, error = %v", got, readErr)
	}
	assertNoStagedFiles(t, root)
}

func TestDeployDeterministicResultOrder(t *testing.T) {
	root := t.TempDir()
	managed := []string{"b.txt", "a.txt"}
	result, err := setup.DeployContextProgress(context.Background(), root, managed, []setup.Artifact{
		{Path: "b.txt", Content: []byte("b")},
		{Path: "a.txt", Content: []byte("a")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Changed, []string{"a.txt", "b.txt"}) {
		t.Errorf("changed paths = %v, want sorted paths", result.Changed)
	}
}

func TestDeployContextProgressReportsPreparedAndAppliedArtifacts(t *testing.T) {
	root := t.TempDir()
	var events []setup.DeploymentProgress
	result, err := setup.DeployContextProgress(context.Background(), root, []string{"a.txt", "b.txt"}, []setup.Artifact{
		{Path: "b.txt", Content: []byte("b")},
		{Path: "a.txt", Content: []byte("a")},
	}, func(event setup.DeploymentProgress) {
		events = append(events, event)
		if event.Message == texts.PhaseApplyingFiles {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(event.Path))); err != nil {
				t.Errorf("applied event for %q before destination exists: %v", event.Path, err)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Changed, []string{"a.txt", "b.txt"}) {
		t.Fatalf("changed paths = %v", result.Changed)
	}
	if len(events) != 4 {
		t.Fatalf("progress events = %#v, want 2 preparing and 2 applied", events)
	}
	for index, phase := range []string{texts.PhasePreparingFiles, texts.PhasePreparingFiles, texts.PhaseApplyingFiles, texts.PhaseApplyingFiles} {
		if events[index].Message != phase || events[index].Total != 2 {
			t.Errorf("event[%d] = %#v, want phase %q of 2", index, events[index], phase)
		}
	}
	if events[2].Completed != 1 || events[3].Completed != 2 {
		t.Errorf("applied counts = %d, %d; want 1, 2", events[2].Completed, events[3].Completed)
	}
}

func TestDeployRejectsSeparatedArtifactPathConflict(t *testing.T) {
	root := t.TempDir()
	_, err := setup.DeployContextProgress(context.Background(), root, []string{"a", "a.foo", "a/b"}, []setup.Artifact{
		{Path: "a", Content: []byte("file")},
		{Path: "a.foo", Content: []byte("sibling")},
		{Path: "a/b", Content: []byte("child")},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), `artifact path "a" conflicts with child artifact "a/b"`) {
		t.Fatalf("DeployContextProgress() error = %v, want separated parent/child conflict", err)
	}
}

func TestDeployRejectsInvalidInputWithoutWriting(t *testing.T) {
	artifact := func(path string) setup.Artifact { return setup.Artifact{Path: path, Content: []byte("bad")} }
	tests := []struct {
		name      string
		managed   []string
		artifacts []setup.Artifact
		wantErr   string
	}{
		{name: "absolute artifact", managed: []string{"managed.txt"}, artifacts: []setup.Artifact{artifact("/tmp/escape")}, wantErr: "path must be relative"},
		{name: "traversal artifact", managed: []string{"managed.txt"}, artifacts: []setup.Artifact{artifact("../escape")}, wantErr: "path must not contain '..'"},
		{name: "backslash artifact", managed: []string{"managed.txt"}, artifacts: []setup.Artifact{artifact("nested\\escape")}, wantErr: "slash separators"},
		{name: "duplicate artifacts", managed: []string{"managed.txt"}, artifacts: []setup.Artifact{artifact("managed.txt"), artifact("managed.txt")}, wantErr: "duplicate artifact path"},
		{name: "duplicate artifacts after normalization", managed: []string{"managed.txt"}, artifacts: []setup.Artifact{artifact("managed.txt"), artifact("./managed.txt")}, wantErr: "duplicate artifact path"},
		{name: "unmanaged artifact", managed: []string{"managed.txt"}, artifacts: []setup.Artifact{artifact("managed.txt"), artifact("user.txt")}, wantErr: "is not managed"},
		{name: "duplicate managed paths", managed: []string{"managed.txt", "./managed.txt"}, artifacts: []setup.Artifact{artifact("managed.txt")}, wantErr: "duplicate managed path"},
		{name: "traversal managed path", managed: []string{"../managed.txt"}, artifacts: []setup.Artifact{artifact("managed.txt")}, wantErr: "invalid managed path"},
		{name: "file then child artifact", managed: []string{"a", "a/b"}, artifacts: []setup.Artifact{artifact("a"), artifact("a/b")}, wantErr: "conflicts with child artifact"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			_, err := setup.DeployContextProgress(context.Background(), root, tc.managed, tc.artifacts, nil)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("DeployContextProgress() error = %v, want substring %q", err, tc.wantErr)
			}
			entries, readErr := os.ReadDir(root)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(entries) != 0 {
				t.Fatalf("rejected deployment created entries: %v", entries)
			}
		})
	}
}

func TestDeployRejectsBlankRoot(t *testing.T) {
	_, err := setup.DeployContextProgress(context.Background(), "  ", nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "deployment root is required") {
		t.Fatalf("DeployContextProgress() error = %v, want blank root refusal", err)
	}
}

func TestDeployPreservesExistingManagedModeWhenReplacing(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "managed.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.DeployContextProgress(context.Background(), root, []string{"managed.txt"}, []setup.Artifact{{Path: "managed.txt", Content: []byte("new")}}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("replaced mode = %o, want 600", got)
	}
}

func TestDeployRollsBackWhenCommitStopsMidBatch(t *testing.T) {
	root := t.TempDir()
	existingPath := filepath.Join(root, "a.txt")
	mustWriteFile(t, existingPath, "old\n")

	err := deployAbortedAfter(t, root, []setup.Artifact{
		{Path: "a.txt", Content: []byte("updated\n")},
		{Path: "new/z.txt", Content: []byte("fresh\n")},
	}, "new/z.txt", func() {})
	if err == nil || !strings.Contains(err.Error(), abortTrigger) {
		t.Fatalf("DeployContextProgress() error = %v, want error mentioning %s", err, abortTrigger)
	}

	if got, readErr := os.ReadFile(existingPath); readErr != nil || string(got) != "old\n" {
		t.Fatalf("existing artifact after rollback = %q, error = %v, want restored original", got, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "new")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("created directory not rolled back: %v", statErr)
	}
	if got, readErr := os.ReadFile(filepath.Join(root, abortTrigger)); readErr != nil || string(got) != userEdit {
		t.Fatalf("%s = %q, %v, want the user edit kept", abortTrigger, got, readErr)
	}
	assertNoStagedFiles(t, root)
}

func TestDeployFsyncCreatedDirectoriesOnSuccess(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "a", "b", "c.txt")

	result, err := setup.DeployContextProgress(context.Background(), root, []string{"a/b/c.txt"}, []setup.Artifact{{Path: "a/b/c.txt", Content: []byte("durable\n")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Changed, []string{"a/b/c.txt"}) {
		t.Fatalf("changed paths = %v, want a/b/c.txt", result.Changed)
	}
	if got, err := os.ReadFile(nested); err != nil || string(got) != "durable\n" {
		t.Fatalf("nested content = %q, error = %v", got, err)
	}
	assertNoStagedFiles(t, root)
}
