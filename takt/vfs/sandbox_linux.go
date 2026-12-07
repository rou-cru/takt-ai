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

//go:build linux

package vfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/landlock-lsm/go-landlock/landlock"
	ll "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"golang.org/x/sys/unix"
)

const landlockApplyEnv = "TAKT_VFS_LANDLOCK_APPLY_SPEC"

func init() {
	specPath := os.Getenv(landlockApplyEnv)
	if specPath == "" {
		return
	}
	if len(os.Args) < 5 || os.Args[1] != "vfs" || os.Args[2] != "exec" || os.Args[3] != "--apply-spec" || os.Args[4] != specPath {
		return
	}
	_ = os.Unsetenv(landlockApplyEnv)
	if err := applySandboxAndExec(specPath); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(ShellNotAdmitted)
	}
	os.Exit(0)
}

func execConfined(ctx context.Context, specPath string, p SandboxPolicy, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if _, err := probeLandlockABI(); err != nil {
		return ShellNotAdmitted, err
	}
	exe, err := os.Executable()
	if err != nil {
		return ShellNotAdmitted, err
	}
	cmd := exec.CommandContext(ctx, exe, "vfs", "exec", "--apply-spec", specPath)
	prefix := landlockApplyEnv + "="
	baseEnv := os.Environ()
	env := make([]string, 0, len(baseEnv)+1)
	for _, kv := range baseEnv {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, prefix+specPath)
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return superviseProcessGroup(ctx, cmd, p.ConfirmPath)
}

func probeLandlockABI() (int, error) {
	abi, err := ll.LandlockGetABIVersion()
	if err != nil || abi < 1 {
		if err == nil {
			err = errors.New("ABI < 1")
		}
		return 0, fmt.Errorf("%w: Linux Landlock LSM unavailable: %w", ErrSandboxUnavailable, err)
	}
	return abi, nil
}

func applySandboxAndExec(specPath string) error {
	abi, err := probeLandlockABI()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(specPath)
	if err != nil {
		return err
	}
	var p SandboxPolicy
	if err := json.Unmarshal(data, &p); err != nil {
		return fmt.Errorf("vfs: invalid sandbox spec: %w", err)
	}
	if err := validateSandboxPolicy(p); err != nil {
		return err
	}
	rules, err := buildLandlockRules(p, abi)
	if err != nil {
		return err
	}
	if err := os.Chdir(p.Cwd); err != nil {
		return err
	}
	var cfg landlock.Config
	switch {
	case abi >= 3:
		cfg = landlock.V3
	case abi == 2:
		cfg = landlock.V2
	default:
		cfg = landlock.V1
	}
	if err := cfg.RestrictPaths(rules...); err != nil {
		return fmt.Errorf("%w: landlock restrict: %w", ErrSandboxUnavailable, err)
	}
	bashPath := "/bin/bash"
	if resolved, lookErr := exec.LookPath("bash"); lookErr == nil {
		bashPath = resolved
	}
	return unix.Exec(bashPath, []string{bashPath, "-c", p.Command}, p.Env)
}

func buildLandlockRules(p SandboxPolicy, abi int) ([]landlock.Rule, error) {
	canonWS, err := canonicalPathInRoot("", p.WorkspaceRoot)
	if err != nil {
		return nil, err
	}
	canonScratch, err := canonicalPathInRoot("", p.ScratchDir)
	if err != nil {
		return nil, err
	}

	roDirs := collectSystemRODirs(p.Env, p.DenyReadPaths)
	rules := make([]landlock.Rule, 0, len(roDirs)+len(p.CacheDirs)+8)
	if len(roDirs) > 0 {
		rules = append(rules, landlock.RODirs(roDirs...).IgnoreIfMissing())
	}

	denySet := make(map[string]bool, len(p.DenyReadPaths))
	for _, raw := range p.DenyReadPaths {
		if canon, cerr := canonicalPathInRoot("", raw); cerr == nil && canon != "" {
			denySet[canon] = true
		}
	}
	rules = append(rules, allowedReadRules(canonWS, denySet)...)

	rwDirList := []string{canonScratch}
	if p.Mode == SandboxModeStaged && p.StageDir != "" {
		canonStage, serr := canonicalPathInRoot("", p.StageDir)
		if serr != nil {
			return nil, serr
		}
		rwDirList = append(rwDirList, canonStage)
	}
	for _, cacheDir := range p.CacheDirs {
		if canonCache, cerr := canonicalPathInRoot("", cacheDir); cerr == nil && canonCache != "" {
			if err := os.MkdirAll(canonCache, shellDirMode); err == nil {
				rwDirList = append(rwDirList, canonCache)
			}
		}
	}
	rwRule := landlock.RWDirs(rwDirList...).IgnoreIfMissing()
	if abi >= 2 {
		rwRule = rwRule.WithRefer()
	}
	rules = append(rules, rwRule)
	rules = append(rules, landlock.RWFiles("/dev/null", "/dev/zero", "/dev/tty").IgnoreIfMissing())
	return rules, nil
}

