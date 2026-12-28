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

//go:build darwin

package vfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

const (
	sandboxExecPath    = "/usr/bin/sandbox-exec"
	darwinCallTokenEnv = "TAKT_SANDBOX_TOKEN"
	darwinProcStatZomb = 5
)

// Seatbelt backend name, invocation and the process sysctls its supervisor reads.
const (
	seatbeltBackend    = "seatbelt"
	seatbeltProfile    = "sandbox.sb"
	sandboxExecProfile = "-f"
	sysctlProcUID      = "kern.proc.uid"
	sysctlProcArgs     = "kern.procargs2"
)

// SBPL fragments of the Seatbelt profile and of the secret-name regexes.
const (
	sbplRequireNotSubpathFmt = "(require-not (subpath %s))"
	sbplStagedReadDenyFmt    = "(deny file-read-data (require-all (subpath %s) %s))\n"
	sbplSubpathLineFmt       = "  (subpath %s)\n"
	sbplCloseRule            = ")\n"
	sbplDenyWriteOpen        = "(deny file-write*\n"
	sbplShellTreeDenyFmt     = "(deny file-read-data file-write* (require-all (subpath %s) (require-not (subpath %s)) (require-not (subpath %s))))\n"
	sbplPathDenyFmt          = "(deny file-read* file-write* (subpath %s))\n"
	sbplRegexFmt             = `(regex #"%s%s)%s$")`
	sbplRequireAllNotFmt     = "(require-all %s (require-not %s))"
	sbplRequireAnyFmt        = "(require-any %s %s)"
	sbplFilesOnlyFmt         = "(require-all (require-not (vnode-type DIRECTORY)) %s)"
	sbplRequireAllLineFmt    = "  (require-all %s %s)"
	sbplDenyReadOpen         = "(deny file-read*\n"
	sbplDenyReadToWrite      = "\n)\n(deny file-write*\n"
	sbplDenyClose            = "\n)\n"
	sbplQuoteMark            = `"`
	sbplQuoteEscaped         = `\"`
	sbplBackslash            = `\`
	sbplBackslashEscaped     = `\\`

	globClassChars     = "[]"
	globWildcards      = "*?"
	reQuotedStar       = `\*`
	reAnySegmentChars  = `[^/]*`
	reQuotedQuestion   = `\?`
	reOneSegmentChar   = `[^/]`
	reAnchor           = "^"
	reAnyDirsGroupOpen = "/(.*/)?("
	reAlternation      = "|"
	reSubtree          = "(/.*)?"
)

func execConfined(ctx context.Context, _ string, p SandboxPolicy, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if _, err := os.Stat(sandboxExecPath); err != nil {
		return ShellNotAdmitted, notLaunched(fmt.Errorf(texts.VFSWrapDetailCauseFmt, ErrSandboxUnavailable, sandboxExecPath, err))
	}
	profile, err := buildSeatbeltProfile(p)
	if err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	profilePath := filepath.Join(filepath.Dir(p.ConfirmPath), seatbeltProfile)
	if err := os.WriteFile(profilePath, []byte(profile), shellFileMode); err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	defer func() { _ = os.Remove(profilePath) }()

	token := newDarwinCallToken()
	env := envWithEntry(p.Env, darwinCallTokenEnv, token)

	// Wrap the bash shell under Seatbelt so bash itself and all descendants
	// inherit the immutable kernel profile.
	cmd := exec.CommandContext(ctx, sandboxExecPath, sandboxExecProfile, profilePath, bashPath, bashCommandFlag, p.Command)
	cmd.Dir = p.Cwd
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return superviseProcessGroup(ctx, cmd, p.ConfirmPath, token)
}

func newDarwinCallToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func superviseProcessGroup(ctx context.Context, cmd *exec.Cmd, confirmPath, token string) (int, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 200 * time.Millisecond

	startFloor := time.Now().Add(-time.Second)
	if err := cmd.Start(); err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}

	pgid := cmd.Process.Pid
	var trackedMu sync.Mutex
	tracked := map[int]bool{pgid: true}
	stopTrack := make(chan struct{})
	trackDone := make(chan struct{})
	var trackFailed atomic.Bool
	go trackDarwinForks(pgid, &trackedMu, tracked, &trackFailed, stopTrack, trackDone)

	waitErr := cmd.Wait()
	close(stopTrack)
	<-trackDone

	if waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay) && ctx.Err() == nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			_ = reapDarwinCallProcesses(pgid, token, filepath.Dir(confirmPath), startFloor, &trackedMu, tracked)
			return ShellNotAdmitted, waitErr
		}
	}

	status := exitStatusOfProcessState(cmd.ProcessState)
	if ctx.Err() != nil && status == 0 {
		status = 130
	}

	// Verify termination of both the process group and any detached setsid
	// descendants (even if they closed all inherited file descriptors) via
	// kernel process-table and procargs inspection before writing ConfirmPath.
	if !reapDarwinCallProcesses(pgid, token, filepath.Dir(confirmPath), startFloor, &trackedMu, tracked) {
		return ShellEscapedDescendants, nil
	}
	// Without complete fork tracking, a re-exec'd detached child that dropped
	// the call token can be invisible to the sweep: refuse confirmation.
	if trackFailed.Load() {
		return ShellEscapedDescendants, nil
	}

	if err := os.WriteFile(confirmPath, []byte(strconv.Itoa(status)), shellFileMode); err != nil {
		return ShellNotAdmitted, err
	}
	return status, nil
}

// adoptLineage marks in tracked every process of procs, other than skipPID,
// that sits in the call's process group pgid or descends from a tracked
// process, repeating until none more join. It returns the newly tracked pids
// in discovery order.
func adoptLineage(procs []unix.KinfoProc, pgid, skipPID int, tracked map[int]bool) (adopted []int) {
	for changed := true; changed; {
		changed = false
		for i := range procs {
			pid := int(procs[i].Proc.P_pid)
			ppid := int(procs[i].Eproc.Ppid)
			pg := int(procs[i].Eproc.Pgid)
			if pid > 0 && pid != skipPID && !tracked[pid] && (pg == pgid || tracked[ppid]) {
				tracked[pid] = true
				adopted = append(adopted, pid)
				changed = true
			}
		}
	}
	return adopted
}

// trackDarwinForks follows the call's process lineage through kqueue fork
// events. Any failure that could hide a descendant sets failed, which makes
// the supervisor refuse confirmation instead of trusting partial tracking.
func trackDarwinForks(rootPID int, mu *sync.Mutex, tracked map[int]bool, failed *atomic.Bool, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	kq, err := unix.Kqueue()
	if err != nil {
		failed.Store(true)
		return
	}
	defer func() { _ = unix.Close(kq) }()

	watched := make(map[int]bool)
	watchPID := func(pid int) {
		if pid <= 0 || watched[pid] {
			return
		}
		var ev unix.Kevent_t
		unix.SetKevent(&ev, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_CLEAR)
		ev.Fflags = unix.NOTE_FORK | unix.NOTE_EXIT
		_, kerr := unix.Kevent(kq, []unix.Kevent_t{ev}, nil, nil)
		switch {
		case kerr == nil:
			watched[pid] = true
		case errors.Is(kerr, syscall.ESRCH):
			// Already exited; its group members remain visible to the sweep.
		default:
			failed.Store(true)
		}
	}

	uid := os.Getuid()
	scan := func() {
		procs, perr := unix.SysctlKinfoProcSlice(sysctlProcUID, uid)
		if perr != nil {
			failed.Store(true)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, pid := range adoptLineage(procs, rootPID, 0, tracked) {
			watchPID(pid)
		}
	}
	watchPID(rootPID)
	// Forks that happened between Start and registration emit no event.
	scan()

	events := make([]unix.Kevent_t, 16)
	timeout := unix.Timespec{Nsec: int64(50 * time.Millisecond)}
	for {
		select {
		case <-stop:
			return
		default:
		}
		n, kerr := unix.Kevent(kq, nil, events, &timeout)
		if kerr != nil {
			if errors.Is(kerr, syscall.EINTR) {
				continue
			}
			failed.Store(true)
			return
		}
		if n <= 0 {
			continue
		}
		scan()
	}
}

// darwinCallCensus recognizes the processes of one call in the process table.
type darwinCallCensus struct {
	selfPID     int
	startFloor  time.Time
	token       string
	tokenMarker []byte
	callDir     []byte
}

func newDarwinCallCensus(token, callDir string, startFloor time.Time) darwinCallCensus {
	c := darwinCallCensus{
		selfPID:     os.Getpid(),
		startFloor:  startFloor,
		token:       token,
		tokenMarker: []byte(darwinCallTokenEnv + model.EnvAssign + token),
	}
	if canonCall, err := canonicalPathInRoot(model.Empty, callDir); err == nil && canonCall != model.Empty {
		c.callDir = []byte(canonCall)
	}
	return c
}

// inspectUntracked decides whether a process that started since the call began
// belongs to it. A call token proves membership; a reference to the call
// directory only suggests it.
func (c darwinCallCensus) inspectUntracked(p *unix.KinfoProc) (member, unverified bool) {
	pid := int(p.Proc.P_pid)
	started := time.Unix(p.Proc.P_starttime.Sec, int64(p.Proc.P_starttime.Usec)*1000)
	if started.Before(c.startFloor) {
		return false, false
	}
	raw, err := unix.SysctlRaw(sysctlProcArgs, pid)
	if err != nil {
		// A process that cannot be inspected might belong to the call;
		// it is not ours to kill, so it only withholds confirmation.
		return false, !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}
	switch {
	case c.token != model.Empty && bytes.Contains(raw, c.tokenMarker):
		// The call token proves membership: the process is ours to kill.
		return true, false
	case len(c.callDir) > 0 && bytes.Contains(raw, c.callDir):
		// A reference to the call directory suggests, but does not
		// prove, membership: withhold confirmation without a signal.
		return false, true
	}
	return false, false
}

// livePIDs returns the live processes of the call, marking token-proven ones
// tracked, and whether any other process might still belong to it.
func (c darwinCallCensus) livePIDs(procs []unix.KinfoProc, tracked map[int]bool) (live []int, unverified bool) {
	for j := range procs {
		p := &procs[j]
		pid := int(p.Proc.P_pid)
		if pid <= 0 || pid == c.selfPID || p.Proc.P_stat == darwinProcStatZomb {
			continue
		}
		if tracked[pid] {
			live = append(live, pid)
			continue
		}
		member, maybe := c.inspectUntracked(p)
		if member {
			tracked[pid] = true
			live = append(live, pid)
		}
		unverified = unverified || maybe
	}
	return live, unverified
}

func reapDarwinCallProcesses(pgid int, token, callDir string, startFloor time.Time, mu *sync.Mutex, tracked map[int]bool) bool {
	uid := os.Getuid()
	census := newDarwinCallCensus(token, callDir, startFloor)

	for i := 0; i < descendantSweepCount; i++ {
		if !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
		procs, err := unix.SysctlKinfoProcSlice(sysctlProcUID, uid)
		if err != nil {
			time.Sleep(descendantSweepInterval)
			continue
		}

		mu.Lock()
		adoptLineage(procs, pgid, census.selfPID, tracked)
		live, unverified := census.livePIDs(procs, tracked)
		mu.Unlock()

		if len(live) == 0 && !unverified && errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
			return true
		}
		for _, pid := range live {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(descendantSweepInterval)
	}
	return false
}

// seatbeltBaseRules opens the profile: everything is allowed except job
// creation and writes, and the write allow-list begins with the devices a
// shell needs. buildSeatbeltProfile closes the allow-list after its paths.
const seatbeltBaseRules = `(version 1)
(allow default)
(deny job-creation)
(deny file-write*)
(allow file-write*
  (literal "/dev/null")
  (literal "/dev/zero")
  (literal "/dev/tty")
  (literal "/dev/dtracehelper")
  (subpath "/dev/fd")
`

// seatbeltDenyPaths splits the policy's denied paths into the deduplicated
// denied paths, in policy order, and the shell trees that the call and its
// scratch sit inside.
func seatbeltDenyPaths(denyPaths []string, canonCall, canonScratch string) (denySet map[string]bool, denied, shells []string) {
	denySet = make(map[string]bool, len(denyPaths))
	for _, raw := range denyPaths {
		canon, cerr := canonicalPathInRoot(model.Empty, raw)
		if cerr != nil {
			canon = filepath.Clean(raw)
		}
		if pathUnder(canonCall, canon) && pathUnder(canonScratch, canon) {
			shells = append(shells, canon)
			continue
		}
		if !denySet[canon] {
			denySet[canon] = true
			denied = append(denied, canon)
		}
	}
	return denySet, denied, shells
}

// seatbeltWritablePaths returns the declared writable paths, deduplicated,
// that are free of denied paths.
func seatbeltWritablePaths(writablePaths []string, denySet map[string]bool) []string {
	var allowed []string
	for _, rwPath := range writablePaths {
		canonRW, cerr := canonicalPathInRoot(model.Empty, rwPath)
		if cerr != nil || canonRW == model.Empty {
			continue
		}
		if isDeniedPath(canonRW, denySet) || hasDeniedDescendant(canonRW, denySet) {
			continue
		}
		if !slices.Contains(allowed, canonRW) {
			allowed = append(allowed, canonRW)
		}
	}
	return allowed
}

// seatbeltStagedReadDeny returns the rule that withholds the workspace from a
// staged shell, which reads it through its view, as under Landlock: only the
// view's links into it (.git and linked trees) stay readable. Metadata stays
// readable, as Landlock leaves stat, so path resolution through the workspace
// still works. The exemptions sit inside the one deny, as require-not filters,
// so no rule order decides them.
func seatbeltStagedReadDeny(canonWS, canonScratch, canonStage string, readOnlyPaths []string) string {
	var exempt []string
	for _, raw := range append([]string{canonScratch, canonStage}, readOnlyPaths...) {
		canon, cerr := canonicalPathInRoot(model.Empty, raw)
		if cerr != nil || !strings.HasPrefix(canon, canonWS+model.Slash) {
			continue
		}
		if rule := fmt.Sprintf(sbplRequireNotSubpathFmt, sbplQuote(canon)); !slices.Contains(exempt, rule) {
			exempt = append(exempt, rule)
		}
	}
	return fmt.Sprintf(sbplStagedReadDenyFmt, sbplQuote(canonWS), strings.Join(exempt, model.Space))
}

func buildSeatbeltProfile(p SandboxPolicy) (string, error) {
	canonWS, canonScratch, canonCall, err := canonicalPolicyRoots(p)
	if err != nil {
		return model.Empty, err
	}
	denySet, denied, shells := seatbeltDenyPaths(p.DenyReadPaths, canonCall, canonScratch)
	allowedWrite := seatbeltWritablePaths(p.WritablePaths, denySet)
	var canonStage string
	if p.Mode == SandboxModeStaged && p.StageDir != model.Empty {
		if canonStage, err = canonicalPathInRoot(model.Empty, p.StageDir); err != nil {
			return model.Empty, err
		}
	}
	writable := append([]string{canonScratch}, allowedWrite...)
	if canonStage != model.Empty {
		writable = append(writable, canonStage)
	}

	var b strings.Builder
	b.WriteString(seatbeltBaseRules)
	for _, w := range writable {
		fmt.Fprintf(&b, sbplSubpathLineFmt, sbplQuote(w))
	}
	b.WriteString(sbplCloseRule)

	// Deny .git writes after all allows so both physical and staged .git symlinks stay read-only.
	b.WriteString(sbplDenyWriteOpen)
	fmt.Fprintf(&b, sbplSubpathLineFmt, sbplQuote(filepath.Join(canonWS, gitDirName)))
	if canonStage != model.Empty {
		fmt.Fprintf(&b, sbplSubpathLineFmt, sbplQuote(filepath.Join(canonStage, gitDirName)))
	}
	b.WriteString(sbplCloseRule)

	if p.Mode == SandboxModeStaged {
		b.WriteString(seatbeltStagedReadDeny(canonWS, canonScratch, canonStage, p.ReadOnlyPaths))
	}

	// A sibling may start after the profile is installed. Exempt only this
	// call (view and isolated home) and its persistent scratch, never a
	// shared parent such as unbound/sessions.
	// Leave ancestor metadata visible for path resolution (e.g. git status).
	for _, tree := range shells {
		fmt.Fprintf(&b, sbplShellTreeDenyFmt,
			sbplQuote(tree), sbplQuote(canonCall), sbplQuote(canonScratch))
	}
	for _, path := range denied {
		fmt.Fprintf(&b, sbplPathDenyFmt, sbplQuote(path))
	}
	secretRules, err := seatbeltSecretNameRules(p.SecretGlobRoots, writable)
	if err != nil {
		return model.Empty, err
	}
	b.WriteString(secretRules)
	return b.String(), nil
}

func seatbeltRuleCategories() (trees, literals, names, templates []string, err error) {
	for _, rule := range model.SensitivePathRules() {
		glob, tree := strings.CutSuffix(rule.Glob, model.GlobDescendants)
		if strings.ContainsAny(glob, globClassChars) {
			return nil, nil, nil, nil, fmt.Errorf(texts.VFSSecretGlobUnsupportedFmt, glob)
		}
		// Seatbelt SBPL has no recursive glob filter; regex is its only arbitrary-depth path matcher.
		re := regexp.QuoteMeta(glob)
		re = strings.ReplaceAll(re, reQuotedStar, reAnySegmentChars)
		re = strings.ReplaceAll(re, reQuotedQuestion, reOneSegmentChar)
		switch {
		case tree:
			trees = append(trees, re)
		case rule.Exempt:
			templates = append(templates, re)
		case !strings.ContainsAny(glob, globWildcards):
			literals = append(literals, re)
		default:
			names = append(names, re)
		}
	}
	return trees, literals, names, templates, nil
}

// seatbeltSecretNameRules protects credential stores and files at any depth.
// Template exemptions apply only to filename globs. The rule protects existing
// user files, so it excludes the writable roots: what the command creates
// there is its own, as under Landlock, whose grants carry no name patterns.
func seatbeltSecretNameRules(roots, writable []string) (string, error) {
	if len(roots) == 0 {
		return model.Empty, nil
	}
	trees, literals, names, templates, err := seatbeltRuleCategories()
	if err != nil {
		return model.Empty, err
	}
	var notWritable []string
	for _, w := range writable {
		notWritable = append(notWritable, fmt.Sprintf(sbplRequireNotSubpathFmt, sbplQuote(w)))
	}
	var rules []string
	for _, root := range roots {
		canon, cerr := canonicalPathInRoot(model.Empty, root)
		if cerr != nil || canon == model.Empty {
			canon = filepath.Clean(root)
		}
		if strings.ContainsAny(canon, sbplQuoteMark) {
			return model.Empty, fmt.Errorf(texts.VFSSecretRootInexpressibleFmt, canon)
		}
		prefix := reAnchor + regexp.QuoteMeta(strings.TrimSuffix(canon, model.Slash)) + reAnyDirsGroupOpen
		match := func(patterns []string, suffix string) string {
			return fmt.Sprintf(sbplRegexFmt, prefix, strings.Join(patterns, reAlternation), suffix)
		}
		nameClause := match(names, model.Empty)
		if len(templates) > 0 {
			nameClause = fmt.Sprintf(sbplRequireAllNotFmt, nameClause, match(templates, model.Empty))
		}
		fileClause := nameClause
		if len(literals) > 0 {
			fileClause = fmt.Sprintf(sbplRequireAnyFmt, match(literals, model.Empty), nameClause)
		}
		files := fmt.Sprintf(sbplFilesOnlyFmt, fileClause)
		target := files
		if len(trees) > 0 {
			target = fmt.Sprintf(sbplRequireAnyFmt, match(trees, reSubtree), files)
		}
		rules = append(rules, fmt.Sprintf(sbplRequireAllLineFmt, target, strings.Join(notWritable, model.Space)))
	}
	body := strings.Join(rules, model.Newline)
	return sbplDenyReadOpen + body + sbplDenyReadToWrite + body + sbplDenyClose, nil
}

func sbplQuote(s string) string {
	escaped := strings.ReplaceAll(s, sbplBackslash, sbplBackslashEscaped)
	escaped = strings.ReplaceAll(escaped, sbplQuoteMark, sbplQuoteEscaped)
	return sbplQuoteMark + escaped + sbplQuoteMark
}

func syncWorkspaceView(rootDir, stageDir, baseDir string, excludes map[string]bool, scope []string, overlay map[string][]byte, classifier sensitiveClassifier) (viewBaseline, error) {
	return syncViewTree(rootDir, stageDir, baseDir, excludes, scope, overlay, classifier, copyAPFSOrFallback)
}

func copyAPFSOrFallback(src, dst, baseDst string, mode fs.FileMode, modTime time.Time) (uint32, bool, error) {
	if err := unix.Clonefile(src, dst, 0); err == nil {
		if baseDst != model.Empty {
			if mkErr := os.MkdirAll(filepath.Dir(baseDst), shellDirMode); mkErr != nil {
				return 0, false, mkErr
			}
			if bErr := unix.Clonefile(dst, baseDst, 0); bErr != nil {
				return 0, false, bErr
			}
		}
		return 0, false, nil
	} else if !errors.Is(err, unix.EXDEV) && !errors.Is(err, unix.ENOTSUP) && !errors.Is(err, unix.EOPNOTSUPP) {
		return 0, false, err
	}
	crc, err := copyRegularFile(src, dst, mode, modTime)
	return crc, err == nil, err
}

func statInoCtime(info fs.FileInfo) (uint64, int64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return st.Ino, st.Ctimespec.Nano()
	}
	return 0, info.ModTime().UnixNano()
}

func checkSandbox(_ string) SandboxHealth {
	if _, err := os.Stat(sandboxExecPath); err != nil {
		return SandboxHealth{
			OK:      false,
			Backend: seatbeltBackend,
			Detail:  fmt.Sprintf(texts.SandboxSeatbeltUnavailableFmt, sandboxExecPath, err),
			Remedy:  texts.SandboxSeatbeltRequiredRemedy,
		}
	}
	if err := runSmokeCheck(); err != nil {
		return SandboxHealth{
			OK:      false,
			Backend: seatbeltBackend,
			Detail:  fmt.Sprintf(texts.SandboxSeatbeltSmokeFailedFmt, err),
			Remedy:  texts.SandboxSeatbeltSmokeRemedy,
		}
	}
	return SandboxHealth{
		OK:      true,
		Backend: seatbeltBackend,
		Detail:  texts.SandboxSeatbeltActive,
	}
}
