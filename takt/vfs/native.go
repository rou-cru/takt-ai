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
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// nativeInspection is the reservation a native call holds over a file or
// subtree, so claims and staged reads are judged against what the call will
// actually touch; an empty Path is the workspace and External means no
// workspace access.
type nativeInspection struct {
	Path     string
	Tree     bool
	External bool
}

// StartNativeInspection atomically authorizes and reserves the native tool's
// complete execution. The caller must end it only after native execution exits.
func (f *FS) StartNativeInspection(c Caller, callID, tool, resource string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	if !isVFSAuthor(c.Agent) {
		return nil
	}
	c, err = f.currentCallerLocked(c, false)
	if err != nil {
		return err
	}
	if callID == "" {
		return ErrIdentity
	}
	index := shellCallKey(c.SessionID, callID)
	if _, exists := f.shellCalls[index]; exists {
		return ErrDuplicateCall
	}
	key, err := f.heldAuthorLocked(c, "")
	if err == errNoHeldBinding {
		err = nil
	}
	if err != nil {
		return err
	}
	inspection, err := f.nativeScope(tool, resource)
	if err != nil {
		return err
	}
	for path, owner := range f.owners {
		if owner != key && inspection.contains(path) {
			if view, granted := f.readViewLocked(key, path); granted && view == owner {
				return errStagedRead(path)
			}
			return errForeignAuthor(owner, f.bindings[key].Invariants)
		}
	}
	f.shellCalls[index] = shellCall{Key: key, Caller: c, Started: true, Inspection: &inspection}
	f.finishLocked(&err)
	return err
}

// EndNativeInspection releases a completed native call, idempotently. It uses
// the recorded identity even if the execution has since ended.
func (f *FS) EndNativeInspection(c Caller, callID string) (err error) {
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
	if call.Inspection == nil || call.Caller.HostSession != c.HostSession || call.Caller.Agent != c.Agent {
		return ErrIdentity
	}
	delete(f.shellCalls, index)
	f.finishLocked(&err)
	return err
}

func (n nativeInspection) contains(path string) bool {
	return !n.External && (n.Path == "" || strings.EqualFold(path, n.Path) || (n.Tree && strings.HasPrefix(strings.ToLower(path), strings.ToLower(n.Path)+"/")))
}

func (f *FS) nativeScope(tool, resource string) (nativeInspection, error) {
	n := nativeInspection{Tree: tool != "read"}
	switch {
	case strings.Contains(strings.ToLower(tool), "codegraph"):
		return n, nil
	case tool == "grep" || tool == "glob":
		if resource == "" {
			return n, nil
		}
	case tool == "read":
		// Preserve native validation errors, while conservatively reserving the
		// workspace for malformed or absent path input.
		if resource == "" {
			n.Tree = true
			return n, nil
		}
	default:
		return n, fmt.Errorf("%w: unsupported native inspection tool", ErrIdentity)
	}
	classifier := f.sensitiveClassifier()
	resolved, err := classifier.resolveResource(resource)
	if err != nil {
		return n, err
	}
	info, e := os.Stat(resolved)
	isDir := e == nil && info.IsDir()
	rel, err := filepath.Rel(f.rootDir, resolved)
	if err != nil {
		return n, err
	}
	if rel != "." && !filepath.IsLocal(rel) {
		if classifier.sensitiveAbsolute(resolved, isDir) {
			return n, fmt.Errorf("%w: sensitive path; use declared non-secret inputs", ErrScopeDenied)
		}
		n.External = true
		return n, nil
	}
	if isDir {
		n.Tree = true
	}
	if rel != "." {
		n.Path = filepath.ToSlash(rel)
		if err := f.validateInspectionPath(n.Path); err != nil {
			return n, err
		}
		if classifier.sensitiveInspection(n.Path, isDir) {
			return n, fmt.Errorf("%w: sensitive path; use declared non-secret inputs", ErrScopeDenied)
		}
	}
	return n, nil
}

// canonicalPath resolves name against the workspace root, evaluating symlinks
// the way Open evaluates the root, so comparisons hold. The nearest existing
// ancestor is resolved too, so a missing file below a symlinked ancestor
// still lands where it would.
func (f *FS) canonicalPath(name string) (string, error) {
	return canonicalPathInRoot(f.rootDir, name)
}

const maxSymlinkHops = 40

func canonicalPathInRoot(rootDir, name string) (string, error) {
	raw, err := rawAbsInRoot(rootDir, name)
	if err != nil {
		return "", err
	}
	if target, err := filepath.EvalSymlinks(raw); err == nil {
		return target, nil
	}
	return resolveComponentsPOSIX(raw, 0)
}

func rawAbsInRoot(rootDir, name string) (string, error) {
	if filepath.IsAbs(name) {
		return name, nil
	}
	if rootDir != "" {
		return rootDir + string(filepath.Separator) + name, nil
	}
	return filepath.Abs(name)
}

