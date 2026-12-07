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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// Sandbox execution modes describe the kernel confinement profile applied to
// a specialist shell command.
const (
	// SandboxModeStaged confines a VFS-governed specialist to write only inside
	// its private staged workspace view, scratch directory, and declared caches.
	SandboxModeStaged = "staged"
	// SandboxModeReadOnly confines a non-VFS or unbound caller to read the
	// non-sensitive workspace while blocking all workspace and .git writes.
	SandboxModeReadOnly = "readonly"

	// ShellEscapedDescendants is the exit status reported when child processes
	// outlive the supervision sweep; ConfirmPath is left unwritten so deltas stay unimported.
	ShellEscapedDescendants = 121
	// ShellNotAdmitted is the exit status reported when confinement setup fails
	// or a shell invocation was not admitted by the coordinator.
	ShellNotAdmitted = 122

	descendantSweepCount    = 30
	descendantSweepInterval = 100 * time.Millisecond
)

// ErrSandboxUnavailable indicates the current OS kernel or runtime lacks the
// required unprivileged confinement primitives (Seatbelt or Landlock LSM).
var ErrSandboxUnavailable = errors.New("vfs: kernel confinement backend unavailable")

// SandboxPolicy describes the exact paths, mode, environment, and command for
// one confined specialist shell execution.
type SandboxPolicy struct {
	Mode          string   `json:"mode"`
	WorkspaceRoot string   `json:"workspace_root"`
	StageDir      string   `json:"stage_dir,omitempty"`
	ScratchDir    string   `json:"scratch_dir"`
	ConfirmPath   string   `json:"confirm_path"`
	HomeDir       string   `json:"home_dir"`
	Cwd           string   `json:"cwd"`
	CacheDirs     []string `json:"cache_dirs,omitempty"`
	DenyReadPaths []string `json:"deny_read_paths,omitempty"`
	Env           []string `json:"env"`
	Command       string   `json:"command"`
}

// SandboxHealth summarizes runtime availability of kernel confinement for
// `takt-ai doctor`.
type SandboxHealth struct {
	OK      bool
	Backend string
	Detail  string
	Remedy  string
}

var safeEnvKeys = map[string]bool{
	"PATH": true, "LANG": true, "TERM": true, "COLORTERM": true, "TZ": true,
	"USER": true, "LOGNAME": true, "SHELL": true,
	"UV_CACHE_DIR": true, "UV_TOOL_BIN_DIR": true,
	"UV_TOOL_DIR": true, "UV_PYTHON_INSTALL_DIR": true, "npm_config_cache": true,
	"GOMODCACHE": true, "GOCACHE": true, "GOPATH": true, "CARGO_HOME": true,
	"RUSTUP_HOME": true, "VIRTUAL_ENV": true, "NO_COLOR": true, "CI": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true,
}

var credentialLocators = []string{
	"KUBECONFIG", "CLOUDSDK_CONFIG", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE",
	"AZURE_CONFIG_DIR", "DOCKER_CONFIG", "PULUMI_HOME", "HELM_REGISTRY_CONFIG",
	"HELM_REPOSITORY_CONFIG",
}

var cacheEnvKeys = []string{
	"UV_CACHE_DIR", "UV_TOOL_BIN_DIR", "UV_TOOL_DIR",
	"UV_PYTHON_INSTALL_DIR", "npm_config_cache", "GOMODCACHE", "GOCACHE",
	"CARGO_HOME", "RUSTUP_HOME",
}

var homeSecretRelPaths = []string{
	".ssh", ".aws", ".kube", ".docker",
	".config/gh", ".config/gcloud", ".config/helm",
	".netrc", ".npmrc", ".pypirc",
	"Library/Preferences/helm",
}

