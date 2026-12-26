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

// Landlock backend names, helper invocation and its control-pipe messages.
const (
	landlockBackend       = "landlock"
	landlockBackendABIFmt = "landlock-v%d"
	landlockPlanFlag      = "--landlock-plan"
	landlockPlanFile      = "landlock-plan.json"
	controlPipeName       = "ctrl"
	bashName              = "bash"

	controlSetupPrefix     = "setup:"
	controlDonePrefix      = "done:"
	controlDoneInterrupted = controlDonePrefix + "130"
	controlEscaped         = "escaped"
)

// Process table entries the descendant sweep reads.
const (
	procDir         = "/proc"
	procStatFile    = "stat"
	procStateZombie = "Z"
)

// Device files every confined command may read and write.
const (
	devNull = "/dev/null"
	devZero = "/dev/zero"
	devTTY  = "/dev/tty"
)

// System directories a confined command may read.
const (
	sysBinDir      = "/bin"
	sysSbinDir     = "/sbin"
	sysUsrDir      = "/usr"
	sysLibDir      = "/lib"
	sysLib64Dir    = "/lib64"
	sysLib32Dir    = "/lib32"
	sysEtcDir      = "/etc"
	sysOptDir      = "/opt"
	sysSysDir      = "/sys"
	sysDevDir      = "/dev"
	sysResolvedDir = "/run/systemd/resolve"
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
	if planPath == model.Empty {
		return
	}
	if len(os.Args) < 5 || os.Args[1] != model.IPCCommandVFS || os.Args[2] != model.IPCVFSExec || os.Args[3] != landlockPlanFlag || os.Args[4] != planPath {
		return
	}
	_ = os.Unsetenv(landlockPlanEnv)
	os.Exit(runLandlockChild(planPath))
}

func runLandlockChild(planPath string) int {
	unix.CloseOnExec(3)
	return runLandlockChildWith(
		planPath,
		os.NewFile(3, controlPipeName),
		func() error { return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) },
		func(plan landlockPlan) error { return landlock.V3.RestrictPaths(landlockRules(plan)...) },
	)
}

// reportControl sends msg on the helper's control pipe and closes it; a nil
// pipe reports nothing.
func reportControl(ctrl io.WriteCloser, msg string) {
	if ctrl != nil {
		_, _ = io.WriteString(ctrl, msg)
		_ = ctrl.Close()
	}
}

// loadLandlockPlan reads the plan at planPath and checks its working
// directory exists.
func loadLandlockPlan(planPath string) (landlockPlan, error) {
	var plan landlockPlan
	data, err := os.ReadFile(planPath)
	if err != nil {
		return plan, err
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		return plan, err
	}
	if info, serr := os.Stat(plan.Cwd); serr != nil || !info.IsDir() {
		if serr == nil {
			serr = fmt.Errorf(texts.VFSCwdNotDirectoryFmt, ErrInvalidPath, plan.Cwd)
		}
		return plan, serr
	}
	return plan, nil
}

// bashSignals forwards the termination signals the helper receives to bash's
// process group, remembering that the call was canceled.
type bashSignals struct {
	ch       chan os.Signal
	mu       sync.Mutex
	pid      int
	canceled bool
	stop     chan struct{}
	done     chan struct{}
}

