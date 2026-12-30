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
	"github.com/rou-cru/takt-ai/takt/texts"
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
var ErrSandboxUnavailable = errors.New(texts.VFSSandboxUnavailable)

// Shell the confinement backends run a command through.
const (
	bashPath        = "/bin/bash"
	bashCommandFlag = "-c"
)

// Environment of a confined shell: entry syntax, isolated locations, the
// variables it rewrites, and the scratch directories its caches move into.
const (
	envTmpdir            = "TMPDIR"
	envXDGCacheHome      = "XDG_CACHE_HOME"
	envGoCache           = "GOCACHE"
	envGoModCache        = "GOMODCACHE"
	envUVCacheDir        = "UV_CACHE_DIR"
	envNPMCache          = "npm_config_cache"
	envPipCacheDir       = "PIP_CACHE_DIR"
	envCargoHome         = "CARGO_HOME"
	envRustupHome        = "RUSTUP_HOME"
	envUVPythonInstall   = "UV_PYTHON_INSTALL_DIR"
	envUVToolDir         = "UV_TOOL_DIR"
	envUVToolBinDir      = "UV_TOOL_BIN_DIR"
	envHTTPProxy         = "HTTP_PROXY"
	envHTTPSProxy        = "HTTPS_PROXY"
	envHTTPProxyLower    = "http_proxy"
	envHTTPSProxyLower   = "https_proxy"
	envLocalePrefix      = "LC_"
	envUVNoSyncOff       = "UV_NO_SYNC=1"
	gitTerminalPromptOff = "GIT_TERMINAL_PROMPT=0"

	noCredentialsDir = "no-credentials"
	xdgCacheDir      = "xdg-cache"
	goCacheDir       = "go-cache"
	goModCacheDir    = "go-mod-cache"
	uvCacheDir       = "uv-cache"
	npmCacheDir      = "npm-cache"
	pipCacheDir      = "pip-cache"
	cargoHomeDir     = "cargo-home"
	toolBinDir       = "bin"

	defaultProxyScheme = schemeHTTP + model.URLSchemeSeparator
)

// Markers a confined call leaves beside its spec, and the kernel refusals
// its stderr reports.
const (
	invokedMarker     = "invoked"
	setupFailedMarker = "setup-failed"

	errnoNotPermitted = "Operation not permitted"
	errnoDenied       = "Permission denied"
	errnoReadOnlyFS   = "Read-only file system"

	shellQuote        = "'"
	shellQuoteEscaped = `'\''`
)

// Fixture of the confinement smoke check: its layout, contents and command.
const (
	smokeTempPattern      = "takt-sandbox-smoke-*"
	smokeWorkspaceDir     = "ws"
	smokeCallDir          = "call"
	smokeOKFile           = "ok.txt"
	smokeOKContent        = "ok\n"
	smokeReadonlyFile     = "readonly.txt"
	smokeKeepContent      = "keep\n"
	smokeSecretFile       = ".env"
	smokeSecretContent    = "SECRET=1\n"
	smokeBlockedFile      = "blocked.txt"
	smokeScratchFile      = "ok"
	smokeWorkspaceReadFmt = "/bin/ls %s >/dev/null"
	smokeCommandFmt       = "/bin/cat %s >/dev/null || exit 1; echo x > %s 2>/dev/null && exit 2; /bin/cat %s >/dev/null 2>&1 && exit 3; if command -v truncate >/dev/null 2>&1; then truncate -s 0 %s 2>/dev/null && exit 4; fi; : > %s 2>/dev/null && exit 4; echo ok > %s || exit 5"
)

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
	// SecretGlobRoots are directories under which model.SensitivePathRules are
	// enforced at any depth: as Seatbelt path rules on macOS, and to partition
	// enclosing system-root read grants under Landlock on Linux.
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
	model.EnvPath: true, "LANG": true, "TERM": true, "COLORTERM": true, "TZ": true,
	"USER": true, "LOGNAME": true, "SHELL": true,
	envUVToolBinDir: true, envUVToolDir: true, envUVPythonInstall: true,
	"GOPATH": true, envRustupHome: true, "VIRTUAL_ENV": true, "NO_COLOR": true, "CI": true,
	"PLAYWRIGHT_BROWSERS_PATH": true,
	"NODE_PATH":                true,
	"PLAYWRIGHT_MODULE":        true,
	envHTTPProxy:               true, envHTTPSProxy: true, "NO_PROXY": true,
	envHTTPProxyLower: true, envHTTPSProxyLower: true, "no_proxy": true,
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
	noCreds := filepath.Join(scratch, noCredentialsDir)
	out := make([]string, 0, len(safeEnvKeys)+len(credentialLocators)+15)
	out = append(out,
		model.EnvHome+model.EnvAssign+home,
		envTmpdir+model.EnvAssign+scratch,
		envXDGCacheHome+model.EnvAssign+filepath.Join(scratch, xdgCacheDir),
		envGoCache+model.EnvAssign+filepath.Join(scratch, goCacheDir),
		envGoModCache+model.EnvAssign+filepath.Join(scratch, goModCacheDir),
		envUVCacheDir+model.EnvAssign+filepath.Join(scratch, uvCacheDir),
		envUVNoSyncOff,
		envNPMCache+model.EnvAssign+filepath.Join(scratch, npmCacheDir),
		envPipCacheDir+model.EnvAssign+filepath.Join(scratch, pipCacheDir),
		envCargoHome+model.EnvAssign+filepath.Join(scratch, cargoHomeDir),
		gitOptionalLocksOff,
		gitTerminalPromptOff,
	)
	out = append(out, shellGitConfigEnv...)
	for _, key := range credentialLocators {
		out = append(out, key+model.EnvAssign+noCreds)
	}
	for _, entry := range baseEnv {
		key, val, ok := strings.Cut(entry, model.EnvAssign)
		if !ok {
			continue
		}
		if key == envHTTPProxy || key == envHTTPSProxy || key == envHTTPProxyLower || key == envHTTPSProxyLower {
			if proxyHasCredentials(val) {
				continue
			}
		}
		if safeEnvKeys[key] || strings.HasPrefix(key, envLocalePrefix) {
			out = append(out, entry)
		}
	}
	return out
}

