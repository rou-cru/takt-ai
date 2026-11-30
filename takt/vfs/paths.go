// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package vfs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/rou-cru/takt-ai/takt/model"
	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"
)

// Sentinel errors for path, scope, verdict and durability rejections.
var (
	// ErrInvalidPath is returned for non-canonical, aliased or unsupported paths.
	ErrInvalidPath = errors.New("vfs: non-canonical, aliased or unsupported path")
	// ErrScopeDenied is returned when a mutation falls outside declared ownership.
	ErrScopeDenied = errors.New("vfs: mutation outside declared ownership")
	// ErrInvalidVerdict is returned for invalid or stale verification verdicts.
	ErrInvalidVerdict = errors.New("vfs: invalid or stale verification verdict")
	// ErrBaseChanged is returned when the physical base diverged from the recorded one.
	ErrBaseChanged = errors.New("vfs: physical base changed; manual reconciliation required")
	// ErrRecoveryRequired is returned after an incomplete consolidation.
	ErrRecoveryRequired = errors.New("vfs: incomplete consolidation; recovery required")
	// ErrStoreFailed is returned when durable persistence failed and the store must be reopened.
	ErrStoreFailed = errors.New("vfs: durable persistence failed; reopen required")
)

// tempPrefix names Takt's private staging files; validatePath rejects it as a path.
const tempPrefix = ".takt-vfs-"

// reservedName reports whether a path component is Git metadata, the workspace
// outbox for VFS-incompatible generated assets, or one of Takt's private
// staging names.
func reservedName(part string) bool {
	return strings.EqualFold(part, ".git") || strings.EqualFold(part, model.OutboxDirName) || privateStateName(part)
}

// privateStateName reports a name holding Takt's own state or staged copies:
// the workspace state directory, with its shell projections, and in-flight
// VFS temporaries. No specialist reads it, through VFS or natively.
func privateStateName(part string) bool {
	return strings.EqualFold(part, ".takt-ai") || strings.HasPrefix(strings.ToLower(part), tempPrefix)
}

// validatePath rejects aliases rather than authorizing their target.
func (f *FS) validatePath(rel string) error {
	if !fs.ValidPath(rel) || rel == "." || !lexicallyCanonical(rel) {
		return ErrInvalidPath
	}
	parts := strings.Split(rel, "/")
	// Lexical, so it holds below directories that do not exist yet.
	if slices.ContainsFunc(parts, func(part string) bool { return strings.EqualFold(part, model.OutboxDirName) }) {
		return fmt.Errorf("%w: %q is in %s/ (outside VFS); inspect natively and promote approved outputs outside %s/", ErrInvalidPath, rel, model.OutboxDirName, model.OutboxDirName)
	}
	if slices.ContainsFunc(parts, reservedName) {
		return fmt.Errorf("%w: %q is a protected workspace-relative path", ErrInvalidPath, rel)
	}
	// The secrets native tools deny stay out of VFS reads, staging and claims.
	if sensitiveInspection(rel, false) {
		return fmt.Errorf("%w: %q is a sensitive path; use declared non-secret inputs", ErrScopeDenied, rel)
	}
	return f.validatePathParts(parts, false)
}

// isOutboxPath reports whether raw resolves to the exact .takt-outbox/
// subtree under the canonical workspace root. Promotion trusts this answer,
// so it refuses aliases, symlink components and sensitive paths rather than
// accept a path that only looks like the outbox.
func (f *FS) isOutboxPath(raw string, dirOK bool) bool {
	if raw == "" || strings.HasPrefix(raw, "~") {
		return false
	}
	for _, seg := range strings.Split(filepath.ToSlash(filepath.Clean(raw)), "/") {
		if strings.EqualFold(seg, model.OutboxDirName) && seg != model.OutboxDirName {
			return false
		}
	}
	resolved, err := f.canonicalPath(raw)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(f.rootDir, resolved)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return false
	}
	slash := filepath.ToSlash(rel)
	if !lexicallyCanonical(slash) {
		return false
	}
	if slash == model.OutboxDirName {
		if !dirOK {
			return false
		}
	} else if !strings.HasPrefix(slash, model.OutboxDirName+"/") {
		return false
	}
	if _, err := f.checkSiblings(".", model.OutboxDirName); err != nil {
		return false
	}
	parts := strings.Split(slash, "/")
	for i := range parts {
		info, err := f.root.Lstat(strings.Join(parts[:i+1], "/"))
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return !sensitiveInspection(slash, false) && !sensitiveInspection(slash, true)
}