// BuildSafeEnv returns a scrubbed environment containing only allowlisted host
// variables, HOME/TMPDIR isolation, GIT_OPTIONAL_LOCKS=0 for read-only .git,
// and credential locators redirected into scratch/no-credentials (PR-HAR-10).
func BuildSafeEnv(baseEnv []string, home, scratch string) []string {
	noCreds := filepath.Join(scratch, "no-credentials")
	out := make([]string, 0, len(safeEnvKeys)+len(credentialLocators)+4)
	out = append(out,
		"HOME="+home,
		"TMPDIR="+scratch,
		"XDG_CACHE_HOME="+filepath.Join(scratch, "xdg-cache"),
		"GIT_OPTIONAL_LOCKS=0",
	)
	for _, key := range credentialLocators {
		out = append(out, key+"="+noCreds)
	}
	for _, entry := range baseEnv {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if safeEnvKeys[key] || strings.HasPrefix(key, "LC_") {
			out = append(out, entry)
		}
	}
	return out
}

// ExecShell loads specPath, validates the policy, executes the command inside
// the platform kernel confiner under process-group supervision, and writes
// the exit code to ConfirmPath only once all descendants have exited.
func ExecShell(ctx context.Context, specPath string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if specPath == "" {
		return ShellNotAdmitted, fmt.Errorf("%w: missing sandbox spec path", ErrIdentity)
	}
	data, err := os.ReadFile(specPath)
	if err != nil {
		return ShellNotAdmitted, err
	}
	var policy SandboxPolicy
	if err := json.Unmarshal(data, &policy); err != nil {
		return ShellNotAdmitted, fmt.Errorf("vfs: invalid sandbox spec: %w", err)
	}
	if err := validateSandboxPolicy(policy); err != nil {
		return ShellNotAdmitted, err
	}
	sniffer := newStderrSniffer(stderr)
	status, execErr := execConfined(ctx, specPath, policy, stdin, stdout, sniffer)
	if errors.Is(execErr, ErrSandboxUnavailable) {
		return status, fmt.Errorf("%w: %s", execErr, sandboxUnavailablePrompt(execErr.Error()))
	}
	if execErr == nil && status != 0 && sniffer.hasKernelBlock() && stderr != nil {
		_, _ = fmt.Fprintf(stderr, "\nTakt: %s\n", kernelBlockedPrompt(policy.Mode))
	}
	return status, execErr
}

const maxSniffedStderrBytes = 4096

type stderrSniffer struct {
	dst io.Writer
	buf strings.Builder
}

func newStderrSniffer(dst io.Writer) *stderrSniffer {
	return &stderrSniffer{dst: dst}
}

func (s *stderrSniffer) Write(p []byte) (int, error) {
	if rem := maxSniffedStderrBytes - s.buf.Len(); rem > 0 {
		if len(p) <= rem {
			s.buf.Write(p)
		} else {
			s.buf.Write(p[:rem])
		}
	}
	if s.dst == nil {
		return len(p), nil
	}
	return s.dst.Write(p)
}

func (s *stderrSniffer) hasKernelBlock() bool {
	text := s.buf.String()
	return strings.Contains(text, "Operation not permitted") ||
		strings.Contains(text, "Permission denied") ||
		strings.Contains(text, "Read-only file system")
}

func outOfScopePrompt(paths []string) string {
	return prompts.Default().MustRender("refusal.vfs.shell_out_of_scope", map[string]string{
		"paths":  strings.Join(paths, ", "),
		"outbox": model.OutboxDirName,
	})
}

func kernelBlockedPrompt(mode string) string {
	if mode == SandboxModeStaged {
		return prompts.Default().MustRender("refusal.vfs.shell_kernel_blocked_staged", map[string]string{
			"outbox": model.OutboxDirName,
		})
	}
	return prompts.Default().MustRender("refusal.vfs.shell_kernel_blocked_readonly", nil)
}

func sandboxUnavailablePrompt(reason string) string {
	return prompts.Default().MustRender("refusal.vfs.shell_sandbox_unavailable", map[string]string{
		"reason": reason,
	})
}

// CheckSandbox verifies kernel confinement support for workspace.
func CheckSandbox(workspace string) SandboxHealth {
	return checkSandbox(workspace)
}

func validateSandboxPolicy(p SandboxPolicy) error {
	switch p.Mode {
	case SandboxModeStaged:
		if p.StageDir == "" {
			return fmt.Errorf("%w: staged sandbox policy requires stage_dir", ErrIdentity)
		}
	case SandboxModeReadOnly:
	default:
		return fmt.Errorf("%w: unsupported sandbox mode %q", ErrIdentity, p.Mode)
	}
	if p.WorkspaceRoot == "" || p.ScratchDir == "" || p.ConfirmPath == "" || p.HomeDir == "" || p.Cwd == "" || strings.TrimSpace(p.Command) == "" {
		return fmt.Errorf("%w: incomplete sandbox policy", ErrIdentity)
	}
	return nil
}

