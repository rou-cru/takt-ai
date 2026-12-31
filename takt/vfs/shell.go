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
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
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
var ErrShellDescendants = errors.New(texts.VFSShellDescendantsUnconfirmed)

// Layout of the shell cache: per author, per host session and per call.
const (
	shellsDir        = "shells"
	unboundAuthorDir = "unbound"
	sessionsDir      = "sessions"
	callsDir         = "calls"
	callViewName     = "view"
	callBaseName     = "base"
	callBaselineFile = "baseline.json"
	scratchDir       = "scratch"
	callHomeDir      = "home"
	confirmFile      = "confirm"
	specFile         = "spec.json"
)

// ShellPlan is the execution layout resolved from the caller's role and held
// VFS binding. Every path and policy decision comes from the harness; none is
// accepted from the model.
type ShellPlan struct {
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
		return model.Empty, err
	}
	return filepath.Join(cache, model.StateAppDirName, shellsDir, shortHash(f.stateDir)), nil
}

func authorRoot(base string, key BindingKey) string {
	if key == model.Empty {
		return filepath.Join(base, unboundAuthorDir)
	}
	return filepath.Join(base, shortHash(string(key)))
}

func sessionRoot(base, hostSession string) string {
	return filepath.Join(authorRoot(base, model.Empty), sessionsDir, shortHash(hostSession))
}

// callRoot is the per-call directory for the session-qualified call index
// (shellCallKey), so concurrent sessions that reuse a host call ID never share
// or remove each other's call state.
func callRoot(base string, key BindingKey, index string) string {
	return filepath.Join(authorRoot(base, key), callsDir, shortHash(index))
}

func callViewDir(base string, key BindingKey, index string) string {
	return filepath.Join(callRoot(base, key, index), callViewName)
}

func callBaseDir(base string, key BindingKey, index string) string {
	return filepath.Join(callRoot(base, key, index), callBaseName)
}

func callBaselinePath(base string, key BindingKey, index string) string {
	return filepath.Join(callRoot(base, key, index), callBaselineFile)
}

func shortHash(s string) string { return hashOf([]byte(s), true)[:shellRootHashLen] }

// dropAuthorRootLocked deletes key's shell root (view, scratch, call records)
// once its work ends via release, discard, or consolidation.
func (f *FS) dropAuthorRootLocked(key BindingKey) {
	if base, err := f.shellBase(); err == nil {
		_ = os.RemoveAll(authorRoot(base, key))
	}
}

