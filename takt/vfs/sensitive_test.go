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
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

// syntheticGitHubToken builds a Gitleaks-detectable token at runtime so test
// source never embeds a literal credential string.
func syntheticGitHubToken() string {
	return "GITHUB_TOKEN=" + "ghp_" + "aB3dE6gH9jK2mN5pQ8rS1tU4vW7xY0zA2bC4\n"
}

// syntheticPrivateKey builds a Gitleaks-detectable PEM private key block at
// runtime without storing a real key in source.
func syntheticPrivateKey() string {
	return "-----BEGIN " + "RSA PRIVATE KEY-----\n" + strings.Repeat("MIIEpAIBAAKCAQEA", 5) + "\n-----END " + "RSA PRIVATE KEY-----\n"
}

func TestGuardPathReadClassifiesCurrentPaths(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	f, root, _ := newStore(t)

	writeFile := func(p string, body []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }

	// Secret names are denied wherever they live and whenever they appear:
	// there is no startup snapshot to miss a later or skipped file.
	writeFile(ws(".env"), []byte(syntheticGitHubToken()))
	writeFile(ws("vendor/lib/.env.local"), []byte(syntheticGitHubToken()))
	writeFile(ws("deploy/tls.key"), []byte(syntheticPrivateKey()))
	writeFile(ws("oversized/.env"), bytes.Repeat([]byte("a"), 1<<20+128))
	writeFile(filepath.Join(fakeHome, "production.key"), []byte(syntheticPrivateKey()))
	writeFile(filepath.Join(fakeHome, "dotfiles", "aws-credentials"), []byte(syntheticGitHubToken()))
	if err := os.MkdirAll(filepath.Join(fakeHome, ".aws"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(fakeHome, "dotfiles", "aws-credentials"), filepath.Join(fakeHome, ".aws", "credentials")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ws(".env"), ws("innocent.txt")); err != nil {
		t.Fatal(err)
	}

	// Templates and ordinary files with historically blocked names stay readable.
	writeFile(ws(".env.example"), []byte("APP_ENV=development\n"))
	writeFile(ws("certs/certifi/cacert.pem"), []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"))
	writeFile(ws("credentials.json"), []byte(`{"provider":"local"}`+"\n"))
	writeFile(ws("go.sum"), []byte("example.com/m v1.0.0 h1:abc=\n"))
	writeFile(ws("app/.npmrc"), []byte("auto-install-peers=true\n"))
	if err := os.Symlink(ws("app"), ws("settings.env.d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ws("go.sum"), ws("alias.key")); err != nil {
		t.Fatal(err)
	}

	orch := orchestrator(testSession)
	for _, denied := range []string{".env", "vendor/lib/.env.local", "deploy/tls.key", "oversized/.env", "innocent.txt", "alias.key",
		"~/production.key", filepath.Join(fakeHome, "production.key"), "~/.aws/credentials"} {
		if err := f.GuardPath(orch, "read", []string{denied}); !errors.Is(err, vfs.ErrScopeDenied) {
			t.Errorf("GuardPath(read, %s) = %v; want ErrScopeDenied", denied, err)
		}
	}
	for _, allowed := range []string{".env.example", "certs/certifi/cacert.pem", "credentials.json", "go.sum", "app/.npmrc", "settings.env.d", "settings.env.d/.npmrc"} {
		if err := f.GuardPath(orch, "read", []string{allowed}); err != nil {
			t.Errorf("GuardPath(read, %s) = %v; want nil", allowed, err)
		}
	}

	// A secret created after the store opened is denied as well.
	writeFile(ws("later/.env"), []byte(syntheticGitHubToken()))
	if err := f.GuardPath(orch, "read", []string{"later/.env"}); !errors.Is(err, vfs.ErrScopeDenied) {
		t.Errorf("GuardPath(read, later/.env) = %v; want ErrScopeDenied", err)
	}
}

func TestGuardPathReadAndEditSingleClassifier(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	sshKey := filepath.Join(fakeHome, ".ssh", "id_rsa")
	if err := os.MkdirAll(filepath.Dir(sshKey), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sshKey, []byte("home-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	awsCreds := filepath.Join(fakeHome, ".aws", "credentials")
	if err := os.MkdirAll(filepath.Dir(awsCreds), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(awsCreds, []byte("aws-creds\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plain.txt"), []byte("APP_ENV=local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "app.go"), []byte("package app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "env-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sshKey, filepath.Join(root, "ssh-link")); err != nil {
		t.Fatal(err)
	}
	sshNested := filepath.Join(fakeHome, ".ssh", "keys")
	if err := os.MkdirAll(sshNested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sshNested, filepath.Join(root, "ssh-subdir-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(fakeHome, ".ssh", "future_id_rsa"), filepath.Join(root, "dangling-ssh-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src", "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "src", "nested"), filepath.Join(root, "src-nested-link")); err != nil {
		t.Fatal(err)
	}

	dev, _ := delegate(t, f, state, testSession, "dev", "unit", "src/app.go")
	orch := orchestrator(testSession)
	otherAgent := vfs.Caller{SessionID: testSession, HostSession: "other-host", Agent: "verify"}

	// Read denies secret names (direct, abs, symlink) and home credential stores.
	for _, denied := range []string{
		".env",
		filepath.Join(root, ".env"),
		"env-link",
		"ssh-link",
		"ssh-subdir-link/../id_rsa",
		filepath.Join(root, "ssh-subdir-link") + "/../id_rsa",
		"ssh-subdir-link/../future_id_rsa",
		"dangling-ssh-link",
		"~/.ssh/id_rsa",
		"~/.ssh",
		sshKey,
		awsCreds,
		filepath.Join(fakeHome, ".gitconfig"),
	} {
		if err := f.GuardPath(orch, "read", []string{denied}); !errors.Is(err, vfs.ErrScopeDenied) {
			t.Errorf("GuardPath(read, %q) = %v; want ErrScopeDenied", denied, err)
		}
		if err := f.GuardPath(orch, "edit", []string{denied}); !errors.Is(err, vfs.ErrScopeDenied) {
			t.Errorf("GuardPath(edit, %q) = %v; want ErrScopeDenied", denied, err)
		}
	}

	// Read allows non-sensitive workspace files, INCLUDING files held by another unit's write claim.
	for _, allowed := range []string{"plain.txt", "src/app.go", filepath.Join(root, "src", "app.go")} {
		if err := f.GuardPath(otherAgent, "read", []string{allowed}); err != nil {
			t.Errorf("GuardPath(verify, read, %q) = %v; want nil", allowed, err)
		}
		if err := f.GuardPath(orch, "read", []string{allowed}); err != nil {
			t.Errorf("GuardPath(orch, read, %q) = %v; want nil", allowed, err)
		}
	}

	// Edit allows orchestrator on unclaimed non-sensitive files, denies claimed files, and denies VFS authors.
	if err := f.GuardPath(orch, "edit", []string{"plain.txt"}); err != nil {
		t.Errorf("GuardPath(orch, edit, plain.txt) = %v; want nil", err)
	}
	if err := f.GuardPath(orch, "edit", []string{"src/app.go"}); err == nil || !strings.Contains(err.Error(), "held by claim_key") {
		t.Errorf("GuardPath(orch, edit, claimed src/app.go) = %v; want claim refusal", err)
	}
	if err := f.GuardPath(orch, "edit", []string{"src-nested-link/../app.go"}); err == nil || !strings.Contains(err.Error(), "held by claim_key") {
		t.Errorf("GuardPath(orch, edit, claimed via symlink/.. src-nested-link/../app.go) = %v; want claim refusal", err)
	}
	if err := f.GuardPath(dev, "edit", []string{"plain.txt"}); err == nil || !strings.Contains(err.Error(), "VFS authors cannot use native edit") {
		t.Errorf("GuardPath(dev, edit, plain.txt) = %v; want VFS author refusal", err)
	}

	// Unsupported action is rejected.
	if err := f.GuardPath(orch, "delete", []string{"plain.txt"}); !errors.Is(err, vfs.ErrIdentity) {
		t.Errorf("GuardPath(orch, delete) = %v; want ErrIdentity", err)
	}
}

func TestSandboxAllowsToolchainAndVenvCABundles(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	sshKey := filepath.Join(fakeHome, ".ssh", "id_rsa")
	if err := os.MkdirAll(filepath.Dir(sshKey), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sshKey, []byte("home-ssh-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	toolDir := t.TempDir()
	toolCert := filepath.Join(toolDir, "cpython", "lib", "certifi", "cacert.pem")
	toolEnvDirFile := filepath.Join(toolDir, "runtime.env.1", "ca.txt")
	for path, body := range map[string]string{
		toolCert:       "ca-bundle-ok\n",
		toolEnvDirFile: "external-env-dir-ok\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("UV_PYTHON_INSTALL_DIR", toolDir)

	f, root, state := newStore(t)
	venvCert := filepath.Join(root, ".venv", "lib", "certifi", "cacert.pem")
	envDirReadme := filepath.Join(root, "docs", "settings.env.d", "readme.md")
	envDirSecret := filepath.Join(root, "docs", "settings.env.d", ".env.local")
	wsSSHSecret := filepath.Join(root, "docs", ".ssh", "id_rsa")
	for path, body := range map[string]string{
		venvCert:     "venv-ca-ok\n",
		envDirReadme: "env-dir-readme-ok\n",
		envDirSecret: syntheticGitHubToken(),
		wsSSHSecret:  syntheticPrivateKey(),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wsSecret := filepath.Join(root, ".env")
	if err := os.WriteFile(wsSecret, []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	outboxProducer := vfs.Caller{SessionID: testSession, HostSession: "outbox-host", Agent: "analyst"}
	orch := orchestrator(testSession)

	if err := f.GuardPath(orch, "read", []string{"docs/settings.env.d", "docs/settings.env.d/readme.md"}); err != nil {
		t.Fatalf("GuardPath(read, settings.env.d) = %v; want nil", err)
	}
	if err := f.GuardPath(orch, "read", []string{"docs/settings.env.d/.env.local"}); !errors.Is(err, vfs.ErrScopeDenied) {
		t.Fatalf("GuardPath(read, settings.env.d/.env.local) = %v; want ErrScopeDenied", err)
	}

	// Both UV_PYTHON_INSTALL_DIR and workspace .venv CA bundles, plus ordinary
	// files inside *.env.* directories, are readable across read-only, outbox, and staged shells.
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		cmd    string
		want   string
	}{
		{"ro-tool-ca", verifier, "cat " + toolCert, "ca-bundle-ok"},
		{"ro-tool-env-dir", verifier, "cat " + toolEnvDirFile, "external-env-dir-ok"},
		{"ro-venv-ca", verifier, "cat .venv/lib/certifi/cacert.pem", "venv-ca-ok"},
		{"ro-env-dir-readme", verifier, "cat docs/settings.env.d/readme.md", "env-dir-readme-ok"},
		{"outbox-env-dir-readme", outboxProducer, "cat docs/settings.env.d/readme.md", "env-dir-readme-ok"},
		{"staged-tool-ca", c, "cat " + toolCert, "ca-bundle-ok"},
		{"staged-tool-env-dir", c, "cat " + toolEnvDirFile, "external-env-dir-ok"},
		{"staged-venv-ca", c, "cat .venv/lib/certifi/cacert.pem", "venv-ca-ok"},
		{"staged-env-dir-readme", c, "cat docs/settings.env.d/readme.md", "env-dir-readme-ok"},
	} {
		if status, out, serr := runConfined(t, f, tc.caller, tc.name, tc.cmd); status != 0 || !strings.Contains(out, tc.want) {
			t.Fatalf("%s failed (%d): out=%q stderr=%q", tc.name, status, out, serr)
		}
	}

	// HomeSecretPaths, credential-store directories, and secret-named workspace files remain denied.
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		cmd    string
	}{
		{"ro-home-ssh", verifier, "cat " + sshKey},
		{"ro-ws-secret", verifier, "cat .env"},
		{"ro-env-dir-secret", verifier, "cat docs/settings.env.d/.env.local"},
		{"ro-ws-ssh-dir", verifier, "cat docs/.ssh/id_rsa"},
		{"outbox-env-dir-secret", outboxProducer, "cat docs/settings.env.d/.env.local"},
		{"outbox-ws-ssh-dir", outboxProducer, "cat docs/.ssh/id_rsa"},
		{"staged-home-ssh", c, "cat " + sshKey},
		{"staged-ws-secret", c, "cat .env"},
		{"staged-env-dir-secret", c, "cat docs/settings.env.d/.env.local"},
		{"staged-ws-ssh-dir", c, "cat docs/.ssh/id_rsa"},
	} {
		if status, out, _ := runConfined(t, f, tc.caller, tc.name, tc.cmd); status == 0 || strings.Contains(out, "home-ssh-secret") || strings.Contains(out, "ghp_") || strings.Contains(out, "PRIVATE KEY") {
			t.Fatalf("%s leaked secret (%d): out=%q", tc.name, status, out)
		}
	}
}
