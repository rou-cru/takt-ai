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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
)

// Shell decisions. PR-HAR-8 resolves every governed action to exactly one of
// them, and PR-HAR-11 routes shell execution through the same three.
const (
	// ShellAllow runs the command inside the sandbox with no approval.
	ShellAllow = "allow"
	// ShellAsk holds the exact command for a single-execution approval.
	ShellAsk = "ask"
	// ShellDeny refuses the command instead of running it unstaged.
	ShellDeny = "deny"
)

// OpShell records one shell command as a single VFS transaction: its input
// revision and delta hash, the resulting delta hash, the identity, and the
// command's own outcome. PR-VFS-JRN §2.5 scopes journaling to the command, not
// to its internal reads or syscalls.
const OpShell OperationType = "shell"

const (
	// shellDirMode keeps the private projection unreadable to other users.
	shellDirMode os.FileMode = 0o700
	// shellFileMode is the projection copy's mode; the staged delta carries the
	// content, never this mode.
	shellFileMode os.FileMode = 0o600
	// shellRootHashLen is how much of the derived digest names the sandbox root.
	shellRootHashLen = 16
	// everythingWritable is the write grant an approved out-of-workspace command
	// receives. The workspace and the private state stay denied inside it, so an
	// approval can never become a way around PR-HAR-15.
	everythingWritable = "/"
)

// Shell errors mark outcomes the caller must treat as no-import, never retry blind.
var (
	// ErrShellUncapturable is returned when a caller that stages nothing (no
	// binding, or a verifier's empty scope) runs a workspace-mutating command:
	// PR-HAR-15 denies it rather than running it unstaged.
	ErrShellUncapturable = errors.New("this agent does not modify the workspace through the shell")

	// ErrShellDescendants is returned when a command's descendants were not
	// confirmed terminated. Its delta is retained, unimported: a surviving
	// process could still be writing into the projection.
	ErrShellDescendants = errors.New("vfs: shell descendants not confirmed terminated; delta retained unimported")
)

// ShellPlan is what the coordinator hands the sandbox wrapper for one command.
// Every path in it is resolved here from the binding's own scope; none of it is
// ever accepted from the model.
type ShellPlan struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	// Cwd is the directory the command runs in: the private projection for a
	// captured mutation, the workspace itself for inspection.
	Cwd string `json:"cwd,omitempty"`
	// Scratch is the sandbox-root directory the command may write freely; it is
	// wiped with the projection when the result is imported.
	Scratch string `json:"scratch,omitempty"`
	// Confirm is where the supervisor records the command's status once it has
	// confirmed no descendant survives. Its absence blocks the import.
	Confirm string `json:"confirm,omitempty"`
	// Writable, Protected and Private are the sandbox's write grant, its
	// write-denied paths, and the paths denied for both reading and writing.
	Writable  []string `json:"writable,omitempty"`
	Protected []string `json:"protected,omitempty"`
	Private   []string `json:"private,omitempty"`
	// Unreadable is denied for reading only: the base holding every command's
	// sandbox root. Readable re-allows reading inside a denied path: the
	// projection's files and the managed CodeGraph install; the sandbox
	// re-allows the scratch itself.
	Unreadable []string `json:"unreadable,omitempty"`
	Readable   []string `json:"readable,omitempty"`
	// AllowedDomains is the user's network allowlist for the sandbox; absent
	// leaves the network unrestricted.
	AllowedDomains []string `json:"allowedDomains,omitempty"`
	// SandboxMode selects how specialist shells are isolated: "bubblewrap" or
	// "host-isolated" (PR-HAR-10).
	SandboxMode string `json:"sandboxMode,omitempty"`
	// Capture reports that the command's result must be imported as a VFS
	// transaction once it ends.
	Capture bool `json:"capture"`
}

// shellBase is the one directory holding every sandbox root of this store, so
// a single read denial covers roots created after a plan is prepared. It lies
// outside the workspace and Takt's state: a path denied to the sandbox must
// never be an ancestor of a command's own root, or the denial wins over the
// grant. Every path below it is derived here, never accepted from a caller.
func (f *FS) shellBase() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "takt-ai", "shells", shortHash(f.stateDir)), nil
}

// authorRoot is key's sandbox root. Its scratch is the $TMPDIR every command
// of key shares, so work kept there survives between commands until key's
// claims are released. Commands without a binding share one root.
func authorRoot(base string, key AgentID) string {
	if key == "" {
		return filepath.Join(base, "unbound")
	}
	return filepath.Join(base, shortHash(string(key)))
}

// callRoot holds one command's projection and its supervisor's confirmation.
func callRoot(base string, key AgentID, callID string) string {
	return filepath.Join(authorRoot(base, key), "calls", shortHash(callID))
}