// DropSessionScratch deletes hostSession's unbound shell scratch root once the
// host session ends.
func (f *FS) DropSessionScratch(hostSession string) error {
	if hostSession == model.Empty {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	base, err := f.shellBase()
	if err != nil {
		return fmt.Errorf(texts.VFSScratchLocateFailedFmt, err)
	}
	if err := os.RemoveAll(sessionRoot(base, hostSession)); err != nil {
		return fmt.Errorf(texts.VFSScratchCleanupFailedFmt, err)
	}
	return nil
}

type shellCall struct {
	Inspection *nativeInspection `json:",omitempty"`
	HostCallID string            `json:"host_call_id,omitempty"`
	Key        BindingKey
	Revision   uint64
	DeltaHash  string
	Caller     Caller
	Command    string
	Plan       ShellPlan
	Started    bool
	Evaluated  bool
}

var errShellMoved = fmt.Errorf(texts.ErrorDetailFmt, ErrStaleRevision, prompts.Default().MustRender(promptShellMoved, nil))

// PrepareShell resolves the kernel confinement profile and, for VFS-bound authors,
// synchronizes the isolated staged view before writing a single-call SandboxPolicy.
func (f *FS) PrepareShell(c Caller, callID, command string, hostCallID ...string) (plan ShellPlan, err error) {
	return f.PrepareShellIn(c, callID, command, model.Empty, hostCallID...)
}

// PrepareShellIn is PrepareShell for a command that starts in workdir. A
// workspace directory is entered in the call's view of it; any other one is
// entered as named. Starting somewhere grants no access: the confinement
// profile alone decides what the command reads and writes.
func (f *FS) PrepareShellIn(c Caller, callID, command, workdir string, hostCallID ...string) (plan ShellPlan, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return ShellPlan{}, err
	}
	defer f.finishLocked(&err)
	if callID == model.Empty || strings.TrimSpace(command) == model.Empty {
		return ShellPlan{}, fmt.Errorf(texts.VFSShellCommandIncompleteFmt, ErrIdentity)
	}
	c, err = f.currentCallerLocked(c, false)
	if err != nil {
		return ShellPlan{}, err
	}
	key, err := f.heldAuthorLocked(c, model.Empty)
	if errors.Is(err, errNoHeldBinding) {
		key, err = model.Empty, nil
	}
	if err != nil {
		return ShellPlan{}, err
	}
	if err = f.guardMaintenanceLocked(model.IPCVFSShellPrepare, model.Empty, model.Empty, key); err != nil {
		return ShellPlan{}, err
	}
	codegraphErr := f.guardCodeQueryLocked(c)
	fields := strings.Fields(command)
	codegraphQuery := len(fields) > 0 && filepath.Base(fields[0]) == string(model.ComponentCodegraph)
	if codegraphQuery && codegraphErr != nil {
		return ShellPlan{}, codegraphErr
	}
	index := shellCallKey(c.SessionID, callID)
	if _, exists := f.shellCalls[index]; exists {
		return ShellPlan{}, fmt.Errorf(texts.ErrorDetailFmt, ErrDuplicateCall, prompts.Default().MustRender(promptShellAlreadyPrepared, nil))
	}
	plan, err = f.prepareShellLocked(c.Agent, key, c.HostSession, index, command, workdir, codegraphErr != nil, codegraphQuery)
	if err == nil {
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

func shellCallKey(session, callID string) string { return session + keySeparator + callID }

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
	if skillsDir == model.Empty {
		return nil
	}
	dst := filepath.Join(home, filepath.FromSlash(model.OpenCodeSkillsDir))
	if err := os.MkdirAll(filepath.Dir(dst), shellDirMode); err != nil {
		return err
	}
	return os.Symlink(skillsDir, dst)
}

// shellSetup is the per-call context both confinement modes build their
// working view from.
type shellSetup struct {
	base, call, index string
	stageKey          BindingKey
	key               BindingKey
	canonRoot         string
	relExcludes       map[string]bool
	classifier        sensitiveClassifier
	skillsDir         string
	workdir           shellWorkdir
}

// shellWorkdir is where a command starts: rel, slash-separated, inside the
// call's view of the workspace, or the outside path external names.
type shellWorkdir struct{ rel, external string }

// resolveWorkdir places workdir against the workspace. A path under the view
// of any call of this caller, bound or not, names the same workspace directory,
// because pwd shows the agent that view and each call replaces it.
func (s shellSetup) resolveWorkdir(workdir string) (shellWorkdir, error) {
	if workdir == model.Empty {
		return shellWorkdir{}, nil
	}
	resolved, err := s.classifier.resolveResource(workdir)
	if err != nil {
		return shellWorkdir{}, errWorkdirUnavailable(workdir)
	}
	for _, key := range []BindingKey{s.key, model.Empty} {
		if rel, ok := relInCallView(filepath.Join(authorRoot(s.base, key), callsDir), resolved); ok {
			resolved = filepath.Join(s.canonRoot, rel)
			break
		}
	}
	if s.classifier.sensitiveAbsolute(resolved, true) {
		return shellWorkdir{}, errSensitiveInspection
	}
	rel, err := filepath.Rel(s.canonRoot, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return shellWorkdir{external: resolved}, nil
	}
	return shellWorkdir{rel: filepath.ToSlash(rel)}, nil
}

// relInCallView returns path relative to the workspace view holding it, when
// that is the view of one of the calls under calls.
func relInCallView(calls, path string) (string, bool) {
	canonCalls, err := canonicalPathInRoot(model.Empty, calls)
	if err != nil {
		return model.Empty, false
	}
	rel, err := filepath.Rel(canonCalls, path)
	if err != nil || !filepath.IsLocal(rel) {
		return model.Empty, false
	}
	parts := strings.SplitN(filepath.ToSlash(rel), model.Slash, 3)
	if len(parts) < 2 || parts[1] != callViewName {
		return model.Empty, false
	}
	return filepath.Join(parts[2:]...), true
}

// enter returns the directory the command starts in, given the call's view.
func (w shellWorkdir) enter(viewRoot, workdir string) (string, error) {
	dir := cmp.Or(w.external, filepath.Join(viewRoot, filepath.FromSlash(w.rel)))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return model.Empty, errWorkdirUnavailable(workdir)
	}
	return dir, nil
}

