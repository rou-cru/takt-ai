package lifecycle

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// InstallSummary is what an install sets up, in the user's terms rather than
// file paths, so review can state agents, skills and integrations directly.
type InstallSummary struct {
	// Agents is every deployed agent instance with its effective model.
	Agents []AgentModel
	// Skills counts the distinct Takt skills, not their files.
	Skills int
	// MCPServers names the MCP servers the install configures.
	MCPServers []string
	// Integrations names the OpenCode plugins the install deploys.
	Integrations []string
	// Configs lists the user's configuration files the install changes.
	Configs []ConfigChange
}

// AgentModel is one agent instance and the model it runs on; an empty Model
// means it inherits OpenCode's default.
type AgentModel struct {
	Name  string
	Role  model.RoleClass
	Model string
}

// ConfigChange is a configuration file the install changes. Merged means the
// file is the user's own and Takt merges into it, keeping their keys.
type ConfigChange struct {
	Path   string
	Merged bool
}

// Summarize states what an install plan sets up in the user's terms, for
// any surface that reviews a plan (the TUI review, the CLI's --plan-only).
// Configs stays empty: ConfigChanges needs the files compared against disk.
func Summarize(request setup.PlanRequest, preview InstallPreview) (InstallSummary, error) {
	summary := InstallSummary{MCPServers: slices.Clone(setup.InjectedServers)}
	packages, err := catalog.LoadPackages()
	if err != nil {
		return InstallSummary{}, err
	}
	summary.Agents = agentModels(packages, request)
	selected := make([]model.ComponentID, 0, len(request.Components))
	for _, c := range request.Components {
		selected = append(selected, model.ComponentID(c))
	}
	archifyOn := slices.Contains(selected, model.ComponentArchify)
	for _, skill := range packages.Skills {
		if catalog.SkillActive(skill.Component, selected) {
			summary.Skills++
		}
	}
	if archifyOn {
		summary.Skills++
	}
	if slices.Contains(selected, model.ComponentContext7) {
		summary.MCPServers = append(summary.MCPServers, string(model.ComponentContext7))
	}
	slices.Sort(summary.MCPServers)
	summary.Integrations = pluginIntegrations(preview)
	if archifyOn {
		summary.Integrations = append(summary.Integrations, texts.ArchifyLabel)
	}
	return summary, nil
}

// agentModels lists every agent instance with the model the request assigns
// it: its override, else the request's default model.
func agentModels(packages catalog.Catalog, request setup.PlanRequest) []AgentModel {
	var agents []AgentModel
	for _, def := range packages.Agents {
		for _, instance := range def.Instances {
			assignment, ok := request.OpenCodeModelOverrides[instance]
			if !ok {
				assignment = model.ModelAssignment{Model: request.OpenCode.Model}
			}
			agents = append(agents, AgentModel{Name: instance, Role: def.Role, Model: assignment.Model})
		}
	}
	return agents
}

// pluginIntegrations names the OpenCode plugins the plan deploys.
func pluginIntegrations(preview InstallPreview) []string {
	var labels []string
	for _, target := range preview.Plans {
		for _, artifact := range target.Artifacts {
			if !strings.Contains(artifact.Path, model.Slash+model.OpenCodePluginsDir+model.Slash) {
				continue
			}
			base := path.Base(artifact.Path)
			if label := texts.IntegrationLabel(base); label != base {
				labels = append(labels, label)
			}
		}
	}
	return labels
}

// ConfigChanges lists the JSON configs among the changed paths; a file the
// ownership manifest does not manage is the user's own and is merged into. A
// root without a manifest has nothing managed; an unreadable or invalid
// manifest is an error, never an empty one.
func ConfigChanges(rootDir string, modify, keptModify []string) ([]ConfigChange, error) {
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var configs []ConfigChange
	for _, changed := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(modify, keptModify)))) {
		if !strings.HasSuffix(changed, model.JSONExt) {
			continue
		}
		merged := true
		if manifest != nil {
			_, managed := manifest.Entries[changed]
			merged = !managed
		}
		configs = append(configs, ConfigChange{Path: changed, Merged: merged})
	}
	return configs, nil
}