func superviseProcessGroup(ctx context.Context, cmd *exec.Cmd, confirmPath string) (int, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 200 * time.Millisecond

	if err := cmd.Start(); err != nil {
		return ShellNotAdmitted, err
	}
	pgid := cmd.Process.Pid

	waitErr := cmd.Wait()
	if waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay) && ctx.Err() == nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			_ = waitForProcessGroupExit(pgid)
			return ShellNotAdmitted, waitErr
		}
	}

	status := exitStatusOfProcessState(cmd.ProcessState)
	if ctx.Err() != nil && status == 0 {
		status = 130
	}

	// Reap every descendant before writing ConfirmPath so a backgrounded child
	// cannot keep mutating the staged view after the call settles.
	if !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		if !waitForProcessGroupExit(pgid) {
			return ShellEscapedDescendants, nil
		}
	}

	if err := os.WriteFile(confirmPath, []byte(strconv.Itoa(status)), shellFileMode); err != nil {
		return ShellNotAdmitted, err
	}
	return status, nil
}

func waitForProcessGroupExit(pgid int) bool {
	for i := 0; i < descendantSweepCount; i++ {
		err := syscall.Kill(-pgid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		time.Sleep(descendantSweepInterval)
	}
	return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
}

func exitStatusOfProcessState(state *os.ProcessState) int {
	if state == nil {
		return 1
	}
	if code := state.ExitCode(); code >= 0 {
		return code
	}
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return 1
}

func collectCacheDirs(baseEnv []string, realHome, workspace, stateDir, shellBase string) []string {
	homeCanon, _ := canonicalPathInRoot("", realHome)
	wsCanon, _ := canonicalPathInRoot("", workspace)
	stCanon, _ := canonicalPathInRoot("", stateDir)
	sbCanon, _ := canonicalPathInRoot("", shellBase)
	seen := make(map[string]bool)
	var dirs []string
	add := func(raw string) {
		if raw == "" {
			return
		}
		resolved, err := canonicalPathInRoot("", raw)
		if err != nil || filepath.Dir(resolved) == resolved {
			return
		}
		if homeCanon != "" && pathUnder(homeCanon, resolved) {
			return
		}
		if wsCanon != "" && (pathUnder(resolved, wsCanon) || pathUnder(wsCanon, resolved)) {
			return
		}
		if stCanon != "" && (pathUnder(resolved, stCanon) || pathUnder(stCanon, resolved)) {
			return
		}
		if sbCanon != "" && (pathUnder(resolved, sbCanon) || pathUnder(sbCanon, resolved)) {
			return
		}
		if !seen[resolved] {
			seen[resolved] = true
			dirs = append(dirs, resolved)
		}
	}
	wanted := make(map[string]bool, len(cacheEnvKeys))
	for _, k := range cacheEnvKeys {
		wanted[k] = true
	}
	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, "=")
		if ok && wanted[k] {
			add(v)
		}
	}
	if userCache, err := os.UserCacheDir(); err == nil {
		// Allow package managers writing directly under user cache except Takt's
		// own private shell/store tree if kept elsewhere; individual tools still use $XDG_CACHE_HOME.
		if _, err := os.Stat(userCache); err == nil {
			add(filepath.Join(userCache, "go-build"))
			add(filepath.Join(userCache, "pip"))
		}
	}
	slices.Sort(dirs)
	return dirs
}