func errWorkdirUnavailable(workdir string) error {
	return fmt.Errorf(texts.ErrorDetailFmt, ErrInvalidPath, prompts.Default().MustRender(promptShellWorkdirUnavailable, map[string]string{
		prompts.VarPath: strconv.Quote(workdir),
	}))
}

// readOnlyVenv reports whether the virtual environment nearest to cwd, up to
// viewRoot, is one the command cannot write: uv must then run it as it is. A
// linked environment is as writable as the directory it resolves to. A project
// without an environment keeps uv's default, which creates it.
func readOnlyVenv(viewRoot string, policy SandboxPolicy) bool {
	for dir := policy.Cwd; pathUnder(dir, viewRoot); dir = filepath.Dir(dir) {
		venv := filepath.Join(dir, venvDirName)
		if _, err := os.Lstat(venv); err == nil {
			target, err := filepath.EvalSymlinks(venv)
			return err != nil || !policy.writable(target)
		}
		if dir == viewRoot {
			break
		}
	}
	return false
}

// writable reports whether the policy grants writes to the canonical path.
func (p SandboxPolicy) writable(path string) bool {
	return slices.ContainsFunc(append([]string{p.StageDir, p.ScratchDir}, p.WritablePaths...), func(root string) bool {
		if root == model.Empty {
			return false
		}
		canon, err := canonicalPathInRoot(model.Empty, root)
		return err == nil && pathUnder(path, canon)
	})
}

// shellScratch names the command's $TMPDIR: the author's shared scratch, the
// host session's for an unbound caller, or a private one under call.
func shellScratch(base string, stageKey BindingKey, hostSession, call string) string {
	switch {
	case stageKey != model.Empty:
		return filepath.Join(authorRoot(base, stageKey), scratchDir)
	case hostSession != model.Empty:
		return filepath.Join(sessionRoot(base, hostSession), scratchDir)
	}
	return filepath.Join(call, scratchDir)
}

// resetCallDirs starts the call from directories the harness creates now, so
// host-side preparation never operates on entries an earlier shell could have
// written. The shared author or session scratch is outside call and is never
// removed here; the harness only names it, never walks or edits it.
func resetCallDirs(call, scratch string) error {
	if err := os.RemoveAll(call); err != nil {
		return err
	}
	for _, dir := range []string{scratch, call} {
		if err := os.MkdirAll(dir, shellDirMode); err != nil {
			return err
		}
	}
	return nil
}

// withheldWorkspacePaths returns the sensitive workspace paths and the
// relative paths a view withholds: the sensitive ones, the code index when
// denied, and the internal directories that live inside the workspace.
func withheldWorkspacePaths(canonRoot string, classifier sensitiveClassifier, denyCodegraph bool, internalDirs ...string) (sensitive []string, relExcludes map[string]bool) {
	sensitive, relExcludes = collectSensitiveWorkspacePaths(canonRoot, classifier)
	if denyCodegraph {
		relExcludes[model.CodegraphDirName] = true
	}
	for _, internal := range internalDirs {
		if canonInternal, err := canonicalPathInRoot(model.Empty, internal); err == nil {
			if rel, err := filepath.Rel(canonRoot, canonInternal); err == nil && rel != model.CurrentDir && filepath.IsLocal(rel) {
				relExcludes[filepath.ToSlash(rel)] = true
			}
		}
	}
	return sensitive, relExcludes
}

