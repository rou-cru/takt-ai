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

//go:build linux

package vfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/landlock-lsm/go-landlock/landlock"
	ll "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"golang.org/x/sys/unix"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

const (
	minLandlockABI  = 3
	landlockPlanEnv = "TAKT_VFS_LANDLOCK_PLAN"
)

type landlockPlan struct {
	Cwd         string   `json:"cwd"`
	Command     string   `json:"command"`
	Env         []string `json:"env"`
	RODirs      []string `json:"ro_dirs,omitempty"`
	ROFiles     []string `json:"ro_files,omitempty"`
	ReadDirOnly []string `json:"read_dir_only,omitempty"`
	RWDirs      []string `json:"rw_dirs,omitempty"`
	RWFiles     []string `json:"rw_files,omitempty"`
}

func init() {
	planPath := os.Getenv(landlockPlanEnv)
	if planPath == "" {
		return
	}
	if len(os.Args) < 5 || os.Args[1] != "vfs" || os.Args[2] != "exec" || os.Args[3] != "--landlock-plan" || os.Args[4] != planPath {
		return
	}
	_ = os.Unsetenv(landlockPlanEnv)
	os.Exit(runLandlockChild(planPath))
}

func runLandlockChild(planPath string) int {
	unix.CloseOnExec(3)
	return runLandlockChildWith(
		planPath,
		os.NewFile(3, "ctrl"),
		func() error { return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) },
		func(plan landlockPlan) error { return landlock.V3.RestrictPaths(landlockRules(plan)...) },
	)
}

func runLandlockChildWith(
	planPath string,
	ctrl io.WriteCloser,
	enableSubreaper func() error,
	restrict func(landlockPlan) error,
) int {
	failSetup := func(err error) int {
		if ctrl != nil {
			_, _ = io.WriteString(ctrl, "setup:"+err.Error())
			_ = ctrl.Close()
		}
		return ShellNotAdmitted
	}

	if err := enableSubreaper(); err != nil {
		return failSetup(fmt.Errorf("subreaper: %w", err))
	}
	data, err := os.ReadFile(planPath)
	if err != nil {
		return failSetup(err)
	}
	var plan landlockPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		return failSetup(err)
	}
	if info, serr := os.Stat(plan.Cwd); serr != nil || !info.IsDir() {
		if serr == nil {
			serr = fmt.Errorf("%w: cwd %q is not a directory", ErrInvalidPath, plan.Cwd)
		}
		return failSetup(serr)
	}
	if err := restrict(plan); err != nil {
		return failSetup(fmt.Errorf("landlock restrict: %w", err))
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	var procMu sync.Mutex
	var bashPID int
	canceled := false
	stopSig := make(chan struct{})
	sigDone := make(chan struct{})
	go func() {
		defer close(sigDone)
		for {
			select {
			case <-sigCh:
				procMu.Lock()
				canceled = true
				pid := bashPID
				procMu.Unlock()
				if pid > 0 {
					_ = unix.Kill(-pid, unix.SIGKILL)
				}
			case <-stopSig:
				return
			}
		}
	}()
	cleanupSig := func() {
		signal.Stop(sigCh)
		close(stopSig)
		<-sigDone
	}

	bashPath := "/bin/bash"
	if resolved, lookErr := exec.LookPath("bash"); lookErr == nil {
		bashPath = resolved
	}
	bash := exec.Command(bashPath, "-c", plan.Command)
	bash.Dir = plan.Cwd
	bash.Env = plan.Env
	bash.Stdin = os.Stdin
	bash.Stdout = os.Stdout
	bash.Stderr = os.Stderr
	bash.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	procMu.Lock()
	if canceled {
		procMu.Unlock()
		cleanupSig()
		if ctrl != nil {
			_, _ = io.WriteString(ctrl, "done:130")
			_ = ctrl.Close()
		}
		return 130
	}
	startErr := bash.Start()
	if startErr == nil && bash.Process != nil {
		bashPID = bash.Process.Pid
	}
	killAfterStart := canceled
	procMu.Unlock()
	if startErr != nil {
		cleanupSig()
		return failSetup(startErr)
	}
	if killAfterStart && bashPID > 0 {
		_ = unix.Kill(-bashPID, unix.SIGKILL)
	}

	_ = bash.Wait()
	cleanupSig()
	status := exitStatusOfProcessState(bash.ProcessState)
	if !reapAndKillDescendants(bashPID) {
		if ctrl != nil {
			_, _ = io.WriteString(ctrl, "escaped")
			_ = ctrl.Close()
		}
		return ShellEscapedDescendants
	}
	if ctrl != nil {
		_, _ = io.WriteString(ctrl, "done:"+strconv.Itoa(status))
		_ = ctrl.Close()
	}
	return status
}