func collectSensitiveWorkspacePaths(rootDir string) (paths []string, relExcludes map[string]bool) {
	relExcludes = make(map[string]bool)
	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == rootDir {
			return nil
		}
		relPath, relErr := filepath.Rel(rootDir, p)
		if relErr != nil {
			return nil
		}
		rel := filepath.ToSlash(relPath)
		base := d.Name()
		if d.IsDir() && (base == ".git" || base == model.OutboxDirName || heavyIgnoredDirs[base]) {
			return fs.SkipDir
		}
		isDir := d.IsDir()
		if d.Type()&os.ModeSymlink != 0 {
			if target, statErr := os.Stat(p); statErr == nil && target.IsDir() {
				isDir = true
			}
			// A symlink inside rootDir pointing to a sensitive file must also be hidden.
			if resolved, evalErr := filepath.EvalSymlinks(p); evalErr == nil {
				if r, err := filepath.Rel(rootDir, resolved); err == nil && filepath.IsLocal(r) {
					if sensitiveInspection(filepath.ToSlash(r), isDir) {
						relExcludes[rel] = true
						paths = append(paths, p)
						return nil
					}
				}
			}
		}
		if sensitiveInspection(rel, isDir) {
			relExcludes[rel] = true
			paths = append(paths, p)
			if isDir {
				return fs.SkipDir
			}
		}
		return nil
	})
	return paths, relExcludes
}

func defaultDenyReadPaths(realHome, rootDir, stateDir, shellBase, ownAuthorDir string, sensitiveWS []string, denyCodegraph bool) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		if raw == "" {
			return
		}
		resolved, err := canonicalPathInRoot("", raw)
		if err != nil {
			resolved = filepath.Clean(raw)
		}
		if !seen[resolved] {
			seen[resolved] = true
			out = append(out, resolved)
		}
	}
	add(stateDir)
	for _, p := range sensitiveWS {
		add(p)
	}
	if realHome != "" {
		for _, rel := range homeSecretRelPaths {
			add(filepath.Join(realHome, filepath.FromSlash(rel)))
		}
	}
	if denyCodegraph {
		add(filepath.Join(rootDir, ".codegraph"))
	}
	// Hide sibling agents' staged views and scratches from other specialists.
	if shellBase != "" {
		if entries, err := os.ReadDir(shellBase); err == nil {
			ownCanon, _ := canonicalPathInRoot("", ownAuthorDir)
			for _, e := range entries {
				candidate := filepath.Join(shellBase, e.Name())
				candCanon, _ := canonicalPathInRoot("", candidate)
				if ownCanon != "" && pathUnder(ownCanon, candCanon) {
					continue
				}
				add(candidate)
			}
		}
	}
	slices.Sort(out)
	return out
}

func pathUnder(path, root string) bool {
	if path == root {
		return true
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func runSmokeCheck() error {
	tmp, err := os.MkdirTemp("", "takt-sandbox-smoke-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	ws := filepath.Join(tmp, "ws")
	scratch := filepath.Join(tmp, "scratch")
	callDir := filepath.Join(tmp, "call")
	for _, d := range []string{ws, scratch, callDir} {
		if err := os.MkdirAll(d, shellDirMode); err != nil {
			return err
		}
	}
	secret := filepath.Join(ws, ".env")
	if err := os.WriteFile(secret, []byte("SECRET=1\n"), shellFileMode); err != nil {
		return err
	}
	outside := filepath.Join(ws, "blocked.txt")
	specPath := filepath.Join(callDir, "spec.json")
	confirmPath := filepath.Join(callDir, "confirm")
	policy := SandboxPolicy{
		Mode:          SandboxModeReadOnly,
		WorkspaceRoot: ws,
		ScratchDir:    scratch,
		ConfirmPath:   confirmPath,
		HomeDir:       scratch,
		Cwd:           ws,
		DenyReadPaths: []string{secret},
		Env:           BuildSafeEnv(os.Environ(), scratch, scratch),
		Command:       fmt.Sprintf("echo x > %q 2>/dev/null && exit 1; cat %q >/dev/null 2>&1 && exit 2; echo ok > %q", outside, secret, filepath.Join(scratch, "ok")),
	}
	data, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	if err := os.WriteFile(specPath, data, shellFileMode); err != nil {
		return err
	}
	status, err := execConfined(context.Background(), specPath, policy, nil, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("smoke command exited %d", status)
	}
	if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
		return errors.New("write outside allowed path succeeded")
	}
	if _, err := os.Stat(filepath.Join(scratch, "ok")); err != nil {
		return fmt.Errorf("allowed scratch write failed: %w", err)
	}
	return nil
}
