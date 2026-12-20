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
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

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

func scanWorkspaceSecrets(t *testing.T, root, state string) []string {
	t.Helper()
	paths, err := vfs.ScanWorkspaceSecrets(root, state)
	if err != nil {
		t.Fatalf("ScanWorkspaceSecrets(%q, %q) error = %v", root, state, err)
	}
	return paths
}

func TestScanWorkspaceSecretsRulesAndPersistence(t *testing.T) {
	f, root, state := newStore(t)

	writeFile := func(rel string, body []byte) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Preexisting workspace files carrying real secrets must be detected.
	writeFile(".env", []byte(syntheticGitHubToken()))
	writeFile("config/signing.pem", []byte(syntheticPrivateKey()))

	// Non-secret files with historically blocked names must NOT be detected.
	writeFile(".env.example", []byte("APP_ENV=development\nPORT=8080\n"))
	writeFile("certs/certifi/cacert.pem", []byte("-----BEGIN CERTIFICATE-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8A\n-----END CERTIFICATE-----\n"))
	writeFile("secrets/readme.txt", []byte("No secrets stored here.\n"))
	writeFile("credentials.json", []byte(`{"provider":"local","debug":true}`+"\n"))

	// Skipped directories: .git and heavyIgnoredDirs.
	writeFile(".git/secret.txt", []byte(syntheticGitHubToken()))
	writeFile("node_modules/pkg/secret.env", []byte(syntheticGitHubToken()))
	writeFile(".venv/lib/certifi/cacert.pem", []byte(syntheticGitHubToken()))
	writeFile("vendor/lib/token.txt", []byte(syntheticGitHubToken()))

	// Oversized file (> 1 MiB) is skipped.
	oversized := append([]byte(syntheticGitHubToken()), bytes.Repeat([]byte("a"), 1<<20+128)...)
	writeFile("oversized.txt", oversized)

	// Symlink to a secret outside root is never followed.
	outsideSecret := filepath.Join(t.TempDir(), "outside.env")
	if err := os.WriteFile(outsideSecret, []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(root, "link-secret.env")); err != nil {
		t.Fatal(err)
	}

	// Non-regular file (FIFO) is skipped without blocking.
	if err := unix.Mkfifo(filepath.Join(root, "secret.fifo"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := scanWorkspaceSecrets(t, root, state)
	want := []string{".env", "config/signing.pem"}
	if !slices.Equal(got, want) {
		t.Fatalf("ScanWorkspaceSecrets() = %v; want %v", got, want)
	}

	info, err := os.Stat(filepath.Join(state, "secrets.json"))
	if err != nil {
		t.Fatalf("stat secrets.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("secrets.json perm = %o; want 0600", info.Mode().Perm())
	}

	// Files created AFTER startup scan are never added to the persisted store.
	writeFile("post-scan.env", []byte(syntheticGitHubToken()))

	orch := orchestrator(testSession)
	if err := f.GuardPath(orch, "read", []string{"post-scan.env"}); err != nil {
		t.Errorf("GuardPath(read, post-scan.env) = %v; want nil", err)
	}
	if err := f.GuardPath(orch, "read", []string{".env"}); !errors.Is(err, vfs.ErrScopeDenied) {
		t.Errorf("GuardPath(read, .env) = %v; want ErrScopeDenied", err)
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
	if err := os.WriteFile(filepath.Join(root, "plain.env"), []byte("APP_ENV=local\n"), 0o600); err != nil {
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
	scanWorkspaceSecrets(t, root, state)

	dev, _ := delegate(t, f, state, testSession, "dev", "unit", "src/app.go")
	orch := orchestrator(testSession)
	otherAgent := vfs.Caller{SessionID: testSession, HostSession: "other-host", Agent: "verify"}

	// Read denies preexisting scanned secrets (direct, abs, symlink) and home credential stores.
	for _, denied := range []string{
		".env",
		filepath.Join(root, ".env"),
		"env-link",
		"ssh-link",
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
	for _, allowed := range []string{"plain.env", "src/app.go", filepath.Join(root, "src", "app.go")} {
		if err := f.GuardPath(otherAgent, "read", []string{allowed}); err != nil {
			t.Errorf("GuardPath(verify, read, %q) = %v; want nil", allowed, err)
		}
		if err := f.GuardPath(orch, "read", []string{allowed}); err != nil {
			t.Errorf("GuardPath(orch, read, %q) = %v; want nil", allowed, err)
		}
	}

	// Edit allows orchestrator on unclaimed non-sensitive files, denies claimed files, and denies VFS authors.
	if err := f.GuardPath(orch, "edit", []string{"plain.env"}); err != nil {
		t.Errorf("GuardPath(orch, edit, plain.env) = %v; want nil", err)
	}
	if err := f.GuardPath(orch, "edit", []string{"src/app.go"}); err == nil || !strings.Contains(err.Error(), "held by claim_key") {
		t.Errorf("GuardPath(orch, edit, claimed src/app.go) = %v; want claim refusal", err)
	}
	if err := f.GuardPath(dev, "edit", []string{"plain.env"}); err == nil || !strings.Contains(err.Error(), "VFS authors cannot use native edit") {
		t.Errorf("GuardPath(dev, edit, plain.env) = %v; want VFS author refusal", err)
	}

	// Unsupported action is rejected.
	if err := f.GuardPath(orch, "delete", []string{"plain.env"}); !errors.Is(err, vfs.ErrIdentity) {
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
	if err := os.MkdirAll(filepath.Dir(toolCert), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolCert, []byte("ca-bundle-ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UV_PYTHON_INSTALL_DIR", toolDir)

	f, root, state := newStore(t)
	venvCert := filepath.Join(root, ".venv", "lib", "certifi", "cacert.pem")
	if err := os.MkdirAll(filepath.Dir(venvCert), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(venvCert, []byte("venv-ca-ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsSecret := filepath.Join(root, ".env")
	if err := os.WriteFile(wsSecret, []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	scanWorkspaceSecrets(t, root, state)

	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)

	// Both UV_PYTHON_INSTALL_DIR and workspace .venv CA bundles are readable.
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		cmd    string
		want   string
	}{
		{"ro-tool-ca", verifier, "cat " + toolCert, "ca-bundle-ok"},
		{"ro-venv-ca", verifier, "cat .venv/lib/certifi/cacert.pem", "venv-ca-ok"},
		{"staged-tool-ca", c, "cat " + toolCert, "ca-bundle-ok"},
		{"staged-venv-ca", c, "cat .venv/lib/certifi/cacert.pem", "venv-ca-ok"},
	} {
		if status, out, serr := runConfined(t, f, tc.caller, tc.name, tc.cmd); status != 0 || !strings.Contains(out, tc.want) {
			t.Fatalf("%s failed (%d): out=%q stderr=%q", tc.name, status, out, serr)
		}
	}

	// HomeSecretPaths and preexisting scanned workspace secrets remain denied.
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		cmd    string
	}{
		{"ro-home-ssh", verifier, "cat " + sshKey},
		{"ro-ws-secret", verifier, "cat .env"},
		{"staged-home-ssh", c, "cat " + sshKey},
		{"staged-ws-secret", c, "cat .env"},
	} {
		if status, out, _ := runConfined(t, f, tc.caller, tc.name, tc.cmd); status == 0 || strings.Contains(out, "home-ssh-secret") || strings.Contains(out, "ghp_") {
			t.Fatalf("%s leaked secret (%d): out=%q", tc.name, status, out)
		}
	}
}
