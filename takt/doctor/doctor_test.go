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

package doctor_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/doctor"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// everyCheck is the report of a healthy machine, in the order doctor runs them.
var everyCheck = []string{
	"tool:takt-ai", "tool:opencode", "control-plane:health", "sandbox:confinement",
	"deployment:manifest", "deployment:opencode",
	"memory:service",
	"codegraph:binary", "codegraph:version",
	"opencode:version", "opencode:vfs-plugin", "opencode:memory-plugin", "opencode:dag-plugin", "opencode:plugin-helpers",
	"disk:space",
}

func TestRunHealthyMachinePassesEveryCheck(t *testing.T) {
	h := newHost(t)
	checks, out, err := h.run()
	if err != nil {
		t.Fatalf("Run() error = %v\n%s", err, out)
	}
	if len(checks) != len(everyCheck) {
		t.Errorf("report has %d checks, want %d:\n%s", len(checks), len(everyCheck), out)
	}
	for _, name := range everyCheck {
		expect(t, checks, name, passMark, "", "")
	}
	expect(t, checks, "deployment:manifest", passMark, "4 managed files deployed (opencode)", "")
	for _, want := range []string{"Summary: 15 passed, 0 failed, 0 warnings", "Status:  healthy"} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
}

func TestRunReportsDegradedWhenOnlyWarnings(t *testing.T) {
	h := newHost(t)
	if err := os.Remove(model.OpenCodePluginPath(h.home, "takt-memory.ts")); err != nil {
		t.Fatal(err)
	}
	checks, out, err := h.run()
	if err != nil {
		t.Fatalf("Run() error = %v, want none for warnings only", err)
	}
	expect(t, checks, "opencode:memory-plugin", warnMark, "Memory binding not installed", "setup sync")
	if !strings.Contains(out, "Status:  degraded") {
		t.Errorf("report missing degraded status:\n%s", out)
	}
}

func TestRunFailsTheVerdictWhenACheckFails(t *testing.T) {
	h := newHost(t)
	if err := os.Remove(filepath.Join(h.bin, "opencode")); err != nil {
		t.Fatal(err)
	}
	checks, out, err := h.run()
	if !errors.Is(err, doctor.ErrUnhealthy) {
		t.Fatalf("Run() error = %v, want ErrUnhealthy", err)
	}
	expect(t, checks, "tool:opencode", failMark, "opencode not found in PATH", "Install opencode")
	if !strings.Contains(out, "Status:  unhealthy") {
		t.Errorf("report missing unhealthy status:\n%s", out)
	}
}