// homeDir returns the home-relative directory rel, or "" when there is none to
// expose.
func homeDir(home, rel string) string {
	if home == model.Empty {
		return model.Empty
	}
	dir := filepath.Join(home, filepath.FromSlash(rel))
	if _, err := os.Stat(dir); err != nil {
		return model.Empty
	}
	return dir
}

// openCodeReadOnlyPaths returns the installed skills and the saved tool output
// OpenCode points every agent to, leaving out the ones that do not exist.
func openCodeReadOnlyPaths(home, skillsDir string) []string {
	var paths []string
	for _, dir := range []string{skillsDir, homeDir(home, model.OpenCodeToolOutputDir)} {
		if dir != model.Empty {
			paths = append(paths, dir)
		}
	}
	return paths
}

// isolateShellHome creates a writing shell's per-call HOME instead of the real
// one: tools that write under ~ stay confined, and the installed skills stay
// reachable at their documented ~/.config/opencode/skills path.
func isolateShellHome(call, skillsDir string) (string, error) {
	home := filepath.Join(call, callHomeDir)
	if err := os.Mkdir(home, shellDirMode); err != nil {
		return model.Empty, err
	}
	return home, linkInstalledSkills(home, skillsDir)
}

func (f *FS) prepareShellLocked(agent AgentID, key BindingKey, hostSession, index, command, workdir string, denyCodegraph, readOnly bool) (ShellPlan, error) {
	base, err := f.shellBase()
	if err != nil {
		return ShellPlan{}, err
	}
	stageKey := key
	if readOnly {
		stageKey = model.Empty
	}
	call := callRoot(base, stageKey, index)
	scratch := shellScratch(base, stageKey, hostSession, call)
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(call)
		}
	}()
	if err := resetCallDirs(call, scratch); err != nil {
		return ShellPlan{}, err
	}

	canonRoot, err := canonicalPathInRoot(model.Empty, f.rootDir)
	if err != nil {
		return ShellPlan{}, err
	}
	classifier := f.sensitiveClassifier()
	sensitiveWS, relExcludes := withheldWorkspacePaths(canonRoot, classifier, denyCodegraph, f.stateDir, filepath.Dir(base))
	realHome, _ := os.UserHomeDir()
	baseEnv := os.Environ()
	setup := shellSetup{
		base: base, call: call, index: index, stageKey: stageKey, key: key, canonRoot: canonRoot,
		relExcludes: relExcludes, classifier: classifier, skillsDir: homeDir(realHome, model.OpenCodeSkillsDir),
	}
	if setup.workdir, err = setup.resolveWorkdir(workdir); err != nil {
		return ShellPlan{}, err
	}
	policy := SandboxPolicy{
		Mode:          SandboxModeReadOnly,
		WorkspaceRoot: canonRoot,
		ScratchDir:    scratch,
		ConfirmPath:   filepath.Join(call, confirmFile),
		HomeDir:       cmp.Or(realHome, scratch),
		Cwd:           canonRoot,
		ReadOnlyPaths: append(collectToolchainReadOnlyPaths(baseEnv), openCodeReadOnlyPaths(realHome, setup.skillsDir)...),
		DenyReadPaths: defaultDenyReadPaths(realHome, canonRoot, f.stateDir, base, sensitiveWS, denyCodegraph),
		Command:       command,
	}
	// OpenCode points every agent to its temporary directory.
	policy.WritablePaths = append(policy.WritablePaths, filepath.Join(os.TempDir(), model.OpenCodeTempDirName))
	if realHome != model.Empty {
		policy.SecretGlobRoots = []string{realHome}
	}

	capture := stageKey != model.Empty
	outbox := !capture && !readOnly && eligibleOutboxAgent(agent)
	if err := f.buildViewLocked(setup, &policy, capture, outbox); err != nil {
		return ShellPlan{}, err
	}
	viewRoot := policy.Cwd
	if policy.Cwd, err = setup.workdir.enter(viewRoot, workdir); err != nil {
		return ShellPlan{}, err
	}
	policy.Env = BuildSafeEnv(baseEnv, policy.HomeDir, scratch)
	if readOnlyVenv(viewRoot, policy) {
		policy.Env = append(policy.Env, uvNoSyncOn)
	}
	specPath := filepath.Join(call, specFile)
	if err := writeShellSpec(specPath, policy); err != nil {
		return ShellPlan{}, err
	}

	ok = true
	return ShellPlan{
		Mode:     policy.Mode,
		SpecPath: specPath,
		Cwd:      policy.Cwd,
		Scratch:  scratch,
		Confirm:  policy.ConfirmPath,
		Capture:  capture,
		Outbox:   outbox,
	}, nil
}

