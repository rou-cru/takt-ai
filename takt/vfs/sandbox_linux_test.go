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

package vfs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

func TestLinuxDescendantDiscoveryAndReap(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})

	if got := vfs.ListDescendantPIDs(os.Getpid()); !slices.Contains(got, pid) {
		t.Fatalf("ListDescendantPIDs = %v; want child PID %d present", got, pid)
	}
	if !vfs.ReapAndKillDescendants(pid) {
		t.Fatal("ReapAndKillDescendants returned false; want true")
	}
	if got := vfs.ListDescendantPIDs(os.Getpid()); slices.Contains(got, pid) {
		t.Fatalf("ListDescendantPIDs after reap still contains %d: %v", pid, got)
	}
}

func TestLinuxSetupErrorDistinctFromExit122(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	scratch := filepath.Join(tmp, "scratch")
	for _, d := range []string{ws, scratch} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Setup failure inside child helper (nonexistent cwd) reports ErrSandboxUnavailable and leaves ConfirmPath unwritten.
	badConfirm := filepath.Join(tmp, "bad-confirm")
	badSpec := filepath.Join(tmp, "bad-spec.json")
	badPolicy := vfs.SandboxPolicy{
		Mode:          vfs.SandboxModeReadOnly,
		WorkspaceRoot: ws,
		ScratchDir:    scratch,
		ConfirmPath:   badConfirm,
		HomeDir:       scratch,
		Cwd:           filepath.Join(tmp, "does-not-exist"),
		Env:           vfs.BuildSafeEnv(os.Environ(), scratch, scratch),
		Command:       "echo ok",
	}
	raw, err := json.Marshal(badPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badSpec, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	status, execErr := vfs.ExecShell(context.Background(), badSpec, nil, &out, &errBuf)
	if status != vfs.ShellNotAdmitted || !errors.Is(execErr, vfs.ErrSandboxUnavailable) || !strings.Contains(execErr.Error(), "confinement is unavailable") {
		t.Fatalf("ExecShell(bad cwd) = (%d, %v); want ShellNotAdmitted + ErrSandboxUnavailable with guidance", status, execErr)
	}
	if _, statErr := os.Lstat(badConfirm); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("ConfirmPath unexpectedly written after setup error: %v", statErr)
	}

	// Normal command exiting 122 settles normally and writes ConfirmPath.
	f, _, state := newStore(t)
	_, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	plan, err := f.PrepareShell(verifier, "exit-122", "exit 122")
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	status, execErr = vfs.ExecShell(context.Background(), plan.SpecPath, nil, &out, &errBuf)
	if execErr != nil || status != vfs.ShellNotAdmitted {
		t.Fatalf("ExecShell(exit 122) = (%d, %v); want (122, nil)", status, execErr)
	}
	confirm, rerr := os.ReadFile(plan.Confirm)
	if rerr != nil || strings.TrimSpace(string(confirm)) != "122" {
		t.Fatalf("confirm = %q (%v); want 122", confirm, rerr)
	}
}

func TestLinuxLandlockHomeUnderSystemGrant(t *testing.T) {
	if testing.Short() {
		t.Skip("requires native Landlock confinement")
	}
	// The test image provides writable space under /opt; /dev also exercises
	// partitioning a system grant with links to process file descriptors.
	for _, base := range []string{"/opt/models", "/dev/shm"} {
		t.Run(base, func(t *testing.T) {
			home, err := os.MkdirTemp(base, "takt-home-")
			if err != nil {
				t.Skipf("no writable fixture directory under %s: %v", base, err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(home) })
			alias := filepath.Join(t.TempDir(), "home")
			if err := os.Symlink(home, alias); err != nil {
				t.Fatal(err)
			}
			checkToolchainHome(t, alias)
		})
	}
}

