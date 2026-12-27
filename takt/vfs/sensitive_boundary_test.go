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

package vfs_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

func TestSensitiveClassificationByBoundary(t *testing.T) {
	writeFile := func(t *testing.T, p string, body []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	modes := []struct {
		name              string
		boundary          string
		setEnv            bool
		allowWSNameSecret bool
	}{
		{name: "unset", setEnv: false, allowWSNameSecret: false},
		{name: "host", boundary: model.BoundaryHost, setEnv: true, allowWSNameSecret: false},
		{name: "sandbox", boundary: model.BoundarySandbox, setEnv: true, allowWSNameSecret: true},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			fakeHome := t.TempDir()
			t.Setenv("HOME", fakeHome)
			externalDir := t.TempDir()
			if mode.setEnv {
				t.Setenv(model.EnvBoundary, mode.boundary)
			} else {
				t.Setenv(model.EnvBoundary, "")
				if err := os.Unsetenv(model.EnvBoundary); err != nil {
					t.Fatal(err)
				}
			}

			homeSSH := filepath.Join(fakeHome, ".ssh", "id_rsa")
			homeEnv := filepath.Join(fakeHome, ".env")
			externalEnv := filepath.Join(externalDir, ".env")
			writeFile(t, homeSSH, []byte(syntheticPrivateKey()))
			writeFile(t, homeEnv, []byte(syntheticGitHubToken()))
			writeFile(t, externalEnv, []byte(syntheticGitHubToken()))

			f, root, state := newStore(t)
			wsNameSecrets := []string{".env", ".env.local", "server.key"}
			wsCredStores := []string{".aws/credentials", ".ssh/id_rsa", ".kube/config"}
			for _, rel := range append(append([]string{}, wsNameSecrets...), wsCredStores...) {
				writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), []byte(syntheticGitHubToken()))
			}

			orch := orchestrator(testSession)
			author, _ := delegate(t, f, state, testSession, "dev", "unit", "app.go")
			callIdx := 0
			checkPath := func(target string, wantAllowed bool, checkInspection bool) {
				t.Helper()
				for _, action := range []string{"read", "edit"} {
					err := f.GuardPath(orch, action, []string{target})
					if wantAllowed && err != nil {
						t.Errorf("GuardPath(%s, %q) = %v; want nil", action, target, err)
					}
					if !wantAllowed && !errors.Is(err, vfs.ErrScopeDenied) {
						t.Errorf("GuardPath(%s, %q) = %v; want ErrScopeDenied", action, target, err)
					}
				}
				if !checkInspection {
					return
				}
				callIdx++
				callID := fmt.Sprintf("boundary-%s-%d", mode.name, callIdx)
				err := f.StartNativeInspection(author, callID, "read", target)
				if wantAllowed {
					if err != nil {
						t.Errorf("StartNativeInspection(read, %q) = %v; want nil", target, err)
					} else if endErr := f.EndNativeInspection(author, callID); endErr != nil {
						t.Errorf("EndNativeInspection(%q) = %v", callID, endErr)
					}
				} else if !errors.Is(err, vfs.ErrScopeDenied) {
					t.Errorf("StartNativeInspection(read, %q) = %v; want ErrScopeDenied", target, err)
				}
			}

			for _, rel := range wsNameSecrets {
				checkPath(rel, mode.allowWSNameSecret, true)
				checkPath(filepath.Join(root, filepath.FromSlash(rel)), mode.allowWSNameSecret, false)
			}
			for _, rel := range wsCredStores {
				checkPath(rel, false, true)
				checkPath(filepath.Join(root, filepath.FromSlash(rel)), false, false)
			}
			for _, outside := range []string{homeSSH, homeEnv, externalEnv, "~/.ssh/id_rsa", "~/.env"} {
				checkPath(outside, false, true)
			}
		})
	}
}
