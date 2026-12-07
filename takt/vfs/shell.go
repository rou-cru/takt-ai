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
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/rou-cru/takt-ai/takt/model"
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
	// shellRootHashLen is how much of the derived digest names the shell root.
	shellRootHashLen = 16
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

// ShellPlan is what the coordinator hands the supervised shell for one command.
// Every path in it is resolved here from the binding's own scope; none of it is
// ever accepted from the model.
type ShellPlan struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	// Cwd is the directory the command runs in: the private projection for a
	// captured mutation, the workspace itself for inspection.
	Cwd string `json:"cwd,omitempty"`
	// Scratch is the command's temporary directory; it is wiped with the
	// projection when the result is imported.
	Scratch string `json:"scratch,omitempty"`
	// Confirm is where the supervisor records the command's status once it has
	// confirmed no descendant survives. Its absence blocks the import.
	Confirm string `json:"confirm,omitempty"`
	// Capture reports that the command's result must be imported as a VFS
	// transaction once it ends.
	Capture bool `json:"capture"`
}

// shellBase is the one directory holding every shell root of this store. It
// lies outside the workspace and Takt's state. Every path below it is derived
// here, never accepted from a caller.
func (f *FS) shellBase() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "takt-ai", "shells", shortHash(f.stateDir)), nil
}

// authorRoot is key's shell root. Its scratch is the $TMPDIR every command
// of key shares, so work kept there survives between commands until key's
// claims are released. Commands without a binding share one root.
func authorRoot(base string, key AgentID) string {
	if key == "" {
		return filepath.Join(base, "unbound")
	}
	return filepath.Join(base, shortHash(string(key)))
}

// callRoot holds one command's projection and its supervisor's confirmation;
// hashing the call keeps each command's projection separate, so a retry
// cannot read another call's files.
func callRoot(base string, key AgentID, callID string) string {
	return filepath.Join(authorRoot(base, key), "calls", shortHash(callID))
}

func shortHash(s string) string { return hashOf([]byte(s), true)[:shellRootHashLen] }

// dropAuthorRootLocked deletes key's shell root once its work ends
// (released, discarded or consolidated). A root left behind holds only
// disposable files and authorizes nothing, so a failed removal never fails
// the operation that ended the work.
func (f *FS) dropAuthorRootLocked(key AgentID) {
	if base, err := f.shellBase(); err == nil {
		_ = os.RemoveAll(authorRoot(base, key))
	}
}

// shellCall is what a prepared command was planned against, so CompleteShell
// can refuse an import whose staged work changed after preparation instead of
// overwriting it.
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

// PrepareShell reserves the shell files for one command under the author
// binding c holds, without running it. A caller holding no binding may only
// touch VFS-incompatible generated assets under OutboxDirName; a policy denial
// returns a ShellDeny plan with a nil error. A capturing plan records, under
// callID, the binding and staged state its import still requires unchanged.
func (f *FS) PrepareShell(c Caller, callID, command string, hostCallID ...string) (plan ShellPlan, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return ShellPlan{}, err
	}
	defer f.finishLocked(&err)
	if callID == "" || strings.TrimSpace(command) == "" {
		return ShellPlan{}, fmt.Errorf("%w: a shell command names its call and its command text", ErrIdentity)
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
	plan, err = f.prepareShellLocked(key, callID, command)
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
// prepares its shell files.
func (f *FS) prepareShellLocked(key AgentID, callID, command string) (ShellPlan, error) {
	scope := f.scopeLocked(key)
	// Callers with no scope cannot mutate the workspace directly, including
	// via quoted inline scripts (`sh -c`, `eval`, `$(...)`); non-executing
	// quoted data such as grep patterns stays allowed.
	mutates := mutatesWorkspace(command)
	namesScope := f.namesScope(command, scope)
	readOnlyGit := !mutates && isReadOnlyGitCommand(command)
	outbox := mutates && !namesScope && f.outboxOnlyMutation(command)
	// A command naming a path the binding owns is captured however it writes
	// it (`-o`, `--output=`, a tool's own default): the claim decides, not a
	// guess over the command's verbs. Read-only Git inspection on a claimed path
	// runs in the workspace root so Git finds .git, while outbox-only writes stay
	// uncaptured so VFS-incompatible assets can be reviewed and promoted.
	captured := (mutates && !outbox) || (namesScope && !readOnlyGit)
	decision, reason := f.classify(key, command, mutates && !outbox, captured, len(scope) > 0)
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
	plan := ShellPlan{
		Decision: decision, Reason: reason,
		Scratch: scratch, Confirm: filepath.Join(call, "confirm"),
		Capture: key != "" && !outbox,
	}
	for _, dir := range []string{plan.Scratch, call} {
		if err := os.MkdirAll(dir, shellDirMode); err != nil {
			return ShellPlan{}, err
		}
	}
	if captured && decision == ShellAllow {
		return f.projectLocked(key, call, scope, plan)
	}
	// Inspection, outbox-only generation, and user-approved commands run in the
	// workspace root; only a captured mutation gets a projection.
	plan.Cwd = f.rootDir
	return plan, nil
}

// projectLocked writes the binding's merged view of its scope into a private
// projection, so the command mutates a copy the VFS can import as one
// transaction rather than the workspace itself.
func (f *FS) projectLocked(key AgentID, call string, scope []string, plan ShellPlan) (ShellPlan, error) {
	projection := filepath.Join(call, "projection")
	if err := os.MkdirAll(projection, shellDirMode); err != nil {
		return ShellPlan{}, err
	}
	for _, rel := range scope {
		content, existed, err := f.readMergedLocked(key, rel)
		if err != nil {
			return ShellPlan{}, err
		}
		target := filepath.Join(projection, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), shellDirMode); err != nil {
			return ShellPlan{}, err
		}
		if !existed {
			continue
		}
		if err := os.WriteFile(target, content, shellFileMode); err != nil {
			return ShellPlan{}, err
		}
	}
	plan.Cwd = projection
	return plan, nil
}

