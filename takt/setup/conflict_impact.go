package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Impact ranks what keeping local content means for ConflictEntry.Impact.
type Impact string

// The closed set of impacts.
const (
	// ImpactUnrelated means the operation does not need this file; the external change is kept without asking.
	ImpactUnrelated Impact = "unrelated"
	// ImpactUncertain means keeping the user's version works, but Takt cannot guarantee the affected capability.
	ImpactUncertain Impact = "uncertain"
	// ImpactIncompatible means keeping the user's version cannot work; only restoring Takt's version is viable.
	ImpactIncompatible Impact = "incompatible"
)

// classifyConflict rates what keeping a conflict means: incompatible when
// setup would recreate or cannot merge it, unrelated when the operation would
// not change it, and uncertain otherwise, so the user decides with the
// consequence stated. taktChanges reports, for conflicting JSON fields,
// whether the operation changes any of them.
func classifyConflict(conflict *ConflictEntry, artifact Artifact, entry OwnershipEntry, managed bool, current []byte, taktChanges bool) {
	conflict.Affects = capabilityFor(artifact.Path)
	if len(conflict.Fields) > 0 {
		conflict.Affects = fieldsCapability(conflict.Fields)
	}
	switch {
	// The MCP injections write into the OpenCode config after deployment, so a
	// missing one cannot stay deleted: setup recreates it.
	case conflict.Reason == ReasonMissing && artifact.Path == opencode.ConfigPath():
		conflict.Impact = ImpactIncompatible
		conflict.Consequence = texts.ConflictMissingInjectedConsequence
		conflict.Alternative = texts.ConflictMissingInjectedAlternative
	case artifact.Path == opencode.ConfigPath() && current != nil && unmergeableJSON(current) != nil:
		conflict.Impact = ImpactIncompatible
		conflict.Consequence = texts.ConflictInvalidJSONConsequence
		conflict.Alternative = fmt.Sprintf(texts.ConflictInvalidJSONAlternativeFmt, artifact.Path)
	case managed && (hashOf(artifact.Content) == entry.SHA256 || len(conflict.Fields) > 0 && !taktChanges):
		conflict.Impact = ImpactUnrelated
		conflict.Consequence = texts.ConflictUnrelatedConsequence
	default:
		conflict.Impact = ImpactUncertain
		if conflict.Reason == ReasonMissing {
			conflict.Consequence = fmt.Sprintf(texts.ConflictUncertainDeletedFmt, conflict.Affects)
		} else {
			conflict.Consequence = fmt.Sprintf(texts.ConflictUncertainKeptFmt, conflict.Affects)
		}
	}
}

// fieldsCapability names what conflicting JSON fields configure, in user
// terms, so a conflict says exactly which agent, server or setting is at stake.
func fieldsCapability(fields []string) string {
	unescape := strings.NewReplacer(jsonPointerEscapedSlash, model.Slash, jsonPointerEscapedTilde, jsonPointerTilde)
	var names []string
	for _, field := range fields {
		parts := strings.Split(strings.TrimPrefix(field, model.Slash), model.Slash)
		for i := range parts {
			parts[i] = unescape.Replace(parts[i])
		}
		name := fmt.Sprintf(texts.ConflictAffectsSettingFmt, parts[0])
		switch {
		case parts[0] == openCodeAgentsKey && len(parts) > 1:
			name = fmt.Sprintf(texts.ConflictAffectsAgentFmt, parts[1])
		case parts[0] == model.MCPKeyOpenCode && len(parts) > 2 && parts[1] == model.MCPServersKeyOpenCode:
			name = fmt.Sprintf(texts.ConflictAffectsMCPServerFmt, parts[2])
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return strings.Join(names, model.ListSeparator)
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
	if skillPath, ok := strings.CutPrefix(artifactPath, model.OpenCodeSkillsDir+model.Slash); ok {
		skill, _, _ := strings.Cut(skillPath, model.Slash)
		return fmt.Sprintf(texts.ConflictAffectsSkillFmt, skill)
	}
	base := path.Base(artifactPath)
	switch {
	case path.Base(path.Dir(artifactPath)) == openCodeAgentsDir:
		return fmt.Sprintf(texts.ConflictAffectsAgentFmt, strings.TrimSuffix(base, path.Ext(base)))
	case base == model.OpenCodeConfigFile:
		return texts.ConflictAffectsConfig
	}
	return fmt.Sprintf(texts.ConflictAffectsFileFmt, base)
}
