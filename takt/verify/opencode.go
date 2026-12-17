// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package verify

import (
	"context"
	"errors"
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
	id := "orchestrator:opencode:" + shared.OrchestratorID
	agents, err := client.Agents(ctx)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyAgentInventoryQueryFailedFmt, err)}
	}
	for _, agent := range agents {
		if agent.ID == shared.OrchestratorID && !agent.Hidden && (agent.Mode == "primary" || agent.Mode == "all") {
			return CheckResult{id, Verified, texts.VerifyOrchestratorExposed}
		}
	}
	return CheckResult{id, NotVerified, texts.VerifyOrchestratorMissing}
}

// nativeAgentsCheck verifies every catalog subagent reached OpenCode as
// delegatable; the orchestrator is excluded because nativeOrchestratorCheck
// covers it.
func nativeAgentsCheck(ctx context.Context, client *opencodeapi.Client) CheckResult {
	const id = "agents:opencode"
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
		seen[agent.ID] = agent.Mode == "subagent" || agent.Mode == "all"
	}
	var missing []string
	for name := range expected {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return CheckResult{id, NotVerified, texts.VerifyAgentsMissingPrefix + strings.Join(missing, ", ")}
	}
	return CheckResult{id, Verified, fmt.Sprintf(texts.VerifyAgentsRegisteredFmt, len(expected))}
}

func nativeDefaultModelCheck(ctx context.Context, client *opencodeapi.Client) CheckResult {
	const id = "model:opencode:default"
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
	const id = "skills:opencode:takt"
	// A missing record is a legacy core-only installation; an unreadable or
	// malformed one cannot say which optional skills belong to the inventory.
	var components []model.ComponentID
	cfg, err := setup.LoadInstalledConfig(root)
	switch {
	case err == nil:
		for _, c := range cfg.Components {
			components = append(components, model.ComponentID(c))
		}
	case !errors.Is(err, os.ErrNotExist):
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyInstalledSelectionReadFailedFmt, err)}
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
		return CheckResult{id, NotVerified, texts.VerifySkillsMissingPrefix + strings.Join(missing, ", ")}
	}
	return CheckResult{id, Verified, fmt.Sprintf(texts.VerifySkillsDiscoveredFmt, len(names))}
}

func nativePluginsCheck(ctx context.Context, client *opencodeapi.Client) CheckResult {
	const id = "plugins:opencode"
	plugins, err := client.Plugins(ctx)
	if err != nil {
		return CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyPluginsQueryFailedFmt, err)}
	}
	for _, plugin := range plugins {
		if plugin.Status == "failed" {
			message := plugin.ID
			if message == "" {
				message = plugin.Type
			}
			if plugin.Error != "" {
				message += ": " + plugin.Error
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
		return CheckResult{id, NotVerified, texts.VerifyPluginsMissingPrefix + strings.Join(missing, ", ")}
	}
	return CheckResult{id, Verified, fmt.Sprintf(texts.VerifyPluginsActiveFmt, len(plugins))}
}

func inventoryEnvironment(root string) []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch {
		case key == "HOME", strings.HasPrefix(key, "XDG_"), strings.HasPrefix(key, "OPENCODE_CONFIG"):
			continue
		}
		env = append(env, entry)
	}
	return append(env, "HOME="+root,
		"XDG_CONFIG_HOME="+filepath.Join(root, ".config"),
		"XDG_DATA_HOME="+filepath.Join(root, ".local", "share"),
		"XDG_CACHE_HOME="+filepath.Join(root, ".cache"),
		"XDG_STATE_HOME="+filepath.Join(root, ".local", "state"),
		"NO_COLOR=1")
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
	if server.Error != "" {
		detail += " " + server.Error
	}
	return CheckResult{id, NotVerified, detail}
}