// CompleteShell settles a host completion for the command prepared under
// callID, importing the captured delta as one VFS transaction into the binding
// recorded at preparation, or releasing an inspection. Work staged since
// preparation is refused, never overwritten, and a failing command keeps its
// delta retained and unverified (PR-VFS-CSL-5).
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

// captureLocked stages the scope paths whose projection copy diverged, plus
// the projection's outbox artifacts, after validating and reading every
// input. A failure therefore leaves no partial staging and no error mistaken
// for a deletion.
func (f *FS) captureLocked(key AgentID, projection string) error {
	if _, err := os.Stat(projection); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	scope := f.scopeLocked(key)
	scopeSet := make(map[string]bool, len(scope))
	for _, rel := range scope {
		scopeSet[rel] = true
	}
	type stagedChange struct {
		rel     string
		content []byte
	}
	var outboxFiles []outboxFile
	var unclaimed []string
	walkErr := filepath.WalkDir(projection, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == projection {
			return nil
		}
		relPath, err := filepath.Rel(projection, p)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relPath)
		if d.Type()&os.ModeSymlink != 0 {
			if rel == model.OutboxDirName || strings.HasPrefix(rel, model.OutboxDirName+"/") {
				return fmt.Errorf("%w: projected outbox path %q cannot be a symlink", ErrInvalidPath, rel)
			}
			if scopeSet[rel] {
				return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
			}
			unclaimed = append(unclaimed, rel)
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
			outboxFiles = append(outboxFiles, outboxFile{rel: rel, content: data})
			return nil
		}
		unclaimed = append(unclaimed, rel)
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	if len(unclaimed) > 0 {
		slices.Sort(unclaimed)
		return fmt.Errorf("%w: unclaimed outputs %s; assign via claim_assign, write non-VFS assets under %s/, or use $TMPDIR", ErrScopeDenied, strings.Join(unclaimed, ", "), model.OutboxDirName)
	}
	var changes []stagedChange
	for _, rel := range scope {
		before, existed, err := f.readMergedLocked(key, rel)
		if err != nil {
			return err
		}
		target := filepath.Join(projection, filepath.FromSlash(rel))
		info, lstatErr := os.Lstat(target)
		if errors.Is(lstatErr, os.ErrNotExist) {
			if existed {
				changes = append(changes, stagedChange{rel: rel, content: nil})
			}
			continue
		}
		if lstatErr != nil {
			return lstatErr
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
		}
		content, readErr := os.ReadFile(target)
		if readErr != nil {
			return readErr
		}
		if content == nil {
			content = []byte{}
		}
		if !existed || !bytes.Equal(content, before) {
			changes = append(changes, stagedChange{rel: rel, content: content})
		}
	}
	if len(outboxFiles) > 0 && len(changes) > 0 {
		specialist := f.bindings[key].Specialist
		for _, ch := range changes {
			capability := model.VFSCapabilityWrite
			if ch.content == nil {
				capability = model.VFSCapabilityDelete
			}
			if err := RequireVFSCapability(specialist, capability); err != nil {
				return err
			}
		}
	}
	if err := f.publishOutboxFilesLocked(outboxFiles); err != nil {
		return err
	}
	for _, ch := range changes {
		if err := f.stageLocked(key, ch.rel, ch.content); err != nil {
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

// The word lists below route a command to a bucket; they are not a full shell
// AST. Sensitive paths are always denied, scoped mutations are projected, and
// uncaptured writes outside OutboxDirName are denied for callers without scope.
var (
	mutatingWords  = []string{"tee", "cp", "mv", "rm", "rmdir", "mkdir", "touch", "truncate", "dd", "ln", "install", "chmod", "chown", "patch", "sponge"}
	inPlaceWords   = []string{"sed", "perl", "gofmt", "goimports"}
	inPlaceFlags   = []string{"-i", "-w", "--write", "--fix", "--in-place"}
	privilegeWords = []string{"sudo", "doas", "su"}
	hostWideWords  = []string{"systemctl", "launchctl", "crontab", "brew", "apt", "apt-get", "dnf", "yum", "pacman", "mkfs", "shutdown", "reboot"}
	toolchainWords = []string{"npm", "pnpm", "yarn", "bun", "pip", "pip3", "gem", "cargo", "go", "docker", "git", "gh"}
	globalWords    = []string{"install", "uninstall", "publish", "push", "login", "config"}
	// discardedWrites write no file the VFS would have to capture.
	discardedWrites = []string{"2>&1", "1>&2", "2>/dev/null", "2> /dev/null", ">/dev/null", "> /dev/null", ">>/dev/null", ">> /dev/null"}
)

const maxShellParseDepth = 8

// classify resolves the command to allowed, approval-gated or denied.
func (f *FS) classify(key AgentID, command string, mutates, captured, scoped bool) (string, string) {
	words := shellWords(command)
	if sensitive := f.sensitiveShellPath(command); sensitive != "" {
		return ShellDeny, fmt.Sprintf("%v: sensitive path %q in %s; exclude secret paths", ErrScopeDenied, sensitive, command)
	}
	if decision, reason := GitShellDecision(f.bindings[key].Role, command); decision != ShellAllow {
		return decision, reason
	}
	if scoped && mutates && commandWritesAbsoluteWorkspace(command, f.rootDir, 0) {
		return ShellDeny, fmt.Sprintf("%v: mutating command targets an absolute workspace path, bypassing VFS projection; use workspace-relative paths or vfs_write: %s", ErrScopeDenied, command)
	}
	if reason, outside := outsideWorkspace(command, words, mutates, f.rootDir); outside {
		return ShellAsk, reason + ", which the VFS cannot capture: " + command
	}
	if captured && !scoped {
		return ShellDeny, fmt.Sprintf("%v: %s; stage within an assigned VFS scope, or write non-VFS assets under %s/", ErrShellUncapturable, command, model.OutboxDirName)
	}
	if captured {
		return ShellAllow, "workspace mutation captured as a staged VFS delta: " + command
	}
	return ShellAllow, "inspection: " + command
}

// mutatesWorkspace decides whether a command writes files, which is what
// makes its effects capturable; a redirection to a file, an executable in
// mutatingWords, or an in-place tool with an in-place flag counts, including
// inside quoted command substitutions, shell -c scripts, eval, and find -exec.
func mutatesWorkspace(command string) bool {
	return commandMutatesDepth(command, 0)
}

func commandMutatesDepth(command string, depth int) bool {
	if depth > maxShellParseDepth {
		return true
	}
	if capturableRedirect(unquoted(command)) {
		return true
	}
	for _, sub := range doubleQuotedSubstitutions(command) {
		if commandMutatesDepth(sub, depth+1) {
			return true
		}
	}
	for _, words := range shellCommands(command) {
		if executedMutation(words, depth) {
			return true
		}
	}
	return false
}

func executedMutation(words []string, depth int) bool {
	if depth > maxShellParseDepth {
		return true
	}
	words = unwrapCommand(words)
	if len(words) == 0 {
		return false
	}
	name := filepath.Base(words[0])
	switch {
	case name == "eval":
		return commandMutatesDepth(strings.Join(words[1:], " "), depth+1)
	case slices.Contains(gitShells, name):
		if script := shellScript(words[1:]); script != "" {
			return commandMutatesDepth(script, depth+1)
		}
	case slices.Contains(mutatingWords, name):
		return true
	case name == "kubectl":
		return kubectlCpDest(words[1:]) != ""
	case slices.Contains(inPlaceWords, name) && containsAny(words[1:], inPlaceFlags):
		return true
	}
	for i, word := range words {
		if (word == "-exec" || word == "-execdir" || word == "-ok") && executedMutation(words[i+1:], depth+1) {
			return true
		}
	}
	return false
}

// GuardShellSensitive refuses a command that references a secret-bearing path
// in model.SensitivePathGlobs, for shells running natively outside PrepareShell.
func GuardShellSensitive(rootDir, command string) error {
	if resolved, err := filepath.EvalSymlinks(rootDir); err == nil {
		rootDir = resolved
	}
	if sensitive := sensitiveShellPathInRoot(rootDir, command, 0); sensitive != "" {
		return fmt.Errorf("%w: sensitive path %q in %s; exclude secret paths", ErrScopeDenied, sensitive, command)
	}
	return nil
}

func (f *FS) sensitiveShellPath(command string) string {
	return sensitiveShellPathInRoot(f.rootDir, command, 0)
}

func sensitiveShellPathInRoot(rootDir, command string, depth int) string {
	if depth > maxShellParseDepth {
		return "<nested shell>"
	}
	for _, sub := range doubleQuotedSubstitutions(command) {
		if hit := sensitiveShellPathInRoot(rootDir, sub, depth+1); hit != "" {
			return hit
		}
	}
	for _, words := range shellCommands(command) {
		for _, word := range words {
			for _, cand := range wordCandidates(word) {
				if sensitiveShellCandidate(rootDir, cand) {
					return cand
				}
			}
		}
		unwrapped := unwrapCommand(words)
		if len(unwrapped) == 0 {
			continue
		}
		name := filepath.Base(unwrapped[0])
		switch {
		case name == "eval":
			if hit := sensitiveShellPathInRoot(rootDir, strings.Join(unwrapped[1:], " "), depth+1); hit != "" {
				return hit
			}
		case slices.Contains(gitShells, name):
			if script := shellScript(unwrapped[1:]); script != "" {
				if hit := sensitiveShellPathInRoot(rootDir, script, depth+1); hit != "" {
					return hit
				}
			}
		}
	}
	return ""
}

func wordCandidates(word string) []string {
	cands := []string{word}
	if trimmed := strings.TrimLeft(word, "0123456789<>&"); trimmed != "" && trimmed != word {
		cands = append(cands, trimmed)
	}
	if _, rhs, ok := strings.Cut(word, "="); ok && rhs != "" {
		cands = append(cands, rhs)
		if trimmed := strings.TrimLeft(rhs, "0123456789<>&"); trimmed != "" && trimmed != rhs {
			cands = append(cands, trimmed)
		}
	}
	return cands
}

func normalizeSensitiveCandidate(cand string) string {
	for _, prefix := range []string{"~/", "$HOME/", "${HOME}/"} {
		if strings.HasPrefix(cand, prefix) {
			cand = strings.TrimPrefix(cand, prefix)
			break
		}
	}
	if cand == "~" || cand == "$HOME" || cand == "${HOME}" {
		return ""
	}
	norm := filepath.ToSlash(filepath.Clean(cand))
	return strings.TrimPrefix(norm, "./")
}

func sensitiveShellCandidate(rootDir, cand string) bool {
	norm := normalizeSensitiveCandidate(cand)
	if norm == "" || norm == "." {
		return false
	}
	if sensitiveInspection(norm, false) {
		return true
	}
	if (strings.Contains(cand, "/") || strings.HasPrefix(norm, ".")) && sensitiveInspection(norm, true) {
		return true
	}
	if rootDir == "" || strings.HasPrefix(cand, "-") {
		return false
	}
	if info, err := os.Stat(filepath.Join(rootDir, filepath.FromSlash(norm))); err == nil && info.IsDir() && sensitiveInspection(norm, true) {
		return true
	}
	if !strings.HasPrefix(cand, "~") && !strings.HasPrefix(cand, "$") {
		if resolved, err := canonicalPathInRoot(rootDir, cand); err == nil {
			info, statErr := os.Stat(resolved)
			isDir := statErr == nil && info.IsDir()
			if sensitiveResolvedPath(rootDir, resolved, isDir) {
				return true
			}
		}
	}
	if strings.ContainsAny(cand, "*?[") {
		pattern := cand
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(rootDir, cand)
		}
		if matches, err := filepath.Glob(pattern); err == nil {
			for _, m := range matches {
				if resolved, err := canonicalPathInRoot(rootDir, m); err == nil {
					info, statErr := os.Stat(resolved)
					isDir := statErr == nil && info.IsDir()
					if sensitiveResolvedPath(rootDir, resolved, isDir) {
						return true
					}
				}
			}
		}
	}
	return false
}

func sensitiveResolvedPath(rootDir, resolved string, isDir bool) bool {
	if rel, err := filepath.Rel(rootDir, resolved); err == nil && filepath.IsLocal(rel) && rel != "." {
		return sensitiveInspection(filepath.ToSlash(rel), isDir)
	}
	return sensitiveInspection(strings.TrimPrefix(filepath.ToSlash(resolved), "/"), isDir)
}

func (f *FS) outboxOnlyMutation(command string) bool {
	if len(doubleQuotedSubstitutions(command)) > 0 {
		return false
	}
	segments := splitUnquotedSegments(command)
	if len(segments) == 0 {
		return false
	}
	hasOutboxWrite := false
	for _, seg := range segments {
		if !mutatesWorkspace(seg) {
			continue
		}
		targets, ok := redirectTargets(seg)
		if !ok {
			return false
		}
		for _, target := range targets {
			if !f.isOutboxPath(target, false) {
				return false
			}
			hasOutboxWrite = true
		}
		cmds := shellCommands(stripDiscardedWrites(seg))
		if len(cmds) != 1 {
			return false
		}
		words := unwrapCommand(cmds[0])
		if len(words) == 0 {
			return false
		}
		name := filepath.Base(words[0])
		if name == "eval" || slices.Contains(gitShells, name) || name == "ln" || name == "chmod" || name == "chown" || name == "patch" || name == "dd" {
			return false
		}
		for _, w := range words[1:] {
			if w == "-exec" || w == "-execdir" || w == "-ok" {
				return false
			}
		}
		if slices.Contains(mutatingWords, name) || (slices.Contains(inPlaceWords, name) && containsAny(words[1:], inPlaceFlags)) {
			fileTargets, dirTargets, opOK := outboxMutatingOperands(name, words[1:])
			if !opOK {
				return false
			}
			for _, op := range fileTargets {
				if !f.isOutboxPath(op, false) {
					return false
				}
			}
			for _, op := range dirTargets {
				if !f.isOutboxPath(op, true) {
					return false
				}
			}
			hasOutboxWrite = true
		}
	}
	return hasOutboxWrite
}

func stripDiscardedWrites(command string) string {
	for _, discarded := range discardedWrites {
		command = strings.ReplaceAll(command, discarded, "")
	}
	return command
}

func splitUnquotedSegments(command string) []string {
	var segments []string
	var cur strings.Builder
	var quote rune
	escaped := false
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			segments = append(segments, s)
		}
		cur.Reset()
	}
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case escaped:
			escaped = false
			cur.WriteRune(r)
		case r == '\\' && quote != '\'':
			escaped = true
			cur.WriteRune(r)
		case quote != 0:
			if r == quote {
				quote = 0
			}
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			cur.WriteRune(r)
		case r == ';' || r == '\n':
			flush()
		case r == '|' || r == '&':
			if i+1 < len(runes) && runes[i+1] == r {
				i++
				flush()
			} else if r == '|' {
				flush()
			} else {
				// Keep descriptor duplication (`2>&1`, `1>&2`, `<&0`) and `&>` in
				// the same segment; only standalone background `&` ends a segment.
				if (i > 0 && (runes[i-1] == '>' || runes[i-1] == '<')) || (i+1 < len(runes) && runes[i+1] == '>') {
					cur.WriteRune(r)
				} else {
					flush()
				}
			}
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return segments
}

