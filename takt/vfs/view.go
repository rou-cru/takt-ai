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
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// heavyIgnoredDirs are dependency/build directories linked read-only into
// selective staged views whenever they do not intersect an author's scope or
// contain sensitive paths, avoiding multi-thousand-file copies on ext4.
var heavyIgnoredDirs = map[string]bool{
	"node_modules": true,
	venvDirName:    true,
	"venv":         true,
	"vendor":       true,
	"target":       true,
	".next":        true,
	".nuxt":        true,
}

var defaultEphemeralPatterns = []string{
	"__pycache__/",
	".pytest_cache/",
	".mypy_cache/",
	".ruff_cache/",
	"*.pyc",
	"*.pyo",
	"*.tsbuildinfo",
	".DS_Store",
	".coverage",
}

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

const coarseStatGuard = 25 * time.Millisecond

type stagedChange struct {
	rel     string
	content []byte
}

type shellDelta struct {
	OutboxFiles []outboxFile
	OutOfScope  []string
}

// Kinds of entry a staged view's baseline records.
const (
	entryKindFile    = "file"
	entryKindSymlink = "symlink"
)

type baselineEntry struct {
	Kind    string `json:"kind"` // entryKindFile or entryKindSymlink
	Ino     uint64 `json:"ino,omitempty"`
	Size    int64  `json:"size,omitempty"`
	MtimeNs int64  `json:"mtime_ns,omitempty"`
	CtimeNs int64  `json:"ctime_ns,omitempty"`
	CRC32C  uint32 `json:"crc32c,omitempty"`
	HasCRC  bool   `json:"has_crc,omitempty"`
	Target  string `json:"target,omitempty"`
}

type viewBaseline struct {
	CreatedAtNs int64                    `json:"created_at_ns"`
	Entries     map[string]baselineEntry `json:"entries"`
	Ignore      *ignoreRules             `json:"ignore,omitempty"`
	// Withheld lists claimed paths the view omits because they are excluded
	// or sensitive; their absence in the view is not a deletion.
	Withheld []string `json:"withheld,omitempty"`
}

type copyViewFileFn func(src, dst, baseDst string, mode fs.FileMode, modTime time.Time) (crc32c uint32, hasCRC bool, err error)

// pathSet returns the membership set of paths.
func pathSet(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, rel := range paths {
		set[rel] = true
	}
	return set
}

