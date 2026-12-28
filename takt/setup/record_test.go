package setup_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
)

func TestRecordReplacementFailureLeavesNoStagingFile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filename string
		save     func(string) error
	}{
		{"installed config", setup.InstalledConfigFilename, func(root string) error {
			return setup.RecordInstallation(root, setup.PlanRequest{})
		}},
		{"ownership manifest", setup.OwnershipManifestFilename, setup.NewOwnershipManifest().Save},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			// A non-empty directory at the destination makes the replacement fail.
			mustWriteFile(t, filepath.Join(root, tc.filename, "keep"), "x")
			if err := tc.save(root); err == nil {
				t.Fatal("save succeeded over a non-empty directory")
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 1 || entries[0].Name() != tc.filename {
				t.Fatalf("staging files leaked after failed replacement: %v, %v", entries, err)
			}
		})
	}
}