// outboxFile pairs a validated .takt-outbox/ path with the content to publish
// there, so a batch is prepared from complete pairs before any rename.
type outboxFile struct {
	rel     string
	content []byte
}

// publishOutboxFilesLocked publishes files under the workspace outbox
// all-or-nothing: every destination is validated and prepared before the
// first rename, and a mid-publish failure rolls back earlier destinations and
// created directories.
func (f *FS) publishOutboxFilesLocked(files []outboxFile) (err error) {
	if len(files) == 0 {
		return nil
	}
	ordered := slices.Clone(files)
	slices.SortFunc(ordered, func(a, b outboxFile) int { return strings.Compare(a.rel, b.rel) })
	seenFold := make(map[string]struct{}, len(ordered))
	for _, of := range ordered {
		if !fs.ValidPath(of.rel) || !lexicallyCanonical(of.rel) || !strings.HasPrefix(of.rel, model.OutboxDirName+"/") {
			return fmt.Errorf("%w: %q is outside %s/", ErrInvalidPath, of.rel, model.OutboxDirName)
		}
		if sensitiveInspection(of.rel, false) || sensitiveInspection(of.rel, true) {
			return fmt.Errorf("%w: %q is a sensitive path; use declared non-secret inputs", ErrScopeDenied, of.rel)
		}
		folded := strings.ToLower(of.rel)
		if _, dup := seenFold[folded]; dup {
			return fmt.Errorf("%w: duplicate outbox path %q", ErrInvalidPath, of.rel)
		}
		seenFold[folded] = struct{}{}
	}
	if _, err := f.checkSiblings(".", model.OutboxDirName); err != nil {
		return err
	}

	type preparedOutbox struct {
		rel         string
		base        string
		tempBase    string
		parent      *os.File
		existed     bool
		prevContent []byte
		prevMode    os.FileMode
	}
	var createdDirs []string
	seenDirs := make(map[string]bool)
	parents := make(map[string]*os.File)
	defer func() {
		for _, parent := range parents {
			err = errors.Join(err, parent.Close())
		}
	}()

	cleanupPrepared := func(prepared []preparedOutbox, from int) {
		for i := from; i < len(prepared); i++ {
			_ = unix.Unlinkat(int(prepared[i].parent.Fd()), prepared[i].tempBase, 0)
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = f.root.Remove(createdDirs[i])
		}
	}

	prepared := make([]preparedOutbox, 0, len(ordered))
	for _, of := range ordered {
		if err := f.ensureOutboxDirsLocked(path.Dir(of.rel), &createdDirs, seenDirs); err != nil {
			cleanupPrepared(prepared, 0)
			return err
		}
		parentDir := path.Dir(of.rel)
		base := path.Base(of.rel)
		if _, err := f.checkSiblings(parentDir, base); err != nil {
			cleanupPrepared(prepared, 0)
			return err
		}
		parent, ok := parents[parentDir]
		if !ok {
			parent, err = f.openParent(of.rel)
			if err != nil {
				cleanupPrepared(prepared, 0)
				return err
			}
			parents[parentDir] = parent
		}
		existed, prevContent, prevMode, err := snapshotOutboxTarget(int(parent.Fd()), of.rel, base)
		if err != nil {
			cleanupPrepared(prepared, 0)
			return err
		}
		tempBase := fmt.Sprintf("%s%x", tempPrefix, randomID())
		if err := writeAnchoredOutboxTemp(int(parent.Fd()), of.rel, tempBase, of.content, 0o600); err != nil {
			cleanupPrepared(prepared, 0)
			return err
		}
		prepared = append(prepared, preparedOutbox{
			rel: of.rel, base: base, tempBase: tempBase, parent: parent,
			existed: existed, prevContent: prevContent, prevMode: prevMode,
		})
	}

	for i, p := range prepared {
		pubErr := checkOutboxRegularTarget(int(p.parent.Fd()), p.rel, p.base)
		if pubErr == nil {
			pubErr = unix.Renameat(int(p.parent.Fd()), p.tempBase, int(p.parent.Fd()), p.base)
		}
		if pubErr != nil {
			cleanupPrepared(prepared, i)
			rollbackErr := error(nil)
			for j := i - 1; j >= 0; j-- {
				prev := prepared[j]
				if !prev.existed {
					rollbackErr = errors.Join(rollbackErr, unix.Unlinkat(int(prev.parent.Fd()), prev.base, 0))
					continue
				}
				restoreTemp := fmt.Sprintf("%s%x", tempPrefix, randomID())
				if wErr := writeAnchoredOutboxTemp(int(prev.parent.Fd()), prev.rel, restoreTemp, prev.prevContent, prev.prevMode); wErr != nil {
					rollbackErr = errors.Join(rollbackErr, wErr)
					continue
				}
				if rErr := unix.Renameat(int(prev.parent.Fd()), restoreTemp, int(prev.parent.Fd()), prev.base); rErr != nil {
					_ = unix.Unlinkat(int(prev.parent.Fd()), restoreTemp, 0)
					rollbackErr = errors.Join(rollbackErr, rErr)
				}
			}
			for _, parent := range parents {
				rollbackErr = errors.Join(rollbackErr, parent.Sync())
			}
			for k := len(createdDirs) - 1; k >= 0; k-- {
				_ = f.root.Remove(createdDirs[k])
			}
			return errors.Join(pubErr, rollbackErr)
		}
	}
	for _, parent := range parents {
		if syncErr := parent.Sync(); syncErr != nil {
			return syncErr
		}
	}
	return nil
}