func reapAndKillDescendants(leadPID int) bool {
	if leadPID > 0 {
		_ = unix.Kill(-leadPID, unix.SIGKILL)
	}
	selfPID := os.Getpid()
	for i := 0; i < descendantSweepCount; i++ {
		if pids, err := listDescendantPIDs(selfPID); err == nil {
			for _, pid := range pids {
				_ = unix.Kill(-pid, unix.SIGKILL)
				_ = unix.Kill(pid, unix.SIGKILL)
			}
		}
		for {
			var ws unix.WaitStatus
			wpid, err := unix.Wait4(-1, &ws, unix.WNOHANG, nil)
			if errors.Is(err, unix.ECHILD) {
				return true
			}
			if wpid <= 0 || err != nil {
				break
			}
		}
		time.Sleep(descendantSweepInterval)
	}
	for {
		var ws unix.WaitStatus
		wpid, err := unix.Wait4(-1, &ws, unix.WNOHANG, nil)
		if errors.Is(err, unix.ECHILD) {
			return true
		}
		if wpid <= 0 || err != nil {
			return false
		}
	}
}

func listDescendantPIDs(rootPID int) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	children := make(map[int][]int)
	for _, entry := range entries {
		pid, perr := strconv.Atoi(entry.Name())
		if perr != nil || pid <= 0 {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if rerr != nil {
			continue
		}
		idx := bytes.LastIndexByte(data, ')')
		if idx < 0 || idx+2 >= len(data) {
			continue
		}
		fields := strings.Fields(string(data[idx+2:]))
		if len(fields) < 2 || fields[0] == "Z" {
			continue
		}
		if ppid, cerr := strconv.Atoi(fields[1]); cerr == nil && ppid > 0 {
			children[ppid] = append(children[ppid], pid)
		}
	}
	var out []int
	seen := map[int]bool{rootPID: true}
	queue := append([]int(nil), children[rootPID]...)
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		out = append(out, pid)
		queue = append(queue, children[pid]...)
	}
	return out, nil
}

// readControlMessage starts reading the helper's control pipe to EOF and
// returns a waiter. The waiter reports complete=false, closing r, when EOF
// does not arrive within the deadline, so a partial message is never trusted.
func readControlMessage(r *os.File) func(time.Duration) (string, bool) {
	ch := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(r, 4096))
		ch <- strings.TrimSpace(string(b))
	}()
	return func(deadline time.Duration) (string, bool) {
		timer := time.NewTimer(deadline)
		defer timer.Stop()
		select {
		case msg := <-ch:
			return msg, true
		case <-timer.C:
			_ = r.Close()
			<-ch
			return "", false
		}
	}
}

func parseDoneControlMessage(msg string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(msg), "done:")
	if !ok || rest == "" {
		return 0, false
	}
	code, err := strconv.Atoi(rest)
	if err != nil {
		return 0, false
	}
	return code, true
}

func execConfined(ctx context.Context, _ string, p SandboxPolicy, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if _, err := probeLandlockABI(); err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	plan, err := buildLandlockPlan(p)
	if err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	planBytes, err := json.Marshal(plan)
	if err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	planPath := filepath.Join(filepath.Dir(p.ConfirmPath), "landlock-plan.json")
	if err := os.WriteFile(planPath, planBytes, shellFileMode); err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	defer func() { _ = os.Remove(planPath) }()

	exe, err := os.Executable()
	if err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	ctrlR, ctrlW, err := os.Pipe()
	if err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	defer func() { _ = ctrlR.Close() }()

	cmd := exec.CommandContext(ctx, exe, "vfs", "exec", "--landlock-plan", planPath)
	prefix := landlockPlanEnv + "="
	env := make([]string, 0, len(p.Env)+1)
	for _, kv := range p.Env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, prefix+planPath)
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.ExtraFiles = []*os.File{ctrlW}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = time.Second

	if err := cmd.Start(); err != nil {
		_ = ctrlW.Close()
		return ShellNotAdmitted, notLaunched(err)
	}
	_ = ctrlW.Close()

	awaitCtrl := readControlMessage(ctrlR)
	waitErr := cmd.Wait()
	msg, complete := awaitCtrl(time.Second)
	if !complete {
		// A disposition without EOF may be partial; termination is unproven.
		return ShellEscapedDescendants, nil
	}
	if strings.HasPrefix(msg, "setup:") {
		return ShellNotAdmitted, notLaunched(fmt.Errorf("%w: %s", ErrSandboxUnavailable, strings.TrimPrefix(msg, "setup:")))
	}
	if msg == "escaped" || errors.Is(waitErr, exec.ErrWaitDelay) {
		return ShellEscapedDescendants, nil
	}
	if waitErr != nil && ctx.Err() == nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			return ShellNotAdmitted, waitErr
		}
	}
	doneStatus, ok := parseDoneControlMessage(msg)
	if !ok {
		return ShellEscapedDescendants, nil
	}
	status := doneStatus
	if ctx.Err() != nil && status == 0 {
		status = 130
	}
	if err := os.WriteFile(p.ConfirmPath, []byte(strconv.Itoa(status)), shellFileMode); err != nil {
		return ShellNotAdmitted, err
	}
	return status, nil
}