func shortHash(s string) string { return hashOf([]byte(s), true)[:shellRootHashLen] }

// dropAuthorRootLocked deletes key's sandbox root once its work ends
// (released, discarded or consolidated). A root left behind holds only
// disposable files and authorizes nothing, so a failed removal never fails
// the operation that ended the work.
func (f *FS) dropAuthorRootLocked(key AgentID) {
	if base, err := f.shellBase(); err == nil {
		_ = os.RemoveAll(authorRoot(base, key))
	}
}

// shellCall is what a prepared command was planned against: the binding it
// captures into and that binding's staged state at preparation.
type shellCall struct {
	Inspection *nativeInspection `json:",omitempty"`
	HostCallID string            `json:"host_call_id,omitempty"`
	Key        AgentID
	Revision   uint64
	DeltaHash  string
	Caller     Caller
	Command    string
	Plan       ShellPlan
	Started    bool
	Evaluated  bool
}

// errShellMoved refuses an import over staged work that changed after the
// command was prepared: importing would overwrite that change.
var errShellMoved = fmt.Errorf("%w: the staged work changed while the command ran; run the command again", ErrStaleRevision)

// PrepareShell classifies one command for the author binding c holds and
// prepares its sandbox files. A caller holding none gets an unbound plan: it
// may inspect but cannot mutate the workspace. Quoted spans are not treated as
// mutations for callers without file scope, but the sandbox still enforces the
// returned restrictions. Non-denied plans create scratch; only allowed workspace
// mutations create a projection. Preparation does not execute the command;
// a policy denial returns a ShellDeny plan with a nil error. A capturing plan
// records, under callID, the binding and its staged state, which the import
// requires unchanged. Identity problems, and store or filesystem errors,
// propagate.
func (f *FS) PrepareShell(c Caller, callID, command, stateDir string, hostCallID ...string) (plan ShellPlan, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return ShellPlan{}, err
	}
	defer f.finishLocked(&err)
	if callID == "" || strings.TrimSpace(command) == "" || stateDir == "" {
		return ShellPlan{}, fmt.Errorf("%w: a shell command names its call, its command text and the state directory", ErrIdentity)
	}
	c, err = f.currentCallerLocked(c, false)
	if err != nil {
		return ShellPlan{}, err
	}
	key, err := f.heldAuthorLocked(c, "")
	if errors.Is(err, errNoHeldBinding) {
		key, err = "", nil
	}
	if err != nil {
		return ShellPlan{}, err
	}
	if err = f.guardMaintenanceLocked("shell-prepare", "", "", key); err != nil {
		return ShellPlan{}, err
	}
	codegraphQuery := slices.ContainsFunc(shellWords(command), func(word string) bool { return filepath.Base(word) == "codegraph" })
	if codegraphQuery {
		if err = f.guardCodeQueryLocked(c); err != nil {
			return ShellPlan{}, err
		}
	}
	if _, exists := f.shellCalls[shellCallKey(c.SessionID, callID)]; exists {
		return ShellPlan{}, fmt.Errorf("%w: shell call already prepared; issue a new tool call", ErrDuplicateCall)
	}
	plan, err = f.prepareShellLocked(key, callID, command, stateDir)
	if err == nil && plan.Cwd == f.rootDir && isVFSAuthor(c.Agent) {
		plan.Private = append(plan.Private, f.foreignReadPathsLocked(key)...)
	}
	if err == nil && plan.Decision != ShellDeny {
		index := shellCallKey(c.SessionID, callID)
		call := shellCall{Key: key, Revision: f.revisionOf(key), DeltaHash: f.deltaHashLocked(key), Caller: c, Command: command, Plan: plan}
		if len(hostCallID) > 0 {
			call.HostCallID = hostCallID[0]
		}
		if codegraphQuery {
			call.Inspection = &nativeInspection{Tree: true}
		}
		f.shellCalls[index] = call
	}
	return plan, err
}

func shellCallKey(session, callID string) string { return session + "\x00" + callID }

