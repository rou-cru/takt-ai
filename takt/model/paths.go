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
	// OpenCodeSkillsDir is the home-relative directory OpenCode V2 loads skills from.
	OpenCodeSkillsDir = ".opencode/skills"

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

// EnvSandboxAllowedDomains names the environment variable with which the user
// opts shell sandboxes into a network allowlist: comma-separated domain
// patterns such as "github.com,*.npmjs.org". Unset or empty leaves the network
// unrestricted; Takt imposes no domain of its own.
const EnvSandboxAllowedDomains = "TAKT_SANDBOX_ALLOWED_DOMAINS"

// EnvStateDir overrides the per-user base directory for Takt's private
// workspace state (VFS, execution history, and event stores).
const EnvStateDir = "TAKT_STATE_DIR"

// EnvSandboxMode selects how specialist shells are isolated: "bubblewrap"
// (default) or "host-isolated" when the host runtime denies user namespaces.
const EnvSandboxMode = "TAKT_SANDBOX_MODE"

const (
	// SandboxModeBubblewrap runs specialist shells inside bubblewrap.
	SandboxModeBubblewrap = "bubblewrap"
	// SandboxModeHostIsolated delegates process/network isolation to the host
	// runtime while retaining VFS projection, command classification, and env scrubbing.
	SandboxModeHostIsolated = "host-isolated"
)

// EnvXDGStateHome names the XDG base directory variable for user state files.
const EnvXDGStateHome = "XDG_STATE_HOME"

// DefaultStateHome is the home-relative state base directory when
// EnvXDGStateHome is unset, as the XDG Base Directory specification defines it.
const DefaultStateHome = ".local/state"

// StateAppDirName is Takt's directory under the user's state base directory.
const StateAppDirName = "takt-ai"

// WorkspacesDirName is the directory under the state root that holds each
// workspace's private state, keyed by WorkspacePathHash.
const WorkspacesDirName = "workspaces"

// workspaceStateHashLen is the hex length of a WorkspacePathHash key.
const workspaceStateHashLen = 16

// StateDirName is the workspace-local state directory shared across Takt components.
const StateDirName = ".takt-ai"

// EventStoreFileName is the workspace event database filename under the workspace state root.
const EventStoreFileName = "events.db"

// StateRoot returns the base directory for Takt's private per-workspace state,
// outside any workspace tree: EnvStateDir when set, else StateAppDirName under
// EnvXDGStateHome, else StateAppDirName under DefaultStateHome in the home directory.
func StateRoot() (string, error) {
	if dir := strings.TrimSpace(os.Getenv(EnvStateDir)); dir != "" {
		return filepath.Abs(dir)
	}
	if xdg := strings.TrimSpace(os.Getenv(EnvXDGStateHome)); xdg != "" {
		abs, err := filepath.Abs(xdg)
		if err != nil {
			return "", err
		}
		return filepath.Join(abs, StateAppDirName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, filepath.FromSlash(DefaultStateHome), StateAppDirName), nil
}

// WorkspaceStateRoot returns the private state directory for workspace, outside
// the workspace tree itself, keyed by a truncated SHA-256 of its canonical path.
func WorkspaceStateRoot(workspace string) (string, error) {
	root, err := StateRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, WorkspacesDirName, WorkspacePathHash(workspace)), nil
}

// WorkspacePathHash returns the deterministic 16-hex-character key derived from
// the canonical path of workspace.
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
	if err != nil || rel == "." {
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

// ArchifySkillDir returns <root>/.opencode/skills/archify.
func ArchifySkillDir(root string) string {
	return filepath.Join(root, filepath.FromSlash(ArchifySkillRelDir))
}

// ArchifyBinaryPath returns <root>/.opencode/skills/archify/bin/archify.mjs.
func ArchifyBinaryPath(root string) string {
	return filepath.Join(root, filepath.FromSlash(ArchifyBinaryRelPath))
}

// OpenCodeConfigPath returns <home>/.config/opencode/opencode.json.
func OpenCodeConfigPath(home string) string {
	return filepath.Join(home, OpenCodeConfigDir, OpenCodeConfigFile)
}

// OpenCodePluginPath returns <home>/.config/opencode/plugins/<file>.
func OpenCodePluginPath(home, file string) string {
	return filepath.Join(home, OpenCodeConfigDir, OpenCodePluginsDir, file)
}
