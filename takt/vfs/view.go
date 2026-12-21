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
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rou-cru/takt-ai/takt/model"
)

// heavyIgnoredDirs are dependency/build directories linked read-only into
// selective staged views whenever they do not intersect an author's scope or
// contain sensitive paths, avoiding multi-thousand-file copies on ext4.
var heavyIgnoredDirs = map[string]bool{
	"node_modules": true,
	".venv":        true,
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

type baselineEntry struct {
	Kind    string `json:"kind"` // "file" or "symlink"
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
	canonRoot, err := canonicalPathInRoot("", rootDir)
	if err != nil {
		return viewBaseline{}, err
	}
	if err := os.RemoveAll(stageDir); err != nil {
		return viewBaseline{}, err
	}
	if baseDir != "" {
		if err := os.RemoveAll(baseDir); err != nil {
			return viewBaseline{}, err
		}
	}
	if err := os.MkdirAll(stageDir, shellDirMode); err != nil {
		return viewBaseline{}, err
	}
	if err := ensureReadOnlyGitLink(canonRoot, stageDir); err != nil {
		return viewBaseline{}, err
	}
	if err := os.MkdirAll(filepath.Join(stageDir, model.OutboxDirName), shellDirMode); err != nil {
		return viewBaseline{}, err
	}

	scopeSet := make(map[string]bool, len(scope))
	for _, rel := range scope {
		scopeSet[rel] = true
	}
	baseline := viewBaseline{Entries: make(map[string]baselineEntry), Ignore: newIgnoreRules(canonRoot)}

	walkErr := filepath.WalkDir(canonRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == canonRoot {
			return err
		}
		relPath, relErr := filepath.Rel(canonRoot, p)
		if relErr != nil {
			return relErr
		}
		rel := filepath.ToSlash(relPath)
		if rel == ".git" || rel == model.OutboxDirName {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		isDir := d.IsDir()
		if d.Type()&os.ModeSymlink != 0 {
			if info, serr := os.Stat(p); serr == nil && info.IsDir() {
				isDir = true
			}
		}
		if excludes[rel] || classifier.sensitiveInspection(rel, isDir) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		dst := filepath.Join(stageDir, relPath)
		if d.IsDir() {
			if heavyIgnoredDirs[d.Name()] && !intersectsScope(rel, scope) && !hasExcludedDescendant(rel, excludes) {
				if err := ensureSymlink(p, dst); err != nil {
					return err
				}
				baseline.Entries[rel] = baselineEntry{Kind: "symlink", Target: p}
				return fs.SkipDir
			}
			return os.MkdirAll(dst, shellDirMode)
		}

		if d.Type()&os.ModeSymlink != 0 {
			if hasScopeDescendant(rel, scope) {
				return fmt.Errorf("%w: claimed path ancestor %q is a symlink", ErrInvalidPath, rel)
			}
			if scopeSet[rel] {
				return nil
			}
			target, readErr := os.Readlink(p)
			if readErr != nil {
				return readErr
			}
			if err := ensureSymlink(target, dst); err != nil {
				return err
			}
			baseline.Entries[rel] = baselineEntry{Kind: "symlink", Target: target}
			return nil
		}

		if !d.Type().IsRegular() || scopeSet[rel] {
			return nil
		}
		if d.Name() == ".gitignore" {
			rules, readErr := os.ReadFile(p)
			if readErr != nil {
				return readErr
			}
			baseline.Ignore.Files[rel] = string(rules)
		}
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
			return err
		}
		var baseDst string
		if baseDir != "" {
			baseDst = filepath.Join(baseDir, relPath)
		}
		crc, hasCRC, copyErr := copyFileFn(p, dst, baseDst, info.Mode().Perm(), info.ModTime())
		if copyErr != nil {
			return copyErr
		}
		dstInfo, lerr := os.Lstat(dst)
		if lerr != nil {
			return lerr
		}
		ino, ctimeNs := statInoCtime(dstInfo)
		baseline.Entries[rel] = baselineEntry{
			Kind:    "file",
			Ino:     ino,
			Size:    dstInfo.Size(),
			MtimeNs: dstInfo.ModTime().UnixNano(),
			CtimeNs: ctimeNs,
			CRC32C:  crc,
			HasCRC:  hasCRC,
		}
		return nil
	})
	if walkErr != nil {
		return viewBaseline{}, walkErr
	}

	// Materialize every claimed path from VFS merged state via os.Root so no
	// symlink can redirect writes outside stageDir.
	stageRoot, err := os.OpenRoot(stageDir)
	if err != nil {
		return viewBaseline{}, err
	}
	defer func() { _ = stageRoot.Close() }()
	for rel, content := range overlay {
		if excludes[rel] || classifier.sensitiveInspection(rel, false) || configCarriesCredentials(content) {
			baseline.Withheld = append(baseline.Withheld, rel)
			continue
		}
		if content == nil {
			continue
		}
		if path.Base(rel) == ".gitignore" {
			baseline.Ignore.Files[rel] = string(content)
		}
		relNative := filepath.FromSlash(rel)
		if dir := filepath.Dir(relNative); dir != "." {
			if err := stageRoot.MkdirAll(dir, shellDirMode); err != nil {
				return viewBaseline{}, err
			}
		}
		perm := shellFileMode
		if baseInfo, lerr := os.Lstat(filepath.Join(canonRoot, relNative)); lerr == nil && baseInfo.Mode().IsRegular() {
			perm = baseInfo.Mode().Perm()
		}
		if err := stageRoot.WriteFile(relNative, content, perm); err != nil {
			return viewBaseline{}, err
		}
		if perm != shellFileMode {
			if err := stageRoot.Chmod(relNative, perm); err != nil {
				return viewBaseline{}, err
			}
		}
	}

	baseline.CreatedAtNs = time.Now().UnixNano()
	return baseline, nil
}