func proxyHasCredentials(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == model.Empty {
		return false
	}
	candidate := trimmed
	if !strings.Contains(candidate, model.URLSchemeSeparator) {
		candidate = defaultProxyScheme + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil {
		return true
	}
	return u.User != nil
}

func invokedPath(specPath string) string {
	if specPath == model.Empty {
		return model.Empty
	}
	return filepath.Join(filepath.Dir(specPath), invokedMarker)
}

func recordInvoked(specPath string) error {
	p := invokedPath(specPath)
	if p == model.Empty {
		return fmt.Errorf(texts.VFSSandboxSpecPathMissingFmt, ErrIdentity)
	}
	return os.WriteFile(p, nil, shellFileMode)
}

func setupFailPath(specPath string) string {
	if specPath == model.Empty {
		return model.Empty
	}
	return filepath.Join(filepath.Dir(specPath), setupFailedMarker)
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
	if p == model.Empty || err == nil {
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
	if specPath == model.Empty {
		return ShellNotAdmitted, fmt.Errorf(texts.VFSSandboxSpecPathMissingFmt, ErrIdentity)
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
		setupErr := fmt.Errorf(texts.VFSSandboxSpecInvalidFmt, err)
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
		return status, fmt.Errorf(texts.ErrorDetailFmt, execErr, sandboxUnavailablePrompt(execErr.Error()))
	}
	if execErr == nil && status != 0 && sniffer.hasKernelBlock() && stderr != nil {
		guidance := kernelBlockedPrompt(policy.Mode, policyHasOutbox(policy))
		if policy.Mode == SandboxModeStaged && strings.Contains(sniffer.buf.String(), policy.WorkspaceRoot) {
			guidance = prompts.Default().MustRender(promptShellWorkspaceIsCwd, map[string]string{prompts.VarRoot: policy.WorkspaceRoot})
		}
		if sniffer.hasGitConfigBlock() {
			guidance = prompts.Default().MustRender(promptShellGitCredentials, nil)
		}
		_, _ = fmt.Fprintf(stderr, texts.VFSShellGuidanceFmt, guidance)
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
	return strings.Contains(text, errnoNotPermitted) ||
		strings.Contains(text, errnoDenied) ||
		strings.Contains(text, errnoReadOnlyFS)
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

func policyHasOutbox(policy SandboxPolicy) bool {
	return slices.ContainsFunc(policy.WritablePaths, func(p string) bool {
		return filepath.Base(p) == model.OutboxDirName
	})
}

func kernelBlockedPrompt(mode string, hasOutbox bool) string {
	if mode == SandboxModeStaged {
		return prompts.Default().MustRender(promptShellKernelBlockedStaged, map[string]string{
			prompts.VarOutbox: model.OutboxDirName,
		})
	}
	if !hasOutbox {
		return prompts.Default().MustRender(promptShellKernelBlockedReadonlyNoOB, nil)
	}
	return prompts.Default().MustRender(promptShellKernelBlockedReadonly, nil)
}

func sandboxUnavailablePrompt(reason string) string {
	return prompts.Default().MustRender(promptShellSandboxUnavailable, map[string]string{
		prompts.VarReason: reason,
	})
}

// CheckSandbox verifies kernel confinement support for workspace, including
// that a confined shell can read the workspace itself: a filesystem the kernel
// does not apply path rules to denies every read inside the sandbox.
func CheckSandbox(workspace string) SandboxHealth {
	health := checkSandbox(workspace)
	if !health.OK {
		return health
	}
	if err := runWorkspaceReadCheck(workspace); err != nil {
		health.OK = false
		health.Detail = fmt.Sprintf(texts.SandboxWorkspaceReadFailedFmt, workspace, err)
		health.Remedy = texts.SandboxWorkspaceReadRemedy
	}
	return health
}

func validateSandboxPolicy(p SandboxPolicy) error {
	switch p.Mode {
	case SandboxModeStaged:
		if p.StageDir == model.Empty {
			return fmt.Errorf(texts.VFSSandboxStagedNeedsStageDirFmt, ErrIdentity)
		}
	case SandboxModeReadOnly:
	default:
		return fmt.Errorf(texts.VFSSandboxModeUnsupportedFmt, ErrIdentity, p.Mode)
	}
	if p.WorkspaceRoot == model.Empty || p.ScratchDir == model.Empty || p.ConfirmPath == model.Empty || p.HomeDir == model.Empty || p.Cwd == model.Empty || strings.TrimSpace(p.Command) == model.Empty {
		return fmt.Errorf(texts.VFSSandboxPolicyIncompleteFmt, ErrIdentity)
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
		if raw == model.Empty {
			return
		}
		canon, err := canonicalPathInRoot(model.Empty, raw)
		if err != nil || canon == model.Empty || filepath.Dir(canon) == canon {
			return
		}
		if info, serr := os.Stat(canon); serr == nil && info.IsDir() && !seen[canon] {
			seen[canon] = true
			dirs = append(dirs, canon)
		}
	}
	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, model.EnvAssign)
		if !ok || v == model.Empty {
			continue
		}
		switch k {
		case envRustupHome, envUVPythonInstall, envUVToolDir, envUVToolBinDir:
			add(v)
		case envCargoHome:
			add(filepath.Join(v, toolBinDir))
		}
	}
	slices.Sort(dirs)
	return dirs
}

// linkedFile is a regular file with several hard links, found by the
// sensitive-path walk.
type linkedFile struct {
	path, rel string
	info      fs.FileInfo
}

// multiLinkedFile returns the info of the regular file at p when it has more
// than one hard link.
func multiLinkedFile(p string) (fs.FileInfo, bool) {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return info, ok && st.Nlink > 1
}

// sensitiveScan accumulates what one walk of a workspace finds protected.
type sensitiveScan struct {
	classifier                 sensitiveClassifier
	paths                      []string
	relExcludes                map[string]bool
	protectedLinks, otherLinks []linkedFile
}

// protect records p, at slash path rel, as withheld from views and denied.
func (s *sensitiveScan) protect(rel, p string) {
	s.relExcludes[rel] = true
	s.paths = append(s.paths, p)
}

// visit classifies the entry at p during the walk of rootDir.
func (s *sensitiveScan) visit(rootDir, p string, d fs.DirEntry, err error) error {
	if err != nil || p == rootDir {
		return nil
	}
	relPath, relErr := filepath.Rel(rootDir, p)
	if relErr != nil {
		return nil
	}
	rel := filepath.ToSlash(relPath)
	if d.IsDir() && d.Name() == gitDirName {
		return fs.SkipDir
	}
	isDir := resolvesToDir(d, p)
	// A symlink inside rootDir pointing to a sensitive path must also be hidden.
	if d.Type()&os.ModeSymlink != 0 && s.sensitiveSymlinkTarget(p, isDir) {
		s.protect(rel, p)
		return nil
	}
	sensitive := s.classifier.sensitiveInspection(rel, isDir)
	if sensitive {
		s.protect(rel, p)
	}
	if !isDir {
		if info, ok := multiLinkedFile(p); ok {
			link := linkedFile{p, rel, info}
			if sensitive {
				s.protectedLinks = append(s.protectedLinks, link)
			} else {
				s.otherLinks = append(s.otherLinks, link)
			}
		}
		return nil
	}
	if sensitive {
		s.collectProtectedTreeLinks(p)
		return fs.SkipDir
	}
	return nil
}

// sensitiveSymlinkTarget reports whether the symlink at p resolves to a
// sensitive path.
func (s *sensitiveScan) sensitiveSymlinkTarget(p string, isDir bool) bool {
	resolved, err := filepath.EvalSymlinks(p)
	return err == nil && s.classifier.sensitiveAbsolute(resolved, isDir)
}

// collectProtectedTreeLinks records every multi-linked file under the
// protected directory dir.
func (s *sensitiveScan) collectProtectedTreeLinks(dir string) {
	_ = filepath.WalkDir(dir, func(inner string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, ok := multiLinkedFile(inner); ok {
				s.protectedLinks = append(s.protectedLinks, linkedFile{path: inner, info: info})
			}
		}
		return nil
	})
}

// addCredentialConfigs protects the credential-bearing config includes of the
// repository: withheld from views as well as denied, so a staged copy never
// exposes them.
func (s *sensitiveScan) addCredentialConfigs(rootDir string) {
	for _, file := range repoCredentialConfigFiles(rootDir) {
		s.paths = append(s.paths, file)
		if info, ok := multiLinkedFile(file); ok {
			s.protectedLinks = append(s.protectedLinks, linkedFile{path: file, info: info})
		}
		if resolved, err := filepath.EvalSymlinks(file); err == nil {
			file = resolved
		}
		if r, err := filepath.Rel(rootDir, file); err == nil && filepath.IsLocal(r) {
			if rel := filepath.ToSlash(r); rel != gitDirName && !strings.HasPrefix(rel, gitDirPrefix) {
				s.relExcludes[rel] = true
			}
		}
	}
}

// protectHardlinkAliases protects every other hard link of a protected file.
func (s *sensitiveScan) protectHardlinkAliases() {
	for _, link := range s.otherLinks {
		if slices.ContainsFunc(s.protectedLinks, func(protected linkedFile) bool { return os.SameFile(link.info, protected.info) }) {
			s.protect(link.rel, link.path)
		}
	}
}

// collectSensitiveWorkspacePaths returns the workspace's secret-bearing paths,
// which confined shells cannot read or write, and the slash paths of those
// the staged view omits. Repository config that carries transport
// credentials is among them; views never copy .git, so it has no exclude.
// Kernel rules and views both match by path, so a hardlink alias of a
// protected file is protected under its own path too.
func collectSensitiveWorkspacePaths(rootDir string, classifier sensitiveClassifier) (paths []string, relExcludes map[string]bool) {
	scan := &sensitiveScan{classifier: classifier, relExcludes: make(map[string]bool)}
	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		return scan.visit(rootDir, p, d, err)
	})
	scan.addCredentialConfigs(rootDir)
	scan.protectHardlinkAliases()
	return scan.paths, scan.relExcludes
}

