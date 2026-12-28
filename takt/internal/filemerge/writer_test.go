// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

package filemerge

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestWriteFileAtomicPropagatesSyncDirError verifies that any syncDirFn
// error is propagated — no silent swallowing.
func TestWriteFileAtomicPropagatesSyncDirError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.json")
	content := []byte("{\"ok\":true}\n")

	origSyncDir := syncDirFn
	t.Cleanup(func() {
		syncDirFn = origSyncDir
	})

	syncDirFn = func(string) error { return os.ErrPermission }

	_, err := WriteFileAtomic(path, content, 0o644)
	if err == nil {
		t.Fatal("WriteFileAtomic() error = nil, want sync parent directory failure")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("WriteFileAtomic() error = %v, want ErrPermission", err)
	}
}
