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
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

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

type stagedChange struct {
	rel     string
	content []byte
}

type shellDelta struct {
	OutboxFiles []outboxFile
	OutOfScope  []string
}

// syncViewTree builds or refreshes stageDir from rootDir, keeping .git and
// un-scoped heavy dependency dirs linked read-only, omitting excludes, and
// applying staged overlay deltas (and tombstones).
func syncViewTree(
	rootDir, stageDir string,
	excludes map[string]bool,
	scope []string,
	overlay map[string][]byte,
	copyFileFn func(src, dst string, mode fs.FileMode, modTime time.Time) error,
) error {
	canonRoot, err := canonicalPathInRoot("", rootDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stageDir, shellDirMode); err != nil {
		return err
	}

	symlinks := make(map[string]bool)
	if err := ensureReadOnlyGitLink(canonRoot, stageDir); err != nil {
		return err
	}
	symlinks[".git"] = true

	// Reset .takt-outbox inside the view so CompleteShell only inspects
	// artifacts produced by the upcoming command.
	stageOutbox := filepath.Join(stageDir, model.OutboxDirName)
	if err := os.RemoveAll(stageOutbox); err != nil {
		return err
	}
	if err := os.MkdirAll(stageOutbox, shellDirMode); err != nil {
		return err
	}

	expected := make(map[string]bool)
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
		if excludes[rel] || sensitiveInspection(rel, d.IsDir()) {
			if err := os.RemoveAll(filepath.Join(stageDir, relPath)); err != nil {
				return err
			}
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
				symlinks[rel] = true
				expected[rel] = true
				return fs.SkipDir
			}
			expected[rel] = true
			return ensureDir(dst)
		}

		if d.Type()&os.ModeSymlink != 0 {
			expected[rel] = true
			symlinks[rel] = true
			target, readErr := os.Readlink(p)
			if readErr != nil {
				return readErr
			}
			return ensureSymlink(target, dst)
		}

		if !d.Type().IsRegular() {
			return nil
		}
		expected[rel] = true
		if _, staged := overlay[rel]; staged {
			// Overlay applies the staged version (or deletion) below.
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
			return err
		}
		if dstInfo, lerr := os.Lstat(dst); lerr == nil {
			if dstInfo.Mode().IsRegular() && dstInfo.Size() == info.Size() && dstInfo.ModTime().UnixNano() == info.ModTime().UnixNano() && !slices.Contains(scope, rel) {
				return nil
			}
			if removeErr := os.RemoveAll(dst); removeErr != nil {
				return removeErr
			}
		}
		return copyFileFn(p, dst, info.Mode().Perm(), info.ModTime())
	})
	if walkErr != nil {
		return walkErr
	}

	// Remove stale files/dirs in stageDir not present in workspace or active overlay.
	pruneStaleViewEntries(stageDir, expected, overlay, symlinks)

	// Materialize staged deltas and tombstones.
	for rel, content := range overlay {
		if excludes[rel] || sensitiveInspection(rel, false) {
			continue
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if content == nil {
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
			return err
		}
		perm := shellFileMode
		if baseInfo, lerr := os.Lstat(filepath.Join(canonRoot, filepath.FromSlash(rel))); lerr == nil && baseInfo.Mode().IsRegular() {
			perm = baseInfo.Mode().Perm()
		}
		if existing, rerr := os.ReadFile(dst); rerr == nil && bytes.Equal(existing, content) {
			if info, lerr := os.Lstat(dst); lerr == nil && info.Mode().IsRegular() && info.Mode().Perm() == perm {
				continue
			}
		}
		_ = os.RemoveAll(dst)
		if err := os.WriteFile(dst, content, perm); err != nil {
			return err
		}
		if perm != shellFileMode {
			if err := os.Chmod(dst, perm); err != nil {
				return err
			}
		}
	}

	return nil
}