func writeShellSpec(path string, policy SandboxPolicy) error {
	spec, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return os.WriteFile(path, spec, shellFileMode)
}

// buildViewLocked prepares the view of the workspace the command runs in: the
// author's staged one, the outbox one, or the workspace itself.
func (f *FS) buildViewLocked(s shellSetup, policy *SandboxPolicy, capture, outbox bool) error {
	switch {
	case capture:
		return f.stageViewLocked(s, policy)
	case outbox:
		return s.outboxView(policy)
	}
	return nil
}

// stageViewLocked gives a bound author's shell an isolated staged view of the
// workspace overlaid with its staged scope, and records the baseline the
// completion diffs against.
func (f *FS) stageViewLocked(s shellSetup, policy *SandboxPolicy) error {
	home, err := isolateShellHome(s.call, s.skillsDir)
	if err != nil {
		return err
	}
	stageDir := callViewDir(s.base, s.stageKey, s.index)
	policy.Mode, policy.StageDir, policy.Cwd, policy.HomeDir = SandboxModeStaged, stageDir, stageDir, home
	policy.WritablePaths = append(policy.WritablePaths, home)

	scope := f.scopeLocked(s.stageKey)
	overlay, err := f.stagedOverlayLocked(s.stageKey, scope)
	if err != nil {
		return err
	}
	baseline, err := syncWorkspaceView(s.canonRoot, stageDir, callBaseDir(s.base, s.stageKey, s.index), s.relExcludes, scope, overlay, s.classifier)
	if err != nil {
		return err
	}
	if err := writeViewBaseline(callBaselinePath(s.base, s.stageKey, s.index), baseline); err != nil {
		return err
	}
	// The view is the workspace: its links into the real one (.git and
	// linked dependency trees) are the only reads granted there, so an
	// absolute workspace path never shows a second, unstaged truth.
	policy.ReadOnlyPaths = append(policy.ReadOnlyPaths, filepath.Join(s.canonRoot, gitDirName))
	for _, e := range baseline.Entries {
		if e.Kind == entryKindSymlink && strings.HasPrefix(e.Target, s.canonRoot+string(filepath.Separator)) {
			policy.ReadOnlyPaths = append(policy.ReadOnlyPaths, e.Target)
		}
	}
	return nil
}

// outboxView gives an unbound specialist's shell a read-only workspace view
// with an isolated .takt-outbox/ drop-zone to publish on completion.
func (s shellSetup) outboxView(policy *SandboxPolicy) error {
	view := callViewDir(s.base, model.Empty, s.index)
	if err := prepareOutboxView(s.canonRoot, view, s.workdir.rel, s.relExcludes, s.classifier); err != nil {
		return err
	}
	home, err := isolateShellHome(s.call, s.skillsDir)
	if err != nil {
		return err
	}
	policy.Cwd, policy.HomeDir = view, home
	policy.ReadOnlyPaths = append(policy.ReadOnlyPaths, view)
	policy.WritablePaths = append(policy.WritablePaths, home, filepath.Join(view, model.OutboxDirName))
	return nil
}

