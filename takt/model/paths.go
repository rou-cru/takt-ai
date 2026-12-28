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

package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/rou-cru/takt-ai/takt/texts"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// OpenCode's home-relative configuration paths and the plugin filenames Takt
// deploys into its plugin directory.
const (
	// OpenCodeConfigDir is OpenCode's configuration directory under home.
	OpenCodeConfigDir = ".config/opencode"
	// OpenCodeConfigFile is OpenCode's configuration filename.
	OpenCodeConfigFile = "opencode.json"
	// OpenCodeConfigRelativePath is the slash-separated manifest path owned by OpenCode.
	OpenCodeConfigRelativePath = OpenCodeConfigDir + "/" + OpenCodeConfigFile
	// OpenCodeCLIConfigFile is the terminal client's configuration filename.
	OpenCodeCLIConfigFile = "cli.json"
	// OpenCodeCLIConfigRelativePath is the slash-separated manifest path of the terminal client configuration.
	OpenCodeCLIConfigRelativePath = OpenCodeConfigDir + "/" + OpenCodeCLIConfigFile
	// OpenCodeSkillsSubdir is the directory, relative to OpenCode's configuration
	// directory, that its skill tool loads skills from.
	OpenCodeSkillsSubdir = "skills"
	// OpenCodeSkillsDir is the home-relative form of OpenCodeSkillsSubdir.
	OpenCodeSkillsDir = OpenCodeConfigDir + "/" + OpenCodeSkillsSubdir
	// OpenCodeToolOutputDir is the home-relative directory where OpenCode saves
	// a truncated tool result's full output and points the agent to it.
	OpenCodeToolOutputDir = ".local/share/opencode/tool-output"
	// OpenCodeTempDirName is the directory under the system temporary directory
	// that OpenCode advertises to every agent as its temporary directory.
	OpenCodeTempDirName = "opencode"

	// ArchifySkillID is the upstream Archify skill directory name OpenCode discovers.
	ArchifySkillID = "archify"
	// ArchifySkillRelDir is the home-relative slash path of the installed Archify skill.
	ArchifySkillRelDir = OpenCodeSkillsDir + "/" + ArchifySkillID
	// ArchifyBinaryRelPath is the home-relative slash path of Archify's Node CLI entrypoint.
	ArchifyBinaryRelPath = ArchifySkillRelDir + "/bin/archify.mjs"
	// ArchifyLauncherRelPath is the home-relative slash path of the Takt launcher
	// agents run Archify through, deployed with the takt-archify bridge skill.
	ArchifyLauncherRelPath = OpenCodeSkillsDir + "/takt-archify/scripts/archify.mjs"
	// ArchifyManagedMarkerKey is the receipt Takt writes into the Archify tree it
	// extracts, tracked in the ownership manifest for a Takt-managed install.
	ArchifyManagedMarkerKey = ArchifySkillRelDir + "/.takt-receipt"

	// OpenCodePluginsDir is the directory OpenCode loads plugins from.
	OpenCodePluginsDir = "plugins"
	// VFSPluginFile is the deployed governed-VFS plugin filename.
	VFSPluginFile = "takt-vfs.ts"
)

// MCP object keys per target native config.
const (
	// MCPKeyOpenCode is the top-level MCP map key in opencode.json.
	MCPKeyOpenCode = "mcp"
	// MCPServersKeyOpenCode is the object under mcp that holds one entry per
	// server; OpenCode V2 nests them there instead of directly under mcp.
	MCPServersKeyOpenCode = "servers"
)

// EnvStateDir overrides the per-user base directory for Takt's private
// workspace state (VFS, execution history, and event stores).
const EnvStateDir = "TAKT_STATE_DIR"

// Environment entries: the name/value separator and the variables Takt reads or forwards.
const (
	// EnvAssign separates a variable name from its value in an environment entry.
	EnvAssign = "="
	// EnvHome names the user's home directory variable.
	EnvHome = "HOME"
	// EnvPath names the executable search path variable.
	EnvPath = "PATH"
)

// EnvXDGStateHome names the XDG base directory variable for user state files.
const EnvXDGStateHome = "XDG_STATE_HOME"

// DefaultStateHome is the home-relative state base directory when
// EnvXDGStateHome is unset, as the XDG Base Directory specification defines it.
const DefaultStateHome = ".local/state"

// StateAppDirName keeps every Takt state path under one application
// directory, so the layout has one root.
const StateAppDirName = "takt-ai"

// WorkspacesDirName is the directory under the state root that holds each
// workspace's private state, keyed by WorkspacePathHash.
const WorkspacesDirName = "workspaces"

// workspaceStateHashLen is the hex length of a WorkspacePathHash key.
const workspaceStateHashLen = 16

// StateDirName names Takt's state directory every component reads, so none
// invents a private location. A workspace's private state never lives in the
// workspace: it lives under <state>/workspaces/<hash>/ (WorkspaceStateRoot).
const StateDirName = ".takt-ai"

// CodegraphDirName names the workspace-relative CodeGraph index directory.
const CodegraphDirName = ".codegraph"