func redirectTargets(segment string) ([]string, bool) {
	var targets []string
	var quote rune
	escaped := false
	for i := 0; i < len(segment); {
		ch := segment[i]
		if escaped {
			escaped = false
			i++
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			i++
			continue
		}
		if quote != 0 {
			if rune(ch) == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = rune(ch)
			i++
			continue
		}
		if skipped := matchDiscardedWrite(segment[i:]); skipped > 0 {
			i += skipped
			continue
		}
		// Match optional fd digits before '>' or '&>'.
		j := i
		for j < len(segment) && segment[j] >= '0' && segment[j] <= '9' {
			j++
		}
		if j == i && segment[i] == '&' && i+1 < len(segment) && segment[i+1] == '>' {
			j = i + 1
		}
		if j < len(segment) && segment[j] == '>' && (j == i || i == 0 || isRedirectBoundary(segment[i-1])) {
			k := j + 1
			for k < len(segment) && (segment[k] == '>' || segment[k] == '|' || segment[k] == '&') {
				k++
			}
			for k < len(segment) && (segment[k] == ' ' || segment[k] == '\t') {
				k++
			}
			word, next, ok := readShellWord(segment, k)
			if !ok {
				return nil, false
			}
			targets = append(targets, word)
			i = next
			continue
		}
		i++
	}
	return targets, true
}

