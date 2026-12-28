package setup_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
)

// #12693: an invalid ownership target must be rejected before any artifact is
// written, so no files or manifest are left on disk.
func TestApplyRejectsInvalidTargetBeforeDeploy(t *testing.T) {
	root := t.TempDir()
	plans := []setup.TargetPlan{{
		Target:       "cursor",
		ManagedPaths: []string{"evil.txt"},
		Artifacts:    []setup.Artifact{{Path: "evil.txt", Content: []byte("must not write")}},
	}}
	_, err := setup.ApplyContext(context.Background(), root, plans)
	if err == nil || !strings.Contains(err.Error(), "unsupported target") {
		t.Fatalf("Apply() error = %v, want unsupported target", err)
	}
	entries, readErr := os.ReadDir(root)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected deployment wrote files: %v", entries)
	}
	_, manifestErr := setup.LoadOwnershipManifest(root)
	if !errors.Is(manifestErr, os.ErrNotExist) {
		t.Errorf("manifest load error = %v, want absent after rejected deploy", manifestErr)
	}
}