func probeLandlockABI() (int, error) {
	abi, err := ll.LandlockGetABIVersion()
	if err != nil || abi < minLandlockABI {
		if err == nil {
			err = fmt.Errorf("ABI v%d < required v%d (Linux kernel >= 6.2 required for truncate confinement)", abi, minLandlockABI)
		}
		return 0, fmt.Errorf("%w: Linux Landlock LSM unavailable: %w", ErrSandboxUnavailable, err)
	}
	return abi, nil
}

func buildLandlockPlan(p SandboxPolicy) (landlockPlan, error) {
	canonWS, err := canonicalPathInRoot("", p.WorkspaceRoot)
	if err != nil {
		return landlockPlan{}, err
	}
	canonScratch, err := canonicalPathInRoot("", p.ScratchDir)
	if err != nil {
		return landlockPlan{}, err
	}
	canonCall, err := canonicalPathInRoot("", filepath.Dir(p.ConfirmPath))
	if err != nil {
		return landlockPlan{}, err
	}
	var shells []string
	denySet := make(map[string]bool, len(p.DenyReadPaths))
	for _, raw := range p.DenyReadPaths {
		if canon, cerr := canonicalPathInRoot("", raw); cerr == nil && canon != "" {
			if pathUnder(canonCall, canon) && pathUnder(canonScratch, canon) {
				shells = append(shells, canon)
				continue
			}
			denySet[canon] = true
		}
	}

	// Every read grant is partitioned the same way: a root inside a denied
	// path is skipped, and a root holding a denied descendant is granted
	// around it, so one protected file never costs its siblings their access.
	var roDirs, roFiles, readDirOnly []string
	grantRead := func(root string, deny map[string]bool) {
		if isDeniedPath(root, deny) {
			return
		}
		// A file root, such as a submodule's .git file, takes a file rule:
		// directory access rights on it would fail the whole ruleset.
		if info, err := os.Stat(root); err == nil && !info.IsDir() {
			roFiles = append(roFiles, root)
			return
		}
		dirs, files, listOnly := allowedReadPaths(root, deny)
		roDirs = append(roDirs, dirs...)
		roFiles = append(roFiles, files...)
		readDirOnly = append(readDirOnly, listOnly...)
	}
	// The workspace and the shared shell cache have their own grants, even
	// when a PATH or toolchain entry is an ancestor of them; a workspace-contained
	// shell cache is excluded from workspace read grants as well.
	wsDeny := maps.Clone(denySet)
	for _, tree := range shells {
		wsDeny[tree] = true
	}
	outside := maps.Clone(wsDeny)
	outside[canonWS] = true
	sysRoots, roots := systemReadRoots(p.Env)
	for _, rawRO := range p.ReadOnlyPaths {
		canonRO, rerr := canonicalPathInRoot("", rawRO)
		if rerr != nil || canonRO == "" {
			continue
		}
		if _, serr := os.Stat(canonRO); serr != nil {
			continue
		}
		if pathUnder(canonRO, canonCall) {
			grantRead(canonRO, denySet)
		} else if pathUnder(canonRO, canonWS) && canonRO != canonWS {
			grantRead(canonRO, wsDeny)
		} else {
			roots = append(roots, canonRO)
		}
	}
	// System roots normally need no scan. If one grants the user's home,
	// partition that grant around secrets in the home, not the entire OS.
	underSystemRoot := func(path string) bool {
		return slices.ContainsFunc(sysRoots, func(sys string) bool { return pathUnder(path, sys) })
	}
	for _, raw := range p.SecretGlobRoots {
		home, err := canonicalPathInRoot("", raw)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return landlockPlan{}, err
		}
		if underSystemRoot(home) && !isDeniedPath(home, outside) {
			classifyExternalTree(home, outside)
		}
	}
	// Classify each external tree before granting it. A second grant for
	// a nested PATH entry must not reopen a denied descendant.
	slices.Sort(roots)
	var covered []string
	for _, root := range roots {
		if root == "/" || isDeniedPath(root, outside) || slices.ContainsFunc(covered, func(parent string) bool { return pathUnder(root, parent) }) {
			continue
		}
		covered = append(covered, root)
		if !underSystemRoot(root) {
			classifyExternalTree(root, outside)
		}
		grantRead(root, outside)
	}
	if p.Mode != SandboxModeStaged {
		grantRead(canonWS, wsDeny)
	}

	rwDirs := []string{canonScratch}
	if p.Mode == SandboxModeStaged && p.StageDir != "" {
		canonStage, serr := canonicalPathInRoot("", p.StageDir)
		if serr != nil {
			return landlockPlan{}, serr
		}
		rwDirs = append(rwDirs, canonStage)
	}
	for _, rawRW := range p.WritablePaths {
		canonRW, cerr := canonicalPathInRoot("", rawRW)
		if cerr != nil || canonRW == "" {
			continue
		}
		if isDeniedPath(canonRW, denySet) || hasDeniedDescendant(canonRW, denySet) {
			continue
		}
		if err := os.MkdirAll(canonRW, shellDirMode); err == nil && !slices.Contains(rwDirs, canonRW) {
			rwDirs = append(rwDirs, canonRW)
		}
	}

	return landlockPlan{
		Cwd:         p.Cwd,
		Command:     p.Command,
		Env:         p.Env,
		RODirs:      roDirs,
		ROFiles:     roFiles,
		ReadDirOnly: readDirOnly,
		RWDirs:      rwDirs,
		RWFiles:     []string{"/dev/null", "/dev/zero", "/dev/tty"},
	}, nil
}

