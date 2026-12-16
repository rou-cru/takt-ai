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

package setup

import (
	"cmp"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
)

// OpenCodePlanOptions contains explicit OpenCode global projection inputs, so
// a caller can project only models by leaving GlobalPrompt empty.
type OpenCodePlanOptions struct {
	// Model is the fallback model for sub-agents without an override.
	Model string `json:"model"`
	// GlobalPrompt is the shared crew prompt every OpenCode agent reads. Empty
	// skips the artifact so callers that only project models stay valid.
	GlobalPrompt string `json:"global_prompt"`
}

// PlanRequest carries the user's explicit content and model choices; an empty
// selection means the defaults, so a caller states intent rather than a
// complete plan.
type PlanRequest struct {
	// OpenCode holds the OpenCode fallback model.
	OpenCode OpenCodePlanOptions `json:"opencode"`
	// OpenCodeModelOverrides reassigns OpenCode sub-agent models by ID.
	OpenCodeModelOverrides map[string]model.ModelAssignment `json:"opencode_model_overrides"`
	// Components names artifact-only components for a custom setup; empty means defaults.
	Components []string `json:"components"`
}

// BuildTargetPlans validates the request and resolves the component selection
// before building OpenCode's plan, so an invalid or unsatisfiable selection
// is refused before deployment; the returned removals are dependencies
// dropped from it.
func BuildTargetPlans(request PlanRequest) ([]TargetPlan, []catalog.Removal, error) {
	components, removals, err := ResolveComponents(request.Components)
	if err != nil {
		return nil, nil, err
	}
	plan, err := buildOpenCodePlan(request.OpenCode, request.OpenCodeModelOverrides, components)
	if err != nil {
		return nil, nil, err
	}
	return []TargetPlan{plan}, removals, nil
}

// buildOpenCodePlan builds an OpenCode configuration plan from the declarative
// catalog, the default selected model and the per-instance overrides that take
// precedence. OpenCode compiles no per-agent prompt file: the catalog tree is
// deployed as-is and each agent's prompt points at it via {file:...}
// references (opencode.ComposePrompt), so no global prompt artifact is built.
func buildOpenCodePlan(options OpenCodePlanOptions, overrides map[string]model.ModelAssignment, components []model.ComponentID) (TargetPlan, error) {
	modelID := options.Model
	pack, err := catalog.LoadPackages()
	if err != nil {
		return TargetPlan{}, err
	}
	specs := make([]opencode.AgentSpec, 0, len(pack.Agents))
	archifyEnabled := slices.Contains(components, model.ComponentArchify)
	for _, def := range pack.Agents {
		skills := pack.ActiveAgentSkills(def, components)
		if archifyEnabled && slices.Contains(skills, "takt-archify") && def.Role != model.RoleVerification && def.Role != model.RoleQualityAssurance {
			skills = append(skills, model.ArchifySkillID)
		}
		for _, instanceID := range def.Instances {
			assignment, ok := overrides[instanceID]
			if !ok {
				assignment = model.ModelAssignment{Model: modelID}
			}
			vfsCapabilities, _ := def.VFSCapabilities(instanceID) // the catalog rejects an undeclared grant on load
			specs = append(specs, opencode.AgentSpec{
				ID:              instanceID,
				Description:     def.Description,
				Mode:            opencode.AgentMode(def.Role),
				System:          opencode.ComposePrompt(def, instanceID, components...),
				Model:           assignment.Model,
				Variant:         assignment.Effort,
				Role:            def.Role,
				VFSCapabilities: vfsCapabilities,
				Skills:          skills,
			})
		}
	}
	configRequest := opencode.ConfigRequest{
		Assignment: model.ModelAssignment{Model: modelID},
		Agents:     specs,
	}
	componentArtifacts, err := openCodeComponentArtifacts(components, &configRequest)
	if err != nil {
		return TargetPlan{}, err
	}
	config, err := opencode.RenderConfig(configRequest)
	if err != nil {
		return TargetPlan{}, err
	}

	cliConfig, err := opencode.RenderCLIConfig()
	if err != nil {
		return TargetPlan{}, err
	}
	autonomous, err := opencode.RenderAutonomousConfig(specs)
	if err != nil {
		return TargetPlan{}, err
	}

	artifacts := make([]Artifact, 0, len(pack.Files)+len(componentArtifacts)+3)
	generatedPaths := make([]string, 0, len(pack.Files)+len(componentArtifacts))
	for _, f := range pack.Files {
		if !catalogFileActive(f.Path, pack, components) {
			continue
		}
		content, err := resolveCatalogContent(f.Path, f.Content)
		if err != nil {
			return TargetPlan{}, err
		}
		artifacts = append(artifacts, Artifact{Path: opencode.DeployPath(f.Path), Content: content})
	}
	artifacts = append(artifacts, componentArtifacts...)
	artifacts = append(artifacts, Artifact{Path: cliConfig.Path, Content: cliConfig.Content}, Artifact{Path: autonomous.Path, Content: autonomous.Content})
	for _, artifact := range artifacts {
		generatedPaths = append(generatedPaths, artifact.Path)
	}
	artifacts = append(artifacts, Artifact{Path: config.Path, Content: config.Content})
	sortArtifacts(artifacts)
	managedPaths, err := shared.NewManagedPaths(generatedPaths)
	if err != nil {
		return TargetPlan{}, err
	}
	return TargetPlan{Target: model.AgentOpenCode, ManagedPaths: managedPaths, Artifacts: artifacts}, nil
}

// sortArtifacts orders artifacts by path, so deployment and the ownership
// manifest are deterministic for the same plan.
func sortArtifacts(artifacts []Artifact) {
	slices.SortFunc(artifacts, func(a, b Artifact) int { return cmp.Compare(a.Path, b.Path) })
}

// resolveCatalogContent fills the admission-policy markers of catalog prose;
// every other resource is deployed byte for byte.
func resolveCatalogContent(path string, content []byte) ([]byte, error) {
	if !strings.HasSuffix(path, ".md") {
		return content, nil
	}
	return catalog.ResolvePolicyPlaceholders(content)
}

func catalogFileActive(relPath string, pack catalog.Catalog, components []model.ComponentID) bool {
	if !strings.HasPrefix(relPath, "skills/") {
		return true
	}
	rest := strings.TrimPrefix(relPath, "skills/")
	skillID, _, _ := strings.Cut(rest, "/")
	return catalog.SkillActive(pack.SkillComponent(skillID), components)
}
