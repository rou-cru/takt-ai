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
}

type copyViewFileFn func(src, dst string, mode fs.FileMode, modTime time.Time) (crc32c uint32, hasCRC bool, err error)

// syncViewTree populates a fresh per-call stageDir from rootDir, keeping .git
// and un-scoped heavy dependency dirs linked read-only, omitting excludes,
// materializing claimed paths from overlay, and recording the projected baseline.
func syncViewTree(
	rootDir, stageDir string,
	excludes map[string]bool,
	scope []string,
	overlay map[string][]byte,
	copyFileFn copyViewFileFn,
) (viewBaseline, error) {
	canonRoot, err := canonicalPathInRoot("", rootDir)
	if err != nil {
		return viewBaseline{}, err
	}
	if err := os.RemoveAll(stageDir); err != nil {
		return viewBaseline{}, err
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
	baseline := viewBaseline{Entries: make(map[string]baselineEntry)}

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
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
			return err
		}
		crc, hasCRC, copyErr := copyFileFn(p, dst, info.Mode().Perm(), info.ModTime())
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

	// Materialize every claimed path from VFS merged state.
	for rel, content := range overlay {
		if excludes[rel] || sensitiveInspection(rel, false) || content == nil {
			continue
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
			return viewBaseline{}, err
		}
		perm := shellFileMode
		if baseInfo, lerr := os.Lstat(filepath.Join(canonRoot, filepath.FromSlash(rel))); lerr == nil && baseInfo.Mode().IsRegular() {
			perm = baseInfo.Mode().Perm()
		}
		if err := os.WriteFile(dst, content, perm); err != nil {
			return viewBaseline{}, err
		}
		if perm != shellFileMode {
			if err := os.Chmod(dst, perm); err != nil {
				return viewBaseline{}, err
			}
		}
	}

	baseline.CreatedAtNs = time.Now().UnixNano()
	return baseline, nil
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
// compiler/test caches, and reporting any out-of-scope edits or deletions.
func harvestDelta(rootDir, stageDir string, scope []string, baseline viewBaseline) (shellDelta, error) {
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
	baseDirs := baselineDirSet(baseline)
	oosSeen := make(map[string]bool)
	addOutOfScope := func(rel string) {
		if !oosSeen[rel] {
			oosSeen[rel] = true
			res.OutOfScope = append(res.OutOfScope, rel)
		}
	}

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
		if rel == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if rel == model.OutboxDirName || strings.HasPrefix(rel, model.OutboxDirName+"/") {
				return fmt.Errorf("%w: projected outbox path %q cannot be a symlink", ErrInvalidPath, rel)
			}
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
			if rel == model.OutboxDirName {
				return nil
			}
			// Skip newly created ignored build/dependency trees (e.g. `npm ci` recreating node_modules).
			if !intersectsScope(rel, scope) && !baseDirs[rel] && !sensitiveInspection(rel, true) {
				if isEphemeralOutput(rel+"/") || checkGitIgnore(canonRoot, []string{rel})[rel] {
					return fs.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			if scopeSet[rel] || strings.HasPrefix(rel, model.OutboxDirName+"/") {
				return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
			}
			addOutOfScope(rel)
			return nil
		}
		if scopeSet[rel] {
			return nil
		}
		if strings.HasPrefix(rel, model.OutboxDirName+"/") {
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
			if base.HasCRC && withinCoarseWindow {
				crc, crcErr := fileCRC32C(p)
				if crcErr != nil {
					return crcErr
				}
				if crc != base.CRC32C {
					addOutOfScope(rel)
				}
			}
			return nil
		}
		if base.HasCRC && info.Size() == base.Size {
			crc, crcErr := fileCRC32C(p)
			if crcErr != nil {
				return crcErr
			}
			if crc == base.CRC32C {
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
			if !sensitiveInspection(rel, false) && !sensitiveInspection(rel, true) && !isEphemeralOutput(rel) {
				checkRels = append(checkRels, rel)
			}
		}
		gitIgnored := checkGitIgnore(canonRoot, checkRels)
		for _, rel := range newFiles {
			if !sensitiveInspection(rel, false) && !sensitiveInspection(rel, true) && (isEphemeralOutput(rel) || gitIgnored[rel]) {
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

	if len(res.OutOfScope) > 0 {
		slices.Sort(res.OutOfScope)
		return shellDelta{}, fmt.Errorf("%w: %s", ErrScopeDenied, outOfScopePrompt(res.OutOfScope))
	}
	return res, nil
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
