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
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// File modes merged writes use; private modes protect merge scratch space.
const (
	// DefaultFileMode is the owner-writable mode used when callers omit a mode.
	DefaultFileMode fs.FileMode = 0o644
	// PrivateDirectoryMode keeps temporary merge directories owner-only.
	PrivateDirectoryMode fs.FileMode = 0o700
	// ExecutableDirectoryMode preserves traversal and execution for installed tools.
	ExecutableDirectoryMode fs.FileMode = 0o755
)

// SyncDir flushes a directory entry to disk, tolerating filesystems that
// reject directory synchronization (EINVAL).
func SyncDir(dir string) error {
	fd, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf(texts.FileMergeOpenParentFmt, dir, err)
	}
	defer func() { _ = fd.Close() }()
	if err := fd.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) {
		return fmt.Errorf(texts.FileMergeSyncParentFmt, dir, err)
	}
	return nil
}

// StageTempFile writes content to a temp file in dir with the given mode and
// returns its path. The caller owns the rename; on error nothing is left behind.
func StageTempFile(dir, pattern string, content []byte, perm fs.FileMode) (_ string, err error) {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return model.Empty, err
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err = tmp.Write(content); err != nil {
		return model.Empty, err
	}
	if err = tmp.Chmod(perm); err != nil {
		return model.Empty, err
	}
	if err = tmp.Sync(); err != nil {
		return model.Empty, err
	}
	if err = tmp.Close(); err != nil {
		return model.Empty, err
	}
	return name, nil
}

// syncDirFn is the directory-sync seam atomic writes call, so tests can
// observe the sync without replacing the writer.
var syncDirFn = SyncDir

const maxAtomicFileSize = 16 << 20

// TempFilePattern names the staging file an atomic write renames into place.
const TempFilePattern = ".takt-ai-*.tmp"

// WriteResult reports the outcome of an atomic file write; Changed
// distinguishes a rewrite from a no-op, so callers report only the files they
// actually altered.
type WriteResult struct {
	Changed bool // true when the file content differs from what was on disk
}

// EditFileAtomic replaces a user-owned file's content atomically, keeping the
// permission bits it already has: a file the user made owner-only, which may
// hold credentials, never becomes readable to others. A new file gets
// DefaultFileMode.
func EditFileAtomic(path string, content []byte) (WriteResult, error) {
	perm := DefaultFileMode
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		perm = info.Mode().Perm()
	}
	return WriteFileAtomic(path, content, perm)
}

// WriteFileAtomic writes content to path atomically using a temporary file
// and rename; identical content skips the write and reports Changed false.
func WriteFileAtomic(path string, content []byte, perm fs.FileMode) (WriteResult, error) {
	if perm == 0 {
		perm = DefaultFileMode
	}
	// Content larger than ReadRegularFile reads is refused, so no write
	// leaves a file the next one cannot compare.
	if len(content) > maxAtomicFileSize {
		return WriteResult{}, fmt.Errorf(texts.FileMergeContentTooLargeFmt, len(content), path, maxAtomicFileSize)
	}

	existing, err := ReadRegularFile(path)
	if err == nil {
		if bytes.Equal(existing, content) {
			return WriteResult{}, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return WriteResult{}, fmt.Errorf(texts.FileMergeReadExistingFmt, path, err)
	}

	dir := filepath.Dir(path)
	if err := ensureAtomicParentDir(dir, path); err != nil {
		return WriteResult{}, err
	}

	tmpPath, err := StageTempFile(dir, TempFilePattern, content, perm)
	if err != nil {
		return WriteResult{}, fmt.Errorf(texts.FileMergeStageTempFmt, path, err)
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := os.Rename(tmpPath, path); err != nil {
		return WriteResult{}, fmt.Errorf(texts.FileMergeReplaceFmt, path, err)
	}

	// Sync the parent directory to flush the new directory entry to disk.
	if err := syncDirFn(dir); err != nil {
		return WriteResult{}, fmt.Errorf(texts.FileMergeSyncParentForFmt, path, err)
	}

	cleanup = false
	return WriteResult{Changed: true}, nil
}

// ReadRegularFile reads path only when it is a regular file, never through a
// symlink at path itself, bounded to the atomic-write size; ancestors are the
// caller's to confine.
func ReadRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf(texts.FileMergeSymlinkRefusedFmt, path)
	}
	// Opening a FIFO or a device can block or read without end.
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf(texts.FileMergeNotRegularFmt, path)
	}
	if info.Size() > maxAtomicFileSize {
		return nil, fmt.Errorf(texts.FileMergeFileTooLargeFmt, path, maxAtomicFileSize)
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxAtomicFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAtomicFileSize {
		return nil, fmt.Errorf(texts.FileMergeFileTooLargeFmt, path, maxAtomicFileSize)
	}
	return data, nil
}

func ensureAtomicParentDir(dir, path string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, PrivateDirectoryMode); err != nil {
			return fmt.Errorf(texts.FileMergeCreateParentsFmt, path, err)
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return fmt.Errorf(texts.FileMergeStatParentFmt, path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// Parent is a symlink (e.g. ~/.config/opencode/agents → dotfiles repo).
		// Resolve the target and continue checks against the real directory.
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return fmt.Errorf(texts.FileMergeResolveParentFmt, dir, path, err)
		}
		info, err = os.Stat(resolved)
		if err != nil {
			return fmt.Errorf(texts.FileMergeStatSymlinkTargetFmt, resolved, path, err)
		}
		dir = resolved
	}
	if !info.IsDir() {
		return fmt.Errorf(texts.FileMergeParentNotDirFmt, dir, path)
	}
	if info.Mode().Perm()&0o200 == 0 {
		// Add owner write only: group and other access stays as the user set it.
		if err := os.Chmod(dir, info.Mode().Perm()|0o700); err != nil {
			return fmt.Errorf(texts.FileMergeRelaxParentFmt, path, err)
		}
	}
	return nil
}
