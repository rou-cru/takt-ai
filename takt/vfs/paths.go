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
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"
)

// Sentinel errors for path, scope, verdict and durability rejections.
var (
	// ErrInvalidPath is returned for non-canonical, aliased or unsupported paths.
	ErrInvalidPath = errors.New(texts.VFSInvalidPath)
	// ErrScopeDenied is returned when a mutation falls outside declared ownership.
	ErrScopeDenied = errors.New(texts.VFSScopeDenied)
	// ErrMissingClaim is returned when a delegated implementation launch has no valid pending claim.
	ErrMissingClaim = errors.New(texts.VFSMissingClaim)
	// ErrInvalidVerdict is returned for invalid or stale verification verdicts.
	ErrInvalidVerdict = errors.New(texts.VFSInvalidVerdict)
	// ErrBaseChanged is returned when the physical base diverged from the recorded one.
	ErrBaseChanged = errors.New(texts.VFSBaseChanged)
	// ErrRecoveryRequired is returned after an incomplete consolidation.
	ErrRecoveryRequired = errors.New(texts.VFSRecoveryRequired)
	// ErrStoreFailed is returned when durable persistence failed and the store must be reopened.
	ErrStoreFailed = errors.New(texts.VFSStoreFailed)
)

// tempPrefix names Takt's private staging files; validatePath rejects it as a path.
const tempPrefix = ".takt-vfs-"

// reservedName reports whether a path component is Git metadata, the workspace
// outbox for VFS-incompatible generated assets, or one of Takt's private
// staging names.
func reservedName(part string) bool {
	return strings.EqualFold(part, gitDirName) || strings.EqualFold(part, model.OutboxDirName) || privateStateName(part)
}

// privateStateName reports a name holding Takt's own state or staged copies:
// the workspace state directory, with its shell projections, and in-flight
// VFS temporaries. No specialist reads it, through VFS or natively.
func privateStateName(part string) bool {
	return strings.EqualFold(part, model.StateDirName) || strings.HasPrefix(strings.ToLower(part), tempPrefix)
}

// validatePath rejects aliases rather than authorizing their target.
func (f *FS) validatePath(rel string) error {
	if !fs.ValidPath(rel) || rel == model.CurrentDir || !lexicallyCanonical(rel) {
		return ErrInvalidPath
	}
	parts := strings.Split(rel, model.Slash)
	// Lexical, so it holds below directories that do not exist yet.
	if slices.ContainsFunc(parts, func(part string) bool { return strings.EqualFold(part, model.OutboxDirName) }) {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrInvalidPath, prompts.Default().MustRender(promptPathInOutbox, map[string]string{
			prompts.VarPath:   strconv.Quote(rel),
			prompts.VarOutbox: model.OutboxDirName,
		}))
	}
	if slices.ContainsFunc(parts, reservedName) {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrInvalidPath, prompts.Default().MustRender(promptPathProtected, map[string]string{
			prompts.VarPath: strconv.Quote(rel),
		}))
	}
	// The secrets native tools deny stay out of VFS reads, staging and claims.
	if f.sensitiveClassifier().sensitiveInspection(rel, false) {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptPathSensitive, map[string]string{
			prompts.VarPath: strconv.Quote(rel),
		}))
	}
	return f.validatePathParts(parts, false)
}

// outboxFile pairs a validated .takt-outbox/ path with the content to publish
// there, so a batch is prepared from complete pairs before any rename.
type outboxFile struct {
	rel     string
	content []byte
}

// preparedOutbox is one outbox destination whose temp file is written and
// whose previous state is captured, awaiting its rename.
type preparedOutbox struct {
	rel         string
	base        string
	tempBase    string
	parent      *os.File
	existed     bool
	prevContent []byte
	prevMode    os.FileMode
}

// outboxBatch carries the state of one publishOutboxFilesLocked run: the
// directories it created, the parent directories it holds open and the
// destinations prepared so far.
type outboxBatch struct {
	f           *FS
	createdDirs []string
	seenDirs    map[string]bool
	parents     map[string]*os.File
	prepared    []preparedOutbox
}