// stagedOverlayLocked reads key's staged content for every path of scope; a
// path with no content is overlaid as absent.
func (f *FS) stagedOverlayLocked(key BindingKey, scope []string) (map[string][]byte, error) {
	overlay := make(map[string][]byte, len(scope))
	for _, rel := range scope {
		content, present, err := f.readMergedLocked(key, rel)
		if err != nil {
			return nil, err
		}
		if !present {
			overlay[rel] = nil
			continue
		}
		if content == nil {
			content = []byte{}
		}
		overlay[rel] = content
	}
	return overlay, nil
}

// writeViewBaseline records the baseline a view was projected from.
func writeViewBaseline(path string, baseline viewBaseline) error {
	data, err := json.Marshal(baseline)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, shellFileMode)
}

// readViewBaseline loads the baseline writeViewBaseline recorded.
func readViewBaseline(path string) (viewBaseline, error) {
	var baseline viewBaseline
	data, err := os.ReadFile(path)
	if err != nil {
		return baseline, err
	}
	return baseline, json.Unmarshal(data, &baseline)
}

// errShellNotLaunched marks a call that never reached launch — either the
// supervisor was never invoked or setup failed before the command started:
// nothing ran, so nothing can be imported.
var errShellNotLaunched = errors.New(texts.VFSShellNotLaunched)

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
		return model.Empty, errShellNotLaunched
	}
	if inv := invokedPath(plan.SpecPath); inv != model.Empty {
		if _, invErr := os.Stat(inv); errors.Is(invErr, os.ErrNotExist) {
			return model.Empty, errShellNotLaunched
		}
	}
	return model.Empty, fmt.Errorf(texts.ErrorWrapFmt, ErrShellDescendants, err)
}

// recordedShellLocked returns the call prepared under callID, refusing one
// that was never prepared or that belongs to another execution.
func (f *FS) recordedShellLocked(c Caller, callID string) (index string, recorded shellCall, err error) {
	index = shellCallKey(c.SessionID, callID)
	recorded, ok := f.shellCalls[index]
	if !ok || callID == model.Empty || recorded.Command == model.Empty {
		return model.Empty, shellCall{}, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptShellNotPrepared, nil))
	}
	if c != recorded.Caller {
		return model.Empty, shellCall{}, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptShellEarlierExecution, map[string]string{prompts.VarCall: callID}))
	}
	return index, recorded, nil
}