// classifyExternalTree excludes credentials before any enclosing read grant
// can make them accessible. Workspace and session trees have separate grants.
func classifyExternalTree(root string, outside map[string]bool) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		isDir := d != nil && d.IsDir()
		sensitiveTarget := false
		if d != nil && d.Type()&os.ModeSymlink != 0 {
			if target, serr := os.Stat(p); serr == nil && target.IsDir() {
				isDir = true
			}
			if resolved, evalErr := filepath.EvalSymlinks(p); evalErr == nil {
				sensitiveTarget = model.MatchesSensitiveEntry(filepath.ToSlash(resolved), isDir)
			}
		}
		if err != nil || outside[p] || sensitiveTarget || model.MatchesSensitiveEntry(filepath.ToSlash(p), isDir) {
			outside[p] = true
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
}

func landlockRules(plan landlockPlan) []landlock.Rule {
	var rules []landlock.Rule
	if len(plan.RODirs) > 0 {
		rules = append(rules, landlock.RODirs(plan.RODirs...).IgnoreIfMissing())
	}
	if len(plan.ReadDirOnly) > 0 {
		rules = append(rules, landlock.PathAccess(ll.AccessFSReadDir, plan.ReadDirOnly...).IgnoreIfMissing())
	}
	if len(plan.ROFiles) > 0 {
		rules = append(rules, landlock.ROFiles(plan.ROFiles...).IgnoreIfMissing())
	}
	if len(plan.RWDirs) > 0 {
		rules = append(rules, landlock.RWDirs(plan.RWDirs...).WithRefer().IgnoreIfMissing())
	}
	if len(plan.RWFiles) > 0 {
		rules = append(rules, landlock.RWFiles(plan.RWFiles...).IgnoreIfMissing())
	}
	return rules
}

// systemReadRoots returns the canonical, existing base OS trees and the full
// set of system and PATH directories every confined shell may read.
func systemReadRoots(env []string) (sysRoots, out []string) {
	baseDirs := []string{"/bin", "/sbin", "/usr", "/lib", "/lib64", "/lib32", "/etc", "/opt", "/proc", "/sys", "/dev", "/run/systemd/resolve"}
	sysCount := len(baseDirs)
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == "PATH" {
			baseDirs = append(baseDirs, filepath.SplitList(v)...)
		}
	}
	seen := make(map[string]bool)
	for i, raw := range baseDirs {
		if raw == "" {
			continue
		}
		canon, err := canonicalPathInRoot("", raw)
		if err != nil || seen[canon] {
			continue
		}
		if _, err := os.Stat(canon); err != nil {
			continue
		}
		seen[canon] = true
		if i < sysCount {
			sysRoots = append(sysRoots, canon)
		}
		out = append(out, canon)
	}
	return sysRoots, out
}