// orderedOutboxFiles returns files sorted by destination after validating
// each one: inside the outbox, canonical, not sensitive and unique under case
// folding.
func (f *FS) orderedOutboxFiles(files []outboxFile) ([]outboxFile, error) {
	ordered := slices.Clone(files)
	slices.SortFunc(ordered, func(a, b outboxFile) int { return strings.Compare(a.rel, b.rel) })
	classifier := f.sensitiveClassifier()
	seenFold := make(map[string]struct{}, len(ordered))
	for _, of := range ordered {
		if !fs.ValidPath(of.rel) || !lexicallyCanonical(of.rel) || !strings.HasPrefix(of.rel, model.OutboxDirName+model.Slash) {
			return nil, fmt.Errorf(texts.VFSPathOutsideOutboxFmt, ErrInvalidPath, of.rel, model.OutboxDirName)
		}
		if classifier.sensitiveInspection(of.rel, false) {
			return nil, fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptPathSensitive, map[string]string{
				prompts.VarPath: strconv.Quote(of.rel),
			}))
		}
		folded := strings.ToLower(of.rel)
		if _, dup := seenFold[folded]; dup {
			return nil, fmt.Errorf(texts.VFSDuplicateOutboxPathFmt, ErrInvalidPath, of.rel)
		}
		seenFold[folded] = struct{}{}
	}
	return ordered, nil
}

// closeParents closes every held parent directory, joining failures onto err.
func (b *outboxBatch) closeParents(err error) error {
	for _, parent := range b.parents {
		err = errors.Join(err, parent.Close())
	}
	return err
}

// parentFor returns the open parent directory of rel, opening it on first use.
func (b *outboxBatch) parentFor(parentDir, rel string) (*os.File, error) {
	if parent, ok := b.parents[parentDir]; ok {
		return parent, nil
	}
	parent, err := b.f.openParent(rel)
	if err != nil {
		return nil, err
	}
	b.parents[parentDir] = parent
	return parent, nil
}

// prepare creates the directories of of, snapshots its target and writes its
// temp file, recording the destination as prepared.
func (b *outboxBatch) prepare(of outboxFile) error {
	if err := b.f.ensureOutboxDirsLocked(path.Dir(of.rel), &b.createdDirs, b.seenDirs); err != nil {
		return err
	}
	parentDir := path.Dir(of.rel)
	base := path.Base(of.rel)
	if _, err := b.f.checkSiblings(parentDir, base); err != nil {
		return err
	}
	parent, err := b.parentFor(parentDir, of.rel)
	if err != nil {
		return err
	}
	existed, prevContent, prevMode, err := snapshotOutboxTarget(int(parent.Fd()), of.rel, base)
	if err != nil {
		return err
	}
	tempBase := fmt.Sprintf(tempNameFmt, tempPrefix, randomID())
	if err := writeAnchoredOutboxTemp(int(parent.Fd()), of.rel, tempBase, of.content, 0o600); err != nil {
		return err
	}
	b.prepared = append(b.prepared, preparedOutbox{
		rel: of.rel, base: base, tempBase: tempBase, parent: parent,
		existed: existed, prevContent: prevContent, prevMode: prevMode,
	})
	return nil
}

// discard removes the temp files of the destinations prepared from index from
// on, and every directory the batch created.
func (b *outboxBatch) discard(from int) {
	for i := from; i < len(b.prepared); i++ {
		_ = unix.Unlinkat(int(b.prepared[i].parent.Fd()), b.prepared[i].tempBase, 0)
	}
	b.removeCreatedDirs()
}

// removeCreatedDirs removes the directories the batch created, newest first.
func (b *outboxBatch) removeCreatedDirs() {
	for i := len(b.createdDirs) - 1; i >= 0; i-- {
		_ = b.f.root.Remove(b.createdDirs[i])
	}
}

// publish renames the temp file of p over its destination.
func (b *outboxBatch) publish(p preparedOutbox) error {
	if err := checkOutboxRegularTarget(int(p.parent.Fd()), p.rel, p.base); err != nil {
		return err
	}
	return unix.Renameat(int(p.parent.Fd()), p.tempBase, int(p.parent.Fd()), p.base)
}

// restoreOutboxTarget puts prev's destination back to the state captured before the batch.
func restoreOutboxTarget(prev preparedOutbox) error {
	if !prev.existed {
		return unix.Unlinkat(int(prev.parent.Fd()), prev.base, 0)
	}
	restoreTemp := fmt.Sprintf(tempNameFmt, tempPrefix, randomID())
	if err := writeAnchoredOutboxTemp(int(prev.parent.Fd()), prev.rel, restoreTemp, prev.prevContent, prev.prevMode); err != nil {
		return err
	}
	if err := unix.Renameat(int(prev.parent.Fd()), restoreTemp, int(prev.parent.Fd()), prev.base); err != nil {
		_ = unix.Unlinkat(int(prev.parent.Fd()), restoreTemp, 0)
		return err
	}
	return nil
}