// prepareShellLocked classifies command for key (empty when unbound) and
// prepares its sandbox files.
func (f *FS) prepareShellLocked(key AgentID, callID, command, stateDir string) (ShellPlan, error) {
	mode, err := sandboxMode()
	if err != nil {
		return ShellPlan{}, err
	}
	scope := f.scopeLocked(key)
	// A caller with no scope can only inspect, so quoted text (a pattern, an
	// inline script) is data, not a write; a write hidden in quotes, such as
	// `sh -c '… > f'`, runs as an inspection and fails on the sandbox instead.
	mutates := mutatesWorkspace(command)
	if len(scope) == 0 {
		mutates = mutatesWorkspace(unquoted(command))
	}
	// A command naming a path the binding owns is captured however it writes
	// it (`-o`, `--output=`, a tool's own default): the claim decides, not a
	// guess over the command's verbs. Only the verbs decide whether it writes
	// outside the workspace.
	captured := mutates || f.namesScope(command, scope)
	decision, reason := f.classify(key, command, mutates, captured, len(scope) > 0)
	if decision == ShellDeny {
		return ShellPlan{Decision: decision, Reason: reason}, nil
	}
	base, err := f.shellBase()
	if err != nil {
		return ShellPlan{}, err
	}
	call := callRoot(base, key, callID)
	// A bound author keeps its $TMPDIR until its work ends; an unbound
	// command's lasts only as long as the call.
	scratch := filepath.Join(call, "scratch")
	if key != "" {
		scratch = filepath.Join(authorRoot(base, key), "scratch")
	}
	private, readable, err := taktStatePaths()
	if err != nil {
		return ShellPlan{}, err
	}
	plan := ShellPlan{
		Decision: decision, Reason: reason,
		Scratch: scratch, Confirm: filepath.Join(call, "confirm"),
		Private:        append(append([]string{stateDir}, homeSensitivePaths(userHome())...), private...),
		Unreadable:     []string{base},
		Readable:       readable,
		AllowedDomains: allowedDomains(),
		SandboxMode:    mode,
		Capture:        key != "",
	}
	for _, dir := range []string{plan.Scratch, call} {
		if err := os.MkdirAll(dir, shellDirMode); err != nil {
			return ShellPlan{}, err
		}
	}
	if captured && decision == ShellAllow {
		return f.projectLocked(key, call, scope, plan)
	}
	// Inspection reads the workspace in place and can write only to its scratch,
	// so no projection is needed. An approved command adds everything outside
	// the workspace, which is exactly what the user accepted: the workspace
	// itself stays write-denied, because no approval opens a way around the VFS.
	// It also reads in place, so the secrets the native read rules deny are
	// denied here too; a captured mutation never sees the workspace at all.
	plan.Cwd, plan.Writable, plan.Protected = f.rootDir, []string{plan.Scratch}, []string{f.rootDir}
	plan.Private = append(plan.Private, sensitivePaths(f.rootDir, "")...)
	// The workspace event store records every session's activity; it is the
	// orchestrator's to read, never a specialist's inspection. Its directory
	// is denied whole, so SQLite journal files created later are denied too.
	// The sandbox cannot deny a path that does not exist yet, so the store's
	// directory is created, private, before it is denied.
	storePath, err := obs.StorePath(f.rootDir)
	if err != nil {
		return ShellPlan{}, err
	}
	events := filepath.Dir(storePath)
	if err := os.MkdirAll(events, obs.PrivateTelemetryDirectoryMode); err != nil {
		return ShellPlan{}, err
	}
	if !slices.Contains(plan.Private, events) {
		plan.Private = append(plan.Private, events)
	}
	if decision == ShellAsk {
		plan.Writable = []string{everythingWritable}
	}
	return plan, nil
}

// sandboxMode validates and returns the configured specialist shell isolation mode.
func sandboxMode() (string, error) {
	mode := strings.TrimSpace(os.Getenv(model.EnvSandboxMode))
	switch mode {
	case "", model.SandboxModeBubblewrap:
		return model.SandboxModeBubblewrap, nil
	case model.SandboxModeHostIsolated:
		return model.SandboxModeHostIsolated, nil
	default:
		return "", fmt.Errorf("vfs: unsupported %s=%q (want %q or %q)", model.EnvSandboxMode, mode, model.SandboxModeBubblewrap, model.SandboxModeHostIsolated)
	}
}

// allowedDomains is the network allowlist the user configured for sandboxes,
// or nil when none is: the network is then unrestricted.
func allowedDomains() []string {
	var domains []string
	for _, domain := range strings.Split(os.Getenv(model.EnvSandboxAllowedDomains), ",") {
		if domain = strings.TrimSpace(domain); domain != "" {
			domains = append(domains, domain)
		}
	}
	return domains
}

// projectLocked materializes the binding's scope, as the merged view shows it,
// into the private projection the command will mutate. The physical workspace is
// denied for both reading and writing, so the projection is the only view the
// command has of its scope.
func (f *FS) projectLocked(key AgentID, call string, scope []string, plan ShellPlan) (ShellPlan, error) {
	projection := filepath.Join(call, "projection")
	for _, rel := range scope {
		target := filepath.Join(projection, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), shellDirMode); err != nil {
			return ShellPlan{}, err
		}
		content, _, err := f.readMergedLocked(key, rel)
		if err != nil {
			return ShellPlan{}, err
		}
		// A staged-absent path is still written: the sandbox only grants writes to
		// declared files that already exist.
		if err := os.WriteFile(target, content, shellFileMode); err != nil {
			return ShellPlan{}, err
		}
		plan.Writable = append(plan.Writable, target)
		// Readable file by file: on Linux a re-allowed directory is bound back
		// read-only over the write grants below it.
		plan.Readable = append(plan.Readable, target)
	}
	plan.Cwd, plan.Private, plan.Protected = projection, append(plan.Private, f.rootDir), []string{f.rootDir}
	return plan, nil
}