// allowedReadPaths splits root into readable directories, readable files,
// and ancestor-only listable directories so denied paths stay unreadable.
// A symlink is granted only when it resolves inside root.
func allowedReadPaths(root string, denySet map[string]bool) (roDirs, roFiles, dirListOnly []string) {
	if !hasDeniedDescendant(root, denySet) {
		return []string{root}, nil, nil
	}
	var walk func(dir string)
	walk = func(dir string) {
		dirListOnly = append(dirListOnly, dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			child := filepath.Join(dir, entry.Name())
			if isDeniedPath(child, denySet) {
				continue
			}
			if entry.IsDir() {
				if hasDeniedDescendant(child, denySet) {
					walk(child)
				} else {
					roDirs = append(roDirs, child)
				}
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				// Only grant a verified target. Magic links such as /dev/stderr
				// may stat successfully without resolving to a grantable path.
				canonChild, err := filepath.EvalSymlinks(child)
				if err != nil || !pathUnder(canonChild, root) || isDeniedPath(canonChild, denySet) {
					continue
				}
				info, serr := os.Stat(canonChild)
				if serr != nil {
					continue
				}
				if info.IsDir() {
					if hasDeniedDescendant(canonChild, denySet) {
						continue
					}
					roDirs = append(roDirs, canonChild)
					continue
				}
				roFiles = append(roFiles, canonChild)
				continue
			}
			roFiles = append(roFiles, child)
		}
	}
	walk(root)
	return roDirs, roFiles, dirListOnly
}

func isDeniedPath(p string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(p, d) {
			return true
		}
	}
	return false
}

func hasDeniedDescendant(dir string, denySet map[string]bool) bool {
	for d := range denySet {
		if pathUnder(d, dir) {
			return true
		}
	}
	return false
}

func syncWorkspaceView(rootDir, stageDir, baseDir string, excludes map[string]bool, scope []string, overlay map[string][]byte, classifier sensitiveClassifier) (viewBaseline, error) {
	return syncWorkspaceViewWith(rootDir, stageDir, baseDir, excludes, scope, overlay, classifier, cloneFileFICLONE)
}

func syncWorkspaceViewWith(
	rootDir, stageDir, baseDir string,
	excludes map[string]bool,
	scope []string,
	overlay map[string][]byte,
	classifier sensitiveClassifier,
	cloneFn func(src, dst string, mode fs.FileMode, modTime time.Time) error,
) (viewBaseline, error) {
	reflinkOK := true
	return syncViewTree(rootDir, stageDir, baseDir, excludes, scope, overlay, classifier, func(src, dst, baseDst string, mode fs.FileMode, modTime time.Time) (uint32, bool, error) {
		if reflinkOK {
			err := cloneFn(src, dst, mode, modTime)
			if err == nil {
				if baseDst != "" {
					if mkErr := os.MkdirAll(filepath.Dir(baseDst), shellDirMode); mkErr != nil {
						return 0, false, mkErr
					}
					if bErr := cloneFn(dst, baseDst, mode, modTime); bErr != nil {
						return 0, false, bErr
					}
				}
				return 0, false, nil
			}
			if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
				reflinkOK = false
			}
		}
		crc, err := copyRegularFile(src, dst, mode, modTime)
		return crc, err == nil, err
	})
}

func cloneFileFICLONE(src, dst string, mode fs.FileMode, modTime time.Time) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	perm := mode & fs.ModePerm
	if perm == 0 {
		perm = shellFileMode
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if err := unix.IoctlFileClone(int(out.Fd()), int(in.Fd())); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if !modTime.IsZero() {
		_ = os.Chtimes(dst, modTime, modTime)
	}
	return nil
}

func statInoCtime(info fs.FileInfo) (uint64, int64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return st.Ino, st.Ctim.Nano()
	}
	return 0, info.ModTime().UnixNano()
}

func checkSandbox(_ string) SandboxHealth {
	abi, err := probeLandlockABI()
	if err != nil {
		return SandboxHealth{
			OK:      false,
			Backend: "landlock",
			Detail:  err.Error(),
			Remedy:  texts.SandboxLandlockRequiredRemedy,
		}
	}
	if smokeErr := runSmokeCheck(); smokeErr != nil {
		return SandboxHealth{
			OK:      false,
			Backend: fmt.Sprintf("landlock-v%d", abi),
			Detail:  fmt.Sprintf(texts.SandboxLandlockSmokeFailedFmt, smokeErr),
			Remedy:  texts.SandboxLandlockSmokeRemedy,
		}
	}
	return SandboxHealth{
		OK:      true,
		Backend: fmt.Sprintf("landlock-v%d", abi),
		Detail:  fmt.Sprintf(texts.SandboxLandlockActiveFmt, abi),
	}
}
