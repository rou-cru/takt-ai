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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
)

// Shell decisions resolve every governed shell call under PR-HAR-8 and PR-HAR-11.
const (
	// ShellAllow runs the command inside kernel confinement with no approval.
	ShellAllow = "allow"
	// ShellAsk holds an action outside the execution boundary for single-run approval.
	ShellAsk = "ask"
	// ShellDeny refuses the shell invocation before launching a process.
	ShellDeny = "deny"
)

// OpShell records one shell command as a single VFS transaction: its input
// revision and delta hash, the resulting delta hash, the identity, and the
// command's own outcome (PR-VFS-JRN-4).
const OpShell OperationType = "shell"

const (
	// shellDirMode keeps private views, specs, and scratches unreadable to other users.
	shellDirMode os.FileMode = 0o700
	// shellFileMode keeps private specs and projected copies private to the owner.
	shellFileMode os.FileMode = 0o600
	// shellRootHashLen bounds derived per-author and per-call directory names.
	shellRootHashLen = 16
)

// ErrShellDescendants is returned when a command's descendants were not
// confirmed terminated. Its delta is retained, unimported: a surviving
// process could still be writing into the staged view.
var ErrShellDescendants = errors.New("vfs: shell descendants not confirmed terminated; delta retained unimported")

// ShellPlan is the execution layout resolved from the caller's role and held
// VFS binding. Every path and policy decision comes from the harness; none is
// accepted from the model.
type ShellPlan struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	// Mode selects the kernel confinement profile ("staged" or "readonly").
	Mode string `json:"mode,omitempty"`
	// SpecPath points to the JSON SandboxPolicy consumed by `takt-ai vfs exec --spec`.
	SpecPath string `json:"spec_path,omitempty"`
	// Cwd is the command's working directory: the isolated staged view when
	// Capture is true, or the physical workspace root when read-only.
	Cwd string `json:"cwd,omitempty"`
	// Scratch is the command's isolated temporary directory ($TMPDIR).
	Scratch string `json:"scratch,omitempty"`
	// Confirm is where the supervisor writes the exit status once the entire
	// process group has terminated. Its absence blocks delta import.
	Confirm string `json:"confirm,omitempty"`
	// Capture reports whether CompleteShell imports changes from the staged view.
	Capture bool `json:"capture"`
	// Outbox reports whether an unbound specialist shell has an isolated
	// .takt-outbox/ drop-zone to validate and publish on completion (PR-VFS-STG-10).
	Outbox bool `json:"outbox,omitempty"`
}

func (f *FS) shellBase() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "takt-ai", "shells", shortHash(f.stateDir)), nil
}

func authorRoot(base string, key AgentID) string {
	if key == "" {
		return filepath.Join(base, "unbound")
	}
	return filepath.Join(base, shortHash(string(key)))
}

func sessionRoot(base, hostSession string) string {
	return filepath.Join(authorRoot(base, ""), "sessions", shortHash(hostSession))
}

// callRoot is the per-call directory for the session-qualified call index
// (shellCallKey), so concurrent sessions that reuse a host call ID never share
// or remove each other's call state.
func callRoot(base string, key AgentID, index string) string {
	return filepath.Join(authorRoot(base, key), "calls", shortHash(index))
}

func callViewDir(base string, key AgentID, index string) string {
	return filepath.Join(callRoot(base, key, index), "view")
}

func callBaseDir(base string, key AgentID, index string) string {
	return filepath.Join(callRoot(base, key, index), "base")
}

func callBaselinePath(base string, key AgentID, index string) string {
	return filepath.Join(callRoot(base, key, index), "baseline.json")
}

func shortHash(s string) string { return hashOf([]byte(s), true)[:shellRootHashLen] }

// dropAuthorRootLocked deletes key's shell root (view, scratch, call records)
// once its work ends via release, discard, or consolidation.
func (f *FS) dropAuthorRootLocked(key AgentID) {
	if base, err := f.shellBase(); err == nil {
		_ = os.RemoveAll(authorRoot(base, key))
	}
}

// DropSessionScratch deletes hostSession's unbound shell scratch root once the
// host session ends.
func (f *FS) DropSessionScratch(hostSession string) error {
	if hostSession == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	base, err := f.shellBase()
	if err != nil {
		return fmt.Errorf("session ended but cannot locate scratch: %w", err)
	}
	if err := os.RemoveAll(sessionRoot(base, hostSession)); err != nil {
		return fmt.Errorf("session ended but scratch cleanup failed: %w", err)
	}
	return nil
}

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

