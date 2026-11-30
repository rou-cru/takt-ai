package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"reflect"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/model"
)

// Impact values rank what keeping local content means for ConflictEntry.Impact.
const (
	// ImpactUnrelated means the operation does not need this file; the external change is kept without asking.
	ImpactUnrelated = "unrelated"
	// ImpactUncertain means keeping the user's version works, but Takt cannot guarantee the affected capability.
	ImpactUncertain = "uncertain"
	// ImpactIncompatible means keeping the user's version cannot work; only restoring Takt's version is viable.
	ImpactIncompatible = "incompatible"
)

// injectedConfigPaths are plan artifacts the MCP injections write into after deployment.
// A missing file here cannot stay deleted because setup recreates it.
var injectedConfigPaths = map[string]bool{
	opencode.ConfigPath(): true,
}

// classifyConflict rates what keeping a conflict means: incompatible when
// setup would recreate or cannot merge it, unrelated when the operation would
// not change it, and uncertain otherwise, so the user decides with the
// consequence stated.
func classifyConflict(conflict *ConflictEntry, artifact Artifact, entry OwnershipEntry, managed bool, current []byte) {
	conflict.Affects = capabilityFor(artifact.Path)
	switch {
	case conflict.Reason == "missing" && injectedConfigPaths[artifact.Path]:
		conflict.Impact = ImpactIncompatible
		conflict.Consequence = "Takt memory setup recreates this file, so it cannot stay deleted."
		conflict.Alternative = "Restore Takt version to recreate it."
	case artifact.Path == opencode.ConfigPath() && current != nil && unmergeableJSON(current) != nil:
		conflict.Impact = ImpactIncompatible
		conflict.Consequence = "Your version is not valid JSON, so Takt memory setup would replace its content instead of merging into it."
		conflict.Alternative = "Restore Takt version, or fix the JSON in " + artifact.Path + " and run this operation again."
	case managed && hashOf(artifact.Content) == entry.SHA256:
		conflict.Impact = ImpactUnrelated
		conflict.Consequence = "This operation does not change Takt's version of this file."
	default:
		conflict.Impact = ImpactUncertain
		kept := "while your version is kept"
		if conflict.Reason == "missing" {
			kept = "while this file stays deleted"
		}
		conflict.Consequence = "Takt cannot guarantee the " + conflict.Affects + " " + kept + "."
	}
}

// injectedMCPServers names the MCP server keys InjectMemory and InjectCodegraph
// (takt/lifecycle) merge into opencode.json after deployment writes the
// rendered artifact. They are never part of that artifact's own content, so a
// plain byte comparison against it would read every fresh install as drift.
var injectedMCPServers = []string{model.MemoryServerKey, "codegraph"}

// ContentMatches reports whether current already holds want the way deploy
// would leave it: for opencode.json, MCP servers a later injection owns are
// excluded first (want never has them either); any other path is byte-equal.
func ContentMatches(artifactPath string, current, want []byte) bool {
	if artifactPath != opencode.ConfigPath() {
		return bytes.Equal(current, want)
	}
	pruned, ok := withoutInjectedMCPServers(current)
	if !ok {
		return bytes.Equal(current, want)
	}
	var wantObject map[string]any
	if json.Unmarshal(want, &wantObject) != nil {
		return bytes.Equal(current, want)
	}
	return reflect.DeepEqual(pruned, wantObject)
}

// withoutInjectedMCPServers parses raw and drops injectedMCPServers from
// mcp.servers, pruning now-empty parents so an install that selected no MCP
// config of its own compares equal to one that never had the key at all.
func withoutInjectedMCPServers(raw []byte) (map[string]any, bool) {
	var object map[string]any
	if json.Unmarshal(raw, &object) != nil {
		return nil, false
	}
	mcp, ok := object["mcp"].(map[string]any)
	if !ok {
		return object, true
	}
	servers, ok := mcp["servers"].(map[string]any)
	if !ok {
		return object, true
	}
	for _, name := range injectedMCPServers {
		delete(servers, name)
	}
	if len(servers) == 0 {
		delete(mcp, "servers")
	}
	if len(mcp) == 0 {
		delete(object, "mcp")
	}
	return object, true
}

// hashOf returns the hex SHA-256 of content for manifest and conflict comparison.
func hashOf(content []byte) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

// capabilityFor names the capability a planned path defines in user terms, so
// a conflict says which capability is at stake rather than showing only a
// path.
func capabilityFor(artifactPath string) string {
	harness := "OpenCode"
	switch {
	case strings.HasPrefix(artifactPath, model.OpenCodeSkillsDir+"/"):
		return strings.Split(artifactPath, "/")[2] + " skill"
	}
	base := path.Base(artifactPath)
	switch {
	case path.Base(path.Dir(artifactPath)) == "agents":
		return harness + " " + strings.TrimSuffix(base, path.Ext(base)) + " agent"
	case base == "opencode.json":
		return "OpenCode orchestrator agent and Takt configuration"
	}
	return harness + " " + base
}
