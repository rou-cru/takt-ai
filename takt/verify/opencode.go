// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package verify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/skills"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Environment the inventory probe isolates from the caller's OpenCode config.
const (
	envXDGPrefix            = "XDG_"
	envOpenCodeConfigPrefix = "OPENCODE_CONFIG"
	envHomeAssign           = model.EnvHome + model.EnvAssign
	envXDGConfigHome        = "XDG_CONFIG_HOME="
	envXDGDataHome          = "XDG_DATA_HOME="
	envXDGCacheHome         = "XDG_CACHE_HOME="
	envXDGStateHome         = "XDG_STATE_HOME="
	envNoColor              = "NO_COLOR=1"
	xdgConfigDir            = ".config"
	xdgLocalDir             = ".local"
	xdgShareDir             = "share"
	xdgCacheDir             = ".cache"
	xdgStateDir             = "state"
)

func nativeOpenCodeClient(root string) *opencodeapi.Client {
	return opencodeapi.New(
		opencodeapi.WithDir(root),
		opencodeapi.WithEnv(inventoryEnvironment(root)),
	)
}

func nativeOpenCodeChecks(ctx context.Context, root string) []CheckResult {
	client := nativeOpenCodeClient(root)
	checks := []CheckResult{
		nativeOrchestratorCheck(ctx, client),
		nativeAgentsCheck(ctx, client),
		nativeDefaultModelCheck(ctx, client),
		nativeSkillsCheck(ctx, root, client),
		nativePluginsCheck(ctx, client),
	}
	return checks
}

func nativeOrchestratorCheck(ctx context.Context, client *opencodeapi.Client) CheckResult {
	id := orchestratorCheckIDPrefix + shared.OrchestratorID
	agents, err := client.Agents(ctx)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyAgentInventoryQueryFailedFmt, err)}
	}
	for _, agent := range agents {
		if agent.ID == shared.OrchestratorID && !agent.Hidden && (agent.Mode == opencodeapi.AgentModePrimary || agent.Mode == opencodeapi.AgentModeAll) {
			return CheckResult{id, Verified, texts.VerifyOrchestratorExposed}
		}
	}
	return CheckResult{id, NotVerified, texts.VerifyOrchestratorMissing}
}

// nativeAgentsCheck verifies every catalog subagent reached OpenCode as
// delegatable; the orchestrator is excluded because nativeOrchestratorCheck
// covers it.
func nativeAgentsCheck(ctx context.Context, client *opencodeapi.Client) CheckResult {
	const id = agentsCheckID
	expected, err := catalog.LoadNativeContent()
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyAgentCatalogLoadFailedFmt, err)}
	}
	agents, err := client.Agents(ctx)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyAgentInventoryQueryFailedFmt, err)}
	}
	seen := make(map[string]bool, len(agents))
	for _, agent := range agents {
		seen[agent.ID] = agent.Mode == opencodeapi.AgentModeSubagent || agent.Mode == opencodeapi.AgentModeAll
	}
	var missing []string
	for name := range expected {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return CheckResult{id, NotVerified, texts.VerifyAgentsMissingPrefix + strings.Join(missing, model.ListSeparator)}
	}
	return CheckResult{id, Verified, fmt.Sprintf(texts.VerifyAgentsRegisteredFmt, len(expected))}
}

func nativeDefaultModelCheck(ctx context.Context, client *opencodeapi.Client) CheckResult {
	const id = defaultModelCheckID
	model, err := client.DefaultModel(ctx)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyDefaultModelResolveFailedFmt, err)}
	}
	if model == nil {
		return CheckResult{id, NotVerified, texts.VerifyDefaultModelUnresolved}
	}
	return CheckResult{id, Verified, fmt.Sprintf(texts.VerifyDefaultModelResolvedFmt, model.Ref.String())}
}