// CompleteShell consumes a host completion of the command prepared under
// callID. Only the core's recorded plan decides whether it imports a captured
// delta or just releases an inspection. A capture is admitted as one VFS
// transaction into the binding recorded at preparation, which c must still
// hold: the captured projection becomes staged content through the same path
// the file tools use. Staged work that changed since preparation is refused,
// never overwritten. A failing command keeps its delta, retained and
// unverified (PR-VFS-CSL-5).
func (f *FS) CompleteShell(c Caller, callID string) (result OperationResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return result, err
	}
	c, err = f.currentCallerLocked(c, false)
	if err != nil {
		return result, err
	}
	recorded, ok := f.shellCalls[shellCallKey(c.SessionID, callID)]
	if !ok || callID == "" {
		return result, fmt.Errorf("%w: no command was prepared under this call; run the command again", ErrIdentity)
	}
	if c != recorded.Caller {
		return result, fmt.Errorf("%w: shell %s belongs to an earlier execution; issue the command again as a new tool call", ErrIdentity, callID)
	}
	base, err := f.shellBase()
	if err != nil {
		return result, err
	}
	call := callRoot(base, recorded.Key, callID)
	if recorded.Inspection != nil || !recorded.Plan.Capture {
		delete(f.shellCalls, shellCallKey(c.SessionID, callID))
		result.Revision, result.DeltaHash = f.revisionOf(recorded.Key), f.deltaHashLocked(recorded.Key)
		f.finishLocked(&err)
		return result, errors.Join(err, os.RemoveAll(call))
	}
	if !c.holds(f.bindings[recorded.Key]) {
		return result, errNoHeldBinding
	}
	key, expected := recorded.Key, recorded.Revision
	status, err := os.ReadFile(filepath.Join(call, "confirm"))
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrShellDescendants, err)
	}
	start := len(f.journal)
	defer func() {
		if err != nil && len(f.journal) == start {
			f.appendJournalLocked(JournalEntry{Agent: key, Operation: OpShell, Outcome: "denied"})
		}
		f.correlateLocked(start, key, key, callID)
		f.finishLocked(&err)
	}()
	delete(f.shellCalls, shellCallKey(c.SessionID, callID))
	if f.revisionOf(key) != expected || f.deltaHashLocked(key) != recorded.DeltaHash {
		return result, errShellMoved
	}
	if _, err = f.admitLocked(Operation{Key: key, CallID: callID, Action: OpShell}, key, false); err != nil {
		return result, err
	}
	before := f.deltaHashLocked(key)
	if err = f.captureLocked(key, filepath.Join(call, "projection")); err != nil {
		return result, err
	}
	// One entry per command: the input revision and delta hash, the resulting
	// delta hash, the identity correlateLocked stamps, and the command's status.
	f.appendJournalLocked(JournalEntry{
		Agent: key, Operation: OpShell, BeforeHash: before, AfterHash: f.deltaHashLocked(key),
		Outcome: "status " + strings.TrimSpace(string(status)) + " from revision " + strconv.FormatUint(expected, 10),
	})
	result.Revision, result.DeltaHash = f.revisionOf(key), f.deltaHashLocked(key)
	return result, os.RemoveAll(call)
}