// resolvesToDir reports whether the entry at p is a directory or a symbolic
// link to one.
func resolvesToDir(d fs.DirEntry, p string) bool {
	if d.IsDir() {
		return true
	}
	if d.Type()&os.ModeSymlink == 0 {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// skipEntry prunes d's subtree when it is a directory and skips it otherwise.
func skipEntry(d fs.DirEntry) error {
	if d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// walkProjectedTree walks root, handing each entry other than root itself to
// visit with its absolute path, native relative path and slash-separated
// relative path, and pruning .git and the outbox, which views link or
// isolate rather than project.
func walkProjectedTree(root string, visit func(p, relPath, rel string, d fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		relPath, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return relErr
		}
		rel := filepath.ToSlash(relPath)
		if rel == gitDirName || rel == model.OutboxDirName {
			return skipEntry(d)
		}
		return visit(p, relPath, rel, d)
	})
}

// projectedSymlinkIntact reports whether the symlink at p still matches the
// symlink the baseline projected for rel.
func projectedSymlinkIntact(baseline viewBaseline, rel, p string) bool {
	base, ok := baseline.Entries[rel]
	if !ok || base.Kind != entryKindSymlink {
		return false
	}
	target, err := os.Readlink(p)
	return err == nil && target == base.Target
}

// viewProjection carries the state of one syncViewTree walk of canonRoot into
// stageDir.
type viewProjection struct {
	canonRoot, stageDir, baseDir string
	excludes                     map[string]bool
	scope                        []string
	scopeSet                     map[string]bool
	classifier                   sensitiveClassifier
	copyFileFn                   copyViewFileFn
	baseline                     viewBaseline
}

// syncViewTree populates a fresh per-call stageDir from rootDir, keeping .git
// and un-scoped heavy dependency dirs linked read-only, omitting excludes,
// materializing claimed paths from overlay via os.Root, and recording the
// projected baseline (with COW reference clones in baseDir when cloning succeeds).
func syncViewTree(
	rootDir, stageDir, baseDir string,
	excludes map[string]bool,
	scope []string,
	overlay map[string][]byte,
	classifier sensitiveClassifier,
	copyFileFn copyViewFileFn,
) (viewBaseline, error) {
	canonRoot, err := canonicalPathInRoot(model.Empty, rootDir)
	if err != nil {
		return viewBaseline{}, err
	}
	if err := resetViewDirs(canonRoot, stageDir, baseDir); err != nil {
		return viewBaseline{}, err
	}
	v := &viewProjection{
		canonRoot: canonRoot, stageDir: stageDir, baseDir: baseDir,
		excludes: excludes, scope: scope, scopeSet: pathSet(scope),
		classifier: classifier, copyFileFn: copyFileFn,
		baseline: viewBaseline{Entries: make(map[string]baselineEntry), Ignore: newIgnoreRules(canonRoot)},
	}
	if err := walkProjectedTree(canonRoot, v.visit); err != nil {
		return viewBaseline{}, err
	}
	if err := v.materializeOverlay(overlay); err != nil {
		return viewBaseline{}, err
	}
	v.baseline.CreatedAtNs = time.Now().UnixNano()
	return v.baseline, nil
}

// resetViewDirs recreates an empty stageDir holding the read-only .git link and
// the writable outbox, and removes any stale baseDir.
func resetViewDirs(canonRoot, stageDir, baseDir string) error {
	if err := os.RemoveAll(stageDir); err != nil {
		return err
	}
	if baseDir != model.Empty {
		if err := os.RemoveAll(baseDir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(stageDir, shellDirMode); err != nil {
		return err
	}
	if err := ensureReadOnlyGitLink(canonRoot, stageDir); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(stageDir, model.OutboxDirName), shellDirMode)
}

// visit projects one canonRoot entry into stageDir, omitting excluded and
// sensitive entries.
func (v *viewProjection) visit(p, relPath, rel string, d fs.DirEntry) error {
	if v.excludes[rel] || v.classifier.sensitiveInspection(rel, resolvesToDir(d, p)) {
		return skipEntry(d)
	}
	dst := filepath.Join(v.stageDir, relPath)
	switch {
	case d.IsDir():
		return v.projectDir(p, rel, dst, d)
	case d.Type()&os.ModeSymlink != 0:
		return v.projectSymlink(p, rel, dst)
	default:
		return v.projectFile(p, relPath, rel, dst, d)
	}
}

// projectDir creates the directory in the view, or links it read-only when it
// is an unclaimed heavy dependency tree.
func (v *viewProjection) projectDir(p, rel, dst string, d fs.DirEntry) error {
	if heavyIgnoredDirs[d.Name()] && !intersectsScope(rel, v.scope) && !hasExcludedDescendant(rel, v.excludes) {
		if err := ensureSymlink(p, dst); err != nil {
			return err
		}
		v.baseline.Entries[rel] = baselineEntry{Kind: entryKindSymlink, Target: p}
		return fs.SkipDir
	}
	return os.MkdirAll(dst, shellDirMode)
}

// projectSymlink recreates an unclaimed symlink in the view and refuses one
// that is an ancestor of a claimed path.
func (v *viewProjection) projectSymlink(p, rel, dst string) error {
	if hasScopeDescendant(rel, v.scope) {
		return fmt.Errorf(texts.VFSClaimedAncestorSymlinkFmt, ErrInvalidPath, rel)
	}
	if v.scopeSet[rel] {
		return nil
	}
	target, err := os.Readlink(p)
	if err != nil {
		return err
	}
	if err := ensureSymlink(target, dst); err != nil {
		return err
	}
	v.baseline.Entries[rel] = baselineEntry{Kind: entryKindSymlink, Target: target}
	return nil
}

// projectFile copies an unclaimed regular file into the view and records its
// baseline stat and checksum.
func (v *viewProjection) projectFile(p, relPath, rel, dst string, d fs.DirEntry) error {
	if !d.Type().IsRegular() || v.scopeSet[rel] {
		return nil
	}
	if d.Name() == gitIgnoreFile {
		rules, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		v.baseline.Ignore.Files[rel] = string(rules)
	}
	info, err := d.Info()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
		return err
	}
	var baseDst string
	if v.baseDir != model.Empty {
		baseDst = filepath.Join(v.baseDir, relPath)
	}
	crc, hasCRC, err := v.copyFileFn(p, dst, baseDst, info.Mode().Perm(), info.ModTime())
	if err != nil {
		return err
	}
	dstInfo, err := os.Lstat(dst)
	if err != nil {
		return err
	}
	ino, ctimeNs := statInoCtime(dstInfo)
	v.baseline.Entries[rel] = baselineEntry{
		Kind:    entryKindFile,
		Ino:     ino,
		Size:    dstInfo.Size(),
		MtimeNs: dstInfo.ModTime().UnixNano(),
		CtimeNs: ctimeNs,
		CRC32C:  crc,
		HasCRC:  hasCRC,
	}
	return nil
}

// materializeOverlay writes every claimed path from VFS merged state via
// os.Root so no symlink can redirect writes outside stageDir, recording the
// withheld ones.
func (v *viewProjection) materializeOverlay(overlay map[string][]byte) error {
	stageRoot, err := os.OpenRoot(v.stageDir)
	if err != nil {
		return err
	}
	defer func() { _ = stageRoot.Close() }()
	for rel, content := range overlay {
		if v.excludes[rel] || v.classifier.sensitiveInspection(rel, false) || configCarriesCredentials(content) {
			v.baseline.Withheld = append(v.baseline.Withheld, rel)
			continue
		}
		if content == nil {
			continue
		}
		if path.Base(rel) == gitIgnoreFile {
			v.baseline.Ignore.Files[rel] = string(content)
		}
		if err := v.writeClaimed(stageRoot, rel, content); err != nil {
			return err
		}
	}
	return nil
}

// writeClaimed writes one claimed file into stageRoot, keeping the permission
// of the canonical file it replaces.
func (v *viewProjection) writeClaimed(stageRoot *os.Root, rel string, content []byte) error {
	relNative := filepath.FromSlash(rel)
	if dir := filepath.Dir(relNative); dir != model.CurrentDir {
		if err := stageRoot.MkdirAll(dir, shellDirMode); err != nil {
			return err
		}
	}
	perm := shellFileMode
	if baseInfo, err := os.Lstat(filepath.Join(v.canonRoot, relNative)); err == nil && baseInfo.Mode().IsRegular() {
		perm = baseInfo.Mode().Perm()
	}
	if err := stageRoot.WriteFile(relNative, content, perm); err != nil {
		return err
	}
	if perm != shellFileMode {
		return stageRoot.Chmod(relNative, perm)
	}
	return nil
}

// prepareOutboxView populates a lightweight read-only workspace view in viewDir
// via symlinks to non-sensitive entries of canonRoot, plus an isolated writable
// .takt-outbox directory for eligible unbound producers (PR-VFS-STG-10).
// The directories down to workdir are real, so a command that starts there
// reaches the view's outbox, not the workspace's, through "..".
func prepareOutboxView(canonRoot, viewDir, workdir string, excludes map[string]bool, classifier sensitiveClassifier) error {
	if err := os.RemoveAll(viewDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(viewDir, model.OutboxDirName), shellDirMode); err != nil {
		return err
	}
	return linkOutboxViewDir(canonRoot, viewDir, model.Empty, workdir, excludes, classifier)
}

// linkOutboxViewDir symlinks the non-sensitive entries of srcDir into dstDir,
// descending into directories that hold an excluded descendant, so only their
// permitted entries are linked, and into those that lead to workdir.
func linkOutboxViewDir(srcDir, dstDir, relPrefix, workdir string, excludes map[string]bool, classifier sensitiveClassifier) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		rel := name
		if relPrefix != model.Empty {
			rel = relPrefix + model.Slash + name
		}
		srcPath := filepath.Join(srcDir, name)
		if rel == model.OutboxDirName || excludes[rel] || classifier.sensitiveInspection(rel, resolvesToDir(entry, srcPath)) {
			continue
		}
		dstPath := filepath.Join(dstDir, name)
		if entry.IsDir() && (hasExcludedDescendant(rel, excludes) || pathUnder(workdir, rel)) {
			if err := os.MkdirAll(dstPath, shellDirMode); err != nil {
				return err
			}
			if err := linkOutboxViewDir(srcPath, dstPath, rel, workdir, excludes, classifier); err != nil {
				return err
			}
			continue
		}
		if err := os.Symlink(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

// readRegularFile reads p, named rel in refusals, only if it is still a
// regular file once opened: a final symlink is refused, and a FIFO or device
// that replaced the inspected file is detected without blocking on it.
func readRegularFile(p, rel string) ([]byte, error) {
	file, err := os.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ELOOP) {
		return nil, fmt.Errorf(texts.VFSProjectedNotRegularFmt, ErrInvalidPath, rel)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf(texts.VFSProjectedNotRegularFmt, ErrInvalidPath, rel)
	}
	return io.ReadAll(file)
}

// refuseLinkedAncestor fails when a directory on rel's path under stageDir is
// a symbolic link the baseline did not project unchanged. Capture reads
// claimed paths outside the shell's confinement and O_NOFOLLOW guards only
// the last component, so each ancestor is checked as the filesystem resolves
// it, which also catches an alias differing only in case.
func refuseLinkedAncestor(stageDir, rel string, baseline viewBaseline) error {
	parts := strings.Split(rel, model.Slash)
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], model.Slash)
		p := filepath.Join(stageDir, filepath.FromSlash(dir))
		info, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if projectedSymlinkIntact(baseline, dir, p) {
			continue
		}
		return fmt.Errorf(texts.VFSClaimedPathViaSymlinkFmt, ErrInvalidPath, rel, dir)
	}
	return nil
}