var errShellMoved = fmt.Errorf("%w: the staged work changed while the command ran; run the command again", ErrStaleRevision)

// PrepareShell resolves the kernel confinement profile and, for VFS-bound authors,
// synchronizes the isolated staged view before writing a single-call SandboxPolicy.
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
	codegraphErr := f.guardCodeQueryLocked(c)
	fields := strings.Fields(command)
	codegraphQuery := len(fields) > 0 && filepath.Base(fields[0]) == "codegraph"
	if codegraphQuery && codegraphErr != nil {
		return ShellPlan{}, codegraphErr
	}
	index := shellCallKey(c.SessionID, callID)
	if _, exists := f.shellCalls[index]; exists {
		return ShellPlan{}, fmt.Errorf("%w: shell call already prepared; issue a new tool call", ErrDuplicateCall)
	}
	plan, err = f.prepareShellLocked(c.Agent, key, c.HostSession, index, command, codegraphErr != nil, codegraphQuery)
	if err == nil && plan.Decision != ShellDeny {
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

func eligibleOutboxAgent(agent AgentID) bool {
	role, err := SpecialistRole(string(agent))
	if err != nil {
		return false
	}
	return role == model.RoleExecution || role == model.RoleDirectInterlocutor || role == model.RolePlanningAuthor
}

// linkInstalledSkills exposes the installed skills directory at its documented
// location under home, a fresh harness-created per-call directory: no shell
// has written to it, so creating the link cannot follow a planted symlink.
func linkInstalledSkills(home, skillsDir string) error {
	if skillsDir == "" {
		return nil
	}
	dst := filepath.Join(home, filepath.FromSlash(model.OpenCodeSkillsDir))
	if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
		return err
	}
	return os.Symlink(skillsDir, dst)
}