func collectSystemRODirs(env []string, denyPaths []string) []string {
	denySet := make(map[string]bool, len(denyPaths))
	for _, p := range denyPaths {
		if canon, err := canonicalPathInRoot("", p); err == nil {
			denySet[canon] = true
		}
	}
	baseDirs := []string{"/bin", "/sbin", "/usr", "/lib", "/lib64", "/lib32", "/etc", "/opt", "/proc", "/sys", "/dev", "/run/systemd/resolve"}
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == "PATH" {
			baseDirs = append(baseDirs, filepath.SplitList(v)...)
		}
	}
	seen := make(map[string]bool)
	var out []string
	for _, raw := range baseDirs {
		if raw == "" {
			continue
		}
		canon, err := canonicalPathInRoot("", raw)
		if err != nil {
			continue
		}
		if _, err := os.Stat(canon); err != nil {
			continue
		}
		blocked := false
		for d := range denySet {
			if pathUnder(d, canon) || pathUnder(canon, d) {
				blocked = true
				break
			}
		}
		if blocked || seen[canon] {
			continue
		}
		seen[canon] = true
		out = append(out, canon)
	}
	slices.Sort(out)
	return out
}

// allowedReadRules grants read access across canonWS while omitting every path
// in denySet. Ancestors along a denied descendant only receive AccessFSReadDir
// so `ls` works without inheriting file-read rights into secret files.
func allowedReadRules(canonWS string, denySet map[string]bool) []landlock.Rule {
	if !hasDeniedDescendant(canonWS, denySet) {
		return []landlock.Rule{landlock.RODirs(canonWS)}
	}
	var roDirs, roFiles, dirListOnly []string
	var walk func(dir string)
	walk = func(dir string) {
		dirListOnly = append(dirListOnly, dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			child := filepath.Join(dir, entry.Name())
			canonChild, err := canonicalPathInRoot("", child)
			if err != nil {
				canonChild = child
			}
			if isDeniedPath(child, denySet) || isDeniedPath(canonChild, denySet) {
				continue
			}
			if entry.IsDir() {
				if hasDeniedDescendant(child, denySet) || hasDeniedDescendant(canonChild, denySet) {
					walk(child)
				} else {
					roDirs = append(roDirs, child)
				}
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				info, serr := os.Stat(child)
				if serr != nil || !pathUnder(canonChild, canonWS) || isDeniedPath(canonChild, denySet) {
					continue
				}
				if info.IsDir() {
					if hasDeniedDescendant(canonChild, denySet) {
						continue
					}
					roDirs = append(roDirs, canonChild)
					continue
				}
				roFiles = append(roFiles, canonChild)
				continue
			}
			roFiles = append(roFiles, child)
		}
	}
	walk(canonWS)

	var rules []landlock.Rule
	if len(dirListOnly) > 0 {
		rules = append(rules, landlock.PathAccess(ll.AccessFSReadDir, dirListOnly...).IgnoreIfMissing())
	}
	if len(roDirs) > 0 {
		rules = append(rules, landlock.RODirs(roDirs...).IgnoreIfMissing())
	}
	if len(roFiles) > 0 {
		rules = append(rules, landlock.ROFiles(roFiles...).IgnoreIfMissing())
	}
	return rules
}

func isDeniedPath(p string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(p, d) {
			return true
		}
	}
	return false
}

func hasDeniedDescendant(dir string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(d, dir) {
			return true
		}
	}
	return false
}

func syncWorkspaceView(rootDir, stageDir string, excludes map[string]bool, scope []string, overlay map[string][]byte) error {
	reflinkOK := true
	return syncViewTree(rootDir, stageDir, excludes, scope, overlay, func(src, dst string, mode fs.FileMode, modTime time.Time) error {
		if reflinkOK {
			err := cloneFileFICLONE(src, dst, mode, modTime)
			if err == nil {
				return nil
			}
			if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
				reflinkOK = false
			}
		}
		return copyRegularFile(src, dst, mode, modTime)
	})
}

func cloneFileFICLONE(src, dst string, mode fs.FileMode, modTime time.Time) error {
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
	if err := unix.IoctlFileClone(int(out.Fd()), int(in.Fd())); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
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

func checkSandbox(_ string) SandboxHealth {
	abi, err := probeLandlockABI()
	if err != nil {
		return SandboxHealth{
			OK:      false,
			Backend: "landlock",
			Detail:  err.Error(),
			Remedy:  "Run on Linux kernel >= 5.13 with Landlock LSM enabled (no root or userns required)",
		}
	}
	if smokeErr := runSmokeCheck(); smokeErr != nil {
		return SandboxHealth{
			OK:      false,
			Backend: fmt.Sprintf("landlock-v%d", abi),
			Detail:  fmt.Sprintf("Landlock smoke check failed: %v", smokeErr),
			Remedy:  "Verify container seccomp profile permits landlock_create_ruleset/landlock_add_rule/landlock_restrict_self",
		}
	}
	return SandboxHealth{
		OK:      true,
		Backend: fmt.Sprintf("landlock-v%d", abi),
		Detail:  fmt.Sprintf("Landlock ABI v%d active", abi),
	}
}