// captureLocked stages every scope path whose projection copy diverged from the
// merged view. A projection that was never created captures nothing.
func (f *FS) captureLocked(key AgentID, projection string) error {
	if _, err := os.Stat(projection); err != nil {
		return nil
	}
	for _, rel := range f.scopeLocked(key) {
		before, existed, err := f.readMergedLocked(key, rel)
		if err != nil {
			return err
		}
		content, readErr := os.ReadFile(filepath.Join(projection, filepath.FromSlash(rel)))
		switch {
		case readErr != nil:
			if !existed {
				continue
			}
			err = f.stageLocked(key, rel, nil)
		case string(content) == string(before):
			continue
		default:
			err = f.stageLocked(key, rel, content)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// scopeLocked lists the paths key owns, in a stable order.
func (f *FS) scopeLocked(key AgentID) []string {
	if key == "" {
		return nil
	}
	var scope []string
	for rel, owner := range f.owners {
		if owner == key {
			scope = append(scope, rel)
		}
	}
	slices.Sort(scope)
	return scope
}

// ─── classification ───────────────────────────────────────────────────────────

// The word lists below route a command to a bucket; they are not a shell parser.
// The sandbox is what enforces the bucket, so an unnoticed mutation fails on its
// first write instead of reaching the workspace, and an inspection mistaken for
// a mutation only runs in a projection.
var (
	mutatingWords  = []string{"tee", "cp", "mv", "rm", "rmdir", "mkdir", "touch", "truncate", "dd", "ln", "install", "chmod", "chown", "patch", "sponge"}
	inPlaceWords   = []string{"sed", "perl", "gofmt", "goimports"}
	inPlaceFlags   = []string{"-i", "-w", "--write", "--fix", "--in-place"}
	privilegeWords = []string{"sudo", "doas", "su"}
	hostWideWords  = []string{"systemctl", "launchctl", "crontab", "brew", "apt", "apt-get", "dnf", "yum", "pacman", "mkfs", "shutdown", "reboot"}
	toolchainWords = []string{"npm", "pnpm", "yarn", "bun", "pip", "pip3", "gem", "cargo", "go", "docker", "kubectl", "helm", "git", "gh"}
	globalWords    = []string{"install", "uninstall", "publish", "push", "apply", "login", "config"}
	// discardedWrites write no file the VFS would have to capture.
	discardedWrites = []string{"2>&1", "1>&2", "2>/dev/null", "2> /dev/null", ">/dev/null", "> /dev/null", ">>/dev/null", ">> /dev/null"}
)

// classify resolves the command to allowed, approval-gated or denied.
func (f *FS) classify(key AgentID, command string, mutates, captured, scoped bool) (string, string) {
	words := shellWords(command)
	if decision, reason := GitShellDecision(f.bindings[key].Role, command); decision != ShellAllow {
		return decision, reason
	}
	if reason, outside := outsideWorkspace(words, mutates, f.rootDir); outside {
		return ShellAsk, reason + ", which the VFS cannot capture: " + command
	}
	if captured && !scoped {
		return ShellDeny, fmt.Sprintf("%v: %s", ErrShellUncapturable, command)
	}
	if captured {
		return ShellAllow, "workspace mutation captured as a staged VFS delta: " + command
	}
	return ShellAllow, "inspection: " + command
}

// mutatesWorkspace reports whether the command writes files.
func mutatesWorkspace(command string) bool {
	words := shellWords(command)
	return capturableRedirect(command) || containsAny(words, mutatingWords) ||
		(containsAny(words, inPlaceWords) && containsAny(words, inPlaceFlags))
}

// namesScope reports whether a word of command names one of scope's paths:
// relative, under "./", absolute in the workspace, after a redirection or as
// an `--option=` value.
func (f *FS) namesScope(command string, scope []string) bool {
	for _, word := range shellWords(command) {
		if i := strings.LastIndexAny(word, "<>="); i >= 0 {
			word = word[i+1:]
		}
		word = strings.TrimPrefix(strings.TrimPrefix(word, f.rootDir+string(filepath.Separator)), "./")
		if slices.Contains(scope, filepath.ToSlash(word)) {
			return true
		}
	}
	return false
}

// taktStatePaths returns every existing Takt state directory on this host,
// which no specialist reads: the per-user one and each registered
// workspace's. The managed CodeGraph install inside the per-user one stays
// readable, since a specialist runs it. The sandbox denies only existing
// literal paths on every platform.
func taktStatePaths() (private, readable []string, err error) {
	global, err := history.GlobalStateDir()
	if err != nil {
		return nil, nil, err
	}
	dirs, err := history.StateDirs()
	if err != nil {
		return nil, nil, err
	}
	for _, dir := range append([]string{global}, dirs...) {
		if pathExists(dir) {
			private = append(private, dir)
		}
	}
	if stateRoot, rootErr := model.StateRoot(); rootErr == nil && pathExists(stateRoot) && !slices.Contains(private, stateRoot) {
		private = append(private, stateRoot)
	}
	if managed := model.CodegraphManagedPrefix(filepath.Dir(global)); pathExists(managed) {
		readable = append(readable, managed)
	}
	return private, readable, nil
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// unquoted drops single- and double-quoted spans, quotes included; a
// backslash escapes the next character outside single quotes.
func unquoted(command string) string {
	var out strings.Builder
	var quote rune
	escaped := false
	for _, r := range command {
		switch {
		case escaped:
			escaped = false
			if quote == 0 {
				out.WriteRune(r)
			}
		case r == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// capturableRedirect reports a redirection whose target is a file, ignoring
// descriptor duplication and the null device.
func capturableRedirect(command string) bool {
	for _, discarded := range discardedWrites {
		command = strings.ReplaceAll(command, discarded, "")
	}
	return strings.Contains(command, ">")
}

// outsideWorkspace reports effects the VFS cannot capture: privilege
// escalation, host-wide package or service management, a toolchain's global
// operations, and a mutation aimed at an absolute path outside the workspace.
func outsideWorkspace(words []string, mutates bool, rootDir string) (string, bool) {
	switch {
	case containsAny(words, privilegeWords):
		return "privilege escalation", true
	case containsAny(words, hostWideWords):
		return "host-wide package or service management", true
	case containsAny(words, toolchainWords) && containsAny(words, globalWords):
		return "toolchain operation outside the workspace", true
	case mutates && writesOutside(words, rootDir):
		return "mutation of an absolute path outside the workspace", true
	}
	return "", false
}

// writesOutside reports an absolute or home-relative path that is not inside
// the workspace.
func writesOutside(words []string, rootDir string) bool {
	for _, word := range words {
		word = strings.TrimLeft(word, "<>&")
		if strings.HasPrefix(word, "~") {
			return true
		}
		if strings.HasPrefix(word, "/") && !strings.HasPrefix(filepath.Clean(word), rootDir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// gitMutation returns the first git invocation, as "git <subcommand>", that a
// command the line executes runs with a subcommand outside the read-only set,
// or "" when there is none: each chained or piped command, behind wrappers
// such as `command` or `env`, and the scripts `sh -c`, `eval`, `$(…)` and
// `find -exec` run. A git that is only an argument, such as a grep pattern,
// executes nothing and is not a mutation.
func gitMutation(command string) string {
	for _, words := range shellCommands(command) {
		if git := executedGitMutation(words); git != "" {
			return git
		}
	}
	return ""
}

// gitWrappers run their remaining words as a command.
var gitWrappers = []string{"command", "env", "exec", "sudo", "doas", "nohup", "time", "nice", "timeout", "stdbuf", "xargs", "builtin"}

// gitWrapperValueFlags are the wrapper options whose value is the next word.
var gitWrapperValueFlags = map[string][]string{
	"env":     {"-u", "-C", "--unset", "--chdir"},
	"sudo":    {"-u", "-g", "-C", "-D", "-h", "-p", "-r", "-t", "-U", "--user", "--group", "--chdir", "--host", "--prompt", "--role", "--type", "--other-user"},
	"doas":    {"-u", "-C"},
	"timeout": {"-s", "-k", "--signal", "--kill-after"},
	"nice":    {"-n", "--adjustment"},
	"stdbuf":  {"-i", "-o", "-e", "--input", "--output", "--error"},
	"xargs":   {"-I", "-n", "-L", "-P", "-d", "-E", "-s", "-a", "--max-args", "--max-lines", "--max-procs", "--delimiter", "--eof", "--max-chars", "--arg-file"},
}

// shellReservedWords open a compound command or negate a pipeline; the
// command that follows them still runs.
var shellReservedWords = []string{"{", "!", "if", "then", "else", "elif", "do", "while", "until"}

// gitShells run the script that follows -c.
var gitShells = []string{"sh", "bash", "zsh", "dash", "ksh"}

// executedGitMutation returns the mutating git, as "git <subcommand>", that
// one simple command, given as its words, runs: directly, behind its
// prefixes, or in the script a shell, eval or find -exec runs. Only prefixes
// are skipped, so a git that is merely a later argument does not count.
func executedGitMutation(words []string) string {
	// Assignments, reserved words, wrappers and their flags, flag values or
	// numeric arguments precede the command.
	wrapper := ""
prefix:
	for len(words) > 0 {
		word := words[0]
		switch {
		case slices.Contains(gitWrappers, word):
			wrapper = word
		case slices.Contains(gitWrapperValueFlags[wrapper], word) && len(words) > 1:
			words = words[1:]
		case shellAssignment(word) || slices.Contains(shellReservedWords, word) ||
			strings.HasPrefix(word, "-") || startsWithDigit(word):
		default:
			break prefix
		}
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	name := words[0]
	switch {
	case name == "git" || strings.HasSuffix(name, "/git"):
		return gitArgsMutation(words[1:])
	case name == "eval":
		return gitMutation(strings.Join(words[1:], " "))
	case slices.Contains(gitShells, name) || slices.ContainsFunc(gitShells, func(sh string) bool { return strings.HasSuffix(name, "/"+sh) }):
		return gitMutation(shellScript(words[1:]))
	}
	for i, word := range words {
		if word == "-exec" || word == "-execdir" || word == "-ok" {
			if git := executedGitMutation(words[i+1:]); git != "" {
				return git
			}
		}
	}
	return ""
}

// gitValueOptions are git's global options whose value is the next word.
var gitValueOptions = []string{"-C", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--attr-source"}

// gitArgsMutation classifies git's arguments: "" for a read-only invocation,
// otherwise "git <class>". A read-only subcommand stays read-only only without
// one of its gitWritingOptions before "--". Every other subcommand, unknown
// ones included, is a mutation.
func gitArgsMutation(args []string) string {
	args, override := skipGitGlobalOptions(args)
	if override != "" {
		return override
	}
	if len(args) == 0 {
		return ""
	}
	sub := args[0]
	if !slices.Contains(model.ReadOnlyGitSubcommands(), sub) {
		return "git " + sub
	}
	return gitWritingOption(sub, args[1:])
}

// skipGitGlobalOptions drops git's global options to reach the subcommand, so
// they never hide it. A configuration or executable-path override (-c,
// --config-env, --exec-path=) can make any subcommand run an arbitrary
// program, so it is returned as a mutation class itself.
func skipGitGlobalOptions(args []string) (rest []string, override string) {
	for len(args) > 0 {
		arg := args[0]
		switch {
		case arg == "-c" || arg == "--config-env" || strings.HasPrefix(arg, "--config-env="):
			return nil, "git " + strings.SplitN(arg, "=", 2)[0]
		case strings.HasPrefix(arg, "-c"):
			return nil, "git -c"
		case strings.HasPrefix(arg, "--exec-path="):
			return nil, "git --exec-path"
		case slices.Contains(gitValueOptions, arg):
			args = args[min(2, len(args)):]
		case strings.HasPrefix(arg, "-"):
			args = args[1:]
		default:
			return args, ""
		}
	}
	return nil, ""
}

// gitWritingOption returns "git <sub> <option>" for the first of sub's
// gitWritingOptions in args before "--", or "" when there is none.
func gitWritingOption(sub string, args []string) string {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		for _, option := range model.GitWritingOptions(sub) {
			if gitOptionMatches(option, arg) {
				return "git " + sub + " " + option
			}
		}
	}
	return ""
}

// gitOptionMatches reports whether arg is option as git parses it: a short
// option anywhere in a cluster of short flags (-nOsh), or a long option by any
// unambiguous prefix, with or without a value (--open=sh). A short flag that
// is another option's value is flagged too; that fails safe.
func gitOptionMatches(option, arg string) bool {
	if len(option) == 2 {
		return strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.ContainsRune(arg[1:], rune(option[1]))
	}
	name, _, _ := strings.Cut(arg, "=")
	return strings.HasPrefix(name, "--") && len(name) >= minGitLongOptionPrefix && strings.HasPrefix(option, name)
}

// minGitLongOptionPrefix is the shortest "--" abbreviation matched: "--" plus
// one letter would match every option that starts with it.
const minGitLongOptionPrefix = 3

// shellScript returns the script a shell runs with -c, or "" when it runs
// none. Options come first, short ones possibly clustered as in -lc; the
// first operand after them is the script, and later words are its arguments.
func shellScript(args []string) string {
	inline := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			if inline && i+1 < len(args) {
				return args[i+1]
			}
			return ""
		case arg == "--rcfile" || arg == "--init-file":
			i++
		case strings.HasPrefix(arg, "--"):
		case len(arg) > 1 && (arg[0] == '-' || arg[0] == '+'):
			inline = inline || (arg[0] == '-' && strings.ContainsRune(arg[1:], 'c'))
			// -o and -O take the option name as the next word.
			if last := arg[len(arg)-1]; last == 'o' || last == 'O' {
				i++
			}
		default:
			if inline {
				return arg
			}
			return ""
		}
	}
	return ""
}

// startsWithDigit reports a numeric wrapper argument, such as timeout's duration.
func startsWithDigit(word string) bool {
	return word != "" && unicode.IsDigit(rune(word[0]))
}

// shellAssignment reports a NAME=value prefix word.
func shellAssignment(word string) bool {
	i := strings.IndexByte(word, '=')
	return i > 0 && strings.IndexFunc(word[:i], func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) < 0
}

// shellCommands splits a command line into the word lists of the simple
// commands it runs, with quotes removed. Unquoted operators and parentheses end
// a command; a command substitution, unquoted or inside double quotes, is a
// command of its own.
// ponytail: a lexer, not a shell; variable expansion, aliases, functions and
// scripts on disk that run git pass. Only a sandbox protecting .git closes that.
func shellCommands(command string) [][]string {
	var commands [][]string
	var words []string
	var word strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	endCommand := func() {
		endWord()
		if len(words) > 0 {
			commands = append(commands, words)
			words = nil
		}
	}
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\\' && i+1 < len(runes):
			i++
			word.WriteRune(runes[i])
			inWord = true
		case r == '\'':
			j := i + 1
			for j < len(runes) && runes[j] != '\'' {
				j++
			}
			word.WriteString(string(runes[i+1 : min(j, len(runes))]))
			inWord, i = true, j
		case r == '"':
			j := i + 1
			for j < len(runes) && runes[j] != '"' {
				if runes[j] == '\\' {
					j++
				}
				j++
			}
			quoted := string(runes[i+1 : min(j, len(runes))])
			commands = append(commands, substitutions(quoted)...)
			word.WriteString(quoted)
			inWord, i = true, j
		case unicode.IsSpace(r) && r != '\n':
			endWord()
		case strings.ContainsRune("|;&()`\n", r):
			endCommand()
		case r == '$' && i+1 < len(runes) && runes[i+1] == '(':
			endCommand()
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	endCommand()
	return commands
}

// substitutions returns the commands of each `$(…)` or backtick span inside a
// double-quoted string, which the shell executes despite the quotes.
func substitutions(quoted string) [][]string {
	var commands [][]string
	for _, open := range []string{"$(", "`"} {
		for rest := quoted; ; {
			i := strings.Index(rest, open)
			if i < 0 {
				break
			}
			rest = rest[i+len(open):]
			closer := ")"
			if open == "`" {
				closer = "`"
			}
			end := strings.Index(rest, closer)
			if end < 0 {
				end = len(rest)
			}
			commands = append(commands, shellCommands(rest[:end])...)
			rest = rest[end:]
			if rest != "" {
				rest = rest[1:]
			}
		}
	}
	return commands
}

// GuardShellGit refuses a command that executes a Git mutation, for a caller
// that is not the orchestrator and whose shell runs natively, outside any
// shell plan.
func GuardShellGit(command string) error {
	if git := gitMutation(command); git != "" {
		return fmt.Errorf("%w: %s in %s; %s", ErrGitMutationDenied, git, command, readOnlyGitHint())
	}
	return nil
}

// shellWords splits a command into words, treating shell operators as
// separators so `a&&b` yields both.
func shellWords(command string) []string {
	return strings.FieldsFunc(command, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("|;&()`'\"", r)
	})
}

func containsAny(words, wanted []string) bool {
	return slices.ContainsFunc(words, func(word string) bool { return slices.Contains(wanted, word) })
}

// ContinueShell consumes the next native hook against the current caller,
// binding, staged revision and maintenance barrier. A preparation response is
// never authority for a later create or permission callback.
func (f *FS) ContinueShell(c Caller, callID, phase string) (plan ShellPlan, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return plan, err
	}
	c, err = f.currentCallerLocked(c, false)
	if err != nil {
		return plan, err
	}
	index := shellCallKey(c.SessionID, callID)
	call, ok := f.shellCalls[index]
	if !ok || c != call.Caller {
		return plan, fmt.Errorf("%w: shell call %s no longer belongs to this execution; issue the command again as a new tool call", ErrIdentity, callID)
	}
	if call.Key != "" {
		if !c.holds(f.bindings[call.Key]) {
			return plan, errNoHeldBinding
		}
		if f.revisionOf(call.Key) != call.Revision || f.deltaHashLocked(call.Key) != call.DeltaHash {
			return plan, errShellMoved
		}
	} else if key, e := f.heldAuthorLocked(c, ""); e == nil && key != "" {
		return plan, errShellMoved
	}
	if err = f.guardMaintenanceLocked("shell-prepare", "", "", call.Key); err != nil {
		return plan, err
	}
	if call.Plan.Cwd == f.rootDir && isVFSAuthor(c.Agent) {
		for _, path := range f.foreignReadPathsLocked(call.Key) {
			if !slices.Contains(call.Plan.Private, path) {
				return plan, fmt.Errorf("%w: ownership changed since shell preparation; issue the command again as a new tool call", ErrScopeDenied)
			}
		}
	}
	switch phase {
	case "start":
		if call.Started {
			return plan, fmt.Errorf("%w: shell already started; issue a new tool call", ErrDuplicateCall)
		}
		call.Started = true
	case "evaluate":
		if !call.Started || call.Evaluated {
			return plan, fmt.Errorf("%w: shell was not armed or was already evaluated; issue a new tool call", ErrIdentity)
		}
		call.Evaluated = true
	default:
		return plan, fmt.Errorf("%w: unknown shell continuation", ErrIdentity)
	}
	f.shellCalls[index] = call
	f.finishLocked(&err)
	return call.Plan, err
}

// ReleaseShell forgets transport preparation without importing a running shell.
func (f *FS) ReleaseShell(c Caller, callID string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	index := shellCallKey(c.SessionID, callID)
	call, ok := f.shellCalls[index]
	if !ok {
		return nil
	}
	// A native tool's reservation ends only through EndNativeInspection, after
	// the native call exits; a shell's inspection ends with its shell.
	if (call.Inspection != nil && call.Command == "") || call.Caller.HostSession != c.HostSession || call.Caller.Agent != c.Agent {
		return ErrIdentity
	}
	delete(f.shellCalls, index)
	f.finishLocked(&err)
	if err != nil {
		return err
	}
	base, err := f.shellBase()
	if err != nil {
		return err
	}
	return os.RemoveAll(callRoot(base, call.Key, callID))
}
