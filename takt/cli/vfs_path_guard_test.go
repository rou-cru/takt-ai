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

package main_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVFSPathGuard(t *testing.T) {
	bin := buildTaktAI(t)
	s := newSession(t, bin)

	// Prepare secret-named and ordinary workspace files plus a home secret.
	if err := os.WriteFile(filepath.Join(s.root, ".env"), []byte("TOKEN=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "plain.txt"), []byte("APP_ENV=dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.root, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "src", "held.go"), []byte("package src\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sshKey := filepath.Join(s.home, ".ssh", "id_rsa")
	if err := os.MkdirAll(filepath.Dir(sshKey), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sshKey, []byte("home-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	homeNpmrc := filepath.Join(s.home, ".npmrc")
	if err := os.WriteFile(homeNpmrc, []byte("//registry.npmjs.org/:_authToken=home-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.root, "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "app", ".npmrc"), []byte("registry=https://registry.npmjs.org/\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Assign src/held.go to dev so we can verify read-vs-edit claim behavior.
	assignRes := s.vfs("assign", map[string]any{
		"ipc_version":    vfsIPCVersion,
		"session_id":     rootSession,
		"caller_session": rootSession,
		"caller_agent":   "takt",
		"work_unit_id":   "unit-a",
		"agent_id":       "dev",
		"specialist":     "dev",
		"scope":          []string{"src/held.go"},
	})
	if assignRes.code != 0 || !strings.Contains(assignRes.stdout, `"ok":true`) {
		t.Fatalf("assign failed: exit %d %s %s", assignRes.code, assignRes.stdout, assignRes.stderr)
	}

	// 3. path-guard read: routes root orchestrator sensitive reads through sensitive_path approval,
	// hard-denies non-orchestrators, and allows claimed & plain files (including workspace .npmrc).
	for _, tc := range []struct {
		name  string
		field string
		path  string
	}{
		{"name-action", "action", ".env"},
		{"name-tool", "tool", filepath.Join(s.root, ".env")},
		{"home-tilde", "action", "~/.ssh/id_rsa"},
		{"home-abs", "action", sshKey},
		{"home-only-tilde", "action", "~/.npmrc"},
		{"home-only-abs", "action", homeNpmrc},
	} {
		orchRes := s.vfs("path-guard", map[string]any{
			"ipc_version":    vfsIPCVersion,
			"session_id":     rootSession,
			"caller_session": rootSession,
			"caller_agent":   "takt",
			tc.field:         "read",
			"resources":      []string{tc.path},
		})
		if orchRes.code != 0 || !strings.Contains(orchRes.stdout, `"ok":false`) || !strings.Contains(orchRes.stdout, `"error_code":"sensitive_path"`) {
			t.Errorf("path-guard read(takt, %s %q) = exit %d stdout=%s stderr=%s; want sensitive_path refusal", tc.name, tc.path, orchRes.code, orchRes.stdout, orchRes.stderr)
		}
		for _, agent := range []string{"pm", "verify", "dev"} {
			res := s.vfs("path-guard", map[string]any{
				"ipc_version":    vfsIPCVersion,
				"session_id":     rootSession,
				"caller_session": agent + "-host",
				"caller_agent":   agent,
				tc.field:         "read",
				"resources":      []string{tc.path},
			})
			if res.code == 0 {
				t.Errorf("path-guard read(%s, %s %q) succeeded unexpectedly: %s", agent, tc.name, tc.path, res.stdout)
			}
		}
	}
	for _, allowed := range []string{"plain.txt", "src/held.go", "app/.npmrc"} {
		for _, agent := range []string{"takt", "verify"} {
			callerSess := agent + "-host"
			if agent == "takt" {
				callerSess = rootSession
			}
			res := s.vfs("path-guard", map[string]any{
				"ipc_version":    vfsIPCVersion,
				"session_id":     rootSession,
				"caller_session": callerSess,
				"caller_agent":   agent,
				"action":         "read",
				"resources":      []string{allowed},
			})
			if res.code != 0 || !strings.Contains(res.stdout, `"ok":true`) {
				t.Errorf("path-guard read(%s, %q) = exit %d stdout=%s stderr=%s; want ok", agent, allowed, res.code, res.stdout, res.stderr)
			}
		}
	}

	// 4. path-guard edit: denies sensitive paths, claimed paths, and VFS authors; allows orchestrator on unclaimed plain files.
	if res := s.vfs("path-guard", map[string]any{
		"ipc_version":    vfsIPCVersion,
		"session_id":     rootSession,
		"caller_session": rootSession,
		"caller_agent":   "takt",
		"action":         "edit",
		"resources":      []string{"plain.txt"},
	}); res.code != 0 || !strings.Contains(res.stdout, `"ok":true`) {
		t.Errorf("path-guard edit(orch, plain.txt) = exit %d stdout=%s stderr=%s; want ok", res.code, res.stdout, res.stderr)
	}
	for _, tc := range []struct {
		name  string
		agent string
		path  string
	}{
		{"orch-name", "takt", ".env"},
		{"orch-home", "takt", "~/.ssh/id_rsa"},
		{"orch-home-only", "takt", "~/.npmrc"},
		{"orch-claimed", "takt", "src/held.go"},
		{"dev-native", "dev", "plain.txt"},
	} {
		res := s.vfs("path-guard", map[string]any{
			"ipc_version":    vfsIPCVersion,
			"session_id":     rootSession,
			"caller_session": rootSession,
			"caller_agent":   tc.agent,
			"action":         "edit",
			"resources":      []string{tc.path},
		})
		if res.code == 0 {
			t.Errorf("path-guard edit(%s %q) succeeded unexpectedly: %s", tc.name, tc.path, res.stdout)
		}
	}

	// 5. Conflicting action/tool is rejected, and retired edit-guard is rejected as unknown.
	if res := s.vfs("path-guard", map[string]any{
		"ipc_version":    vfsIPCVersion,
		"session_id":     rootSession,
		"caller_session": rootSession,
		"caller_agent":   "takt",
		"action":         "read",
		"tool":           "edit",
		"resources":      []string{"plain.txt"},
	}); res.code == 0 {
		t.Errorf("path-guard with conflicting action/tool succeeded unexpectedly: %s", res.stdout)
	}
	if res := s.vfs("edit-guard", map[string]any{
		"ipc_version":    vfsIPCVersion,
		"session_id":     rootSession,
		"caller_session": rootSession,
		"caller_agent":   "takt",
		"resources":      []string{"plain.txt"},
	}); res.code == 0 || !strings.Contains(res.stderr, "unknown vfs command") {
		t.Errorf("retired edit-guard = exit %d stderr=%q; want unknown vfs command", res.code, res.stderr)
	}
}