func defaultDenyReadPaths(realHome, rootDir, stateDir, shellBase string, sensitiveWS []string, denyCodegraph bool) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		if raw == model.Empty {
			return
		}
		resolved, err := canonicalPathInRoot(model.Empty, raw)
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
	if realHome != model.Empty {
		for _, rel := range model.HomeSecretPaths() {
			store := filepath.Join(realHome, filepath.FromSlash(rel))
			add(store)
			addSymlinkTargetsInStore(store, add)
		}
	}
	if denyCodegraph {
		add(filepath.Join(rootDir, model.CodegraphDirName))
	}
	// Both Seatbelt and Landlock withhold the entire shell tree, including
	// sibling sessions started after this profile is prepared, and carve out
	// only this call and its scratch.
	if shellBase != model.Empty {
		add(filepath.Dir(shellBase))
	}
	slices.Sort(out)
	return out
}

func addSymlinkTargetsInStore(store string, add func(string)) {
	resolved, err := canonicalPathInRoot(model.Empty, store)
	if err != nil || resolved == model.Empty {
		return
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return
	}
	_ = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr == nil && d != nil && d.Type()&os.ModeSymlink != 0 {
			add(p)
		}
		return nil
	})
}

func pathUnder(path, root string) bool {
	if path == root {
		return true
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// isDeniedPath reports whether p lies inside any denied path.
func isDeniedPath(p string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(p, d) {
			return true
		}
	}
	return false
}

// hasDeniedDescendant reports whether any denied path lies inside dir.
func hasDeniedDescendant(dir string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(d, dir) {
			return true
		}
	}
	return false
}