// settleShell reports whether plan's run was confirmed terminated, with the
// command's exit status. A read-only or never-launched call settles nothing;
// an unconfirmed run is an error and stays unread.
func settleShell(plan ShellPlan) (status string, settled bool, err error) {
	if !plan.Capture && !plan.Outbox {
		return model.Empty, false, nil
	}
	status, err = shellSettlement(plan)
	switch {
	case err == nil:
		return status, true, nil
	case errors.Is(err, errShellNotLaunched):
		return model.Empty, false, nil
	}
	return model.Empty, false, err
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
	index, recorded, err := f.recordedShellLocked(c, callID)
	if err != nil {
		return result, err
	}
	base, err := f.shellBase()
	if err != nil {
		return result, err
	}
	plan, key := recorded.Plan, recorded.Key
	callKey := key
	if !plan.Capture {
		callKey = model.Empty
	}
	call := callRoot(base, callKey, index)
	if plan.Capture && !c.holds(f.bindings[key]) {
		return result, errNoHeldBinding
	}
	status, settled, err := settleShell(plan)
	if err != nil {
		return result, err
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
	start := len(f.journal)
	defer func() {
		f.denyUnjournaledLocked(start, err, key, OpShell)
		f.correlateShellLocked(start, key, c, callID)
		f.finishLocked(&err)
	}()
	if !plan.Capture {
		return result, f.publishShellOutboxLocked(base, index, status)
	}
	return f.importShellDeltaLocked(base, index, callID, status, recorded)
}

// publishShellOutboxLocked publishes the artifacts an unbound specialist's
// shell dropped in its outbox, journaling the command's status.
func (f *FS) publishShellOutboxLocked(base, index, status string) error {
	outboxFiles, err := harvestOutbox(callViewDir(base, model.Empty, index), f.sensitiveClassifier())
	if err != nil {
		return err
	}
	if err = f.publishOutboxFilesLocked(outboxFiles); err != nil {
		return err
	}
	f.appendJournalLocked(JournalEntry{
		Operation: OpShell,
		Outcome:   fmt.Sprintf(texts.VFSShellPublishedOutcomeFmt, status, len(outboxFiles), model.OutboxDirName),
	})
	return nil
}

// importShellDeltaLocked imports a bound author's staged view into its scope,
// provided its staged work did not move while the command ran, and journals
// the command.
func (f *FS) importShellDeltaLocked(base, index, callID, status string, recorded shellCall) (OperationResult, error) {
	var result OperationResult
	key := recorded.Key
	if f.revisionOf(key) != recorded.Revision || f.deltaHashLocked(key) != recorded.DeltaHash {
		return result, errShellMoved
	}
	if _, err := f.admitLocked(Operation{Key: key, CallID: callID, Action: OpShell}, key, false); err != nil {
		return result, err
	}
	baseline, err := readViewBaseline(callBaselinePath(base, key, index))
	if err != nil {
		return result, err
	}
	before := f.deltaHashLocked(key)
	if result.Reverted, err = f.captureLocked(key, callViewDir(base, key, index), callBaseDir(base, key, index), baseline, f.sensitiveClassifier()); err != nil {
		return result, err
	}
	// One entry per command: input revision and delta hashes, caller identity,
	// command exit status, and what it reverted outside the scope (PR-VFS-JRN-4).
	outcome := fmt.Sprintf(texts.VFSShellRevisionOutcomeFmt, status, recorded.Revision)
	if len(result.Reverted) > 0 {
		outcome += fmt.Sprintf(texts.VFSShellRevertedOutcomeFmt, strings.Join(result.Reverted, model.ListSeparator))
	}
	f.appendJournalLocked(JournalEntry{
		Key: key, Operation: OpShell, BeforeHash: before, AfterHash: f.deltaHashLocked(key), Outcome: outcome,
	})
	result.Revision, result.DeltaHash = f.revisionOf(key), f.deltaHashLocked(key)
	return result, nil
}

// correlateShellLocked stamps the entries a shell completion appended with
// its call. A bound author's entries carry its binding's identity; an unbound
// caller has no binding, so its entries carry the caller's own identity.
func (f *FS) correlateShellLocked(start int, key BindingKey, c Caller, callID string) {
	if key != model.Empty {
		f.correlateLocked(start, key, key, callID)
		return
	}
	for i := start; i < len(f.journal); i++ {
		e := &f.journal[i]
		e.Agent, e.CallID, e.SessionID, e.WorkUnitID, e.AttemptID = c.Agent, callID, c.SessionID, c.WorkUnitID, c.AttemptID
	}
}

// captureLocked stages the command's changes to claimed paths and publishes
// its outbox, returning the out-of-scope changes the discarded view reverts.
func (f *FS) captureLocked(key BindingKey, stageDir, baseDir string, baseline viewBaseline, classifier sensitiveClassifier) ([]string, error) {
	scope := f.scopeLocked(key)
	delta, err := harvestDelta(stageDir, baseDir, scope, baseline, classifier)
	if err != nil {
		return nil, err
	}
	changes, err := f.projectedChangesLocked(key, stageDir, scope, baseline)
	if err != nil {
		return nil, err
	}
	if len(delta.OutboxFiles) > 0 && len(changes) > 0 {
		if err := requireChangeCapabilities(f.bindings[key].Specialist, changes); err != nil {
			return nil, err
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

// projectedChangesLocked compares each claimed path in the view with key's
// staged content and returns the writes and deletions the command made.
func (f *FS) projectedChangesLocked(key BindingKey, stageDir string, scope []string, baseline viewBaseline) ([]stagedChange, error) {
	var changes []stagedChange
	for _, rel := range scope {
		if slices.Contains(baseline.Withheld, rel) {
			continue
		}
		change, changed, err := f.projectedChangeLocked(key, stageDir, rel, baseline)
		if err != nil {
			return nil, err
		}
		if changed {
			changes = append(changes, change)
		}
	}
	return changes, nil
}

// projectedChangeLocked reports whether the view's copy of rel differs from
// key's staged content: a deleted path is a change with nil content.
func (f *FS) projectedChangeLocked(key BindingKey, stageDir, rel string, baseline viewBaseline) (stagedChange, bool, error) {
	before, existed, err := f.readMergedLocked(key, rel)
	if err != nil {
		return stagedChange{}, false, err
	}
	if err := refuseLinkedAncestor(stageDir, rel, baseline); err != nil {
		return stagedChange{}, false, err
	}
	target := filepath.Join(stageDir, filepath.FromSlash(rel))
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return stagedChange{rel: rel}, existed, nil
	}
	if err != nil {
		return stagedChange{}, false, err
	}
	if !info.Mode().IsRegular() {
		return stagedChange{}, false, fmt.Errorf(texts.VFSProjectedNotRegularFmt, ErrInvalidPath, rel)
	}
	content, err := readRegularFile(target, rel)
	if err != nil {
		return stagedChange{}, false, err
	}
	if content == nil {
		content = []byte{}
	}
	return stagedChange{rel: rel, content: content}, !existed || !bytes.Equal(content, before), nil
}

// requireChangeCapabilities refuses changes the specialist may not make:
// publishing outbox artifacts alongside them must not widen what it can write
// or delete.
func requireChangeCapabilities(specialist string, changes []stagedChange) error {
	for _, ch := range changes {
		capability := model.VFSCapabilityWrite
		if ch.content == nil {
			capability = model.VFSCapabilityDelete
		}
		if err := RequireVFSCapability(specialist, capability); err != nil {
			return err
		}
	}
	return nil
}

func (f *FS) scopeLocked(key BindingKey) []string {
	if key == model.Empty {
		return nil
	}
	scope := []string{}
	for rel, owner := range f.owners {
		if owner == key {
			scope = append(scope, rel)
		}
	}
	slices.Sort(scope)
	return scope
}

// requireShellUnmovedLocked refuses a continuation whose binding was lost or
// whose staged work moved since the call was prepared; an unbound call is
// refused once its caller has since bound.
func (f *FS) requireShellUnmovedLocked(c Caller, call shellCall) error {
	if call.Key == model.Empty {
		if key, err := f.heldAuthorLocked(c, model.Empty); err == nil && key != model.Empty {
			return errShellMoved
		}
		return nil
	}
	if !c.holds(f.bindings[call.Key]) {
		return errNoHeldBinding
	}
	if f.revisionOf(call.Key) != call.Revision || f.deltaHashLocked(call.Key) != call.DeltaHash {
		return errShellMoved
	}
	return nil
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
		return plan, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptShellNoLongerOwned, map[string]string{prompts.VarCall: callID}))
	}
	if err = f.requireShellUnmovedLocked(c, call); err != nil {
		return plan, err
	}
	if err = f.guardMaintenanceLocked(model.IPCVFSShellPrepare, model.Empty, model.Empty, call.Key); err != nil {
		return plan, err
	}
	switch phase {
	case model.IPCShellPhaseStart:
		if call.Started {
			return plan, fmt.Errorf(texts.ErrorDetailFmt, ErrDuplicateCall, prompts.Default().MustRender(promptShellAlreadyStarted, nil))
		}
		call.Started = true
	case model.IPCShellPhaseEvaluate:
		if !call.Started || call.Evaluated {
			return plan, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptShellNotArmed, nil))
		}
		call.Evaluated = true
	default:
		return plan, fmt.Errorf(texts.VFSShellUnknownContinuationFmt, ErrIdentity)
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
	if (call.Inspection != nil && call.Command == model.Empty) || call.Caller.HostSession != c.HostSession || call.Caller.Agent != c.Agent {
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
		callKey = model.Empty
	}
	return os.RemoveAll(callRoot(base, callKey, index))
}