func (f *FS) ensureOutboxDirsLocked(parentDir string, createdDirs *[]string, seenDirs map[string]bool) error {
	parts := strings.Split(parentDir, "/")
	for i := range parts {
		dir := strings.Join(parts[:i+1], "/")
		if seenDirs[dir] {
			continue
		}
		parent := "."
		if i > 0 {
			parent = strings.Join(parts[:i], "/")
		}
		if _, err := f.checkSiblings(parent, parts[i]); err != nil {
			return err
		}
		if mkErr := f.root.Mkdir(dir, 0o700); mkErr == nil {
			*createdDirs = append(*createdDirs, dir)
		} else if !errors.Is(mkErr, os.ErrExist) {
			return mkErr
		}
		info, statErr := f.root.Lstat(dir)
		if statErr != nil {
			return statErr
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("%w: %q is not a real directory", ErrInvalidPath, dir)
		}
		seenDirs[dir] = true
	}
	return nil
}

func checkOutboxRegularTarget(parentFD int, rel, base string) error {
	var st unix.Stat_t
	err := unix.Fstatat(parentFD, base, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("%w: %q is not a regular file", ErrInvalidPath, rel)
	}
	return nil
}

func snapshotOutboxTarget(parentFD int, rel, base string) (existed bool, content []byte, mode os.FileMode, err error) {
	if err := checkOutboxRegularTarget(parentFD, rel, base); err != nil {
		return false, nil, 0, err
	}
	fd, err := unix.Openat(parentFD, base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return false, nil, 0, nil
	}
	if err != nil {
		return false, nil, 0, err
	}
	file := os.NewFile(uintptr(fd), rel)
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return false, nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return false, nil, 0, fmt.Errorf("%w: %q is not a regular file", ErrInvalidPath, rel)
	}
	content, err = io.ReadAll(file)
	if err != nil {
		return false, nil, 0, err
	}
	return true, content, info.Mode().Perm(), nil
}

func writeAnchoredOutboxTemp(parentFD int, rel, tempBase string, data []byte, mode os.FileMode) error {
	fd, err := unix.Openat(parentFD, tempBase, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(mode))
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), rel)
	if err = file.Chmod(mode); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

// lexicallyCanonical rejects separators and controls the platform reinterprets
// and non-NFC spellings a normalization-insensitive filesystem would alias.
func lexicallyCanonical(rel string) bool {
	return !strings.ContainsAny(rel, "\\\x00\r\n") && norm.NFC.IsNormalString(rel)
}