func matchDiscardedWrite(s string) int {
	for _, d := range discardedWrites {
		if strings.HasPrefix(s, d) {
			next := len(d)
			if next == len(s) || isRedirectBoundary(s[next]) {
				return next
			}
		}
	}
	return 0
}

func isRedirectBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == ';' || b == '|' || b == '&' || b == '\n'
}

func readShellWord(s string, start int) (string, int, bool) {
	if start >= len(s) {
		return "", start, false
	}
	var out strings.Builder
	var quote rune
	escaped := false
	i := start
	for i < len(s) {
		ch := s[i]
		if escaped {
			out.WriteByte(ch)
			escaped = false
			i++
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			i++
			continue
		}
		if quote != 0 {
			if rune(ch) == quote {
				quote = 0
			} else {
				out.WriteByte(ch)
			}
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = rune(ch)
			i++
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == ';' || ch == '|' || ch == '&' || ch == '>' || ch == '<' {
			break
		}
		out.WriteByte(ch)
		i++
	}
	if quote != 0 || out.Len() == 0 {
		return "", i, false
	}
	return out.String(), i, true
}

func outboxMutatingOperands(name string, args []string) (fileTargets, dirTargets []string, ok bool) {
	var operands []string
	var targetDir string
	hasScriptFlag := false
	dirMode := false
	endFlags := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endFlags && arg == "--" {
			endFlags = true
			continue
		}
		if !endFlags && strings.HasPrefix(arg, "-") && arg != "-" {
			if arg == "-t" && (name == "cp" || name == "install" || name == "mv") {
				if i+1 >= len(args) {
					return nil, nil, false
				}
				targetDir = args[i+1]
				i++
				continue
			}
			if val, cut := strings.CutPrefix(arg, "--target-directory="); cut && (name == "cp" || name == "install" || name == "mv") {
				targetDir = val
				continue
			}
			if (arg == "-m" && (name == "mkdir" || name == "install")) || (arg == "-e" && (name == "sed" || name == "perl")) {
				if i+1 >= len(args) {
					return nil, nil, false
				}
				if arg == "-e" {
					hasScriptFlag = true
				}
				i++
				continue
			}
			if !allowedOutboxFlag(name, arg) {
				return nil, nil, false
			}
			if name == "install" && !strings.HasPrefix(arg, "--") && strings.ContainsRune(arg[1:], 'd') {
				dirMode = true
			}
			continue
		}
		operands = append(operands, arg)
	}
	switch name {
	case "mkdir":
		return nil, operands, len(operands) > 0
	case "cp", "install":
		if name == "install" && dirMode {
			dirs := append([]string(nil), operands...)
			if targetDir != "" {
				dirs = append(dirs, targetDir)
			}
			return nil, dirs, len(dirs) > 0
		}
		if targetDir != "" {
			return nil, []string{targetDir}, len(operands) > 0
		}
		if len(operands) < 2 {
			return nil, nil, false
		}
		return nil, []string{operands[len(operands)-1]}, true
	case "mv":
		if targetDir != "" {
			return operands, []string{targetDir}, len(operands) > 0
		}
		if len(operands) < 2 {
			return nil, nil, false
		}
		return operands[:len(operands)-1], []string{operands[len(operands)-1]}, true
	case "sed", "perl":
		if !hasScriptFlag {
			if len(operands) < 2 {
				return nil, nil, false
			}
			operands = operands[1:]
		}
		return operands, nil, len(operands) > 0
	default:
		return operands, nil, len(operands) > 0
	}
}