func pruneStaleViewEntries(stageDir string, expected map[string]bool, overlay map[string][]byte, symlinks map[string]bool) {
	var toDelete []string
	_ = filepath.WalkDir(stageDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == stageDir {
			return nil
		}
		relPath, relErr := filepath.Rel(stageDir, p)
		if relErr != nil {
			return nil
		}
		rel := filepath.ToSlash(relPath)
		if rel == ".git" || rel == model.OutboxDirName {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if symlinks[rel] {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		content, staged := overlay[rel]
		if staged && content != nil {
			return nil
		}
		if staged && content == nil {
			toDelete = append(toDelete, p)
			return nil
		}
		if !expected[rel] && !hasExpectedChild(rel, expected, overlay) {
			toDelete = append(toDelete, p)
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
	for _, p := range toDelete {
		_ = os.RemoveAll(p)
	}
}

func hasExpectedChild(dirRel string, expected map[string]bool, overlay map[string][]byte) bool {
	prefix := dirRel + "/"
	for k := range expected {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	for k, v := range overlay {
		if v != nil && strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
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

func ensureDir(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.IsDir() {
			return nil
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return os.MkdirAll(dir, shellDirMode)
}

func ensureSymlink(target, dst string) error {
	if info, err := os.Lstat(dst); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if cur, rerr := os.Readlink(dst); rerr == nil && cur == target {
				return nil
			}
		}
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
		return err
	}
	return os.Symlink(target, dst)
}

func copyRegularFile(src, dst string, mode fs.FileMode, modTime time.Time) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	perm := mode & fs.ModePerm
	if perm == 0 {
		perm = shellFileMode
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if !modTime.IsZero() {
		_ = os.Chtimes(dst, modTime, modTime)
	}
	return nil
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

func hasExcludedDescendant(dirRel string, excludes map[string]bool) bool {
	prefix := dirRel + "/"
	for ex := range excludes {
		if ex == dirRel || strings.HasPrefix(ex, prefix) {
			return true
		}
	}
	return false
}

func filesEqual(aPath, bPath string) (bool, error) {
	a, err := os.Open(aPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = a.Close() }()
	b, err := os.Open(bPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = b.Close() }()
	bufA := make([]byte, 32*1024)
	bufB := make([]byte, 32*1024)
	for {
		nA, errA := io.ReadFull(a, bufA)
		nB, errB := io.ReadFull(b, bufB)
		if nA != nB || !bytes.Equal(bufA[:nA], bufB[:nB]) {
			return false, nil
		}
		if errA == io.EOF && errB == io.EOF {
			return true, nil
		}
		if errA == io.ErrUnexpectedEOF && errB == io.ErrUnexpectedEOF {
			return true, nil
		}
		if errA != nil && errA != io.EOF && errA != io.ErrUnexpectedEOF {
			return false, errA
		}
		if errB != nil && errB != io.EOF && errB != io.ErrUnexpectedEOF {
			return false, errB
		}
		if (errA == io.EOF || errA == io.ErrUnexpectedEOF) != (errB == io.EOF || errB == io.ErrUnexpectedEOF) {
			return false, nil
		}
	}
}

// harvestDelta inspects stageDir against the physical workspace baseline after
// a command exits, extracting valid .takt-outbox files, cleaning newly created
// ignored compiler/test caches, and reverting out-of-scope edits/deletions
// before reporting ErrScopeDenied.
func harvestDelta(rootDir, stageDir string, scope []string) (shellDelta, error) {
	var res shellDelta
	if _, err := os.Stat(stageDir); errors.Is(err, os.ErrNotExist) {
		return res, nil
	} else if err != nil {
		return res, err
	}
	canonRoot, err := canonicalPathInRoot("", rootDir)
	if err != nil {
		return res, err
	}
	scopeSet := make(map[string]bool, len(scope))
	for _, rel := range scope {
		scopeSet[rel] = true
	}

	type newEntry struct {
		rel  string
		path string
	}
	var newFiles []newEntry

	walkErr := filepath.WalkDir(stageDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == stageDir {
			return err
		}
		relPath, relErr := filepath.Rel(stageDir, p)
		if relErr != nil {
			return relErr
		}
		rel := filepath.ToSlash(relPath)
		if rel == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		basePath := filepath.Join(canonRoot, relPath)
		if d.Type()&os.ModeSymlink != 0 {
			if heavyIgnoredDirs[d.Name()] && !intersectsScope(rel, scope) {
				return nil
			}
			if baseInfo, lerr := os.Lstat(basePath); lerr == nil && baseInfo.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			if rel == model.OutboxDirName || strings.HasPrefix(rel, model.OutboxDirName+"/") {
				return fmt.Errorf("%w: projected outbox path %q cannot be a symlink", ErrInvalidPath, rel)
			}
			if scopeSet[rel] {
				return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
			}
			_ = os.Remove(p)
			res.OutOfScope = append(res.OutOfScope, rel)
			return nil
		}
		if d.IsDir() {
			if scopeSet[rel] {
				return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
			}
			return nil
		}
		if scopeSet[rel] {
			return nil
		}
		if strings.HasPrefix(rel, model.OutboxDirName+"/") {
			if !d.Type().IsRegular() {
				return fmt.Errorf("%w: projected outbox path %q is not a regular file", ErrInvalidPath, rel)
			}
			if sensitiveInspection(rel, false) || sensitiveInspection(rel, true) {
				return fmt.Errorf("%w: %q is a sensitive path; use declared non-secret inputs", ErrScopeDenied, rel)
			}
			data, readErr := os.ReadFile(p)
			if readErr != nil {
				return readErr
			}
			res.OutboxFiles = append(res.OutboxFiles, outboxFile{rel: rel, content: data})
			return nil
		}

		baseInfo, baseErr := os.Lstat(basePath)
		if baseErr == nil && baseInfo.Mode().IsRegular() {
			info, statErr := d.Info()
			if statErr != nil {
				return statErr
			}
			if info.Size() == baseInfo.Size() && info.ModTime().UnixNano() == baseInfo.ModTime().UnixNano() {
				return nil
			}
			same, cmpErr := filesEqual(p, basePath)
			if cmpErr != nil {
				return cmpErr
			}
			if same {
				return nil
			}
			restoreFromWorkspace(canonRoot, stageDir, rel)
			res.OutOfScope = append(res.OutOfScope, rel)
			return nil
		}

		newFiles = append(newFiles, newEntry{rel: rel, path: p})
		return nil
	})
	if walkErr != nil {
		return shellDelta{}, walkErr
	}

	if len(newFiles) > 0 {
		var checkRels []string
		for _, nf := range newFiles {
			if !sensitiveInspection(nf.rel, false) && !sensitiveInspection(nf.rel, true) && !isEphemeralOutput(nf.rel) {
				checkRels = append(checkRels, nf.rel)
			}
		}
		gitIgnored := checkGitIgnore(canonRoot, checkRels)
		for _, nf := range newFiles {
			_ = os.Remove(nf.path)
			if !sensitiveInspection(nf.rel, false) && !sensitiveInspection(nf.rel, true) && (isEphemeralOutput(nf.rel) || gitIgnored[nf.rel]) {
				continue
			}
			res.OutOfScope = append(res.OutOfScope, nf.rel)
		}
	}

	// Detect out-of-scope deletions against canonRoot.
	_ = filepath.WalkDir(canonRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == canonRoot {
			return err
		}
		relPath, relErr := filepath.Rel(canonRoot, p)
		if relErr != nil {
			return nil
		}
		rel := filepath.ToSlash(relPath)
		if rel == ".git" || rel == model.OutboxDirName || rel == ".codegraph" || sensitiveInspection(rel, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if heavyIgnoredDirs[d.Name()] && !intersectsScope(rel, scope) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || scopeSet[rel] {
			return nil
		}
		if _, lerr := os.Lstat(filepath.Join(stageDir, relPath)); errors.Is(lerr, os.ErrNotExist) {
			restoreFromWorkspace(canonRoot, stageDir, rel)
			res.OutOfScope = append(res.OutOfScope, rel)
		}
		return nil
	})

	if len(res.OutOfScope) > 0 {
		slices.Sort(res.OutOfScope)
		return shellDelta{}, fmt.Errorf("%w: %s", ErrScopeDenied, outOfScopePrompt(res.OutOfScope))
	}
	return res, nil
}

func restoreFromWorkspace(rootDir, stageDir, rel string) {
	src := filepath.Join(rootDir, filepath.FromSlash(rel))
	dst := filepath.Join(stageDir, filepath.FromSlash(rel))
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() {
		_ = os.RemoveAll(dst)
		return
	}
	_ = os.RemoveAll(dst)
	_ = os.MkdirAll(filepath.Dir(dst), shellDirMode)
	_ = copyRegularFile(src, dst, info.Mode().Perm(), info.ModTime())
}

func isEphemeralOutput(rel string) bool {
	parts := strings.Split(rel, "/")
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

func checkGitIgnore(canonRoot string, rels []string) map[string]bool {
	ignored := make(map[string]bool)
	if len(rels) == 0 {
		return ignored
	}
	if _, err := os.Lstat(filepath.Join(canonRoot, ".git")); err != nil {
		return ignored
	}
	var stdin bytes.Buffer
	for _, rel := range rels {
		stdin.WriteString(rel)
		stdin.WriteByte(0)
	}
	cmd := exec.Command("git", "-C", canonRoot, "check-ignore", "--no-index", "--stdin", "-z")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	cmd.Stdin = &stdin
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return ignored
		}
	}
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) > 0 {
			ignored[string(entry)] = true
		}
	}
	return ignored
}
