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
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	ReadOnlyPaths []string `json:"read_only_paths,omitempty"`
	WritablePaths []string `json:"writable_paths,omitempty"`
	DenyReadPaths []string `json:"deny_read_paths,omitempty"`
	// SecretGlobRoots are directories under which every file matching
	// model.HomeSecretGlobs is denied at any depth. Backends that allow reads
	// by default (Seatbelt) enforce them as path patterns; allow-list
	// backends (Landlock) already deny paths outside their grants.
	SecretGlobRoots []string `json:"secret_glob_roots,omitempty"`
	Env             []string `json:"env"`
	Command         string   `json:"command"`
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
	"UV_TOOL_BIN_DIR": true, "UV_TOOL_DIR": true, "UV_PYTHON_INSTALL_DIR": true,
	"GOPATH": true, "RUSTUP_HOME": true, "VIRTUAL_ENV": true, "NO_COLOR": true, "CI": true,
	"PLAYWRIGHT_BROWSERS_PATH": true,
	"HTTP_PROXY":               true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true,
}

var credentialLocators = []string{
	"KUBECONFIG", "CLOUDSDK_CONFIG", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE",
	"AZURE_CONFIG_DIR", "DOCKER_CONFIG", "PULUMI_HOME", "HELM_REGISTRY_CONFIG",
	"HELM_REPOSITORY_CONFIG",
}

// shellGitConfigEnv limits git in a confined shell to repository-scoped
// configuration; the credential scan reads config through the same layers.
var shellGitConfigEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}

// BuildSafeEnv returns a scrubbed environment containing only allowlisted host
// variables, HOME/TMPDIR isolation, scratch-isolated build/package caches,
// GIT_OPTIONAL_LOCKS=0 for read-only .git, git host-config/prompt isolation,
// credential-free proxies, and credential locators redirected into
// scratch/no-credentials (PR-HAR-10).
func BuildSafeEnv(baseEnv []string, home, scratch string) []string {
	noCreds := filepath.Join(scratch, "no-credentials")
	out := make([]string, 0, len(safeEnvKeys)+len(credentialLocators)+14)
	out = append(out,
		"HOME="+home,
		"TMPDIR="+scratch,
		"XDG_CACHE_HOME="+filepath.Join(scratch, "xdg-cache"),
		"GOCACHE="+filepath.Join(scratch, "go-cache"),
		"GOMODCACHE="+filepath.Join(scratch, "go-mod-cache"),
		"UV_CACHE_DIR="+filepath.Join(scratch, "uv-cache"),
		"npm_config_cache="+filepath.Join(scratch, "npm-cache"),
		"PIP_CACHE_DIR="+filepath.Join(scratch, "pip-cache"),
		"CARGO_HOME="+filepath.Join(scratch, "cargo-home"),
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
	)
	out = append(out, shellGitConfigEnv...)
	for _, key := range credentialLocators {
		out = append(out, key+"="+noCreds)
	}
	for _, entry := range baseEnv {
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if key == "HTTP_PROXY" || key == "HTTPS_PROXY" || key == "http_proxy" || key == "https_proxy" {
			if proxyHasCredentials(val) {
				continue
			}
		}
		if safeEnvKeys[key] || strings.HasPrefix(key, "LC_") {
			out = append(out, entry)
		}
	}
	return out
}

func proxyHasCredentials(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		candidate = "http://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil {
		return true
	}
	return u.User != nil
}

func invokedPath(specPath string) string {
	if specPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(specPath), "invoked")
}

func recordInvoked(specPath string) error {
	p := invokedPath(specPath)
	if p == "" {
		return fmt.Errorf("%w: missing sandbox spec path", ErrIdentity)
	}
	return os.WriteFile(p, nil, shellFileMode)
}

func setupFailPath(specPath string) string {
	if specPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(specPath), "setup-failed")
}

// notLaunchedError marks a backend failure proven to precede launch of the
// confined command, so no process can still be acting on the staged view.
type notLaunchedError struct{ err error }

func (e notLaunchedError) Error() string { return e.err.Error() }
func (e notLaunchedError) Unwrap() error { return e.err }

// notLaunched wraps err as a confirmed pre-launch failure.
func notLaunched(err error) error { return notLaunchedError{err: err} }

func recordSetupFailure(specPath string, err error) {
	p := setupFailPath(specPath)
	if p == "" || err == nil {
		return
	}
	if info, statErr := os.Stat(filepath.Dir(p)); statErr == nil && info.IsDir() {
		_ = os.WriteFile(p, []byte(err.Error()), shellFileMode)
	}
}