func allowedOutboxFlag(name, arg string) bool {
	if slices.Contains(inPlaceFlags, arg) {
		return true
	}
	switch name {
	case "mkdir":
		return arg == "-p" || arg == "-v" || arg == "--parents" || arg == "--verbose"
	case "cp", "install":
		if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && len(arg) > 1 {
			return !strings.ContainsFunc(arg[1:], func(r rune) bool { return !strings.ContainsRune("adfinprRuvDHLPT", r) })
		}
		return slices.Contains([]string{"--recursive", "--force", "--no-clobber", "--parents"}, arg)
	case "mv", "rm", "rmdir":
		return slices.Contains([]string{"-f", "-i", "-n", "-r", "-R", "-rf", "-fr", "-p", "-v", "--force", "--recursive", "--parents"}, arg)
	case "touch", "tee", "sponge":
		return slices.Contains([]string{"-a", "-c", "-f", "-p", "--append", "--no-create"}, arg)
	default:
		return false
	}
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

// capturableRedirect reports a redirection whose target is a file, so 2>&1
// and >/dev/null do not make a read-only command look like a mutation.
func capturableRedirect(command string) bool {
	for _, discarded := range discardedWrites {
		command = strings.ReplaceAll(command, discarded, "")
	}
	return strings.Contains(command, ">")
}

// outsideWorkspace reports effects the VFS cannot capture: privilege
// escalation, host-wide package or service management, a toolchain's global
// operations, and a mutation aimed at an absolute path outside the workspace.
func outsideWorkspace(command string, words []string, mutates bool, rootDir string) (string, bool) {
	switch {
	case containsAny(words, privilegeWords):
		return "privilege escalation", true
	case containsAny(words, hostWideWords):
		return "host-wide package or service management", true
	case containsAny(words, toolchainWords) && containsAny(words, globalWords):
		return "toolchain operation outside the workspace", true
	case mutates && commandWritesOutside(command, rootDir, 0):
		return "mutation of an absolute path outside the workspace", true
	}
	return "", false
}

func commandWritesOutside(command, rootDir string, depth int) bool {
	return commandTargetsMatch(command, rootDir, depth, writesOutside)
}

func commandWritesAbsoluteWorkspace(command, rootDir string, depth int) bool {
	return commandTargetsMatch(command, rootDir, depth, writesAbsoluteWorkspace)
}

func commandTargetsMatch(command, rootDir string, depth int, match func([]string, string) bool) bool {
	if depth > maxShellParseDepth {
		return true
	}
	for _, sub := range doubleQuotedSubstitutions(command) {
		if commandTargetsMatch(sub, rootDir, depth+1, match) {
			return true
		}
	}
	for _, target := range func() []string { t, _ := redirectTargets(command); return t }() {
		if target != "/dev/null" && match([]string{target}, rootDir) {
			return true
		}
	}
	for _, words := range shellCommands(stripDiscardedWrites(command)) {
		if commandWordsTargetsMatch(words, rootDir, depth, match) {
			return true
		}
	}
	return false
}

func commandWordsTargetsMatch(words []string, rootDir string, depth int, match func([]string, string) bool) bool {
	if depth > maxShellParseDepth {
		return true
	}
	unwrapped := unwrapCommand(words)
	if len(unwrapped) == 0 {
		return false
	}
	name := filepath.Base(unwrapped[0])
	switch {
	case name == "eval":
		return commandTargetsMatch(strings.Join(unwrapped[1:], " "), rootDir, depth+1, match)
	case slices.Contains(gitShells, name):
		if script := shellScript(unwrapped[1:]); script != "" {
			return commandTargetsMatch(script, rootDir, depth+1, match)
		}
		return false
	}
	if match(mutatingTargets(name, unwrapped[1:]), rootDir) {
		return true
	}
	for i, word := range unwrapped {
		if word == "-exec" || word == "-execdir" || word == "-ok" {
			child := unwrapped[i+1:]
			if end := slices.IndexFunc(child, func(w string) bool { return w == ";" || w == "+" }); end >= 0 {
				child = child[:end]
			}
			if commandWordsTargetsMatch(child, rootDir, depth+1, match) {
				return true
			}
		}
	}
	return false
}

// mutatingTargets extracts the write-destination operands of a command so read
// operands (such as `cat /workspace/a.txt > b.txt` or `dd if=/workspace/a of=b`)
// do not trigger write-destination guards, while `of=` and `cd`/`pushd` are checked.
func mutatingTargets(name string, args []string) []string {
	switch name {
	case "cd", "pushd":
		return args
	case "dd":
		var out []string
		for _, arg := range args {
			if dest, ok := strings.CutPrefix(arg, "of="); ok && dest != "" {
				out = append(out, dest)
			}
		}
		return out
	case "cp", "install":
		if fileTargets, dirTargets, ok := outboxMutatingOperands(name, args); ok {
			return append(fileTargets, dirTargets...)
		}
		return args
	case "kubectl":
		if dst := kubectlCpDest(args); dst != "" {
			return []string{dst}
		}
		return nil
	default:
		if slices.Contains(mutatingWords, name) || (slices.Contains(inPlaceWords, name) && containsAny(args, inPlaceFlags)) {
			return args
		}
		return nil
	}
}

// kubectlCpDest returns the local destination of `kubectl cp <src> <dst>`,
// or "" when the invocation does not write a local file.
func kubectlCpDest(args []string) string {
	i := slices.Index(args, "cp")
	if i < 0 {
		return ""
	}
	var operands []string
	for j := i + 1; j < len(args); j++ {
		arg := args[j]
		if arg == "--" {
			operands = append(operands, args[j+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			if arg == "-c" || arg == "-n" || arg == "--container" || arg == "--namespace" || arg == "--retries" {
				j++
			}
			continue
		}
		operands = append(operands, arg)
	}
	if len(operands) < 2 {
		return ""
	}
	dst := operands[len(operands)-1]
	if dst == "-" || strings.Contains(dst, ":") {
		return ""
	}
	return dst
}

func isReadOnlyGitCommand(command string) bool {
	if gitMutation(command) != "" || len(doubleQuotedSubstitutions(command)) > 0 {
		return false
	}
	cmds := shellCommands(command)
	if len(cmds) == 0 {
		return false
	}
	for _, words := range cmds {
		u := unwrapCommand(words)
		if len(u) == 0 || filepath.Base(u[0]) != "git" {
			return false
		}
	}
	return true
}

// writesOutside reports an absolute or home-relative path outside the
// workspace; the VFS cannot capture such a write, so the plan asks for
// approval instead of pretending to capture it.
func writesOutside(words []string, rootDir string) bool {
	for _, word := range words {
		word = strings.TrimLeft(word, "0123456789<>&")
		if word == "/dev/null" {
			continue
		}
		if strings.HasPrefix(word, "~") {
			return true
		}
		if strings.HasPrefix(word, "/") && !strings.HasPrefix(filepath.Clean(word), rootDir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// writesAbsoluteWorkspace reports an absolute path inside the workspace root;
// a mutating command naming one ignores cwd=projection and writes to disk
// directly, bypassing the VFS.
func writesAbsoluteWorkspace(words []string, rootDir string) bool {
	cleanRoot := filepath.Clean(rootDir)
	prefix := cleanRoot + string(filepath.Separator)
	for _, word := range words {
		word = strings.TrimLeft(word, "0123456789<>&")
		if !strings.HasPrefix(word, "/") {
			continue
		}
		clean := filepath.Clean(word)
		if clean == cleanRoot || strings.HasPrefix(clean, prefix) {
			return true
		}
	}
	return false
}

// gitMutation returns the first mutating git invocation on the line as
// "git <subcommand>", following chained and piped commands, wrappers, and the
// scripts `sh -c`, `eval`, `$(…)` and `find -exec` run, or "" when none
// mutates. A git named only as an argument, such as a grep pattern, executes
// nothing.
func gitMutation(command string) string {
	for _, words := range shellCommands(command) {
		if git := executedGitMutation(words); git != "" {
			return git
		}
	}
	return ""
}

// gitWrappers run their remaining words as a command, so unwrapCommand sees
// the git a wrapper launches instead of treating the wrapper as the command.
var gitWrappers = []string{"command", "env", "exec", "sudo", "doas", "nohup", "time", "nice", "timeout", "stdbuf", "xargs", "builtin"}

// gitWrapperValueFlags name each wrapper option whose value is the next word,
// so a value such as a sudo user is not mistaken for the command.
var gitWrapperValueFlags = map[string][]string{
	"env":     {"-u", "-C", "--unset", "--chdir"},
	"sudo":    {"-u", "-g", "-C", "-D", "-h", "-p", "-r", "-t", "-U", "--user", "--group", "--chdir", "--host", "--prompt", "--role", "--type", "--other-user"},
	"doas":    {"-u", "-C"},
	"timeout": {"-s", "-k", "--signal", "--kill-after"},
	"nice":    {"-n", "--adjustment"},
	"stdbuf":  {"-i", "-o", "-e", "--input", "--output", "--error"},
	"xargs":   {"-I", "-n", "-L", "-P", "-d", "-E", "-s", "-a", "--max-args", "--max-lines", "--max-procs", "--delimiter", "--eof", "--max-chars", "--arg-file"},
}

// shellReservedWords open a compound command or negate a pipeline, so the
// command that follows them is still read as the command that runs.
var shellReservedWords = []string{"{", "!", "if", "then", "else", "elif", "do", "while", "until"}

// gitShells run the script that follows -c, so that script is classified as
// its own command line.
var gitShells = []string{"sh", "bash", "zsh", "dash", "ksh"}

func unwrapCommand(words []string) []string {
	// Assignments, reserved words, wrappers and their flags, flag values or
	// numeric arguments precede the command.
	wrapper := ""
	splits := 0
prefix:
	for len(words) > 0 {
		word := words[0]
		base := filepath.Base(word)
		switch {
		case word == "--":
			wrapper = ""
		case wrapper == "env" && splits < maxShellParseDepth && (word == "-S" || word == "--split-string" ||
			(strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && strings.HasSuffix(word, "S") && !strings.ContainsAny(word[1:], "uC"))) && len(words) > 1:
			if cmds := shellCommands(words[1]); len(cmds) > 0 {
				splits++
				words = append(cmds[0], words[2:]...)
				continue
			}
			words = words[1:]
		case wrapper == "env" && splits < maxShellParseDepth && (strings.HasPrefix(word, "--split-string=") || (strings.HasPrefix(word, "-S") && len(word) > 2)):
			payload := strings.TrimPrefix(strings.TrimPrefix(word, "--split-string="), "-S")
			if cmds := shellCommands(payload); len(cmds) > 0 {
				splits++
				words = append(cmds[0], words[1:]...)
				continue
			}
		case !strings.HasPrefix(word, "-") && !shellAssignment(word) && slices.Contains(gitWrappers, base):
			wrapper = base
		case slices.Contains(gitWrapperValueFlags[wrapper], word) && len(words) > 1:
			words = words[1:]
		case shellAssignment(word) || slices.Contains(shellReservedWords, word) ||
			strings.HasPrefix(word, "-") || startsWithDigit(word):
		default:
			break prefix
		}
		words = words[1:]
	}
	return words
}

// executedGitMutation returns the mutating git, as "git <subcommand>", that
// one simple command, given as its words, runs: directly, behind its
// prefixes, or in the script a shell, eval or find -exec runs. Only prefixes
// are skipped, so a git that is merely a later argument does not count.
func executedGitMutation(words []string) string {
	words = unwrapCommand(words)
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

// gitValueOptions are git's global options whose value is the next word;
// skipping them reaches the subcommand, so an option value cannot hide which
// git command runs.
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

// minGitLongOptionPrefix is the shortest "--" abbreviation matched, so one
// letter after "--" cannot match every option beginning with it.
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

// startsWithDigit reports a numeric wrapper argument, such as timeout's
// duration, so it is skipped on the way to the command it follows.
func startsWithDigit(word string) bool {
	return word != "" && unicode.IsDigit(rune(word[0]))
}

// shellAssignment reports a NAME=value prefix word, so an environment
// assignment is skipped and the command after it is still found.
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
		case r == '&' && ((i > 0 && (runes[i-1] == '>' || runes[i-1] == '<')) || (i+1 < len(runes) && runes[i+1] == '>')):
			word.WriteRune(r)
			inWord = true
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

// substitutions returns the commands of each `$(...)` or backtick span inside
// a double-quoted string, so a mutation hidden in a substitution the shell
// still executes is seen.
func substitutions(quoted string) [][]string {
	var commands [][]string
	for _, script := range substitutionScripts(quoted) {
		commands = append(commands, shellCommands(script)...)
	}
	return commands
}

func substitutionScripts(quoted string) []string {
	var scripts []string
	for i := 0; i < len(quoted); {
		if quoted[i] == '\\' && i+1 < len(quoted) {
			i += 2
			continue
		}
		if quoted[i] == '`' {
			j := i + 1
			for j < len(quoted) && quoted[j] != '`' {
				if quoted[j] == '\\' && j+1 < len(quoted) {
					j += 2
					continue
				}
				j++
			}
			scripts = append(scripts, quoted[i+1:min(j, len(quoted))])
			i = j + 1
			continue
		}
		if i+1 < len(quoted) && quoted[i] == '$' && quoted[i+1] == '(' {
			j := i + 2
			depth := 1
			var innerQuote rune
			for j < len(quoted) && depth > 0 {
				ch := quoted[j]
				if ch == '\\' && innerQuote != '\'' && j+1 < len(quoted) {
					j += 2
					continue
				}
				if innerQuote != 0 {
					if rune(ch) == innerQuote {
						innerQuote = 0
					}
					j++
					continue
				}
				if ch == '\'' || ch == '"' {
					innerQuote = rune(ch)
					j++
					continue
				}
				if ch == '(' {
					depth++
				} else if ch == ')' {
					depth--
					if depth == 0 {
						break
					}
				}
				j++
			}
			scripts = append(scripts, quoted[i+2:min(j, len(quoted))])
			i = j + 1
			continue
		}
		i++
	}
	return scripts
}

func doubleQuotedSubstitutions(command string) []string {
	var scripts []string
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\\' && i+1 < len(runes):
			i++
		case r == '\'':
			j := i + 1
			for j < len(runes) && runes[j] != '\'' {
				j++
			}
			i = j
		case r == '"':
			j := i + 1
			for j < len(runes) && runes[j] != '"' {
				if runes[j] == '\\' && j+1 < len(runes) {
					j++
				}
				j++
			}
			quoted := string(runes[i+1 : min(j, len(runes))])
			scripts = append(scripts, substitutionScripts(quoted)...)
			i = j
		}
	}
	return scripts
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