func watchBashSignals() *bashSignals {
	s := &bashSignals{
		ch:   make(chan os.Signal, 2),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	signal.Notify(s.ch, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		defer close(s.done)
		for {
			select {
			case <-s.ch:
				s.mu.Lock()
				s.canceled = true
				pid := s.pid
				s.mu.Unlock()
				if pid > 0 {
					_ = unix.Kill(-pid, unix.SIGKILL)
				}
			case <-s.stop:
				return
			}
		}
	}()
	return s
}

// release stops forwarding signals and waits for the forwarder to exit.
func (s *bashSignals) release() {
	signal.Stop(s.ch)
	close(s.stop)
	<-s.done
}

// start launches bash unless a signal already canceled the call, which it
// reports as canceled. A signal that arrives during the start kills the new
// process group at once.
func (s *bashSignals) start(bash *exec.Cmd) (pid int, canceled bool, err error) {
	s.mu.Lock()
	if s.canceled {
		s.mu.Unlock()
		return 0, true, nil
	}
	err = bash.Start()
	if err == nil && bash.Process != nil {
		s.pid = bash.Process.Pid
	}
	killAfterStart := s.canceled
	pid = s.pid
	s.mu.Unlock()
	if killAfterStart && pid > 0 {
		_ = unix.Kill(-pid, unix.SIGKILL)
	}
	return pid, false, err
}

// newBashCommand returns the command running plan's script in its own
// process group, wired to the helper's standard streams.
func newBashCommand(plan landlockPlan) *exec.Cmd {
	bashPath := bashPath
	if resolved, lookErr := exec.LookPath(bashName); lookErr == nil {
		bashPath = resolved
	}
	bash := exec.Command(bashPath, bashCommandFlag, plan.Command)
	bash.Dir = plan.Cwd
	bash.Env = plan.Env
	bash.Stdin = os.Stdin
	bash.Stdout = os.Stdout
	bash.Stderr = os.Stderr
	bash.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return bash
}

func runLandlockChildWith(
	planPath string,
	ctrl io.WriteCloser,
	enableSubreaper func() error,
	restrict func(landlockPlan) error,
) int {
	failSetup := func(err error) int {
		reportControl(ctrl, controlSetupPrefix+err.Error())
		return ShellNotAdmitted
	}

	if err := enableSubreaper(); err != nil {
		return failSetup(fmt.Errorf(texts.VFSSubreaperFmt, err))
	}
	plan, err := loadLandlockPlan(planPath)
	if err != nil {
		return failSetup(err)
	}
	if err := restrict(plan); err != nil {
		return failSetup(fmt.Errorf(texts.VFSLandlockRestrictFmt, err))
	}

	sig := watchBashSignals()
	bash := newBashCommand(plan)
	bashPID, canceled, startErr := sig.start(bash)
	if canceled {
		sig.release()
		reportControl(ctrl, controlDoneInterrupted)
		return 130
	}
	if startErr != nil {
		sig.release()
		return failSetup(startErr)
	}

	_ = bash.Wait()
	sig.release()
	status := exitStatusOfProcessState(bash.ProcessState)
	if !reapAndKillDescendants(bashPID) {
		reportControl(ctrl, controlEscaped)
		return ShellEscapedDescendants
	}
	reportControl(ctrl, controlDonePrefix+strconv.Itoa(status))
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
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil, err
	}
	children := make(map[int][]int)
	for _, entry := range entries {
		pid, perr := strconv.Atoi(entry.Name())
		if perr != nil || pid <= 0 {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(procDir, entry.Name(), procStatFile))
		if rerr != nil {
			continue
		}
		idx := bytes.LastIndexByte(data, ')')
		if idx < 0 || idx+2 >= len(data) {
			continue
		}
		fields := strings.Fields(string(data[idx+2:]))
		if len(fields) < 2 || fields[0] == procStateZombie {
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
			return model.Empty, false
		}
	}
}

func parseDoneControlMessage(msg string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(msg), controlDonePrefix)
	if !ok || rest == model.Empty {
		return 0, false
	}
	code, err := strconv.Atoi(rest)
	if err != nil {
		return 0, false
	}
	return code, true
}

// stageLandlockPlan builds the plan for p and writes it beside the call's
// confirmation file for the helper to read.
func stageLandlockPlan(p SandboxPolicy) (string, error) {
	plan, err := buildLandlockPlan(p)
	if err != nil {
		return model.Empty, err
	}
	planBytes, err := json.Marshal(plan)
	if err != nil {
		return model.Empty, err
	}
	planPath := filepath.Join(filepath.Dir(p.ConfirmPath), landlockPlanFile)
	return planPath, os.WriteFile(planPath, planBytes, shellFileMode)
}