func (f *FS) prepareShellLocked(agent, key AgentID, hostSession, index, command string, denyCodegraph, readOnly bool) (ShellPlan, error) {
	base, err := f.shellBase()
	if err != nil {
		return ShellPlan{}, err
	}
	stageKey := key
	if readOnly {
		stageKey = ""
	}
	call := callRoot(base, stageKey, index)
	scratch := filepath.Join(call, "scratch")
	if stageKey != "" {
		scratch = filepath.Join(authorRoot(base, stageKey), "scratch")
	} else if hostSession != "" {
		scratch = filepath.Join(sessionRoot(base, hostSession), "scratch")
	}
	// Every call starts from a directory the harness creates now, so host-side
	// preparation never operates on entries an earlier shell could have
	// written. The shared author or session scratch is outside call and is
	// never removed here; the harness only names it, never walks or edits it.
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(call)
		}
	}()
	if err := os.RemoveAll(call); err != nil {
		return ShellPlan{}, err
	}
	for _, dir := range []string{scratch, call} {
		if err := os.MkdirAll(dir, shellDirMode); err != nil {
			return ShellPlan{}, err
		}
	}

	canonRoot, err := canonicalPathInRoot("", f.rootDir)
	if err != nil {
		return ShellPlan{}, err
	}
	classifier := f.sensitiveClassifier()
	sensitiveWS, relExcludes := collectSensitiveWorkspacePaths(canonRoot, classifier)
	if denyCodegraph {
		relExcludes[model.CodegraphDirName] = true
	}
	for _, internal := range []string{f.stateDir, filepath.Dir(base)} {
		if canonInternal, ierr := canonicalPathInRoot("", internal); ierr == nil {
			if rel, rerr := filepath.Rel(canonRoot, canonInternal); rerr == nil && rel != "." && filepath.IsLocal(rel) {
				relExcludes[filepath.ToSlash(rel)] = true
			}
		}
	}
	realHome, _ := os.UserHomeDir()
	baseEnv := os.Environ()
	readOnlyPaths := collectToolchainReadOnlyPaths(baseEnv)
	var skillsDir string
	if realHome != "" {
		cand := filepath.Join(realHome, filepath.FromSlash(model.OpenCodeSkillsDir))
		if _, statErr := os.Stat(cand); statErr == nil {
			skillsDir = cand
			readOnlyPaths = append(readOnlyPaths, skillsDir)
		}
	}
	denyReadPaths := defaultDenyReadPaths(realHome, canonRoot, f.stateDir, base, sensitiveWS, denyCodegraph)

	mode := SandboxModeReadOnly
	capture := false
	outbox := false
	cwd := canonRoot
	homeDir := realHome
	if homeDir == "" {
		homeDir = scratch
	}
	stageDir := ""
	var writablePaths []string
	reason := "read-only kernel-confined workspace inspection: " + command
	// Writing shells get a per-call HOME instead of the real one: tools that
	// write under ~ stay confined, and the installed skills stay reachable at
	// their documented ~/.opencode/skills path.
	isolateHome := func() error {
		homeDir = filepath.Join(call, "home")
		writablePaths = append(writablePaths, homeDir)
		if err := os.Mkdir(homeDir, shellDirMode); err != nil {
			return err
		}
		return linkInstalledSkills(homeDir, skillsDir)
	}

	if stageKey != "" {
		mode = SandboxModeStaged
		capture = true
		stageDir = callViewDir(base, stageKey, index)
		baseDir := callBaseDir(base, stageKey, index)
		cwd = stageDir
		reason = "workspace execution captured over staged view: " + command
		if err := isolateHome(); err != nil {
			return ShellPlan{}, err
		}

		scope := f.scopeLocked(stageKey)
		overlay := make(map[string][]byte, len(scope))
		for _, rel := range scope {
			content, present, rerr := f.readMergedLocked(stageKey, rel)
			if rerr != nil {
				return ShellPlan{}, rerr
			}
			if present {
				if content == nil {
					content = []byte{}
				}
				overlay[rel] = content
			} else {
				overlay[rel] = nil
			}
		}
		baseline, syncErr := syncWorkspaceView(canonRoot, stageDir, baseDir, relExcludes, scope, overlay, classifier)
		if syncErr != nil {
			return ShellPlan{}, syncErr
		}
		baselineBytes, merr := json.Marshal(baseline)
		if merr != nil {
			return ShellPlan{}, merr
		}
		if werr := os.WriteFile(callBaselinePath(base, stageKey, index), baselineBytes, shellFileMode); werr != nil {
			return ShellPlan{}, werr
		}
		// The view is the workspace: its links into the real one (.git and
		// linked dependency trees) are the only reads granted there, so an
		// absolute workspace path never shows a second, unstaged truth.
		readOnlyPaths = append(readOnlyPaths, filepath.Join(canonRoot, ".git"))
		for _, e := range baseline.Entries {
			if e.Kind == "symlink" && strings.HasPrefix(e.Target, canonRoot+string(filepath.Separator)) {
				readOnlyPaths = append(readOnlyPaths, e.Target)
			}
		}
	} else if !readOnly && eligibleOutboxAgent(agent) {
		outboxView := callViewDir(base, "", index)
		if err := prepareOutboxView(canonRoot, outboxView, relExcludes, classifier); err != nil {
			return ShellPlan{}, err
		}
		if err := isolateHome(); err != nil {
			return ShellPlan{}, err
		}
		cwd = outboxView
		readOnlyPaths = append(readOnlyPaths, outboxView)
		writablePaths = append(writablePaths, filepath.Join(outboxView, model.OutboxDirName))
		outbox = true
	}

	confirmPath := filepath.Join(call, "confirm")
	specPath := filepath.Join(call, "spec.json")
	policy := SandboxPolicy{
		Mode:          mode,
		WorkspaceRoot: canonRoot,
		StageDir:      stageDir,
		ScratchDir:    scratch,
		ConfirmPath:   confirmPath,
		HomeDir:       homeDir,
		Cwd:           cwd,
		ReadOnlyPaths: readOnlyPaths,
		WritablePaths: writablePaths,
		DenyReadPaths: denyReadPaths,
		Env:           BuildSafeEnv(baseEnv, homeDir, scratch),
		Command:       command,
	}
	if realHome != "" {
		policy.SecretGlobRoots = []string{realHome}
	}
	specBytes, err := json.Marshal(policy)
	if err != nil {
		return ShellPlan{}, err
	}
	if err := os.WriteFile(specPath, specBytes, shellFileMode); err != nil {
		return ShellPlan{}, err
	}

	ok = true
	return ShellPlan{
		Decision: ShellAllow,
		Reason:   reason,
		Mode:     mode,
		SpecPath: specPath,
		Cwd:      cwd,
		Scratch:  scratch,
		Confirm:  confirmPath,
		Capture:  capture,
		Outbox:   outbox,
	}, nil
}