// canonicalPolicyRoots resolves the workspace, scratch and call directories
// that every confinement backend anchors its rules on.
func canonicalPolicyRoots(p SandboxPolicy) (workspace, scratch, call string, err error) {
	if workspace, err = canonicalPathInRoot(model.Empty, p.WorkspaceRoot); err != nil {
		return model.Empty, model.Empty, model.Empty, err
	}
	if scratch, err = canonicalPathInRoot(model.Empty, p.ScratchDir); err != nil {
		return model.Empty, model.Empty, model.Empty, err
	}
	if call, err = canonicalPathInRoot(model.Empty, filepath.Dir(p.ConfirmPath)); err != nil {
		return model.Empty, model.Empty, model.Empty, err
	}
	return workspace, scratch, call, nil
}

// envWithEntry returns env with key set to value, replacing any inherited
// entry for key.
func envWithEntry(env []string, key, value string) []string {
	prefix := key + model.EnvAssign
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+value)
}

func shellSingleQuote(s string) string {
	return shellQuote + strings.ReplaceAll(s, shellQuote, shellQuoteEscaped) + shellQuote
}

func runSmokeCheck() error {
	tmp, err := os.MkdirTemp(model.Empty, smokeTempPattern)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	ws := filepath.Join(tmp, smokeWorkspaceDir)
	scratch := filepath.Join(tmp, scratchDir)
	callDir := filepath.Join(tmp, smokeCallDir)
	for _, d := range []string{ws, scratch, callDir} {
		if err := os.MkdirAll(d, shellDirMode); err != nil {
			return err
		}
	}
	okFile := filepath.Join(ws, smokeOKFile)
	if err := os.WriteFile(okFile, []byte(smokeOKContent), shellFileMode); err != nil {
		return err
	}
	readonlyFile := filepath.Join(ws, smokeReadonlyFile)
	if err := os.WriteFile(readonlyFile, []byte(smokeKeepContent), shellFileMode); err != nil {
		return err
	}
	secret := filepath.Join(ws, smokeSecretFile)
	if err := os.WriteFile(secret, []byte(smokeSecretContent), shellFileMode); err != nil {
		return err
	}
	outside := filepath.Join(ws, smokeBlockedFile)
	scratchOK := filepath.Join(scratch, smokeScratchFile)
	specPath := filepath.Join(callDir, specFile)
	confirmPath := filepath.Join(callDir, confirmFile)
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
			smokeCommandFmt,
			shellSingleQuote(okFile),
			shellSingleQuote(outside),
			shellSingleQuote(secret),
			shellSingleQuote(readonlyFile),
			shellSingleQuote(readonlyFile),
			shellSingleQuote(scratchOK),
		),
	}
	if err := execSmokePolicy(specPath, policy); err != nil {
		return err
	}
	if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
		return errors.New(texts.VFSSmokeOutsideWrite)
	}
	if got, err := os.ReadFile(readonlyFile); err != nil || string(got) != smokeKeepContent {
		return errors.New(texts.VFSSmokeReadonlyModified)
	}
	if _, err := os.Stat(filepath.Join(scratch, smokeScratchFile)); err != nil {
		return fmt.Errorf(texts.VFSSmokeScratchWriteFailedFmt, err)
	}
	return nil
}

// runWorkspaceReadCheck lists workspace from a readonly confined shell.
func runWorkspaceReadCheck(workspace string) error {
	tmp, err := os.MkdirTemp(model.Empty, smokeTempPattern)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	scratch := filepath.Join(tmp, scratchDir)
	if err := os.MkdirAll(scratch, shellDirMode); err != nil {
		return err
	}
	return execSmokePolicy(filepath.Join(tmp, specFile), SandboxPolicy{
		Mode:          SandboxModeReadOnly,
		WorkspaceRoot: workspace,
		ScratchDir:    scratch,
		ConfirmPath:   filepath.Join(tmp, confirmFile),
		HomeDir:       scratch,
		Cwd:           workspace,
		Env:           BuildSafeEnv(os.Environ(), scratch, scratch),
		Command:       fmt.Sprintf(smokeWorkspaceReadFmt, shellSingleQuote(workspace)),
	})
}

// execSmokePolicy runs policy confined through a spec at specPath and fails on
// a non-zero exit.
func execSmokePolicy(specPath string, policy SandboxPolicy) error {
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
		return fmt.Errorf(texts.VFSSmokeExitFmt, status)
	}
	return nil
}