// harvestOutbox validates and reads regular non-sensitive files under
// stageDir/.takt-outbox (including nested subdirectories). Callers read it
// only once the shell that wrote it is confirmed terminated.
func harvestOutbox(stageDir string, classifier sensitiveClassifier) ([]outboxFile, error) {
	outboxRoot := filepath.Join(stageDir, model.OutboxDirName)
	info, err := os.Lstat(outboxRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf(texts.VFSProjectedOutboxSymlinkFmt, ErrInvalidPath, model.OutboxDirName)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf(texts.VFSProjectedNotRegularFmt, ErrInvalidPath, model.OutboxDirName)
	}
	var files []outboxFile
	err = filepath.WalkDir(outboxRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == outboxRoot {
			return err
		}
		relPath, relErr := filepath.Rel(stageDir, p)
		if relErr != nil {
			return relErr
		}
		rel := filepath.ToSlash(relPath)
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf(texts.VFSProjectedOutboxSymlinkFmt, ErrInvalidPath, rel)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf(texts.VFSProjectedNotRegularFmt, ErrInvalidPath, rel)
		}
		if classifier.sensitiveInspection(rel, false) {
			return fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptPathSensitive, map[string]string{prompts.VarPath: strconv.Quote(rel)}))
		}
		data, readErr := readRegularFile(p, rel)
		if readErr != nil {
			return readErr
		}
		files = append(files, outboxFile{rel: rel, content: data})
		return nil
	})
	return files, err
}