// errShellNotLaunched marks a call that never reached launch — either the
// supervisor was never invoked or setup failed before the command started:
// nothing ran, so nothing can be imported.
var errShellNotLaunched = errors.New("vfs: shell command was not launched")

// shellSettlement is the single gate between a shell run and any import of
// its effects. It returns the supervisor's recorded exit status once every
// descendant was confirmed terminated, errShellNotLaunched when the supervisor
// was never invoked or setup failed before launch, and ErrShellDescendants
// otherwise: until then a survivor could still be writing, so nothing
// shell-writable may be read.
func shellSettlement(plan ShellPlan) (string, error) {
	status, err := os.ReadFile(plan.Confirm)
	if err == nil {
		return strings.TrimSpace(string(status)), nil
	}
	if _, setupErr := os.Stat(setupFailPath(plan.SpecPath)); setupErr == nil {
		return "", errShellNotLaunched
	}
	if inv := invokedPath(plan.SpecPath); inv != "" {
		if _, invErr := os.Stat(inv); errors.Is(invErr, os.ErrNotExist) {
			return "", errShellNotLaunched
		}
	}
	return "", fmt.Errorf("%w: %v", ErrShellDescendants, err)
}

// CompleteShell settles a host shell execution prepared under callID. A
// confirmed run imports its staged scope deltas or publishes its outbox
// artifacts as one journaled VFS transaction; a read-only or never-launched
// call is released; an unconfirmed run is retained, unread.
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
	index := shellCallKey(c.SessionID, callID)
	recorded, ok := f.shellCalls[index]
	if !ok || callID == "" || recorded.Command == "" {
		return result, fmt.Errorf("%w: no command was prepared under this call; run the command again", ErrIdentity)
	}
	if c != recorded.Caller {
		return result, fmt.Errorf("%w: shell %s belongs to an earlier execution; issue the command again as a new tool call", ErrIdentity, callID)
	}
	base, err := f.shellBase()
	if err != nil {
		return result, err
	}
	plan, key := recorded.Plan, recorded.Key
	callKey := key
	if !plan.Capture {
		callKey = ""
	}
	call := callRoot(base, callKey, index)
	if plan.Capture && !c.holds(f.bindings[key]) {
		return result, errNoHeldBinding
	}
	settled, status := false, ""
	if plan.Capture || plan.Outbox {
		status, err = shellSettlement(plan)
		switch {
		case err == nil:
			settled = true
		case errors.Is(err, errShellNotLaunched):
			err = nil
		default:
			return result, err
		}
	}
	delete(f.shellCalls, index)
	defer func() { err = errors.Join(err, os.RemoveAll(call)) }()
	if !settled {
		// Read-only, or never launched: nothing to import.
		result.Revision, result.DeltaHash = f.revisionOf(key), f.deltaHashLocked(key)
		f.finishLocked(&err)
		return result, err
	}

	// One journal entry per settled command, denied or applied (PR-VFS-JRN-4).
	agent := key
	if agent == "" {
		agent = c.Agent
	}
	start := len(f.journal)
	defer func() {
		if err != nil && len(f.journal) == start {
			f.appendJournalLocked(JournalEntry{Agent: agent, Operation: OpShell, Outcome: "denied"})
		}
		f.correlateShellLocked(start, key, c, callID)
		f.finishLocked(&err)
	}()
	classifier := f.sensitiveClassifier()
	if !plan.Capture {
		outboxFiles, harvestErr := harvestOutbox(callViewDir(base, "", index), classifier)
		if harvestErr != nil {
			return result, harvestErr
		}
		if err = f.publishOutboxFilesLocked(outboxFiles); err != nil {
			return result, err
		}
		f.appendJournalLocked(JournalEntry{
			Agent: agent, Operation: OpShell,
			Outcome: "status " + status + ", published " + strconv.Itoa(len(outboxFiles)) + " " + model.OutboxDirName + " files",
		})
		return result, nil
	}

	expected := recorded.Revision
	if f.revisionOf(key) != expected || f.deltaHashLocked(key) != recorded.DeltaHash {
		return result, errShellMoved
	}
	if _, err = f.admitLocked(Operation{Key: key, CallID: callID, Action: OpShell}, key, false); err != nil {
		return result, err
	}
	baselineBytes, err := os.ReadFile(callBaselinePath(base, key, index))
	if err != nil {
		return result, err
	}
	var baseline viewBaseline
	if err = json.Unmarshal(baselineBytes, &baseline); err != nil {
		return result, err
	}
	before := f.deltaHashLocked(key)
	if result.Reverted, err = f.captureLocked(key, callViewDir(base, key, index), callBaseDir(base, key, index), baseline, classifier); err != nil {
		return result, err
	}
	// One entry per command: input revision and delta hashes, caller identity,
	// command exit status, and what it reverted outside the scope (PR-VFS-JRN-4).
	outcome := "status " + status + " from revision " + strconv.FormatUint(expected, 10)
	if len(result.Reverted) > 0 {
		outcome += ", reverted " + strings.Join(result.Reverted, ", ")
	}
	f.appendJournalLocked(JournalEntry{
		Agent: key, Operation: OpShell, BeforeHash: before, AfterHash: f.deltaHashLocked(key), Outcome: outcome,
	})
	result.Revision, result.DeltaHash = f.revisionOf(key), f.deltaHashLocked(key)
	return result, nil
}