func TestRunToolsFlagShadowedCopiesOnce(t *testing.T) {
	h := newHost(t)
	other, third := t.TempDir(), t.TempDir()
	testutil.WriteFakeTool(t, other, "opencode", "#!/bin/sh\n")
	// A directory named like the tool is not a copy of it.
	if err := os.Mkdir(filepath.Join(third, "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The first directory twice, spelled differently, counts once.
	t.Setenv("PATH", strings.Join([]string{h.bin, other, third, h.bin + string(os.PathSeparator)}, string(os.PathListSeparator)))
	checks := h.mustRun()
	expect(t, checks, "tool:opencode", warnMark, "2 copies found in PATH: "+h.bin+", "+other, "Remove duplicate opencode")
	expect(t, checks, "tool:takt-ai", passMark, "", "")
}

func TestRunDeploymentChecks(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, h *host)
		check func(t *testing.T, checks map[string]check)
	}{
		{"no manifest is expected on first use", func(t *testing.T, h *host) {
			if err := os.Remove(filepath.Join(h.home, setup.OwnershipManifestFilename)); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, checks map[string]check) {
			expect(t, checks, "deployment:manifest", warnMark, "no ownership manifest", "setup install")
		}},
		{"unreadable manifest fails", func(t *testing.T, h *host) {
			if err := os.WriteFile(filepath.Join(h.home, setup.OwnershipManifestFilename), []byte("{not json"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, checks map[string]check) {
			expect(t, checks, "deployment:manifest", failMark, "parse ownership manifest", "setup sync")
		}},
		{"missing files are counted per target", func(t *testing.T, h *host) {
			manifest := setup.NewOwnershipManifest()
			for _, item := range []struct {
				path   string
				target setup.OwnershipTarget
				exists bool
			}{
				{"opencode/present.md", setup.TargetOpenCode, true},
				{"opencode/gone.md", setup.TargetOpenCode, false},
				{"skills/x/SKILL.md", setup.TargetSkills, true},
			} {
				entry, err := setup.NewOwnershipEntry(item.path, []byte("x"), 0o644, false, "", "", item.target)
				if err != nil {
					t.Fatal(err)
				}
				manifest.Add(entry)
				if item.exists {
					path := filepath.Join(h.home, filepath.FromSlash(item.path))
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := manifest.Save(h.home); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, checks map[string]check) {
			expect(t, checks, "deployment:manifest", warnMark, "1 of 3 managed files missing", "setup sync")
			expect(t, checks, "deployment:opencode", warnMark, "1 of 2 opencode files missing", "setup sync")
			expect(t, checks, "deployment:skills", passMark, "1 skills files deployed", "")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHost(t)
			tc.setup(t, h)
			tc.check(t, h.mustRun())
		})
	}
}

func TestRunBinaryChecks(t *testing.T) {
	tests := []struct {
		name, script, detail string
	}{
		{"a binary that fails its version command", "#!/bin/sh\nexit 1\n", ".takt-ai/codegraph"},
		{"a binary older than the pinned version", "#!/bin/sh\necho 0.0.1\n", "setup sync"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHost(t)
			testutil.WriteFakeTool(t, h.bin, "codegraph", tc.script)
			checks, _, err := h.run()
			if !errors.Is(err, doctor.ErrUnhealthy) {
				t.Fatalf("Run() error = %v, want ErrUnhealthy", err)
			}
			expect(t, checks, "codegraph:binary", failMark, tc.detail, "")
			if _, found := checks["codegraph:version"]; found {
				t.Error("codegraph:version reported although its binary is unusable")
			}
		})
	}
}

func TestRunMemoryServiceStates(t *testing.T) {
	const name = "memory:service"
	t.Run("ready with its model loaded passes", func(t *testing.T) {
		expect(t, newHost(t).mustRun(), name, passMark, "test-version is ready", "")
	})
	t.Run("not ready without a store", func(t *testing.T) {
		h := newHostWithoutMemory(t)
		h.serve()
		expect(t, h.mustRun(), name, failMark, "not ready (no_store)", "memory start --init")
	})
	t.Run("not ready with a corrupt store", func(t *testing.T) {
		h := newHostWithoutMemory(t)
		if err := os.WriteFile(filepath.Join(h.memoryDir, memory.StoreFile), []byte("not a database, just text padding the file"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.serve()
		expect(t, h.mustRun(), name, failMark, "not ready (corrupt)", "")
	})
	t.Run("unreachable", func(t *testing.T) {
		h := newHostWithoutMemory(t)
		expect(t, h.mustRun(), name, failMark, fmt.Sprintf(texts.MemoryServiceUnreachableFmt, h.memoryDir), "memory start")
	})
	t.Run("malformed response", func(t *testing.T) {
		h := newHostWithoutMemory(t)
		h.answerGarbage()
		expect(t, h.mustRun(), name, failMark, "malformed response", "memory start")
	})
	t.Run("entries without a semantic vector warn", func(t *testing.T) {
		h := newHostWithoutMemory(t)
		if err := memory.Init(h.memoryDir); err != nil {
			t.Fatal(err)
		}
		store, err := memory.Open(h.memoryDir)
		if err != nil {
			t.Fatal(err)
		}
		external := memory.Identity{Principal: memory.PrincipalExternal, HostSession: "k1", Workspace: "ws"}
		_, err = store.Record(context.Background(), external, memory.RecordArgs{Nature: memory.NatureObservation, Scope: memory.ScopeWorkspace, Title: "a", Content: "body", Evidence: "seen"})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		h.serve()
		expect(t, h.mustRun(), name, warnMark, "1 of 1 entries have no semantic vector", "")
		expect(t, h.mustRun(), name, warnMark, "cannot embed entries: load the embedding model", "setup sync")
	})
	t.Run("a covered store whose model failed to load warns with the reason", func(t *testing.T) {
		h := newHostWithoutMemory(t)
		if err := memory.Init(h.memoryDir); err != nil {
			t.Fatal(err)
		}
		h.serve()
		expect(t, h.mustRun(), name, warnMark, "cannot embed entries: load the embedding model", "setup sync")
	})
}

func TestRunNeverStartsTheMemoryService(t *testing.T) {
	h := newHostWithoutMemory(t)
	h.mustRun()
	if _, err := os.Stat(filepath.Join(h.memoryDir, memory.SocketFile)); !os.IsNotExist(err) {
		t.Errorf("doctor started a memory service: stat error = %v", err)
	}
}

// openCodeAt is a fake OpenCode that reports version.
func openCodeAt(version string) []byte {
	return bytes.ReplaceAll(testutil.FakeOpenCodeScript(), []byte(opencodeapi.MinimumVersion), []byte(version))
}

func TestRunOpenCodeVersion(t *testing.T) {
	older := []string{"1.9.0", "2.0.28"}
	for _, version := range older {
		t.Run("below the minimum fails: "+version, func(t *testing.T) {
			h := newHost(t)
			testutil.WriteFakeTool(t, h.bin, "opencode", string(openCodeAt(version)))
			checks, _, err := h.run()
			if !errors.Is(err, doctor.ErrUnhealthy) {
				t.Fatalf("Run() error = %v, want ErrUnhealthy", err)
			}
			expect(t, checks, "opencode:version", failMark, "needs OpenCode "+opencodeapi.MinimumVersion+" or newer", "Upgrade OpenCode")
		})
	}
	for _, version := range []string{opencodeapi.MinimumVersion, "2.9.9", "3.0.0"} {
		t.Run("at or above the minimum passes: "+version, func(t *testing.T) {
			h := newHost(t)
			testutil.WriteFakeTool(t, h.bin, "opencode", string(openCodeAt(version)))
			expect(t, h.mustRun(), "opencode:version", passMark, "OpenCode "+version, "")
		})
	}
	t.Run("a broken API only warns", func(t *testing.T) {
		h := newHost(t)
		testutil.WriteFakeTool(t, h.bin, "opencode", "#!/bin/sh\nexit 1\n")
		expect(t, h.mustRun(), "opencode:version", warnMark, "handshake failed", "opencode api GET /api/info")
	})
}

func TestRunOpenCodePlugins(t *testing.T) {
	plugins := map[string]string{
		"opencode:vfs-plugin":     model.VFSPluginFile,
		"opencode:memory-plugin":  "takt-memory.ts",
		"opencode:dag-plugin":     "takt-dag/tui.tsx",
		"opencode:plugin-helpers": "takt-lib/shared.ts",
	}
	t.Run("missing", func(t *testing.T) {
		h := newHost(t)
		for _, file := range plugins {
			if err := os.Remove(model.OpenCodePluginPath(h.home, file)); err != nil {
				t.Fatal(err)
			}
		}
		checks := h.mustRun()
		for name := range plugins {
			expect(t, checks, name, warnMark, "not installed", "setup sync")
		}
	})
	t.Run("replaced by a directory", func(t *testing.T) {
		h := newHost(t)
		for _, file := range plugins {
			path := model.OpenCodePluginPath(h.home, file)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		checks := h.mustRun()
		for name := range plugins {
			expect(t, checks, name, failMark, "is not a regular file", "setup sync")
		}
	})
}

func TestRunControlPlane(t *testing.T) {
	record := func(t *testing.T, workspace string) {
		t.Helper()
		store, err := obs.OpenStore(workspace)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := store.Close(); err != nil {
				t.Errorf("close store: %v", err)
			}
		}()
		e := obs.NewEnvelope(obs.PlaneVFS, "agent-a")
		e.EventClass = obs.EventVFSDelta
		e.Correlations.SessionID = "s1"
		if _, err := store.AppendEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name         string
		prepare      func(t *testing.T, workspace string)
		mark, detail string
		remedy       string
	}{
		{"no store yet passes", func(*testing.T, string) {}, passMark, "no event store in this workspace yet", ""},
		{"recorded events pass", record, passMark, "1 recorded", ""},
		{"empty store passes", func(t *testing.T, workspace string) {
			store, err := obs.OpenStore(workspace)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
		}, passMark, "no events recorded", ""},
		{"control bus degradation warns", func(t *testing.T, workspace string) {
			record(t, workspace)
			store, err := obs.OpenStore(workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := store.Close(); err != nil {
					t.Errorf("close store: %v", err)
				}
			}()
			bus := obs.NewBus("s1")
			bus.AttachStore(store)
			for range 2 {
				if err := bus.Degrade(); err != nil {
					t.Fatal(err)
				}
			}
		}, warnMark, "lost signal 2 time(s)", "start a new session"},
		{"store readable by others warns", func(t *testing.T, workspace string) {
			record(t, workspace)
			path, err := obs.StorePath(workspace)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
		}, warnMark, "readable by other users", "chmod 600"},
		{"corrupt store fails", func(t *testing.T, workspace string) {
			path, err := obs.StorePath(workspace)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), obs.PrivateTelemetryDirectoryMode); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("this is not a sqlite database, not even close to one"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, failMark, "event store is unusable", "Move"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHost(t)
			tc.prepare(t, h.workspace)
			expect(t, h.mustRun(), "control-plane:health", tc.mark, tc.detail, tc.remedy)
		})
	}
}

func TestRunNeverCreatesWorkspaceState(t *testing.T) {
	h := newHost(t)
	h.mustRun()
	if _, err := os.Stat(filepath.Join(h.workspace, obs.StateDirName)); !os.IsNotExist(err) {
		t.Errorf("doctor created %s in the workspace: stat error = %v", obs.StateDirName, err)
	}
}

func TestRunDiskSpace(t *testing.T) {
	h := newHostWithoutMemory(t)
	if err := os.Remove(filepath.Join(h.home, ".takt-ai")); err != nil {
		t.Fatal(err)
	}
	expect(t, h.mustRun(), "disk:space", warnMark, "could not determine free disk space", "")
}

func TestClassifyFreeSpace(t *testing.T) {
	const mb = 1024 * 1024
	tests := []struct {
		free   uint64
		mark   string
		detail string
	}{
		{0, failMark, "critically low disk space: 0 MB free"},
		{10*mb - 1, failMark, "critically low disk space: 9 MB free"},
		{10 * mb, warnMark, "low disk space: 10 MB free"},
		{100*mb - 1, warnMark, "low disk space: 99 MB free"},
		{100 * mb, passMark, "100 MB free on /work filesystem"},
		{1024 * mb, passMark, "1024 MB free on /work filesystem"},
	}
	marks := map[doctor.CheckStatus]string{doctor.CheckStatusPass: passMark, doctor.CheckStatusWarn: warnMark, doctor.CheckStatusFail: failMark}
	for _, tc := range tests {
		got := doctor.ClassifyFreeSpace("/work", tc.free)
		if got.Name != "disk:space" || marks[got.Status] != tc.mark || !strings.Contains(got.Detail, tc.detail) {
			t.Errorf("ClassifyFreeSpace(%d) = %+v, want %s with %q", tc.free, got, tc.mark, tc.detail)
		}
	}
}

func TestRunReportsUnresolvableHome(t *testing.T) {
	newHost(t)
	t.Setenv("HOME", "")
	var out strings.Builder
	err := doctor.Run(&out)
	if err == nil || !strings.Contains(err.Error(), "resolve home directory") {
		t.Fatalf("Run() error = %v, want the home directory failure", err)
	}
	if out.Len() != 0 {
		t.Errorf("Run() wrote a report despite failing: %q", out.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestRunReportsWriteFailure(t *testing.T) {
	newHost(t)
	if err := doctor.Run(failingWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("Run() error = %v, want the write failure", err)
	}
}

func TestRunArchifyCheckFollowsInstallationSelection(t *testing.T) {
	t.Run("absent when archify is not installed", func(t *testing.T) {
		h := newHost(t)
		checks := h.mustRun()
		if _, ok := checks["archify:skill"]; ok {
			t.Fatalf("archify:skill emitted when Archify was not installed: %+v", checks["archify:skill"])
		}
	})

	t.Run("fails when selected without skill or node", func(t *testing.T) {
		h := newHost(t)
		if err := setup.RecordInstallation(h.home, setup.PlanRequest{Components: []string{string(model.ComponentArchify)}}); err != nil {
			t.Fatal(err)
		}
		checks, _, err := h.run()
		if !errors.Is(err, doctor.ErrUnhealthy) {
			t.Fatalf("Run() error = %v, want ErrUnhealthy", err)
		}
		expect(t, checks, "archify:skill", failMark, "no "+texts.ArchifyLabel, "takt-ai setup sync")
	})

	t.Run("passes when selected and verified with node", func(t *testing.T) {
		h := newHost(t)
		if err := setup.RecordInstallation(h.home, setup.PlanRequest{Components: []string{string(model.ComponentArchify)}}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := testutil.FakeArchify(t).Acquire(context.Background(), http.DefaultClient, h.home); err != nil {
			t.Fatal(err)
		}
		testutil.WriteFakeTool(t, h.bin, "node", "#!/bin/sh\nif [ \"$2\" = \"doctor\" ]; then echo \"Archify ready\"; exit 0; fi\nexit 1\n")
		checks := h.mustRun()
		expect(t, checks, "archify:skill", passMark, texts.ArchifyLabel+" ", "")
	})

	t.Run("fails when node doctor fails", func(t *testing.T) {
		h := newHost(t)
		if err := setup.RecordInstallation(h.home, setup.PlanRequest{Components: []string{string(model.ComponentArchify)}}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := testutil.FakeArchify(t).Acquire(context.Background(), http.DefaultClient, h.home); err != nil {
			t.Fatal(err)
		}
		testutil.WriteFakeTool(t, h.bin, "node", "#!/bin/sh\necho \"node runtime error\" >&2\nexit 1\n")
		checks, _, err := h.run()
		if !errors.Is(err, doctor.ErrUnhealthy) {
			t.Fatalf("Run() error = %v, want ErrUnhealthy", err)
		}
		expect(t, checks, "archify:skill", failMark, "archify doctor failed", "Ensure Node.js >= 18")
	})

	// The remedy names what would actually repair the copy: sync replaces only a
	// managed tree that no longer matches its receipt, a user's own copy is
	// theirs to fix, and an unreadable manifest leaves ownership unknown.
	for _, tc := range []struct {
		name        string
		manifest    string
		removeAsset bool
		remedy      string
	}{
		{name: "managed copy missing an asset is repaired by sync", manifest: "managed", removeAsset: true, remedy: "Run 'takt-ai setup sync' to restore Archify"},
		{name: "intact managed copy points at the Node runtime", manifest: "managed", remedy: "so 'takt-ai setup sync' would keep it as is"},
		{name: "unmanaged copy is the user's to repair", remedy: "Repair or move aside the Archify copy"},
		{name: "unreadable ownership manifest is repaired first", manifest: "corrupt", remedy: "Repair the ownership manifest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHost(t)
			if err := setup.RecordInstallation(h.home, setup.PlanRequest{Components: []string{string(model.ComponentArchify)}}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := testutil.FakeArchify(t).Acquire(context.Background(), http.DefaultClient, h.home); err != nil {
				t.Fatal(err)
			}
			switch tc.manifest {
			case "managed":
				receipt, err := os.ReadFile(filepath.Join(h.home, filepath.FromSlash(model.ArchifyManagedMarkerKey)))
				if err != nil {
					t.Fatal(err)
				}
				entry, err := setup.NewOwnershipEntry(model.ArchifyManagedMarkerKey, receipt, 0o644, false, "", "", setup.TargetOpenCode)
				if err != nil {
					t.Fatal(err)
				}
				manifest := setup.NewOwnershipManifest()
				manifest.Add(entry)
				if err := manifest.Save(h.home); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(filepath.Join(h.home, setup.OwnershipManifestFilename), []byte("{"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.removeAsset {
				if err := os.Remove(filepath.Join(model.ArchifySkillDir(h.home), filepath.FromSlash(testutil.ArchifyTemplateAsset))); err != nil {
					t.Fatal(err)
				}
			}
			testutil.WriteFakeTool(t, h.bin, "node", "#!/bin/sh\necho \"missing assets/template.html\" >&2\nexit 1\n")
			checks, _, err := h.run()
			if !errors.Is(err, doctor.ErrUnhealthy) {
				t.Fatalf("Run() error = %v, want ErrUnhealthy", err)
			}
			expect(t, checks, "archify:skill", failMark, "template.html", tc.remedy)
		})
	}
	// A stalled probe says nothing about the copy, so a manifest that cannot
	// be read is still repaired as its own step.
	for _, tc := range []struct {
		name, manifest, remedy, absent string
	}{
		{name: "stall with an unreadable manifest names both steps", manifest: "corrupt", remedy: "Separately: Repair the ownership manifest", absent: "If the copy is at fault"},
		{name: "stall with an unmanaged copy names the copy as a suspect", remedy: "If the copy is at fault: Repair or move aside the Archify copy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHost(t)
			doctor.SetArchifyProbeTimeout(t, 200*time.Millisecond)
			if err := setup.RecordInstallation(h.home, setup.PlanRequest{Components: []string{string(model.ComponentArchify)}}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := testutil.FakeArchify(t).Acquire(context.Background(), http.DefaultClient, h.home); err != nil {
				t.Fatal(err)
			}
			if tc.manifest == "corrupt" {
				if err := os.WriteFile(filepath.Join(h.home, setup.OwnershipManifestFilename), []byte("{"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			// A shell builtin loop: the host PATH is hidden from the probe.
			testutil.WriteFakeTool(t, h.bin, "node", "#!/bin/sh\nwhile :; do :; done\n")
			checks, _, err := h.run()
			if !errors.Is(err, doctor.ErrUnhealthy) {
				t.Fatalf("Run() error = %v, want ErrUnhealthy", err)
			}
			expect(t, checks, "archify:skill", failMark, "did not finish within", "Check why Node.js on PATH stalls")
			expect(t, checks, "archify:skill", failMark, "did not finish within", tc.remedy)
			if tc.absent != "" && strings.Contains(checks["archify:skill"].remedy, tc.absent) {
				t.Fatalf("remedy = %q, must not contain %q", checks["archify:skill"].remedy, tc.absent)
			}
		})
	}
}
