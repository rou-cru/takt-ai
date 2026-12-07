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
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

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

	// 2. Mixed workspace symlinks (internal regular/dir, escaping external link, secret-bearing dir link) + ReadOnlyPaths.
	ws := filepath.Join(t.TempDir(), "ws")
	roExtra := filepath.Join(t.TempDir(), "skills")
	roBlocked := filepath.Join(t.TempDir(), "blocked-ro")
	for _, d := range []string{filepath.Join(ws, "sub"), filepath.Join(ws, "secdir"), roExtra, roBlocked} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SEC=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "secdir", ".env"), []byte("SEC=2"), 0o600); err != nil {
		t.Fatal(err)
	}
	for dst, target := range map[string]string{
		filepath.Join(ws, "ok-link"):     filepath.Join(ws, "ok.txt"),
		filepath.Join(ws, "dir-link"):    filepath.Join(ws, "sub"),
		filepath.Join(ws, "secdir-link"): filepath.Join(ws, "secdir"),
		filepath.Join(ws, "ext-link"):    "/etc/hosts",
	} {
		if err := os.Symlink(target, dst); err != nil {
			t.Fatal(err)
		}
	}
	rules, err = vfs.BuildLandlockPlanRules(vfs.SandboxPolicy{
		Mode:          vfs.SandboxModeReadOnly,
		WorkspaceRoot: ws,
		ScratchDir:    cleanScratch,
		ConfirmPath:   filepath.Join(clean, "confirm"),
		HomeDir:       cleanScratch,
		Cwd:           ws,
		ReadOnlyPaths: []string{roExtra, roBlocked, filepath.Join(clean, "missing-ro")},
		DenyReadPaths: []string{
			filepath.Join(ws, ".env"),
			filepath.Join(ws, "secdir", ".env"),
			roBlocked,
		},
		Env:     vfs.BuildSafeEnv(os.Environ(), cleanScratch, cleanScratch),
		Command: "ls",
	})
	if err != nil || rules < 3 {
		t.Fatalf("BuildLandlockPlanRules(symlinks) = (%d, %v); want >=3 rules, nil", rules, err)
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