// resolveComponentsPOSIX resolves intermediate symlinks before applying "..",
// matching POSIX open(2) and following broken leaf symlinks to their destination.
func resolveComponentsPOSIX(raw string, hops int) (string, error) {
	if hops > maxSymlinkHops {
		return "", syscall.ELOOP
	}
	vol := filepath.VolumeName(raw)
	cur := vol + string(filepath.Separator)
	if resolvedRoot, err := filepath.EvalSymlinks(cur); err == nil {
		cur = resolvedRoot
	}
	parts := strings.Split(strings.TrimPrefix(raw, vol), string(filepath.Separator))
	for i, part := range parts {
		switch part {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
		default:
			next, done, err := stepComponentPOSIX(cur, part, parts[i+1:], hops)
			if err != nil || done {
				return next, err
			}
			cur = next
		}
	}
	return cur, nil
}

func stepComponentPOSIX(cur, part string, rest []string, hops int) (string, bool, error) {
	next := filepath.Join(cur, part)
	target, err := filepath.EvalSymlinks(next)
	if err == nil {
		return target, false, nil
	}
	if !os.IsNotExist(err) {
		return "", false, err
	}
	linkTarget, lerr := os.Readlink(next)
	if lerr == nil {
		if !filepath.IsAbs(linkTarget) {
			linkTarget = cur + string(filepath.Separator) + linkTarget
		}
		if len(rest) > 0 {
			linkTarget += string(filepath.Separator) + strings.Join(rest, string(filepath.Separator))
		}
		resolved, rerr := resolveComponentsPOSIX(linkTarget, hops+1)
		return resolved, true, rerr
	}
	for _, tail := range rest {
		next = filepath.Join(next, tail)
	}
	return next, true, nil
}

func (f *FS) guardCodeQueryLocked(c Caller) error {
	if !isVFSAuthor(c.Agent) {
		return nil
	}
	c, err := f.currentCallerLocked(c, false)
	if err != nil {
		return err
	}
	key, err := f.heldAuthorLocked(c, "")
	if err != nil && err != errNoHeldBinding {
		return err
	}
	for _, owner := range f.owners {
		if owner != key {
			return fmt.Errorf("%w: local code query has no verifiable scope while other authors hold files; read your inputs by ID or permitted files with read/vfs_read instead", ErrScopeDenied)
		}
	}
	return nil
}

func isVFSAuthor(agent AgentID) bool {
	packages, err := catalog.LoadPackages()
	return err == nil && agent != OrchestratorInstance && slices.Contains(packages.VFSAuthors(), string(agent))
}

// guardInspectionClaimLocked prevents a new claim from invalidating the read
// isolation of a running native inspection. Retry after shell completion releases it.
func (f *FS) guardInspectionClaimLocked(identity Identity, key AgentID, scope []string) error {
	for _, call := range f.shellCalls {
		if !call.Started || call.Inspection == nil || !isVFSAuthor(call.Caller.Agent) {
			continue
		}
		if key == call.Key && identity.SessionID == call.Caller.SessionID && identity.WorkUnitID == call.Caller.WorkUnitID && identity.AgentID == call.Caller.Agent {
			continue
		}
		for _, path := range scope {
			if call.Inspection.contains(path) {
				return fmt.Errorf("%w: claim would expose %s to an active governed inspection; retry claim_assign after that inspection completes", ErrScopeDenied, path)
			}
		}
	}
	return nil
}

// GuardNativeEdit decides against current ownership, including prior roots.
// The plugin transports this decision; it never reconstructs it from claims.
func (f *FS) GuardNativeEdit(session string, resources []string) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if err := f.readyLocked(); err != nil {
		return err
	}
	return f.guardNativeEditLocked(session, resources)
}

// GuardPath decides whether caller may perform a native "read" or "edit" on
// resources. Both actions consult the single sensitive-path classifier
// (persisted startup scan + home credential stores); "edit" additionally
// enforces VFS author boundaries and active ownership claims.
func (f *FS) GuardPath(caller Caller, action string, resources []string) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if err := f.readyLocked(); err != nil {
		return err
	}
	switch action {
	case "read":
		return f.guardSensitiveResourcesLocked("read", resources)
	case "edit":
		if isVFSAuthor(caller.Agent) {
			return fmt.Errorf("edit refused: VFS authors cannot use native edit; use vfs_write/vfs_delete in scope, or shell under %s/ for non-VFS assets", model.OutboxDirName)
		}
		if err := f.guardSensitiveResourcesLocked("edit", resources); err != nil {
			return err
		}
		return f.guardNativeEditLocked(caller.SessionID, resources)
	default:
		return fmt.Errorf("%w: unsupported path-guard action %q (want \"read\" or \"edit\")", ErrIdentity, action)
	}
}

