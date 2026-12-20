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
	"slices"
	"strings"
	"testing"
)

func TestVFSScanSecretsAndPathGuard(t *testing.T) {
	bin := buildTaktAI(t)
	s := newSession(t, bin)

	// Prepare preexisting secret and non-secret workspace files plus a home secret.
	secretToken := "GITHUB_TOKEN=" + "ghp_" + "aB3dE6gH9jK2mN5pQ8rS1tU4vW7xY0zA2bC4\n"
	if err := os.WriteFile(filepath.Join(s.root, ".env"), []byte(secretToken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "plain.env"), []byte("APP_ENV=dev\n"), 0o600); err != nil {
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

	// 1. scan-secrets runs with --workspace/--state and no stdin, returning sorted paths.
	scanRes := s.run("vfs", "scan-secrets", "--workspace", s.root, "--state", s.state)
	if scanRes.code != 0 {
		t.Fatalf("vfs scan-secrets exit %d: stdout=%s stderr=%s", scanRes.code, scanRes.stdout, scanRes.stderr)
	}
	var scanned struct {
		OK    bool     `json:"ok"`
		Paths []string `json:"paths"`
	}
	scanRes.decode(t, &scanned)
	if !scanned.OK || !slices.Equal(scanned.Paths, []string{".env"}) {
		t.Fatalf("scan-secrets = %+v; want ok=true paths=[.env]", scanned)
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

	// 3. path-guard read: denies scanned secrets and HomeSecretPaths, allows claimed & plain files.
	for _, tc := range []struct {
		name  string
		field string
		path  string
	}{
		{"scanned-action", "action", ".env"},
		{"scanned-tool", "tool", filepath.Join(s.root, ".env")},
		{"home-tilde", "action", "~/.ssh/id_rsa"},
		{"home-abs", "action", sshKey},
	} {
		res := s.vfs("path-guard", map[string]any{
			"ipc_version":    vfsIPCVersion,
			"session_id":     rootSession,
			"caller_session": rootSession,
			"caller_agent":   "takt",
			tc.field:         "read",
			"resources":      []string{tc.path},
		})
		if res.code == 0 {
			t.Errorf("path-guard read(%s %q) succeeded unexpectedly: %s", tc.name, tc.path, res.stdout)
		}
	}
	for _, allowed := range []string{"plain.env", "src/held.go"} {
		res := s.vfs("path-guard", map[string]any{
			"ipc_version":    vfsIPCVersion,
			"session_id":     rootSession,
			"caller_session": "verify-host",
			"caller_agent":   "verify",
			"action":         "read",
			"resources":      []string{allowed},
		})
		if res.code != 0 || !strings.Contains(res.stdout, `"ok":true`) {
			t.Errorf("path-guard read(%q) = exit %d stdout=%s stderr=%s; want ok", allowed, res.code, res.stdout, res.stderr)
		}
	}

	// 4. path-guard edit: denies sensitive paths, claimed paths, and VFS authors; allows orchestrator on unclaimed plain files.
	if res := s.vfs("path-guard", map[string]any{
		"ipc_version":    vfsIPCVersion,
		"session_id":     rootSession,
		"caller_session": rootSession,
		"caller_agent":   "takt",
		"action":         "edit",
		"resources":      []string{"plain.env"},
	}); res.code != 0 || !strings.Contains(res.stdout, `"ok":true`) {
		t.Errorf("path-guard edit(orch, plain.env) = exit %d stdout=%s stderr=%s; want ok", res.code, res.stdout, res.stderr)
	}
	for _, tc := range []struct {
		name  string
		agent string
		path  string
	}{
		{"orch-scanned", "takt", ".env"},
		{"orch-home", "takt", "~/.ssh/id_rsa"},
		{"orch-claimed", "takt", "src/held.go"},
		{"dev-native", "dev", "plain.env"},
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
		"resources":      []string{"plain.env"},
	}); res.code == 0 {
		t.Errorf("path-guard with conflicting action/tool succeeded unexpectedly: %s", res.stdout)
	}
	if res := s.vfs("edit-guard", map[string]any{
		"ipc_version":    vfsIPCVersion,
		"session_id":     rootSession,
		"caller_session": rootSession,
		"caller_agent":   "takt",
		"resources":      []string{"plain.env"},
	}); res.code == 0 || !strings.Contains(res.stderr, "unknown vfs command") {
		t.Errorf("retired edit-guard = exit %d stderr=%q; want unknown vfs command", res.code, res.stderr)
	}
}
