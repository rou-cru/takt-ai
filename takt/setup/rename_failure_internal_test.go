package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests here stub renameFile: a failing rename of a regular file over a
// regular destination cannot be provoked through the filesystem from outside.

func TestDeployCommitRenameFailureRemovesEarlierNewFiles(t *testing.T) {
	root := t.TempDir()
	original := renameFile
	t.Cleanup(func() { renameFile = original })
	renameFile = func(from, to string) error {
		if strings.HasSuffix(to, "z.txt") {
			return errors.New("injected rename failure")
		}
		return os.Rename(from, to)
	}

	_, err := DeployContextProgress(context.Background(), root, []string{"a.txt", "z.txt"}, []Artifact{
		{Path: "a.txt", Content: []byte("a")},
		{Path: "z.txt", Content: []byte("z")},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "z.txt") {
		t.Fatalf("error = %v, want z.txt failure", err)
	}
	entries, readErr := os.ReadDir(root)
	if readErr != nil || len(entries) != 0 {
		t.Fatalf("root after failed commit = %v, %v; want rolled back with no temporaries", entries, readErr)
	}
}

func TestRecordRenameFailurePreservesPreviousState(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filename string
		save     func(string) error
	}{
		{"installed config", InstalledConfigFilename, func(root string) error {
			return RecordInstallation(root, PlanRequest{})
		}},
		{"ownership manifest", OwnershipManifestFilename, NewOwnershipManifest().Save},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			destination := filepath.Join(root, tc.filename)
			prior := []byte("previous complete record\n")
			if err := os.WriteFile(destination, prior, 0o644); err != nil {
				t.Fatal(err)
			}
			original := renameFile
			t.Cleanup(func() { renameFile = original })
			failure := errors.New("injected rename failure")
			renameFile = func(string, string) error { return failure }
			if err := tc.save(root); !errors.Is(err, failure) {
				t.Fatalf("save error = %v, want rename failure", err)
			}
			got, err := os.ReadFile(destination)
			if err != nil || string(got) != string(prior) {
				t.Fatalf("prior record changed: %q, %v", got, err)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 1 || entries[0].Name() != tc.filename {
				t.Fatalf("staging files leaked after failed replacement: %v, %v", entries, err)
			}
		})
	}
}