// GuardNativeEditFor decides whether caller may edit resources natively.
func (f *FS) GuardNativeEditFor(caller Caller, resources []string) error {
	return f.GuardPath(caller, "edit", resources)
}

func (f *FS) guardSensitiveResourcesLocked(action string, resources []string) error {
	classifier := f.sensitiveClassifier()
	for _, resource := range resources {
		if strings.TrimSpace(resource) == "" {
			continue
		}
		sensitive, err := classifier.sensitiveResource(resource)
		if err != nil {
			return fmt.Errorf("%s refused: cannot resolve %s to check sensitivity: %w; fix the path or its permissions, then retry", action, resource, err)
		}
		if sensitive {
			return fmt.Errorf("%w: %s", ErrScopeDenied, prompts.Default().MustRender("refusal.vfs.path_sensitive", map[string]string{
				"path": strconv.Quote(resource),
			}))
		}
	}
	return nil
}

func (f *FS) guardNativeEditLocked(session string, resources []string) error {
	for _, resource := range resources {
		if strings.TrimSpace(resource) == "" {
			continue
		}
		// Compare in the canonical root's terms: an alias of the root or a
		// symlinked directory before ".." names the same workspace path.
		resolved, err := f.canonicalPath(resource)
		if err != nil {
			return fmt.Errorf("edit refused: cannot resolve %s to check whether a claim holds it: %w; fix the path or its permissions, then retry the edit", resource, err)
		}
		rel, err := filepath.Rel(f.rootDir, resolved)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		path := filepath.ToSlash(rel)
		for held, key := range f.owners {
			if !strings.EqualFold(path, held) {
				continue
			}
			b := f.bindings[key]
			return fmt.Errorf("edit refused: %s is held by claim_key %s (root session %s, work unit %s, agent %s); %s", path, key, b.SessionID, b.WorkUnitID, b.AgentID, f.releaseExitLocked(session, key, b))
		}
	}
	return nil
}

// releaseExitLocked names the call that frees key's paths for session's
// orchestrator, chosen by what the claim holds and whose root it is.
func (f *FS) releaseExitLocked(session string, key AgentID, b Identity) string {
	switch {
	case b.GateAuthorKey != "":
		return fmt.Sprintf("it is a verifier gate over author_key %s; it is freed with that author's work", b.GateAuthorKey)
	case f.stagedLocked(key) && b.SessionID != session:
		return errOtherRoot(key, b, f.stagedPathsLocked(key)).Error()
	case f.stagedLocked(key):
		return fmt.Sprintf("it holds staged work: vfs_consolidate or vfs_discard author_key %s once its unit returns", key)
	default:
		return fmt.Sprintf("it holds no staged work: claim_release claim_key %s once its unit has ended; while its unit runs, %s", key, runningUnitExit(session, b))
	}
}

// runningUnitExit names how session's orchestrator sees b's running unit end:
// dispatch_abandon reaches only the calling root's own units, so another
// root's unit is left to that root.
func runningUnitExit(session string, b Identity) string {
	if b.SessionID == session {
		return prompts.Default().MustRender("refusal.vfs.running_unit_exit_own", map[string]string{"unit": b.WorkUnitID})
	}
	return prompts.Default().MustRender("refusal.vfs.running_unit_exit_foreign", map[string]string{"root": b.SessionID})
}

// NativeInspectionCall identifies a durable native call for host reconciliation.
type NativeInspectionCall struct {
	CallID     string  `json:"call_id"`
	Session    string  `json:"session_id"`
	Host       string  `json:"caller_session"`
	Agent      AgentID `json:"caller_agent"`
	ToolCallID string  `json:"tool_call_id,omitempty"`
}

// NativeInspections returns pending calls, never inferring completion from age
// or delegation cancellation. The host must observe each exact call terminal.
func (f *FS) NativeInspections() []NativeInspectionCall {
	f.mu.RLock()
	defer f.mu.RUnlock()
	calls := []NativeInspectionCall{}
	for index, call := range f.shellCalls {
		if call.Inspection == nil {
			continue
		}
		_, id, _ := strings.Cut(index, "\x00")
		calls = append(calls, NativeInspectionCall{CallID: id, Session: call.Caller.SessionID, Host: call.Caller.HostSession, Agent: call.Caller.Agent, ToolCallID: call.HostCallID})
	}
	return calls
}

func (f *FS) validateInspectionPath(rel string) error {
	if !filepath.IsLocal(filepath.FromSlash(rel)) || rel == "" || !lexicallyCanonical(rel) {
		return ErrInvalidPath
	}
	parts := strings.Split(rel, "/")
	if slices.ContainsFunc(parts, privateStateName) {
		return fmt.Errorf("%w: %q is Takt private state", ErrScopeDenied, rel)
	}
	return f.validatePathParts(parts, true)
}