func TestLinuxLandlockPlanSymlinksAndCleanWorkspace(t *testing.T) {
	// 1. Clean workspace with no denied paths uses the fast-path RODirs rule.
	clean := t.TempDir()
	cleanScratch := filepath.Join(clean, "scratch")
	cleanWS := filepath.Join(clean, "ws")
	for _, d := range []string{cleanScratch, cleanWS} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cleanWS, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	rules, err := vfs.BuildLandlockPlanRules(vfs.SandboxPolicy{
		Mode:          vfs.SandboxModeReadOnly,
		WorkspaceRoot: cleanWS,
		ScratchDir:    cleanScratch,
		ConfirmPath:   filepath.Join(clean, "confirm"),
		HomeDir:       cleanScratch,
		Cwd:           cleanWS,
		Env:           vfs.BuildSafeEnv(os.Environ(), cleanScratch, cleanScratch),
		Command:       "cat ok.txt",
	})
	if err != nil || rules == 0 {
		t.Fatalf("BuildLandlockPlanRules(clean) = (%d, %v); want >0 rules, nil", rules, err)
	}

	// 2. Mixed workspace symlinks (internal regular/dir, escaping external link, secret-bearing dir link), ReadOnlyPaths, WritablePaths overlap, and host env isolation.
	ws := filepath.Join(t.TempDir(), "ws")
	roExtra := filepath.Join(t.TempDir(), "skills")
	roBlocked := filepath.Join(t.TempDir(), "blocked-ro")
	rwAllowed := filepath.Join(t.TempDir(), "allowed-rw")
	rwOverlappingDeny := filepath.Join(roBlocked, "cache")
	outsideSecret := filepath.Join(t.TempDir(), "outside-secret.txt")
	for _, d := range []string{filepath.Join(ws, "sub"), filepath.Join(ws, "secdir"), roExtra, roBlocked, rwAllowed, rwOverlappingDeny} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(ws, ".env"):             "SEC=1",
		filepath.Join(ws, "ok.txt"):           "ws-ok",
		filepath.Join(ws, "sub", "in.txt"):    "sub-ok",
		filepath.Join(ws, "secdir", ".env"):   "SEC=2",
		filepath.Join(roExtra, "skill.mjs"):   "skill-ok",
		filepath.Join(roBlocked, "cred.json"): "BLOCKED=1",
		outsideSecret:                         "OUTSIDE=1",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for dst, target := range map[string]string{
		filepath.Join(ws, "ok-link"):     filepath.Join(ws, "ok.txt"),
		filepath.Join(ws, "dir-link"):    filepath.Join(ws, "sub"),
		filepath.Join(ws, "secdir-link"): filepath.Join(ws, "secdir"),
		filepath.Join(ws, "ext-link"):    outsideSecret,
	} {
		if err := os.Symlink(target, dst); err != nil {
			t.Fatal(err)
		}
	}

	// An external toolchain grant must not expose credentials, even a
	// template inside a credential store. The sibling launcher still runs.
	writeProjected(t, ".aws/token.env.example", "BLOCKED=1")(roExtra)
	writeProjected(t, "production.key", "BLOCKED=1")(roExtra)
	if err := os.WriteFile(filepath.Join(roExtra, "launcher"), []byte("#!/bin/sh\necho launcher-ok\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAKT_TEST_HOST_SECRET", "super-secret-host-credential")
	runFixtureCmd := func(id, command string) (int, string, error) {
		t.Helper()
		specFile := filepath.Join(clean, "spec-"+id+".json")
		confirmFile := filepath.Join(clean, "confirm-"+id)
		pol := vfs.SandboxPolicy{
			Mode:          vfs.SandboxModeReadOnly,
			WorkspaceRoot: ws,
			ScratchDir:    cleanScratch,
			ConfirmPath:   confirmFile,
			HomeDir:       cleanScratch,
			Cwd:           ws,
			ReadOnlyPaths: []string{roExtra, roBlocked, filepath.Join(clean, "missing-ro")},
			WritablePaths: []string{rwAllowed, rwOverlappingDeny},
			DenyReadPaths: []string{
				filepath.Join(ws, ".env"),
				filepath.Join(ws, "secdir", ".env"),
				roBlocked,
			},
			Env:     vfs.BuildSafeEnv(os.Environ(), cleanScratch, cleanScratch),
			Command: command,
		}
		raw, merr := json.Marshal(pol)
		if merr != nil {
			t.Fatal(merr)
		}
		if werr := os.WriteFile(specFile, raw, 0o600); werr != nil {
			t.Fatal(werr)
		}
		var outBuf, errBuf bytes.Buffer
		st, eerr := vfs.ExecShell(context.Background(), specFile, nil, &outBuf, &errBuf)
		return st, outBuf.String(), eerr
	}

	st, out, execErr := runFixtureCmd("allowed", fmt.Sprintf(
		"%q && cat ok.txt && echo '' && cat ok-link && echo '' && cat dir-link/in.txt && echo '' && cat %q && echo '' && printf rw-ok > %q && cat /proc/$PPID/environ | tr '\\0' '\\n'",
		filepath.Join(roExtra, "launcher"),
		filepath.Join(roExtra, "skill.mjs"),
		filepath.Join(rwAllowed, "out.txt"),
	))
	if execErr != nil || st != 0 {
		t.Fatalf("ExecShell(allowed fixture) = (%d, %v): out=%q", st, execErr, out)
	}
	for _, want := range []string{"launcher-ok", "ws-ok", "sub-ok", "skill-ok"} {
		if !strings.Contains(out, want) {
			t.Fatalf("ExecShell(allowed fixture) output missing %q: %q", want, out)
		}
	}
	if strings.Contains(out, "super-secret-host-credential") {
		t.Fatalf("Landlock helper leaked host environment credential via /proc/$PPID/environ: %q", out)
	}

	for i, deniedCmd := range []string{
		"cat .env",
		"cat secdir/.env",
		"cat secdir-link/.env",
		"cat ext-link",
		fmt.Sprintf("cat %q", filepath.Join(roExtra, ".aws/token.env.example")),
		fmt.Sprintf("cat %q", filepath.Join(roExtra, "production.key")),
		fmt.Sprintf("cat %q", filepath.Join(roBlocked, "cred.json")),
		fmt.Sprintf("printf x > %q", filepath.Join(rwOverlappingDeny, "escape")),
	} {
		st, deniedOut, derr := runFixtureCmd(filepath.Base(deniedCmd)+string(rune('a'+i)), deniedCmd)
		if derr != nil || st == 0 {
			t.Fatalf("ExecShell(denied %q) = (%d, %v); want non-zero block, out=%q", deniedCmd, st, derr, deniedOut)
		}
		for _, secret := range []string{"SEC=1", "SEC=2", "BLOCKED=1", "OUTSIDE=1"} {
			if strings.Contains(deniedOut, secret) {
				t.Fatalf("ExecShell(denied %q) leaked %q: %q", deniedCmd, secret, deniedOut)
			}
		}
	}

	// 3. Invalid paths in buildLandlockPlan and unwritable ConfirmPath dir in ExecShell return errors cleanly.
	for _, invalid := range []vfs.SandboxPolicy{
		{Mode: vfs.SandboxModeReadOnly, WorkspaceRoot: "bad\x00path", ScratchDir: cleanScratch, Cwd: cleanWS},
		{Mode: vfs.SandboxModeReadOnly, WorkspaceRoot: cleanWS, ScratchDir: "bad\x00path", Cwd: cleanWS},
		{Mode: vfs.SandboxModeStaged, WorkspaceRoot: cleanWS, ScratchDir: cleanScratch, StageDir: "bad\x00path", Cwd: cleanWS},
	} {
		if _, berr := vfs.BuildLandlockPlanRules(invalid); berr == nil {
			t.Errorf("BuildLandlockPlanRules(%+v) = nil; want error", invalid)
		}
	}
	unwritableSpec := filepath.Join(clean, "unwritable-spec.json")
	unwritablePol := vfs.SandboxPolicy{
		Mode:          vfs.SandboxModeReadOnly,
		WorkspaceRoot: cleanWS,
		ScratchDir:    cleanScratch,
		ConfirmPath:   filepath.Join(clean, "missing-dir", "confirm"),
		HomeDir:       cleanScratch,
		Cwd:           cleanWS,
		Env:           vfs.BuildSafeEnv(os.Environ(), cleanScratch, cleanScratch),
		Command:       "echo ok",
	}
	raw, err := json.Marshal(unwritablePol)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unwritableSpec, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if st, eerr := vfs.ExecShell(context.Background(), unwritableSpec, nil, nil, nil); st != vfs.ShellNotAdmitted || eerr == nil {
		t.Fatalf("ExecShell(unwritable plan dir) = (%d, %v); want ShellNotAdmitted + error", st, eerr)
	}
}

func TestLinuxControlProtocolAndChildLifecycle(t *testing.T) {
	if code, ok := vfs.ParseDoneControlMessage("done:0"); !ok || code != 0 {
		t.Fatalf("ParseDoneControlMessage(done:0) = (%d, %v); want (0, true)", code, ok)
	}
	if code, ok := vfs.ParseDoneControlMessage("done:122\n"); !ok || code != 122 {
		t.Fatalf("ParseDoneControlMessage(done:122) = (%d, %v); want (122, true)", code, ok)
	}
	for _, invalid := range []string{"", "escaped", "setup:boom", "done:", "done:notanint"} {
		if code, ok := vfs.ParseDoneControlMessage(invalid); ok {
			t.Fatalf("ParseDoneControlMessage(%q) = (%d, true); want false", invalid, code)
		}
	}

	tmp := t.TempDir()
	runChild := func(planPath string, subErr, restrictErr error) (int, string) {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		code := vfs.RunLandlockChildForTest(planPath, w, func() error { return subErr }, func() error { return restrictErr })
		_ = w.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r)
		return code, buf.String()
	}

	// 1. Subreaper Prctl failure fails setup before launching Bash.
	if code, msg := runChild(filepath.Join(tmp, "any.json"), errors.New("prctl denied"), nil); code != vfs.ShellNotAdmitted || !strings.HasPrefix(msg, "setup:subreaper:") {
		t.Fatalf("subreaper failure = (%d, %q); want (122, setup:subreaper:...)", code, msg)
	}

	// 2. Missing plan, invalid JSON, non-directory Cwd, and restrict failure report setup errors.
	if code, msg := runChild(filepath.Join(tmp, "missing.json"), nil, nil); code != vfs.ShellNotAdmitted || !strings.HasPrefix(msg, "setup:") {
		t.Fatalf("missing plan = (%d, %q); want setup error", code, msg)
	}
	badJSON := filepath.Join(tmp, "bad.json")
	if err := os.WriteFile(badJSON, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, msg := runChild(badJSON, nil, nil); code != vfs.ShellNotAdmitted || !strings.HasPrefix(msg, "setup:") {
		t.Fatalf("bad json = (%d, %q); want setup error", code, msg)
	}
	fileAsCwd := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(fileAsCwd, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileCwdPlan := filepath.Join(tmp, "filecwd.json")
	if err := os.WriteFile(fileCwdPlan, []byte(`{"cwd":`+`"`+fileAsCwd+`","command":"true"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, msg := runChild(fileCwdPlan, nil, nil); code != vfs.ShellNotAdmitted || !strings.HasPrefix(msg, "setup:") {
		t.Fatalf("file cwd = (%d, %q); want setup error", code, msg)
	}
	okPlan := filepath.Join(tmp, "ok.json")
	if err := os.WriteFile(okPlan, []byte(`{"cwd":`+`"`+tmp+`","command":"exit 7","env":["PATH=/usr/bin:/bin"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, msg := runChild(okPlan, nil, errors.New("enosys")); code != vfs.ShellNotAdmitted || !strings.Contains(msg, "landlock restrict") {
		t.Fatalf("restrict error = (%d, %q); want landlock restrict setup error", code, msg)
	}

	// 3. Normal child run writes explicit done:<status> completion message after ECHILD reap, and SIGHUP cancels in-flight bash cleanly.
	if code, msg := runChild(okPlan, nil, nil); code != 7 || msg != "done:7" {
		t.Fatalf("normal child = (%d, %q); want (7, done:7)", code, msg)
	}
	if health := vfs.CheckSandbox(""); !health.OK || !strings.HasPrefix(health.Backend, "landlock-v") {
		t.Fatalf("CheckSandbox() = %+v; want healthy landlock", health)
	}
	// The child installs its handler before it starts bash, so bash creating
	// the ready file proves SIGHUP reaches the handler, not guardSig.
	ready := filepath.Join(tmp, "sleep-ready")
	sleepPlan := filepath.Join(tmp, "sleep.json")
	sleepSpec, err := json.Marshal(map[string]any{
		"cwd":     tmp,
		"command": ": > '" + strings.ReplaceAll(ready, "'", `'\''`) + "'; sleep 5",
		"env":     []string{"PATH=/usr/bin:/bin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sleepPlan, sleepSpec, 0o600); err != nil {
		t.Fatal(err)
	}
	guardSig := make(chan os.Signal, 2)
	signal.Notify(guardSig, syscall.SIGHUP)
	defer signal.Stop(guardSig)
	go func() {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if _, err := os.Stat(ready); err == nil {
				break
			}
		}
		_ = syscall.Kill(os.Getpid(), syscall.SIGHUP)
	}()
	if code, msg := runChild(sleepPlan, nil, nil); code == 0 || !strings.HasPrefix(msg, "done:") {
		t.Fatalf("signaled child = (%d, %q); want non-zero done:<status>", code, msg)
	}

	// 4. Abnormal helper termination before cleanup (kill -9 $PPID from bash) leaves ConfirmPath unwritten and returns ShellEscapedDescendants.
	killHelperConfirm := filepath.Join(tmp, "kill-helper-confirm")
	killHelperSpec := filepath.Join(tmp, "kill-helper-spec.json")
	pol := vfs.SandboxPolicy{
		Mode:          vfs.SandboxModeReadOnly,
		WorkspaceRoot: tmp,
		ScratchDir:    tmp,
		ConfirmPath:   killHelperConfirm,
		HomeDir:       tmp,
		Cwd:           tmp,
		Env:           vfs.BuildSafeEnv(os.Environ(), tmp, tmp),
		Command:       "kill -9 $PPID",
	}
	raw, err := json.Marshal(pol)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(killHelperSpec, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st, execErr := vfs.ExecShell(context.Background(), killHelperSpec, nil, nil, nil)
	if execErr != nil || st != vfs.ShellEscapedDescendants {
		t.Fatalf("ExecShell(helper killed before ack) = (%d, %v); want (%d, nil)", st, execErr, vfs.ShellEscapedDescendants)
	}
	if _, statErr := os.Lstat(killHelperConfirm); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("ConfirmPath written despite missing helper ack: %v", statErr)
	}
}

func TestLinuxReflinkBaselineAndOutboxEdgeCases(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	large := bytes.Repeat([]byte("0123456789abcdef"), 5*1024) // 80 KiB (> 2 chunks of 32 KiB)
	if err := os.WriteFile(filepath.Join(ws, "big.bin"), large, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "run.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Unchanged multi-chunk COW clone passes coarse-window byte comparison against baseDir.
	stageOK := filepath.Join(t.TempDir(), "stage")
	baseOK := filepath.Join(t.TempDir(), "base")
	err := vfs.SyncAndHarvestReflinkForTest(ws, stageOK, baseOK, []string{"run.sh"}, map[string][]byte{
		"run.sh": []byte("#!/bin/sh\necho updated\n"),
	}, nil)
	if err != nil {
		t.Fatalf("SyncAndHarvestReflinkForTest(unchanged) = %v; want nil", err)
	}

	// 2. Same-size edit in second 32 KiB chunk or out-of-scope symlink in COW clone is rejected.
	stageMod := filepath.Join(t.TempDir(), "stage-mod")
	baseMod := filepath.Join(t.TempDir(), "base-mod")
	err = vfs.SyncAndHarvestReflinkForTest(ws, stageMod, baseMod, []string{"run.sh"}, map[string][]byte{
		"run.sh": []byte("#!/bin/sh\necho updated\n"),
	}, func(stageDir string) error {
		mutated := bytes.Clone(large)
		mutated[40*1024] ^= 0xff
		return os.WriteFile(filepath.Join(stageDir, "big.bin"), mutated, 0o644)
	})
	if !errors.Is(err, vfs.ErrScopeDenied) {
		t.Fatalf("SyncAndHarvestReflinkForTest(same-size edit) = %v; want ErrScopeDenied", err)
	}
	stageSym := filepath.Join(t.TempDir(), "stage-sym")
	baseSym := filepath.Join(t.TempDir(), "base-sym")
	err = vfs.SyncAndHarvestReflinkForTest(ws, stageSym, baseSym, []string{"run.sh"}, nil, func(stageDir string) error {
		return os.Symlink("/tmp", filepath.Join(stageDir, "oos-link"))
	})
	if !errors.Is(err, vfs.ErrScopeDenied) {
		t.Fatalf("SyncAndHarvestReflinkForTest(oos symlink) = %v; want ErrScopeDenied", err)
	}

	// 3. Replacing stageDir with a regular file fails harvestDelta with ErrInvalidPath.
	stageFile := filepath.Join(t.TempDir(), "stage-file")
	baseFile := filepath.Join(t.TempDir(), "base-file")
	err = vfs.SyncAndHarvestReflinkForTest(ws, stageFile, baseFile, nil, nil, func(stageDir string) error {
		if rerr := os.RemoveAll(stageDir); rerr != nil {
			return rerr
		}
		return os.WriteFile(stageDir, []byte("not-a-dir"), 0o600)
	})
	if !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("SyncAndHarvestReflinkForTest(non-dir stage) = %v; want ErrInvalidPath", err)
	}

	// 4. Unbound outbox view projects directory symlinks and partial excluded subtrees, while rejecting symlinks or preexisting secrets in .takt-outbox.
	store, outboxWS, _ := newStore(t)
	if err := os.MkdirAll(filepath.Join(outboxWS, "real-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outboxWS, "real-dir", "doc.txt"), []byte("doc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outboxWS, "real-dir"), filepath.Join(outboxWS, "dir-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outboxWS, "mixed"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outboxWS, "mixed", "public.txt"), []byte("pub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outboxWS, "mixed", ".env"), []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outboxWS, ".takt-outbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outboxWS, ".takt-outbox", ".env"), []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}

	caller := vfs.Caller{
		SessionID:   testSession,
		HostSession: "unbound-outbox-linux",
		Agent:       "analyst",
	}
	for i, badCmd := range []string{
		"cat dir-link/doc.txt >/dev/null && cat mixed/public.txt >/dev/null && ln -s /etc/hosts .takt-outbox/bad-link",
		"printf 'SECRET=1' > .takt-outbox/.env",
		"mkfifo .takt-outbox/bad-fifo",
	} {
		callID := fmt.Sprintf("unbound-bad-%d", i)
		plan, perr := store.PrepareShell(caller, callID, badCmd)
		if perr != nil {
			t.Fatalf("PrepareShell(%s): %v", callID, perr)
		}
		st, eerr := vfs.ExecShell(ctx, plan.SpecPath, nil, nil, nil)
		if eerr != nil || st != 0 {
			t.Fatalf("ExecShell(%s) = (%d, %v); want (0, nil)", callID, st, eerr)
		}
		if _, cerr := store.CompleteShell(caller, callID); cerr == nil {
			t.Fatalf("CompleteShell(%s) = nil; want rejection for invalid outbox artifact", callID)
		}
	}

	// Landlock blocks unlinking .takt-outbox itself in the read-only outbox view; if a writable staged view replaces .takt-outbox with a symlink or file, harvestOutbox rejects it.
	planReplace, perr := store.PrepareShell(caller, "unbound-unlink-outbox", "rm -rf .takt-outbox")
	if perr != nil {
		t.Fatal(perr)
	}
	if st, eerr := vfs.ExecShell(ctx, planReplace.SpecPath, nil, nil, nil); eerr != nil || st == 0 {
		t.Fatalf("ExecShell(rm -rf .takt-outbox) = (%d, %v); want kernel denial in read-only parent view", st, eerr)
	}
	if err := os.RemoveAll(filepath.Join(planReplace.Cwd, ".takt-outbox")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp", filepath.Join(planReplace.Cwd, ".takt-outbox")); err != nil {
		t.Fatal(err)
	}
	if _, cerr := store.CompleteShell(caller, "unbound-unlink-outbox"); !errors.Is(cerr, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(outbox root symlink) = %v; want ErrInvalidPath", cerr)
	}

	// Host-side symlink replacing physical .takt-outbox causes publishOutboxFilesLocked to fail safely on CompleteShell.
	planHostFail, perr := store.PrepareShell(caller, "unbound-host-symlink", "printf ok > .takt-outbox/report.bin")
	if perr != nil {
		t.Fatal(perr)
	}
	if st, eerr := vfs.ExecShell(ctx, planHostFail.SpecPath, nil, nil, nil); eerr != nil || st != 0 {
		t.Fatalf("ExecShell(unbound-host-symlink) = (%d, %v); want (0, nil)", st, eerr)
	}
	if err := os.RemoveAll(filepath.Join(outboxWS, ".takt-outbox")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp", filepath.Join(outboxWS, ".takt-outbox")); err != nil {
		t.Fatal(err)
	}
	if _, cerr := store.CompleteShell(caller, "unbound-host-symlink"); cerr == nil {
		t.Fatal("CompleteShell(host .takt-outbox symlink) = nil; want error")
	}
}

func TestLinuxControlMessageRequiresEOF(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	// A descendant still holding the write end after "done:0" leaves the
	// disposition unproven: it must not be parsed as completion.
	if _, err := w.WriteString("done:0"); err != nil {
		t.Fatal(err)
	}
	if msg, complete := vfs.ReadControlMessageForTest(r, 100*time.Millisecond); complete || msg != "" {
		t.Fatalf("ReadControlMessage(open writer) = (%q, %v); want (\"\", false)", msg, complete)
	}

	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.WriteString("done:7\n"); err != nil {
		t.Fatal(err)
	}
	_ = w2.Close()
	if msg, complete := vfs.ReadControlMessageForTest(r2, time.Second); !complete || msg != "done:7" {
		t.Fatalf("ReadControlMessage(closed writer) = (%q, %v); want (\"done:7\", true)", msg, complete)
	}
	_ = r2.Close()
}

func TestLinuxPostLaunchErrorKeepsCallRetained(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	scratch := filepath.Join(tmp, "scratch")
	callDir := filepath.Join(tmp, "call")
	for _, d := range []string{ws, scratch, callDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The command launches and occupies ConfirmPath with a directory, so the
	// supervisor fails only after launch, when writing the confirmation.
	confirm := filepath.Join(scratch, "confirm")
	spec := filepath.Join(callDir, "spec.json")
	policy := vfs.SandboxPolicy{
		Mode:          vfs.SandboxModeReadOnly,
		WorkspaceRoot: ws,
		ScratchDir:    scratch,
		ConfirmPath:   confirm,
		HomeDir:       scratch,
		Cwd:           ws,
		Env:           vfs.BuildSafeEnv(os.Environ(), scratch, scratch),
		Command:       "mkdir " + confirm,
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	status, execErr := vfs.ExecShell(context.Background(), spec, nil, nil, nil)
	if execErr == nil || status != vfs.ShellNotAdmitted {
		t.Fatalf("ExecShell(post-launch confirm failure) = (%d, %v); want ShellNotAdmitted + error", status, execErr)
	}
	if errors.Is(execErr, vfs.ErrSandboxUnavailable) {
		t.Fatalf("post-launch failure reported as setup failure: %v", execErr)
	}
	if _, statErr := os.Lstat(filepath.Join(callDir, "setup-failed")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("setup-failed marker written after launch (%v); the call must stay retained", statErr)
	}
}
