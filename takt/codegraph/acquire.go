// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

// Package codegraph keeps the codebase-exploration MCP wiring in one place so every agent target shares the same setup and checks.
package codegraph

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rou-cru/takt-ai/takt/internal/semver"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// CodegraphVersion pins the oldest release Takt accepts and installs, so
// resolution and installation cannot drift apart.
const CodegraphVersion = "1.6.7"

const (
	// codegraphDirectoryMode keeps the installed tool directory traversable by its owner.
	codegraphDirectoryMode os.FileMode = 0o755
	// codegraphFileMode keeps the install's project files readable and owner-writable.
	codegraphFileMode os.FileMode = 0o644
)

// npmPackage names the distribution Acquire installs; its per-platform
// optional dependency carries the native bundle.
const npmPackage = "@colbymchenry/codegraph"

// BinaryName is the CodeGraph executable looked up on PATH and linked by npm.
const BinaryName = "codegraph"

// Managed install layout: npm's link directory and the project files `npm ci` reads.
const (
	nodeModulesDir  = "node_modules"
	npmBinDir       = ".bin"
	packageLockFile = "package-lock.json"
)

// npm command line of the managed install.
const (
	npmCommand     = "npm"
	npmCI          = "ci"
	npmPrefixFlag  = "--prefix"
	npmNoFund      = "--no-fund"
	npmNoAudit     = "--no-audit"
	npmLogLevelErr = "--loglevel=error"
)

// package.json keys and values of the managed install project.
const (
	packageKeyName         = "name"
	packageKeyPrivate      = "private"
	packageKeyDependencies = "dependencies"
	packageName            = "takt-codegraph"
)

// CodeGraph CLI subcommands and flags, the single home of its CLI tokens.
const (
	CommandInit     = "init"
	CommandIndex    = "index"
	CommandSync     = "sync"
	CommandStatus   = "status"
	CommandNode     = "node"
	CommandImpact   = "impact"
	CommandQuery    = "query"
	CommandServe    = "serve"
	FlagProject     = "-p"
	FlagFile        = "-f"
	FlagSymbolsOnly = "--symbols-only"
	FlagJSON        = "-j"
	FlagDepth       = "-d"
	FlagLimit       = "-l"
	QueryLimit      = "100"
)

// CodeGraph CLI arguments and the status output that marks a missing index.
const (
	yesFlag           = "--yes"
	versionFlag       = "--version"
	mcpFlag           = "--mcp"
	notInitializedOut = "not initialized"
)

// pinnedLock is the npm lockfile for CodegraphVersion: the integrity digest of
// the package and of every platform bundle it can pull. `npm ci` installs only
// what it lists and refuses a tarball that does not match, and refuses a
// lockfile that does not agree with the package.json written from
// CodegraphVersion.
//
// Regenerate it with the new version, inside a container:
//
//	npm install --package-lock-only --ignore-scripts @colbymchenry/codegraph@<version>
//
//go:embed codegraph.package-lock.json
var pinnedLock []byte

// ManagedMarkerKey is a regular file inside the managed install; the ownership manifest tracks it
// because it holds files, not directories, and the rest of the tree is removed with it.
const ManagedMarkerKey = ManagedPrefixKey + "/node_modules/@colbymchenry/codegraph/npm-shim.js"

// ManagedPrefixKey keeps the manifest marker, resolution and uninstall
// agreeing on where the managed tree lives.
const ManagedPrefixKey = model.CodegraphManagedPrefixKey

// runCommand runs a CodeGraph command from the workspace, so status and init
// see the project the agent will query.
func runCommand(ctx context.Context, binary, workspace string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workspace
	return cmd.CombinedOutput()
}

// ManagedPrefix is where Takt installs its own copy: <root>/.takt-ai/codegraph
func ManagedPrefix(root string) string {
	return model.CodegraphManagedPrefix(root)
}

// ManagedBinaryPath names the launcher npm links, the absolute command
// injection writes into the MCP entry.
func ManagedBinaryPath(root string) string {
	return filepath.Join(ManagedPrefix(root), nodeModulesDir, npmBinDir, BinaryName)
}

// Resolve is read-only. Order: (1) `codegraph` on PATH whose `--version` >= CodegraphVersion,
// (2) ManagedBinaryPath(root) if it exists and reports >= CodegraphVersion. Returns absolute path.
func Resolve(root string) (string, bool) {
	candidates := []string{}
	if onPath, err := exec.LookPath(BinaryName); err == nil {
		candidates = append(candidates, onPath)
	}
	candidates = append(candidates, ManagedBinaryPath(root))
	return resolveBinary(candidates, func(absolute string) bool {
		version, err := VerifyVersion(absolute)
		return err == nil && compatibleVersion(version)
	})
}

// resolveBinary picks the first candidate that is compatible, preserving the
// intended priority of PATH over the managed copy.
func resolveBinary(candidates []string, isCompatible func(absolute string) bool) (string, bool) {
	for _, candidate := range candidates {
		absolute, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if info, err := os.Stat(absolute); err != nil || info.IsDir() {
			continue
		}
		if isCompatible(absolute) {
			return absolute, true
		}
	}
	return model.Empty, false
}