// settleLandlockRun turns the helper's exit and control message into the
// call's status, writing ConfirmPath only when termination is proven.
func settleLandlockRun(ctx context.Context, confirmPath string, waitErr error, msg string) (int, error) {
	if strings.HasPrefix(msg, controlSetupPrefix) {
		return ShellNotAdmitted, notLaunched(fmt.Errorf(texts.ErrorDetailFmt, ErrSandboxUnavailable, strings.TrimPrefix(msg, controlSetupPrefix)))
	}
	if msg == controlEscaped || errors.Is(waitErr, exec.ErrWaitDelay) {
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
	if err := os.WriteFile(confirmPath, []byte(strconv.Itoa(status)), shellFileMode); err != nil {
		return ShellNotAdmitted, err
	}
	return status, nil
}

func execConfined(ctx context.Context, _ string, p SandboxPolicy, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if _, err := probeLandlockABI(); err != nil {
		return ShellNotAdmitted, notLaunched(err)
	}
	planPath, err := stageLandlockPlan(p)
	if err != nil {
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

	cmd := exec.CommandContext(ctx, exe, model.IPCCommandVFS, model.IPCVFSExec, landlockPlanFlag, planPath)
	cmd.Env = envWithEntry(p.Env, landlockPlanEnv, planPath)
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
	return settleLandlockRun(ctx, p.ConfirmPath, waitErr, msg)
}

func probeLandlockABI() (int, error) {
	abi, err := ll.LandlockGetABIVersion()
	if err != nil || abi < minLandlockABI {
		if err == nil {
			err = fmt.Errorf(texts.VFSLandlockABITooOldFmt, abi, minLandlockABI)
		}
		return 0, fmt.Errorf(texts.VFSLandlockUnavailableFmt, ErrSandboxUnavailable, err)
	}
	return abi, nil
}

// landlockPlanBuilder carries the state of one buildLandlockPlan run. Every
// read grant is partitioned the same way: a root inside a denied path is
// skipped, and a root holding a denied descendant is granted around it, so one
// protected file never costs its siblings their access.
type landlockPlanBuilder struct {
	policy                           SandboxPolicy
	canonWS, canonScratch, canonCall string
	// denySet holds the denied paths; wsDeny adds the shell trees, which
	// workspace-contained grants also exclude; outside adds the workspace
	// itself and everything classified as secret in external trees.
	denySet, wsDeny, outside map[string]bool
	sysRoots, roots          []string
	roDirs, roFiles          []string
	readDirOnly              []string
}

// landlockDenySets splits the policy's denied paths into the set the grants
// avoid and the shell trees that the call and its scratch sit inside.
func landlockDenySets(denyPaths []string, canonCall, canonScratch string) (denySet map[string]bool, shells []string) {
	denySet = make(map[string]bool, len(denyPaths))
	for _, raw := range denyPaths {
		if canon, cerr := canonicalPathInRoot(model.Empty, raw); cerr == nil && canon != model.Empty {
			if pathUnder(canonCall, canon) && pathUnder(canonScratch, canon) {
				shells = append(shells, canon)
				continue
			}
			denySet[canon] = true
		}
	}
	return denySet, shells
}

// grantRead adds the read rules for root, avoiding the paths in deny.
func (b *landlockPlanBuilder) grantRead(root string, deny map[string]bool) {
	if isDeniedPath(root, deny) {
		return
	}
	// A file root, such as a submodule's .git file, takes a file rule:
	// directory access rights on it would fail the whole ruleset.
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		b.roFiles = append(b.roFiles, root)
		return
	}
	dirs, files, listOnly := allowedReadPaths(root, deny)
	b.roDirs = append(b.roDirs, dirs...)
	b.roFiles = append(b.roFiles, files...)
	b.readDirOnly = append(b.readDirOnly, listOnly...)
}

// underSystemRoot reports whether path lies inside a base OS tree.
func (b *landlockPlanBuilder) underSystemRoot(path string) bool {
	return slices.ContainsFunc(b.sysRoots, func(sys string) bool { return pathUnder(path, sys) })
}

// grantPolicyReadOnly grants the policy's read-only paths. The workspace and
// the shared shell cache have their own grants, even when a PATH or toolchain
// entry is an ancestor of them; a workspace-contained shell cache is excluded
// from workspace read grants as well. Paths elsewhere join the external roots.
func (b *landlockPlanBuilder) grantPolicyReadOnly() {
	for _, rawRO := range b.policy.ReadOnlyPaths {
		canonRO, rerr := canonicalPathInRoot(model.Empty, rawRO)
		if rerr != nil || canonRO == model.Empty {
			continue
		}
		if _, serr := os.Stat(canonRO); serr != nil {
			continue
		}
		if pathUnder(canonRO, b.canonCall) {
			b.grantRead(canonRO, b.denySet)
		} else if pathUnder(canonRO, b.canonWS) && canonRO != b.canonWS {
			b.grantRead(canonRO, b.wsDeny)
		} else {
			b.roots = append(b.roots, canonRO)
		}
	}
}

// classifySecretGlobRoots handles system roots that grant the user's home:
// system roots normally need no scan, but that grant is partitioned around
// secrets in the home, not the entire OS.
func (b *landlockPlanBuilder) classifySecretGlobRoots() error {
	for _, raw := range b.policy.SecretGlobRoots {
		home, err := canonicalPathInRoot(model.Empty, raw)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if b.underSystemRoot(home) && !isDeniedPath(home, b.outside) {
			classifyExternalTree(home, b.outside)
		}
	}
	return nil
}

// grantExternalRoots classifies each external tree before granting it, so a
// second grant for a nested PATH entry cannot reopen a denied descendant.
func (b *landlockPlanBuilder) grantExternalRoots() {
	slices.Sort(b.roots)
	var covered []string
	for _, root := range b.roots {
		if root == model.Slash || isDeniedPath(root, b.outside) || slices.ContainsFunc(covered, func(parent string) bool { return pathUnder(root, parent) }) {
			continue
		}
		covered = append(covered, root)
		if !b.underSystemRoot(root) {
			classifyExternalTree(root, b.outside)
		}
		b.grantRead(root, b.outside)
	}
}

// writableDirs returns the directories the confined shell may write: its
// scratch, the staged view and the declared writable paths free of denied ones.
func (b *landlockPlanBuilder) writableDirs() ([]string, error) {
	rwDirs := []string{b.canonScratch}
	if b.policy.Mode == SandboxModeStaged && b.policy.StageDir != model.Empty {
		canonStage, serr := canonicalPathInRoot(model.Empty, b.policy.StageDir)
		if serr != nil {
			return nil, serr
		}
		rwDirs = append(rwDirs, canonStage)
	}
	for _, rawRW := range b.policy.WritablePaths {
		canonRW, cerr := canonicalPathInRoot(model.Empty, rawRW)
		if cerr != nil || canonRW == model.Empty {
			continue
		}
		if isDeniedPath(canonRW, b.denySet) || hasDeniedDescendant(canonRW, b.denySet) {
			continue
		}
		if err := os.MkdirAll(canonRW, shellDirMode); err == nil && !slices.Contains(rwDirs, canonRW) {
			rwDirs = append(rwDirs, canonRW)
		}
	}
	return rwDirs, nil
}

func buildLandlockPlan(p SandboxPolicy) (landlockPlan, error) {
	canonWS, canonScratch, canonCall, err := canonicalPolicyRoots(p)
	if err != nil {
		return landlockPlan{}, err
	}
	denySet, shells := landlockDenySets(p.DenyReadPaths, canonCall, canonScratch)
	wsDeny := maps.Clone(denySet)
	for _, tree := range shells {
		wsDeny[tree] = true
	}
	outside := maps.Clone(wsDeny)
	outside[canonWS] = true
	b := &landlockPlanBuilder{
		policy:  p,
		canonWS: canonWS, canonScratch: canonScratch, canonCall: canonCall,
		denySet: denySet, wsDeny: wsDeny, outside: outside,
	}
	b.sysRoots, b.roots = systemReadRoots(p.Env)

	b.grantPolicyReadOnly()
	if err := b.classifySecretGlobRoots(); err != nil {
		return landlockPlan{}, err
	}
	b.grantExternalRoots()
	if p.Mode != SandboxModeStaged {
		b.grantRead(canonWS, wsDeny)
	}
	rwDirs, err := b.writableDirs()
	if err != nil {
		return landlockPlan{}, err
	}

	return landlockPlan{
		Cwd:         p.Cwd,
		Command:     p.Command,
		Env:         p.Env,
		RODirs:      b.roDirs,
		ROFiles:     b.roFiles,
		ReadDirOnly: b.readDirOnly,
		RWDirs:      rwDirs,
		RWFiles:     []string{devNull, devZero, devTTY},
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
	baseDirs := []string{sysBinDir, sysSbinDir, sysUsrDir, sysLibDir, sysLib64Dir, sysLib32Dir, sysEtcDir, sysOptDir, procDir, sysSysDir, sysDevDir, sysResolvedDir}
	sysCount := len(baseDirs)
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, model.EnvAssign); ok && k == model.EnvPath {
			baseDirs = append(baseDirs, filepath.SplitList(v)...)
		}
	}
	seen := make(map[string]bool)
	for i, raw := range baseDirs {
		if raw == model.Empty {
			continue
		}
		canon, err := canonicalPathInRoot(model.Empty, raw)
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
				if baseDst != model.Empty {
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
			Backend: landlockBackend,
			Detail:  err.Error(),
			Remedy:  texts.SandboxLandlockRequiredRemedy,
		}
	}
	if smokeErr := runSmokeCheck(); smokeErr != nil {
		return SandboxHealth{
			OK:      false,
			Backend: fmt.Sprintf(landlockBackendABIFmt, abi),
			Detail:  fmt.Sprintf(texts.SandboxLandlockSmokeFailedFmt, smokeErr),
			Remedy:  texts.SandboxLandlockSmokeRemedy,
		}
	}
	return SandboxHealth{
		OK:      true,
		Backend: fmt.Sprintf(landlockBackendABIFmt, abi),
		Detail:  fmt.Sprintf(texts.SandboxLandlockActiveFmt, abi),
	}
}