func ensureReadOnlyGitLink(canonRoot, stageDir string) error {
	gitSrc := filepath.Join(canonRoot, gitDirName)
	if _, err := os.Lstat(gitSrc); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return ensureSymlink(gitSrc, filepath.Join(stageDir, gitDirName))
}

func ensureSymlink(target, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
		return err
	}
	return os.Symlink(target, dst)
}

func copyRegularFile(src, dst string, mode fs.FileMode, modTime time.Time) (uint32, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	perm := mode & fs.ModePerm
	if perm == 0 {
		perm = shellFileMode
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return 0, err
	}
	h := crc32.New(crc32cTable)
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		_ = out.Close()
		return 0, err
	}
	if err := out.Close(); err != nil {
		return 0, err
	}
	if !modTime.IsZero() {
		_ = os.Chtimes(dst, modTime, modTime)
	}
	return h.Sum32(), nil
}

func fileCRC32C(p string) (uint32, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	h := crc32.New(crc32cTable)
	if _, err := io.Copy(h, f); err != nil {
		return 0, err
	}
	return h.Sum32(), nil
}

func intersectsScope(dirRel string, scope []string) bool {
	prefix := dirRel + model.Slash
	for _, s := range scope {
		if s == dirRel || strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func hasScopeDescendant(dirRel string, scope []string) bool {
	prefix := dirRel + model.Slash
	for _, s := range scope {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func filesEqual(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer func() { _ = fa.Close() }()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer func() { _ = fb.Close() }()
	const chunk = 32 * 1024
	ba := make([]byte, chunk)
	bb := make([]byte, chunk)
	for {
		na, erra := io.ReadFull(fa, ba)
		nb, errb := io.ReadFull(fb, bb)
		if erra != nil && !errors.Is(erra, io.EOF) && !errors.Is(erra, io.ErrUnexpectedEOF) {
			return false, erra
		}
		if errb != nil && !errors.Is(errb, io.EOF) && !errors.Is(errb, io.ErrUnexpectedEOF) {
			return false, errb
		}
		if na != nb || !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if erra != nil {
			return true, nil
		}
	}
}

func matchesBaselineContent(stagedPath, relPath, baseDir string, base baselineEntry) (bool, error) {
	if base.HasCRC {
		crc, err := fileCRC32C(stagedPath)
		if err != nil {
			return false, err
		}
		return crc == base.CRC32C, nil
	}
	if baseDir != model.Empty {
		return filesEqual(stagedPath, filepath.Join(baseDir, relPath))
	}
	return false, nil
}

func hasExcludedDescendant(dirRel string, excludes map[string]bool) bool {
	prefix := dirRel + model.Slash
	for ex := range excludes {
		if ex == dirRel || strings.HasPrefix(ex, prefix) {
			return true
		}
	}
	return false
}

func baselineDirSet(baseline viewBaseline) map[string]bool {
	dirs := make(map[string]bool)
	for rel := range baseline.Entries {
		for dir := path.Dir(rel); dir != model.CurrentDir && dir != model.Slash; dir = path.Dir(dir) {
			if dirs[dir] {
				break
			}
			dirs[dir] = true
		}
	}
	return dirs
}

// deltaScan carries the state of one harvestDelta inspection of stageDir
// against the prepare-time baseline.
type deltaScan struct {
	stageDir, baseDir  string
	scope              []string
	scopeSet           map[string]bool
	baseline           viewBaseline
	classifier         sensitiveClassifier
	ignore             *ignoreClassifier
	baseDirs           map[string]bool
	withinCoarseWindow bool
	oosSeen            map[string]bool
	outOfScope         []string
	newFiles           []string
}

// harvestDelta inspects stageDir against the prepare-time baseline after a
// command exits, extracting valid .takt-outbox files, ignoring newly created
// compiler/test caches, and listing out-of-scope edits or deletions, which
// the discarded view reverts.
func harvestDelta(stageDir, baseDir string, scope []string, baseline viewBaseline, classifier sensitiveClassifier) (shellDelta, error) {
	if info, err := os.Lstat(stageDir); err != nil {
		return shellDelta{}, fmt.Errorf(texts.VFSStagedViewUnavailableFmt, err)
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return shellDelta{}, fmt.Errorf(texts.VFSStagedViewNotDirFmt, ErrInvalidPath, stageDir)
	}
	ignore := &ignoreClassifier{rules: baseline.Ignore, parent: filepath.Dir(stageDir)}
	defer ignore.close()
	scan := &deltaScan{
		stageDir: stageDir, baseDir: baseDir,
		scope: scope, scopeSet: pathSet(scope),
		baseline: baseline, classifier: classifier,
		ignore:             ignore,
		baseDirs:           baselineDirSet(baseline),
		withinCoarseWindow: time.Now().UnixNano()-baseline.CreatedAtNs < int64(coarseStatGuard),
		oosSeen:            make(map[string]bool),
	}

	outboxFiles, err := harvestOutbox(stageDir, classifier)
	if err != nil {
		return shellDelta{}, err
	}
	if err := walkProjectedTree(stageDir, scan.visit); err != nil {
		return shellDelta{}, err
	}
	scan.reportNewFiles()
	scan.reportDeletions()
	slices.Sort(scan.outOfScope)
	return shellDelta{OutboxFiles: outboxFiles, OutOfScope: scan.outOfScope}, nil
}

func (s *deltaScan) addOutOfScope(rel string) {
	if !s.oosSeen[rel] {
		s.oosSeen[rel] = true
		s.outOfScope = append(s.outOfScope, rel)
	}
}

// refuseClaimed fails when rel is a claimed path, which must stay a regular
// file.
func (s *deltaScan) refuseClaimed(rel string) error {
	if s.scopeSet[rel] {
		return fmt.Errorf(texts.VFSProjectedNotRegularFmt, ErrInvalidPath, rel)
	}
	return nil
}

// visit classifies one staged entry as unchanged, new or out of scope.
func (s *deltaScan) visit(p, relPath, rel string, d fs.DirEntry) error {
	switch {
	case d.Type()&os.ModeSymlink != 0:
		if err := s.refuseClaimed(rel); err != nil {
			return err
		}
		if !projectedSymlinkIntact(s.baseline, rel, p) {
			s.addOutOfScope(rel)
		}
		return nil
	case d.IsDir():
		return s.visitDir(rel)
	case !d.Type().IsRegular():
		if err := s.refuseClaimed(rel); err != nil {
			return err
		}
		s.addOutOfScope(rel)
		return nil
	case s.scopeSet[rel]:
		return nil
	}
	return s.visitFile(p, relPath, rel, d)
}

// visitDir prunes newly created ignored build/dependency trees (e.g. `npm ci`
// recreating node_modules).
func (s *deltaScan) visitDir(rel string) error {
	if err := s.refuseClaimed(rel); err != nil {
		return err
	}
	if !intersectsScope(rel, s.scope) && !s.baseDirs[rel] && !s.classifier.sensitiveInspection(rel, true) {
		if isEphemeralOutput(rel+model.Slash) || s.ignore.ignored([]string{rel + model.Slash})[rel+model.Slash] {
			return fs.SkipDir
		}
	}
	return nil
}

// visitFile defers a file the baseline does not hold to reportNewFiles and
// reports one whose content changed.
func (s *deltaScan) visitFile(p, relPath, rel string, d fs.DirEntry) error {
	base, ok := s.baseline.Entries[rel]
	if !ok || base.Kind != entryKindFile {
		s.newFiles = append(s.newFiles, rel)
		return nil
	}
	info, err := d.Info()
	if err != nil {
		return err
	}
	changed, err := s.fileChanged(p, relPath, info, base)
	if err != nil {
		return err
	}
	if changed {
		s.addOutOfScope(rel)
	}
	return nil
}

// fileChanged compares a staged file with its baseline entry, reading content
// only when stat data cannot decide.
func (s *deltaScan) fileChanged(p, relPath string, info fs.FileInfo, base baselineEntry) (bool, error) {
	ino, ctimeNs := statInoCtime(info)
	statMatch := ino == base.Ino && info.Size() == base.Size &&
		info.ModTime().UnixNano() == base.MtimeNs && ctimeNs == base.CtimeNs
	if statMatch && !s.withinCoarseWindow {
		return false, nil
	}
	if !statMatch && info.Size() != base.Size {
		return true, nil
	}
	same, err := matchesBaselineContent(p, relPath, s.baseDir, base)
	return !same, err
}

// reportNewFiles reports new files that are neither ephemeral nor ignored;
// an ignored file is still reported when sensitive.
func (s *deltaScan) reportNewFiles() {
	if len(s.newFiles) == 0 {
		return
	}
	var checkRels []string
	for _, rel := range s.newFiles {
		if !s.classifier.sensitiveInspection(rel, false) && !isEphemeralOutput(rel) {
			checkRels = append(checkRels, rel)
		}
	}
	gitIgnored := s.ignore.ignored(checkRels)
	// Ephemeral output goes with the view whatever it holds, as its pruned
	// directories do.
	for _, rel := range s.newFiles {
		if isEphemeralOutput(rel) || (gitIgnored[rel] && !s.classifier.sensitiveInspection(rel, false)) {
			continue
		}
		s.addOutOfScope(rel)
	}
}

// reportDeletions reports out-of-scope deletions (regular files and projected
// symlinks) against the prepare-time baseline.
func (s *deltaScan) reportDeletions() {
	for rel := range s.baseline.Entries {
		if s.scopeSet[rel] {
			continue
		}
		if _, err := os.Lstat(filepath.Join(s.stageDir, filepath.FromSlash(rel))); errors.Is(err, os.ErrNotExist) {
			s.addOutOfScope(rel)
		}
	}
}

// revertedRoots names each reverted change by its shallowest ancestor holding
// no claimed path, so a reverted tree such as a virtualenv reads as one entry.
func revertedRoots(paths, scope []string) []string {
	var roots []string
	for _, rel := range paths {
		root, parts := rel, strings.Split(rel, model.Slash)
		for i := 1; i < len(parts); i++ {
			if dir := strings.Join(parts[:i], model.Slash); !intersectsScope(dir, scope) {
				root = dir + model.Slash
				break
			}
		}
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots
}

func isEphemeralOutput(rel string) bool {
	parts := strings.Split(rel, model.Slash)
	for i := 0; i < len(parts)-1; i++ {
		if heavyIgnoredDirs[parts[i]] {
			return true
		}
	}
	for _, raw := range defaultEphemeralPatterns {
		dirOnly := strings.HasSuffix(raw, model.Slash)
		pat := strings.TrimSuffix(raw, model.Slash)
		if dirOnly {
			for i := 0; i < len(parts)-1; i++ {
				if ok, _ := path.Match(pat, parts[i]); ok {
					return true
				}
			}
			continue
		}
		for _, part := range parts {
			if ok, _ := path.Match(pat, part); ok {
				return true
			}
		}
	}
	return false
}