// Acquire returns Resolve's path when found; otherwise installs the pinned npm package into
// ManagedPrefix(root) so the MCP entry can point at an absolute path instead of relying on PATH.
func Acquire(ctx context.Context, root string) (string, error) {
	if path, found := Resolve(root); found {
		return path, nil
	}
	prefix := ManagedPrefix(root)
	if err := os.MkdirAll(prefix, codegraphDirectoryMode); err != nil {
		return model.Empty, fmt.Errorf(texts.CodeGraphPrepareInstallDirFmt, err)
	}
	if err := writePinnedProject(prefix); err != nil {
		return model.Empty, err
	}
	output, err := exec.CommandContext(ctx, npmCommand, npmCI, npmPrefixFlag, prefix, npmNoFund, npmNoAudit, npmLogLevelErr).CombinedOutput()
	if err != nil {
		return model.Empty, fmt.Errorf(texts.CodeGraphNpmInstallFmt, CodegraphVersion, err, strings.TrimSpace(string(output)))
	}
	path, found := Resolve(root)
	if !found {
		return model.Empty, fmt.Errorf(texts.CodeGraphNotUsableFmt, CodegraphVersion, ManagedBinaryPath(root))
	}
	return path, nil
}

// writePinnedProject writes the package.json and the lockfile `npm ci` installs
// from into prefix, so what lands there is the locked release and nothing else.
func writePinnedProject(prefix string) error {
	manifest, err := json.Marshal(map[string]any{
		packageKeyName:         packageName,
		packageKeyPrivate:      true,
		packageKeyDependencies: map[string]string{npmPackage: CodegraphVersion},
	})
	if err != nil {
		return err
	}
	for name, content := range map[string][]byte{model.PackageJSONFile: manifest, packageLockFile: pinnedLock} {
		if err := os.WriteFile(filepath.Join(prefix, name), content, codegraphFileMode); err != nil {
			return fmt.Errorf(texts.CodeGraphWriteProjectFmt, name, err)
		}
	}
	return nil
}

// EnsureIndexed initializes CodeGraph once for a workspace before its MCP
// server is started. Existing indexes are validated and left to CodeGraph's
// serve-time reconciliation; a broken existing index is reported, not reset.
func EnsureIndexed(ctx context.Context, binary, workspace string) error {
	if strings.TrimSpace(binary) == model.Empty {
		return fmt.Errorf(texts.CodeGraphBinaryRequired)
	}
	if strings.TrimSpace(workspace) == model.Empty {
		return fmt.Errorf(texts.CodeGraphWorkspaceRequired)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf(texts.ResolveHomeDirFmt, err)
	}
	same, err := sameDirectory(workspace, home)
	if err != nil {
		return fmt.Errorf(texts.CodeGraphCompareHomeFmt, err)
	}
	if same {
		return fmt.Errorf(texts.CodeGraphHomeRefusedFmt, home)
	}
	output, err := runCommand(ctx, binary, workspace, CommandStatus, workspace)
	if err != nil {
		return fmt.Errorf(texts.CodeGraphCheckIndexFmt, workspace, err, strings.TrimSpace(string(output)))
	}
	needsInit := strings.Contains(strings.ToLower(string(output)), notInitializedOut)
	if !needsInit {
		return nil
	}
	output, err = runCommand(ctx, binary, workspace, CommandInit, yesFlag, workspace)
	if err != nil {
		return fmt.Errorf(texts.CodeGraphInitIndexFmt, workspace, err, strings.TrimSpace(string(output)))
	}
	if output, err := runCommand(ctx, binary, workspace, CommandStatus, workspace); err != nil {
		return fmt.Errorf(texts.CodeGraphVerifyIndexFmt, workspace, err, strings.TrimSpace(string(output)))
	} else if strings.Contains(strings.ToLower(string(output)), notInitializedOut) {
		return fmt.Errorf(texts.CodeGraphStillUninitFmt, workspace)
	}
	return nil
}

func sameDirectory(left, right string) (bool, error) {
	leftInfo, err := os.Stat(left)
	if err != nil {
		return false, err
	}
	rightInfo, err := os.Stat(right)
	if err != nil {
		return false, err
	}
	return os.SameFile(leftInfo, rightInfo), nil
}

// VerifyVersion runs `<binary> --version` so broken installs fail fast with a clear error.
func VerifyVersion(binary string) (string, error) {
	out, err := exec.CommandContext(context.Background(), binary, versionFlag).Output()
	if err != nil {
		return model.Empty, fmt.Errorf(texts.CodeGraphVersionFailedFmt, err)
	}
	version := strings.TrimSpace(string(out))
	if version == model.Empty {
		return model.Empty, fmt.Errorf(texts.CodeGraphVersionEmpty)
	}
	return version, nil
}

// compatibleVersion accepts only a parseable version at or above the pin, so
// a garbled probe never passes as compatible.
func compatibleVersion(output string) bool {
	return semver.AtLeast(strings.TrimSpace(output), CodegraphVersion)
}