// validatePathParts checks every existing component of a path, not only the
// last, so no part can be reached through an aliased or symlinked directory.
func (f *FS) validatePathParts(parts []string, dirOK bool) error {
	for i, part := range parts {
		parent := strings.Join(parts[:i], "/")
		if parent == "" {
			parent = "."
		}
		if exists, err := f.checkSiblings(parent, part); !exists || err != nil {
			return err
		}
		if exists, err := f.checkEntry(strings.Join(parts[:i+1], "/"), i == len(parts)-1, dirOK); !exists || err != nil {
			return err
		}
	}
	return nil
}

// checkSiblings rejects part when parent holds a case or normalization alias.
func (f *FS) checkSiblings(parent, part string) (exists bool, err error) {
	dir, err := f.root.Open(parent)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	entries, readErr := dir.ReadDir(-1)
	closeErr := dir.Close()
	err = errors.Join(readErr, closeErr)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	for _, entry := range entries {
		if norm.NFC.String(entry.Name()) != part && strings.EqualFold(norm.NFC.String(entry.Name()), part) {
			return false, ErrInvalidPath
		}
	}
	return true, nil
}

// checkEntry accepts rel as a plain directory or single-link regular file; a
// last entry is a directory only when dirOK.
func (f *FS) checkEntry(rel string, last, dirOK bool) (exists bool, err error) {
	info, err := f.root.Lstat(rel)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, ErrInvalidPath
	}
	if !last || dirOK && info.IsDir() {
		if !info.IsDir() {
			return false, ErrInvalidPath
		}
		return true, nil
	}
	if !info.Mode().IsRegular() {
		return false, ErrInvalidPath
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink != 1 {
		return false, ErrInvalidPath
	}
	return true, nil
}

type baseFile struct {
	Content []byte      `json:"content"`
	Present bool        `json:"present"`
	Mode    os.FileMode `json:"mode"`
}

func (f *FS) physical(rel string) (result baseFile, err error) {
	if err := f.validatePath(rel); err != nil {
		return baseFile{}, err
	}
	file, err := f.root.Open(rel)
	if errors.Is(err, os.ErrNotExist) {
		return baseFile{}, nil
	}
	if err != nil {
		return baseFile{}, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return baseFile{}, err
	}
	if !info.Mode().IsRegular() {
		return baseFile{}, ErrInvalidPath
	}
	// Read via the same descriptor that was checked, not another path lookup.
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		return baseFile{}, ErrInvalidPath
	}
	data, err := io.ReadAll(file)
	return baseFile{data, true, info.Mode().Perm()}, err
}

func (f *FS) captureBaseLocked(agent AgentID, rel string) error {
	d := f.ensureDelta(agent)
	if _, ok := d.bases[rel]; ok {
		return nil
	}
	b, err := f.physical(rel)
	if err != nil {
		return err
	}
	d.bases[rel] = b
	return nil
}

func sameFile(a, b baseFile) bool {
	return a.Present == b.Present && a.Mode == b.Mode && hashOf(a.Content, a.Present) == hashOf(b.Content, b.Present)
}

// syncParent makes a rename or unlink durable on supported native targets, so
// a crash cannot lose the directory entry the operation just changed.
func (f *FS) syncParent(rel string) (err error) {
	dir, err := f.root.Open(path.Dir(rel))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	err = dir.Sync()
	return err
}

// openParent walks directory descriptors without following symlinks.
func (f *FS) openParent(rel string) (*os.File, error) {
	dir, err := f.root.Open(".")
	if err != nil {
		return nil, err
	}
	if path.Dir(rel) == "." {
		return dir, nil
	}
	for _, part := range strings.Split(path.Dir(rel), "/") {
		fd, e := unix.Openat(int(dir.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		closeErr := dir.Close()
		if e != nil {
			return nil, errors.Join(e, closeErr)
		}
		if closeErr != nil {
			return nil, errors.Join(closeErr, unix.Close(fd))
		}
		dir = os.NewFile(uintptr(fd), part)
	}
	return dir, nil
}