// rollback undoes a batch whose publish of prepared[failed] failed with
// pubErr: it drops the unpublished temp files, restores the earlier
// destinations, syncs the parents and removes the created directories.
func (b *outboxBatch) rollback(failed int, pubErr error) error {
	b.discard(failed)
	var rollbackErr error
	for j := failed - 1; j >= 0; j-- {
		rollbackErr = errors.Join(rollbackErr, restoreOutboxTarget(b.prepared[j]))
	}
	for _, parent := range b.parents {
		rollbackErr = errors.Join(rollbackErr, parent.Sync())
	}
	b.removeCreatedDirs()
	return errors.Join(pubErr, rollbackErr)
}

// publishOutboxFilesLocked publishes files under the workspace outbox
// all-or-nothing: every destination is validated and prepared before the
// first rename, and a mid-publish failure rolls back earlier destinations and
// created directories.
func (f *FS) publishOutboxFilesLocked(files []outboxFile) (err error) {
	if len(files) == 0 {
		return nil
	}
	ordered, err := f.orderedOutboxFiles(files)
	if err != nil {
		return err
	}
	if _, err := f.checkSiblings(model.CurrentDir, model.OutboxDirName); err != nil {
		return err
	}

	b := &outboxBatch{
		f:        f,
		seenDirs: make(map[string]bool),
		parents:  make(map[string]*os.File),
		prepared: make([]preparedOutbox, 0, len(ordered)),
	}
	defer func() { err = b.closeParents(err) }()

	for _, of := range ordered {
		if err := b.prepare(of); err != nil {
			b.discard(0)
			return err
		}
	}
	for i, p := range b.prepared {
		if pubErr := b.publish(p); pubErr != nil {
			return b.rollback(i, pubErr)
		}
	}
	for _, parent := range b.parents {
		if syncErr := parent.Sync(); syncErr != nil {
			return syncErr
		}
	}
	return nil
}

func (f *FS) ensureOutboxDirsLocked(parentDir string, createdDirs *[]string, seenDirs map[string]bool) error {
	parts := strings.Split(parentDir, model.Slash)
	for i := range parts {
		dir := strings.Join(parts[:i+1], model.Slash)
		if seenDirs[dir] {
			continue
		}
		parent := model.CurrentDir
		if i > 0 {
			parent = strings.Join(parts[:i], model.Slash)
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
			return fmt.Errorf(texts.VFSNotRealDirectoryFmt, ErrInvalidPath, dir)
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
		return fmt.Errorf(texts.VFSNotRegularFileFmt, ErrInvalidPath, rel)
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
		return false, nil, 0, fmt.Errorf(texts.VFSNotRegularFileFmt, ErrInvalidPath, rel)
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
	return !strings.ContainsAny(rel, forbiddenPathChars) && norm.NFC.IsNormalString(rel)
}

// validatePathParts checks every existing component of a path, not only the
// last, so no part can be reached through an aliased or symlinked directory.
func (f *FS) validatePathParts(parts []string, dirOK bool) error {
	for i, part := range parts {
		parent := strings.Join(parts[:i], model.Slash)
		if parent == model.Empty {
			parent = model.CurrentDir
		}
		if exists, err := f.checkSiblings(parent, part); !exists || err != nil {
			return err
		}
		if exists, err := f.checkEntry(strings.Join(parts[:i+1], model.Slash), i == len(parts)-1, dirOK); !exists || err != nil {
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
		return false, fmt.Errorf(texts.ErrorWrapFmt, ErrInvalidPath, err)
	}
	entries, readErr := dir.ReadDir(-1)
	closeErr := dir.Close()
	err = errors.Join(readErr, closeErr)
	if err != nil {
		return false, fmt.Errorf(texts.ErrorWrapFmt, ErrInvalidPath, err)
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

func (f *FS) captureBaseLocked(agent BindingKey, rel string) error {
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
	dir, err := f.root.Open(model.CurrentDir)
	if err != nil {
		return nil, err
	}
	if path.Dir(rel) == model.CurrentDir {
		return dir, nil
	}
	for _, part := range strings.Split(path.Dir(rel), model.Slash) {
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
