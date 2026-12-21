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

func execConfined(ctx context.Context, _ string, p SandboxPolicy, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if _, err := os.Stat(sandboxExecPath); err != nil {
		return ShellNotAdmitted, notLaunched(fmt.Errorf("%w: %s: %w", ErrSandboxUnavailable, sandboxExecPath, err))
	}
	profile, err := buildSeatbeltProfile(p)
	if err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	profilePath := filepath.Join(filepath.Dir(p.ConfirmPath), "sandbox.sb")
	if err := os.WriteFile(profilePath, []byte(profile), shellFileMode); err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	defer func() { _ = os.Remove(profilePath) }()

	token, err := newDarwinCallToken()
	if err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	prefix := darwinCallTokenEnv + "="
	env := make([]string, 0, len(p.Env)+1)
	for _, kv := range p.Env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, prefix+token)

	// Wrap the bash shell under Seatbelt so bash itself and all descendants
	// inherit the immutable kernel profile.
	cmd := exec.CommandContext(ctx, sandboxExecPath, "-f", profilePath, "/bin/bash", "-c", p.Command)
	cmd.Dir = p.Cwd
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return superviseProcessGroup(ctx, cmd, p.ConfirmPath, token)
}

func newDarwinCallToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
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
		procs, perr := unix.SysctlKinfoProcSlice("kern.proc.uid", uid)
		if perr != nil {
			failed.Store(true)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		changed := true
		for changed {
			changed = false
			for i := range procs {
				pid := int(procs[i].Proc.P_pid)
				ppid := int(procs[i].Eproc.Ppid)
				pg := int(procs[i].Eproc.Pgid)
				if pid > 0 && !tracked[pid] && (pg == rootPID || tracked[ppid]) {
					tracked[pid] = true
					watchPID(pid)
					changed = true
				}
			}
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

func reapDarwinCallProcesses(pgid int, token, callDir string, startFloor time.Time, mu *sync.Mutex, tracked map[int]bool) bool {
	selfPID := os.Getpid()
	uid := os.Getuid()
	tokenMarker := []byte(darwinCallTokenEnv + "=" + token)
	var callDirBytes []byte
	if canonCall, err := canonicalPathInRoot("", callDir); err == nil && canonCall != "" {
		callDirBytes = []byte(canonCall)
	}

	for i := 0; i < descendantSweepCount; i++ {
		if !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
		procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", uid)
		if err != nil {
			time.Sleep(descendantSweepInterval)
			continue
		}

		mu.Lock()
		changed := true
		for changed {
			changed = false
			for j := range procs {
				pid := int(procs[j].Proc.P_pid)
				ppid := int(procs[j].Eproc.Ppid)
				pg := int(procs[j].Eproc.Pgid)
				if pid > 0 && pid != selfPID && !tracked[pid] && (pg == pgid || tracked[ppid]) {
					tracked[pid] = true
					changed = true
				}
			}
		}
		var live []int
		unverified := false
		for j := range procs {
			p := &procs[j]
			pid := int(p.Proc.P_pid)
			if pid <= 0 || pid == selfPID || p.Proc.P_stat == darwinProcStatZomb {
				continue
			}
			if tracked[pid] {
				live = append(live, pid)
				continue
			}
			started := time.Unix(p.Proc.P_starttime.Sec, int64(p.Proc.P_starttime.Usec)*1000)
			if started.Before(startFloor) {
				continue
			}
			raw, rerr := unix.SysctlRaw("kern.procargs2", pid)
			if rerr != nil {
				// A process that cannot be inspected might belong to the call;
				// it is not ours to kill, so it only withholds confirmation.
				if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
					unverified = true
				}
				continue
			}
			switch {
			case token != "" && bytes.Contains(raw, tokenMarker):
				// The call token proves membership: the process is ours to kill.
				tracked[pid] = true
				live = append(live, pid)
			case len(callDirBytes) > 0 && bytes.Contains(raw, callDirBytes):
				// A reference to the call directory suggests, but does not
				// prove, membership: withhold confirmation without a signal.
				unverified = true
			}
		}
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

func buildSeatbeltProfile(p SandboxPolicy) (string, error) {
	canonWS, err := canonicalPathInRoot("", p.WorkspaceRoot)
	if err != nil {
		return "", err
	}
	canonScratch, err := canonicalPathInRoot("", p.ScratchDir)
	if err != nil {
		return "", err
	}
	canonCall, err := canonicalPathInRoot("", filepath.Dir(p.ConfirmPath))
	if err != nil {
		return "", err
	}
	var shells []string
	var denied []string
	denySet := make(map[string]bool, len(p.DenyReadPaths))
	for _, raw := range p.DenyReadPaths {
		canon, cerr := canonicalPathInRoot("", raw)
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

	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n(deny job-creation)\n(deny file-write*)\n")
	b.WriteString("(allow file-write*\n")
	b.WriteString("  (literal \"/dev/null\")\n")
	b.WriteString("  (literal \"/dev/zero\")\n")
	b.WriteString("  (literal \"/dev/tty\")\n")
	b.WriteString("  (literal \"/dev/dtracehelper\")\n")
	b.WriteString("  (subpath \"/dev/fd\")\n")
	fmt.Fprintf(&b, "  (subpath %s)\n", sbplQuote(canonScratch))
	var allowedWrite []string
	for _, rwPath := range p.WritablePaths {
		canonRW, cerr := canonicalPathInRoot("", rwPath)
		if cerr != nil || canonRW == "" {
			continue
		}
		if isDarwinDenied(canonRW, denySet) || hasDarwinDeniedDescendant(canonRW, denySet) {
			continue
		}
		if !slices.Contains(allowedWrite, canonRW) {
			allowedWrite = append(allowedWrite, canonRW)
			fmt.Fprintf(&b, "  (subpath %s)\n", sbplQuote(canonRW))
		}
	}
	var canonStage string
	if p.Mode == SandboxModeStaged && p.StageDir != "" {
		if canonStage, err = canonicalPathInRoot("", p.StageDir); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "  (subpath %s)\n", sbplQuote(canonStage))
	}
	b.WriteString(")\n")

	// Deny .git writes after all allows so both physical and staged .git symlinks stay read-only.
	b.WriteString("(deny file-write*\n")
	fmt.Fprintf(&b, "  (subpath %s)\n", sbplQuote(filepath.Join(canonWS, ".git")))
	if canonStage != "" {
		fmt.Fprintf(&b, "  (subpath %s)\n", sbplQuote(filepath.Join(canonStage, ".git")))
	}
	b.WriteString(")\n")

	// A staged shell reads the workspace through its view, as under Landlock:
	// only the view's links into it (.git and linked trees) stay readable.
	// Metadata stays readable, as Landlock leaves stat, so path resolution
	// through the workspace still works. The exemptions sit inside the one
	// deny, as require-not filters, so no rule order decides them.
	if p.Mode == SandboxModeStaged {
		var exempt []string
		for _, raw := range append([]string{canonScratch, canonStage}, p.ReadOnlyPaths...) {
			canon, cerr := canonicalPathInRoot("", raw)
			if cerr != nil || !strings.HasPrefix(canon, canonWS+"/") {
				continue
			}
			if rule := fmt.Sprintf("(require-not (subpath %s))", sbplQuote(canon)); !slices.Contains(exempt, rule) {
				exempt = append(exempt, rule)
			}
		}
		fmt.Fprintf(&b, "(deny file-read-data (require-all (subpath %s) %s))\n", sbplQuote(canonWS), strings.Join(exempt, " "))
	}

	// A sibling may start after the profile is installed. Exempt only this
	// call (view and isolated home) and its persistent scratch, never a
	// shared parent such as unbound/sessions.
	// Leave ancestor metadata visible for path resolution (e.g. git status).
	for _, tree := range shells {
		fmt.Fprintf(&b, "(deny file-read-data file-write* (require-all (subpath %s) (require-not (subpath %s)) (require-not (subpath %s))))\n",
			sbplQuote(tree), sbplQuote(canonCall), sbplQuote(canonScratch))
	}
	for _, path := range denied {
		fmt.Fprintf(&b, "(deny file-read* file-write* (subpath %s))\n", sbplQuote(path))
	}
	writable := append([]string{canonScratch}, allowedWrite...)
	if canonStage != "" {
		writable = append(writable, canonStage)
	}
	secretRules, err := seatbeltSecretNameRules(p.SecretGlobRoots, writable)
	if err != nil {
		return "", err
	}
	b.WriteString(secretRules)
	return b.String(), nil
}

func seatbeltRuleCategories() (trees, literals, names, templates []string, err error) {
	for _, rule := range model.SensitivePathRules() {
		glob, tree := strings.CutSuffix(rule.Glob, "/**")
		if strings.ContainsAny(glob, "[]") {
			return nil, nil, nil, nil, fmt.Errorf("vfs: unsupported secret glob %q", glob)
		}
		// Seatbelt SBPL has no recursive glob filter; regex is its only arbitrary-depth path matcher.
		re := regexp.QuoteMeta(glob)
		re = strings.ReplaceAll(re, `\*`, `[^/]*`)
		re = strings.ReplaceAll(re, `\?`, `[^/]`)
		switch {
		case tree:
			trees = append(trees, re)
		case rule.Exempt:
			templates = append(templates, re)
		case !strings.ContainsAny(glob, "*?"):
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
		return "", nil
	}
	trees, literals, names, templates, err := seatbeltRuleCategories()
	if err != nil {
		return "", err
	}
	var notWritable []string
	for _, w := range writable {
		notWritable = append(notWritable, fmt.Sprintf("(require-not (subpath %s))", sbplQuote(w)))
	}
	var rules []string
	for _, root := range roots {
		canon, cerr := canonicalPathInRoot("", root)
		if cerr != nil || canon == "" {
			canon = filepath.Clean(root)
		}
		if strings.ContainsAny(canon, `"`) {
			return "", fmt.Errorf("vfs: secret name root %q cannot be expressed in a Seatbelt profile", canon)
		}
		prefix := "^" + regexp.QuoteMeta(strings.TrimSuffix(canon, "/")) + "/(.*/)?("
		match := func(patterns []string, suffix string) string {
			return fmt.Sprintf(`(regex #"%s%s)%s$")`, prefix, strings.Join(patterns, "|"), suffix)
		}
		nameClause := match(names, "")
		if len(templates) > 0 {
			nameClause = fmt.Sprintf("(require-all %s (require-not %s))", nameClause, match(templates, ""))
		}
		fileClause := nameClause
		if len(literals) > 0 {
			fileClause = fmt.Sprintf("(require-any %s %s)", match(literals, ""), nameClause)
		}
		files := fmt.Sprintf("(require-all (require-not (vnode-type DIRECTORY)) %s)", fileClause)
		target := files
		if len(trees) > 0 {
			target = fmt.Sprintf("(require-any %s %s)", match(trees, "(/.*)?"), files)
		}
		rules = append(rules, fmt.Sprintf("  (require-all %s %s)", target, strings.Join(notWritable, " ")))
	}
	body := strings.Join(rules, "\n")
	return "(deny file-read*\n" + body + "\n)\n(deny file-write*\n" + body + "\n)\n", nil
}

func isDarwinDenied(p string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(p, d) {
			return true
		}
	}
	return false
}

func hasDarwinDeniedDescendant(dir string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(d, dir) {
			return true
		}
	}
	return false
}

func sbplQuote(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func syncWorkspaceView(rootDir, stageDir, baseDir string, excludes map[string]bool, scope []string, overlay map[string][]byte, classifier sensitiveClassifier) (viewBaseline, error) {
	return syncViewTree(rootDir, stageDir, baseDir, excludes, scope, overlay, classifier, copyAPFSOrFallback)
}

func copyAPFSOrFallback(src, dst, baseDst string, mode fs.FileMode, modTime time.Time) (uint32, bool, error) {
	if err := unix.Clonefile(src, dst, 0); err == nil {
		if baseDst != "" {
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
			Backend: "seatbelt",
			Detail:  fmt.Sprintf(texts.SandboxSeatbeltUnavailableFmt, sandboxExecPath, err),
			Remedy:  texts.SandboxSeatbeltRequiredRemedy,
		}
	}
	if err := runSmokeCheck(); err != nil {
		return SandboxHealth{
			OK:      false,
			Backend: "seatbelt",
			Detail:  fmt.Sprintf(texts.SandboxSeatbeltSmokeFailedFmt, err),
			Remedy:  texts.SandboxSeatbeltSmokeRemedy,
		}
	}
	return SandboxHealth{
		OK:      true,
		Backend: "seatbelt",
		Detail:  texts.SandboxSeatbeltActive,
	}
}