// prepareOutboxView populates a lightweight read-only workspace view in viewDir
// via symlinks to non-sensitive entries of canonRoot, plus an isolated writable
// .takt-outbox directory for eligible unbound producers (PR-VFS-STG-10).
func prepareOutboxView(canonRoot, viewDir string, excludes map[string]bool, classifier sensitiveClassifier) error {
	if err := os.RemoveAll(viewDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(viewDir, model.OutboxDirName), shellDirMode); err != nil {
		return err
	}
	var linkDir func(srcDir, dstDir, relPrefix string) error
	linkDir = func(srcDir, dstDir, relPrefix string) error {
		entries, err := os.ReadDir(srcDir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			rel := name
			if relPrefix != "" {
				rel = relPrefix + "/" + name
			}
			if rel == model.OutboxDirName {
				continue
			}
			isDir := entry.IsDir()
			srcPath := filepath.Join(srcDir, name)
			if entry.Type()&os.ModeSymlink != 0 {
				if info, serr := os.Stat(srcPath); serr == nil && info.IsDir() {
					isDir = true
				}
			}
			if excludes[rel] || classifier.sensitiveInspection(rel, isDir) {
				continue
			}
			dstPath := filepath.Join(dstDir, name)
			if entry.IsDir() && hasExcludedDescendant(rel, excludes) {
				if err := os.MkdirAll(dstPath, shellDirMode); err != nil {
					return err
				}
				if err := linkDir(srcPath, dstPath, rel); err != nil {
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
	return linkDir(canonRoot, viewDir, "")
}

// readRegularFile reads p, named rel in refusals, only if it is still a
// regular file once opened: a final symlink is refused, and a FIFO or device
// that replaced the inspected file is detected without blocking on it.
func readRegularFile(p, rel string) ([]byte, error) {
	file, err := os.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ELOOP) {
		return nil, fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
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
		return nil, fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
	}
	return io.ReadAll(file)
}

// refuseLinkedAncestor fails when a directory on rel's path under stageDir is
// a symbolic link the baseline did not project unchanged. Capture reads
// claimed paths outside the shell's confinement and O_NOFOLLOW guards only
// the last component, so each ancestor is checked as the filesystem resolves
// it, which also catches an alias differing only in case.
func refuseLinkedAncestor(stageDir, rel string, baseline viewBaseline) error {
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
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
		if base, ok := baseline.Entries[dir]; ok && base.Kind == "symlink" {
			if target, rerr := os.Readlink(p); rerr == nil && target == base.Target {
				continue
			}
		}
		return fmt.Errorf("%w: claimed path %q is reached through the symbolic link %q", ErrInvalidPath, rel, dir)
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
		return nil, fmt.Errorf("%w: projected outbox path %q cannot be a symlink", ErrInvalidPath, model.OutboxDirName)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, model.OutboxDirName)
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
			return fmt.Errorf("%w: projected outbox path %q cannot be a symlink", ErrInvalidPath, rel)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
		}
		if classifier.sensitiveInspection(rel, false) {
			return fmt.Errorf("%w: %q is a sensitive path; use declared non-secret inputs", ErrScopeDenied, rel)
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
	gitSrc := filepath.Join(canonRoot, ".git")
	if _, err := os.Lstat(gitSrc); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return ensureSymlink(gitSrc, filepath.Join(stageDir, ".git"))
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
	prefix := dirRel + "/"
	for _, s := range scope {
		if s == dirRel || strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func hasScopeDescendant(dirRel string, scope []string) bool {
	prefix := dirRel + "/"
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
	if baseDir != "" {
		return filesEqual(stagedPath, filepath.Join(baseDir, relPath))
	}
	return false, nil
}

func hasExcludedDescendant(dirRel string, excludes map[string]bool) bool {
	prefix := dirRel + "/"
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
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if dirs[dir] {
				break
			}
			dirs[dir] = true
		}
	}
	return dirs
}

// harvestDelta inspects stageDir against the prepare-time baseline after a
// command exits, extracting valid .takt-outbox files, ignoring newly created
// compiler/test caches, and listing out-of-scope edits or deletions, which
// the discarded view reverts.
func harvestDelta(stageDir, baseDir string, scope []string, baseline viewBaseline, classifier sensitiveClassifier) (shellDelta, error) {
	var res shellDelta
	if info, err := os.Lstat(stageDir); err != nil {
		return res, fmt.Errorf("vfs: staged view unavailable: %w", err)
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return res, fmt.Errorf("%w: staged view %q is not a directory", ErrInvalidPath, stageDir)
	}
	scopeSet := make(map[string]bool, len(scope))
	for _, rel := range scope {
		scopeSet[rel] = true
	}
	ignore := &ignoreClassifier{rules: baseline.Ignore, parent: filepath.Dir(stageDir)}
	defer ignore.close()
	baseDirs := baselineDirSet(baseline)
	oosSeen := make(map[string]bool)
	addOutOfScope := func(rel string) {
		if !oosSeen[rel] {
			oosSeen[rel] = true
			res.OutOfScope = append(res.OutOfScope, rel)
		}
	}

	outboxFiles, err := harvestOutbox(stageDir, classifier)
	if err != nil {
		return shellDelta{}, err
	}
	res.OutboxFiles = outboxFiles

	var newFiles []string
	withinCoarseWindow := time.Now().UnixNano()-baseline.CreatedAtNs < int64(coarseStatGuard)

	walkErr := filepath.WalkDir(stageDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == stageDir {
			return err
		}
		relPath, relErr := filepath.Rel(stageDir, p)
		if relErr != nil {
			return relErr
		}
		rel := filepath.ToSlash(relPath)
		if rel == ".git" || rel == model.OutboxDirName {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if scopeSet[rel] {
				return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
			}
			if base, ok := baseline.Entries[rel]; ok && base.Kind == "symlink" {
				if target, rerr := os.Readlink(p); rerr == nil && target == base.Target {
					return nil
				}
			}
			addOutOfScope(rel)
			return nil
		}
		if d.IsDir() {
			if scopeSet[rel] {
				return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
			}
			// Skip newly created ignored build/dependency trees (e.g. `npm ci` recreating node_modules).
			if !intersectsScope(rel, scope) && !baseDirs[rel] && !classifier.sensitiveInspection(rel, true) {
				if isEphemeralOutput(rel+"/") || ignore.ignored([]string{rel + "/"})[rel+"/"] {
					return fs.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			if scopeSet[rel] {
				return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
			}
			addOutOfScope(rel)
			return nil
		}
		if scopeSet[rel] {
			return nil
		}

		base, ok := baseline.Entries[rel]
		if !ok || base.Kind != "file" {
			newFiles = append(newFiles, rel)
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		ino, ctimeNs := statInoCtime(info)
		statMatch := ino == base.Ino && info.Size() == base.Size &&
			info.ModTime().UnixNano() == base.MtimeNs && ctimeNs == base.CtimeNs
		if statMatch {
			if withinCoarseWindow {
				same, matchErr := matchesBaselineContent(p, relPath, baseDir, base)
				if matchErr != nil {
					return matchErr
				}
				if !same {
					addOutOfScope(rel)
				}
			}
			return nil
		}
		if info.Size() == base.Size {
			same, matchErr := matchesBaselineContent(p, relPath, baseDir, base)
			if matchErr != nil {
				return matchErr
			}
			if same {
				return nil
			}
		}
		addOutOfScope(rel)
		return nil
	})
	if walkErr != nil {
		return shellDelta{}, walkErr
	}

	if len(newFiles) > 0 {
		var checkRels []string
		for _, rel := range newFiles {
			if !classifier.sensitiveInspection(rel, false) && !isEphemeralOutput(rel) {
				checkRels = append(checkRels, rel)
			}
		}
		gitIgnored := ignore.ignored(checkRels)
		// Ephemeral output goes with the view whatever it holds, as its pruned
		// directories do; only an ignored file is still reported when sensitive.
		for _, rel := range newFiles {
			if isEphemeralOutput(rel) || (gitIgnored[rel] && !classifier.sensitiveInspection(rel, false)) {
				continue
			}
			addOutOfScope(rel)
		}
	}

	// Detect out-of-scope deletions (regular files and projected symlinks) against the prepare-time baseline.
	for rel := range baseline.Entries {
		if scopeSet[rel] {
			continue
		}
		if _, lerr := os.Lstat(filepath.Join(stageDir, filepath.FromSlash(rel))); errors.Is(lerr, os.ErrNotExist) {
			addOutOfScope(rel)
		}
	}

	slices.Sort(res.OutOfScope)
	return res, nil
}

// revertedRoots names each reverted change by its shallowest ancestor holding
// no claimed path, so a reverted tree such as a virtualenv reads as one entry.
func revertedRoots(paths, scope []string) []string {
	var roots []string
	for _, rel := range paths {
		root, parts := rel, strings.Split(rel, "/")
		for i := 1; i < len(parts); i++ {
			if dir := strings.Join(parts[:i], "/"); !intersectsScope(dir, scope) {
				root = dir + "/"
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
	parts := strings.Split(rel, "/")
	for i := 0; i < len(parts)-1; i++ {
		if heavyIgnoredDirs[parts[i]] {
			return true
		}
	}
	for _, raw := range defaultEphemeralPatterns {
		dirOnly := strings.HasSuffix(raw, "/")
		pat := strings.TrimSuffix(raw, "/")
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