func nativeSkillsCheck(ctx context.Context, root string, client *opencodeapi.Client) CheckResult {
	const id = skillsCheckID
	// Without a readable record nothing says which optional skills belong to
	// the inventory.
	cfg, err := setup.LoadInstalledConfig(root)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyInstalledSelectionReadFailedFmt, err)}
	}
	var components []model.ComponentID
	for _, c := range cfg.Components {
		components = append(components, model.ComponentID(c))
	}
	expected, err := skills.LoadSkills(components...)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifySkillCatalogLoadFailedFmt, err)}
	}
	actual, err := client.Skills(ctx)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifySkillsQueryFailedFmt, err)}
	}
	seen := make(map[string]bool, len(actual))
	for _, entry := range actual {
		seen[entry.ID] = true
	}
	// LoadSkills yields one definition per file; a skill is its distinct name.
	names := make([]string, 0, len(expected)+1)
	for _, entry := range expected {
		names = append(names, entry.Name)
	}
	if slices.Contains(components, model.ComponentArchify) {
		names = append(names, model.ArchifySkillID)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	var missing []string
	for _, name := range names {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return CheckResult{id, NotVerified, texts.VerifySkillsMissingPrefix + strings.Join(missing, model.ListSeparator)}
	}
	return CheckResult{id, Verified, fmt.Sprintf(texts.VerifySkillsDiscoveredFmt, len(names))}
}

func nativePluginsCheck(ctx context.Context, client *opencodeapi.Client) CheckResult {
	const id = pluginsCheckID
	plugins, err := client.Plugins(ctx)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyPluginsQueryFailedFmt, err)}
	}
	for _, plugin := range plugins {
		if plugin.Status == opencodeapi.PluginFailed {
			message := plugin.ID
			if message == model.Empty {
				message = plugin.Type
			}
			if plugin.Error != model.Empty {
				message += texts.DetailSep + plugin.Error
			}
			return CheckResult{id, NotVerified, texts.VerifyPluginFailedPrefix + message}
		}
	}
	seen := make(map[string]bool, len(plugins))
	for _, plugin := range plugins {
		seen[plugin.ID] = true
	}
	var missing []string
	for _, want := range opencode.TaktPluginIDs() {
		if !seen[want] {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return CheckResult{id, NotVerified, texts.VerifyPluginsMissingPrefix + strings.Join(missing, model.ListSeparator)}
	}
	return CheckResult{id, Verified, fmt.Sprintf(texts.VerifyPluginsActiveFmt, len(plugins))}
}

func inventoryEnvironment(root string) []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, model.EnvAssign)
		switch {
		case key == model.EnvHome, strings.HasPrefix(key, envXDGPrefix), strings.HasPrefix(key, envOpenCodeConfigPrefix):
			continue
		}
		env = append(env, entry)
	}
	return append(env, envHomeAssign+root,
		envXDGConfigHome+filepath.Join(root, xdgConfigDir),
		envXDGDataHome+filepath.Join(root, xdgLocalDir, xdgShareDir),
		envXDGCacheHome+filepath.Join(root, xdgCacheDir),
		envXDGStateHome+filepath.Join(root, xdgLocalDir, xdgStateDir),
		envNoColor)
}

func managedMCPStatus(ctx context.Context, root string) (map[string]opencodeapi.MCPServer, error) {
	servers, err := nativeOpenCodeClient(root).MCPStatus(ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]opencodeapi.MCPServer, len(servers))
	for _, server := range servers {
		byName[server.Name] = server
	}
	return byName, nil
}

func mcpResult(id string, server opencodeapi.MCPServer) CheckResult {
	if server.State == opencodeapi.MCPConnected {
		return CheckResult{id, Verified, texts.VerifyMCPConnected}
	}
	detail := fmt.Sprintf(texts.VerifyMCPStateFmt, server.State)
	if server.Error != model.Empty {
		detail += model.Space + server.Error
	}
	return CheckResult{id, NotVerified, detail}
}