// OutboxDirName is the single workspace-relative directory where specialists
// may place generated assets the VFS cannot carry (such as incompatible
// multimedia binaries) awaiting orchestrator review and promotion.
const OutboxDirName = ".takt-outbox"

// EventStoreFileName fixes the store's name under the workspace state root,
// so writers and readers find it without a second path definition.
const EventStoreFileName = "events.db"

// StateStoreBusyPragma is the SQLite pragma every connection to Takt's private
// state stores sets, so a writer or reader waits, bounded, for another
// process's lock instead of failing with SQLITE_BUSY.
const StateStoreBusyPragma = "busy_timeout(5000)"

// readOnlyStoreQuery opens a store read-only under the same bounded wait.
var readOnlyStoreQuery = url.Values{"mode": {"ro"}, "_pragma": {StateStoreBusyPragma}}.Encode()

// ReadOnlyStoreDSN is the read-only data source of the SQLite store at path,
// with the bounded busy wait, so a reader never fails a concurrent writer.
func ReadOnlyStoreDSN(path string) string {
	return (&url.URL{Scheme: SQLiteDSNScheme, OmitHost: true, Path: path, RawQuery: readOnlyStoreQuery}).String()
}

// StateRoot returns the base directory for Takt's private per-workspace state,
// outside any workspace tree: EnvStateDir when set, else StateAppDirName under
// EnvXDGStateHome, else StateAppDirName under DefaultStateHome in the home directory.
func StateRoot() (string, error) {
	if dir := strings.TrimSpace(os.Getenv(EnvStateDir)); dir != Empty {
		return filepath.Abs(dir)
	}
	if xdg := strings.TrimSpace(os.Getenv(EnvXDGStateHome)); xdg != Empty {
		abs, err := filepath.Abs(xdg)
		if err != nil {
			return Empty, err
		}
		return filepath.Join(abs, StateAppDirName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Empty, err
	}
	return filepath.Join(home, filepath.FromSlash(DefaultStateHome), StateAppDirName), nil
}

// WorkspaceStateRoot returns the private state directory for workspace, outside
// the workspace tree itself, keyed by a truncated SHA-256 of its canonical path.
// It returns an error when the resolved state root lies inside or equals the
// canonical workspace, including the default home state root when workspace is
// the home directory.
func WorkspaceStateRoot(workspace string) (string, error) {
	root, err := StateRoot()
	if err != nil {
		return Empty, err
	}
	stateDir := filepath.Join(root, WorkspacesDirName, WorkspacePathHash(workspace))
	ws := canonicalWorkspacePath(workspace)
	for _, candidate := range []string{root, stateDir} {
		if rel, err := filepath.Rel(ws, canonicalWorkspacePath(candidate)); err == nil && (rel == CurrentDir || filepath.IsLocal(rel)) {
			return Empty, fmt.Errorf(texts.ModelStateDirInsideWorkspaceFmt, root, workspace, EnvStateDir)
		}
	}
	return stateDir, nil
}

// WorkspacePathHash keys a workspace's private state by its canonical path,
// so the same workspace resolves to one directory however its path was
// written.
func WorkspacePathHash(workspace string) string {
	canonical := canonicalWorkspacePath(workspace)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])[:workspaceStateHashLen]
}

func canonicalWorkspacePath(workspace string) string {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return filepath.Clean(workspace)
	}
	ancestor := abs
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return abs
		}
		ancestor = parent
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return abs
	}
	rel, err := filepath.Rel(ancestor, abs)
	if err != nil || rel == CurrentDir {
		return resolved
	}
	return filepath.Join(resolved, rel)
}

// CodegraphManagedPrefixKey is the root-relative slash path of the managed CodeGraph install.
const CodegraphManagedPrefixKey = StateDirName + "/codegraph"

// CodegraphManagedPrefix is where Takt installs its own CodeGraph copy: <root>/.takt-ai/codegraph.
func CodegraphManagedPrefix(root string) string {
	return filepath.Join(root, filepath.FromSlash(CodegraphManagedPrefixKey))
}

// ArchifySkillDir resolves the installed Archify tree, so acquisition,
// ownership and removal address the same location.
func ArchifySkillDir(root string) string {
	return filepath.Join(root, filepath.FromSlash(ArchifySkillRelDir))
}

// ArchifyBinaryPath resolves the Archify CLI exactly where extraction wrote
// it, so callers never guess the entrypoint.
func ArchifyBinaryPath(root string) string {
	return filepath.Join(root, filepath.FromSlash(ArchifyBinaryRelPath))
}

// OpenCodeConfigPath resolves the config OpenCode loads, so every writer and
// reader targets that file rather than a second guess.
func OpenCodeConfigPath(home string) string {
	return filepath.Join(home, OpenCodeConfigDir, OpenCodeConfigFile)
}

// OpenCodePluginPath resolves a deployed plugin where OpenCode discovers it,
// so deployment and loading agree.
func OpenCodePluginPath(home, file string) string {
	return filepath.Join(home, OpenCodeConfigDir, OpenCodePluginsDir, file)
}