// ExecShell loads specPath, validates the policy, executes the command inside
// the platform kernel confiner under process-group supervision, and writes
// the exit code to ConfirmPath only once all descendants have exited.
func ExecShell(ctx context.Context, specPath string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if specPath == "" {
		return ShellNotAdmitted, fmt.Errorf("%w: missing sandbox spec path", ErrIdentity)
	}
	// Mark supervisor invocation before reading the spec so settlement can
	// distinguish a never-invoked tool call from an invoked call that exited
	// without confirming descendant termination.
	if err := recordInvoked(specPath); err != nil {
		return ShellNotAdmitted, err
	}
	data, err := os.ReadFile(specPath)
	if err != nil {
		recordSetupFailure(specPath, err)
		return ShellNotAdmitted, err
	}
	var policy SandboxPolicy
	if err := json.Unmarshal(data, &policy); err != nil {
		setupErr := fmt.Errorf("vfs: invalid sandbox spec: %w", err)
		recordSetupFailure(specPath, setupErr)
		return ShellNotAdmitted, setupErr
	}
	if err := validateSandboxPolicy(policy); err != nil {
		recordSetupFailure(specPath, err)
		return ShellNotAdmitted, err
	}
	sniffer := newStderrSniffer(stderr)
	status, execErr := execConfined(ctx, specPath, policy, stdin, stdout, sniffer)
	// Only a backend-confirmed pre-launch failure retires the call; any later
	// error leaves termination unproven, so the staged view stays retained.
	var nl notLaunchedError
	if errors.As(execErr, &nl) {
		recordSetupFailure(specPath, execErr)
	}
	if errors.Is(execErr, ErrSandboxUnavailable) {
		return status, fmt.Errorf("%w: %s", execErr, sandboxUnavailablePrompt(execErr.Error()))
	}
	if execErr == nil && status != 0 && sniffer.hasKernelBlock() && stderr != nil {
		guidance := kernelBlockedPrompt(policy.Mode)
		if policy.Mode == SandboxModeStaged && strings.Contains(sniffer.buf.String(), policy.WorkspaceRoot) {
			guidance = prompts.Default().MustRender("refusal.vfs.shell_workspace_is_cwd", map[string]string{"root": policy.WorkspaceRoot})
		}
		if sniffer.hasGitConfigBlock() {
			guidance = prompts.Default().MustRender("refusal.vfs.shell_git_credentials", nil)
		}
		_, _ = fmt.Fprintf(stderr, "\nTakt: %s\n", guidance)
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

// gitConfigDenied matches git's report that confinement refused a file it
// reads, such as a repository config or include withheld for carrying
// transport credentials; a remote URL failing for network reasons does not match.
var gitConfigDenied = regexp.MustCompile(`unable to access '[^']*': (Permission denied|Operation not permitted)`)

// hasGitConfigBlock reports git's own refusal to read a repository config
// file, which confinement denies when it carries transport credentials.
func (s *stderrSniffer) hasGitConfigBlock() bool {
	return gitConfigDenied.MatchString(s.buf.String())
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

func collectToolchainReadOnlyPaths(baseEnv []string) []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(raw string) {
		if raw == "" {
			return
		}
		canon, err := canonicalPathInRoot("", raw)
		if err != nil || canon == "" || filepath.Dir(canon) == canon {
			return
		}
		if info, serr := os.Stat(canon); serr == nil && info.IsDir() && !seen[canon] {
			seen[canon] = true
			dirs = append(dirs, canon)
		}
	}
	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || v == "" {
			continue
		}
		switch k {
		case "RUSTUP_HOME", "UV_PYTHON_INSTALL_DIR", "UV_TOOL_DIR", "UV_TOOL_BIN_DIR":
			add(v)
		case "CARGO_HOME":
			add(filepath.Join(v, "bin"))
		}
	}
	slices.Sort(dirs)
	return dirs
}

// collectSensitiveWorkspacePaths returns the workspace's secret-bearing paths,
// which confined shells cannot read or write, and the slash paths of those
// the staged view omits. Repository config that carries transport
// credentials is among them; views never copy .git, so it has no exclude.
// Kernel rules and views both match by path, so a hardlink alias of a
// protected file is protected under its own path too.
func collectSensitiveWorkspacePaths(rootDir string) (paths []string, relExcludes map[string]bool) {
	relExcludes = make(map[string]bool)
	type linkedFile struct {
		path, rel string
		info      fs.FileInfo
	}
	var protectedLinks, otherLinks []linkedFile
	multiLinked := func(p string) (fs.FileInfo, bool) {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return nil, false
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		return info, ok && st.Nlink > 1
	}
	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == rootDir {
			return nil
		}
		relPath, relErr := filepath.Rel(rootDir, p)
		if relErr != nil {
			return nil
		}
		rel := filepath.ToSlash(relPath)
		if d.IsDir() && d.Name() == ".git" {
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
		sensitive := sensitiveInspection(rel, isDir)
		if sensitive {
			relExcludes[rel] = true
			paths = append(paths, p)
		}
		if !isDir {
			if info, ok := multiLinked(p); ok {
				link := linkedFile{p, rel, info}
				if sensitive {
					protectedLinks = append(protectedLinks, link)
				} else {
					otherLinks = append(otherLinks, link)
				}
			}
			return nil
		}
		if sensitive {
			_ = filepath.WalkDir(p, func(inner string, d fs.DirEntry, err error) error {
				if err == nil && d.Type().IsRegular() {
					if info, ok := multiLinked(inner); ok {
						protectedLinks = append(protectedLinks, linkedFile{path: inner, info: info})
					}
				}
				return nil
			})
			return fs.SkipDir
		}
		return nil
	})
	// A credential-bearing config include inside the workspace is withheld from
	// views as well as denied, so a staged copy never exposes it.
	for _, file := range repoCredentialConfigFiles(rootDir) {
		paths = append(paths, file)
		if info, ok := multiLinked(file); ok {
			protectedLinks = append(protectedLinks, linkedFile{path: file, info: info})
		}
		if resolved, err := filepath.EvalSymlinks(file); err == nil {
			file = resolved
		}
		if r, err := filepath.Rel(rootDir, file); err == nil && filepath.IsLocal(r) {
			if rel := filepath.ToSlash(r); rel != ".git" && !strings.HasPrefix(rel, ".git/") {
				relExcludes[rel] = true
			}
		}
	}
	for _, link := range otherLinks {
		if slices.ContainsFunc(protectedLinks, func(protected linkedFile) bool { return os.SameFile(link.info, protected.info) }) {
			relExcludes[link.rel] = true
			paths = append(paths, link.path)
		}
	}
	return paths, relExcludes
}