// correlateShellLocked stamps the entries a shell completion appended with
// its call. A bound author's entries carry its binding's identity; an unbound
// caller has no binding, so its entries carry the caller's own identity.
func (f *FS) correlateShellLocked(start int, key AgentID, c Caller, callID string) {
	if key != "" {
		f.correlateLocked(start, key, key, callID)
		return
	}
	for i := start; i < len(f.journal); i++ {
		e := &f.journal[i]
		e.CallID, e.SessionID, e.WorkUnitID, e.AttemptID = callID, c.SessionID, c.WorkUnitID, c.AttemptID
	}
}

// captureLocked stages the command's changes to claimed paths and publishes
// its outbox, returning the out-of-scope changes the discarded view reverts.
func (f *FS) captureLocked(key AgentID, stageDir, baseDir string, baseline viewBaseline, classifier sensitiveClassifier) ([]string, error) {
	scope := f.scopeLocked(key)
	delta, err := harvestDelta(stageDir, baseDir, scope, baseline, classifier)
	if err != nil {
		return nil, err
	}

	var changes []stagedChange
	for _, rel := range scope {
		if slices.Contains(baseline.Withheld, rel) {
			continue
		}
		before, existed, err := f.readMergedLocked(key, rel)
		if err != nil {
			return nil, err
		}
		if err := refuseLinkedAncestor(stageDir, rel, baseline); err != nil {
			return nil, err
		}
		target := filepath.Join(stageDir, filepath.FromSlash(rel))
		info, lstatErr := os.Lstat(target)
		if errors.Is(lstatErr, os.ErrNotExist) {
			if existed {
				changes = append(changes, stagedChange{rel: rel, content: nil})
			}
			continue
		}
		if lstatErr != nil {
			return nil, lstatErr
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: projected path %q is not a regular file", ErrInvalidPath, rel)
		}
		content, readErr := readRegularFile(target, rel)
		if readErr != nil {
			return nil, readErr
		}
		if content == nil {
			content = []byte{}
		}
		if !existed || !bytes.Equal(content, before) {
			changes = append(changes, stagedChange{rel: rel, content: content})
		}
	}
	if len(delta.OutboxFiles) > 0 && len(changes) > 0 {
		specialist := f.bindings[key].Specialist
		for _, ch := range changes {
			capability := model.VFSCapabilityWrite
			if ch.content == nil {
				capability = model.VFSCapabilityDelete
			}
			if err := RequireVFSCapability(specialist, capability); err != nil {
				return nil, err
			}
		}
	}
	if err := f.publishOutboxFilesLocked(delta.OutboxFiles); err != nil {
		return nil, err
	}
	for _, ch := range changes {
		if err := f.stageLocked(key, ch.rel, ch.content); err != nil {
			return nil, err
		}
	}
	// Reset stageDir/.takt-outbox once promoted so subsequent commands in this
	// binding do not re-publish earlier outbox artifacts.
	_ = os.RemoveAll(filepath.Join(stageDir, model.OutboxDirName))
	return revertedRoots(delta.OutOfScope, scope), nil
}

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

// ContinueShell consumes the next native hook against the current caller,
// binding, staged revision, and maintenance barrier.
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
	callKey := call.Key
	if !call.Plan.Capture {
		callKey = ""
	}
	return os.RemoveAll(callRoot(base, callKey, index))
}