func defaultDenyReadPaths(realHome, rootDir, stateDir, shellBase string, ownShellDirs, sensitiveWS, readOnlyPaths []string, denyCodegraph bool) []string {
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
		for _, rel := range model.HomeSecretPaths() {
			add(filepath.Join(realHome, filepath.FromSlash(rel)))
		}
		// Match home-level secret globs (*.pem, *.key, .env.*) without walking TCC-protected user folders.
		if entries, err := os.ReadDir(realHome); err == nil {
			for _, e := range entries {
				if model.MatchesHomeSecretGlob(e.Name()) {
					add(filepath.Join(realHome, e.Name()))
				}
			}
		}
		for _, sub := range append([]string{filepath.Join(realHome, ".config")}, readOnlyPaths...) {
			if sub == "" {
				continue
			}
			_ = filepath.WalkDir(sub, func(p string, d fs.DirEntry, err error) error {
				if err != nil || p == sub {
					return nil
				}
				if model.MatchesHomeSecretGlob(d.Name()) {
					add(p)
				}
				return nil
			})
		}
	}
	if denyCodegraph {
		add(filepath.Join(rootDir, model.CodegraphDirName))
	}
	// Hide sibling agents' staged views, calls, and session scratches from
	// other specialists. Strict ancestors of ownShellDirs are descended so
	// sibling sessions or calls under unbound/ stay denied on Seatbelt as well
	// as Landlock; owned directories themselves are never walked.
	if shellBase != "" {
		ownCanons := make([]string, 0, len(ownShellDirs))
		for _, own := range ownShellDirs {
			if own == "" {
				continue
			}
			canon, err := canonicalPathInRoot("", own)
			if err != nil {
				canon = filepath.Clean(own)
			}
			ownCanons = append(ownCanons, canon)
		}
		var denySiblings func(dir string)
		denySiblings = func(dir string) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return
			}
			for _, e := range entries {
				candidate := filepath.Join(dir, e.Name())
				candCanon, err := canonicalPathInRoot("", candidate)
				if err != nil {
					candCanon = filepath.Clean(candidate)
				}
				if slices.ContainsFunc(ownCanons, func(own string) bool { return pathUnder(candCanon, own) }) {
					continue
				}
				if slices.ContainsFunc(ownCanons, func(own string) bool { return own != candCanon && pathUnder(own, candCanon) }) {
					denySiblings(candidate)
					continue
				}
				add(candCanon)
			}
		}
		denySiblings(shellBase)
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

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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
	okFile := filepath.Join(ws, "ok.txt")
	if err := os.WriteFile(okFile, []byte("ok\n"), shellFileMode); err != nil {
		return err
	}
	readonlyFile := filepath.Join(ws, "readonly.txt")
	if err := os.WriteFile(readonlyFile, []byte("keep\n"), shellFileMode); err != nil {
		return err
	}
	secret := filepath.Join(ws, ".env")
	if err := os.WriteFile(secret, []byte("SECRET=1\n"), shellFileMode); err != nil {
		return err
	}
	outside := filepath.Join(ws, "blocked.txt")
	scratchOK := filepath.Join(scratch, "ok")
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
		Command: fmt.Sprintf(
			"/bin/cat %s >/dev/null || exit 1; echo x > %s 2>/dev/null && exit 2; /bin/cat %s >/dev/null 2>&1 && exit 3; if command -v truncate >/dev/null 2>&1; then truncate -s 0 %s 2>/dev/null && exit 4; fi; : > %s 2>/dev/null && exit 4; echo ok > %s || exit 5",
			shellSingleQuote(okFile),
			shellSingleQuote(outside),
			shellSingleQuote(secret),
			shellSingleQuote(readonlyFile),
			shellSingleQuote(readonlyFile),
			shellSingleQuote(scratchOK),
		),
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
	if got, err := os.ReadFile(readonlyFile); err != nil || string(got) != "keep\n" {
		return errors.New("readonly file was modified or truncated")
	}
	if _, err := os.Stat(filepath.Join(scratch, "ok")); err != nil {
		return fmt.Errorf("allowed scratch write failed: %w", err)
	}
	return nil
}
