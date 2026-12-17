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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/model"
)

// ApplyModelOverrideChanges reassigns every changed sub-agent in one
// deployment, starting from the real installed configuration and redeploying
// only the artifacts the changes touch. An empty Model clears an override.
func ApplyModelOverrideChanges(ctx context.Context, rootDir string, changes map[string]model.ModelAssignment, runtime ProviderRuntime) (DeploymentResult, error) {
	request, err := LoadInstalledConfig(rootDir)
	if err != nil {
		return DeploymentResult{}, err
	}
	before, _, err := BuildTargetPlans(request)
	if err != nil {
		return DeploymentResult{}, err
	}
	manifest, err := loadOrCreateManifest(rootDir)
	if err != nil {
		return DeploymentResult{}, err
	}

	request.OpenCodeModelOverrides = mergedOverrides(request.OpenCodeModelOverrides, changes)

	after, _, err := BuildTargetPlans(request)
	if err != nil {
		return DeploymentResult{}, err
	}

	managedPaths, _, _, err := flattenPlans(after)
	if err != nil {
		return DeploymentResult{}, err
	}
	changed := changedArtifactPathSet(before, after)
	// The installed record can disagree with the file (edits made outside
	// Takt), so a request the record already satisfies may still change it.
	deployed, err := LoadDeployedModels(rootDir)
	if err != nil {
		return DeploymentResult{}, err
	}
	for id := range changes {
		wanted, ok := request.OpenCodeModelOverrides[id]
		if !ok {
			wanted = model.ModelAssignment{Model: request.OpenCode.Model}
		}
		if deployed[id].Model != wanted.Model {
			changed[opencode.ConfigPath()] = true
		}
	}
	preserve := unchangedPaths(managedPaths, changed)

	// A reassignment overrides only the models asked for; every other change
	// the user made to the config stays.
	var wins map[string]filemerge.TaktWins
	var snapshots map[string][]byte
	if config := opencode.ConfigPath(); changed[config] {
		entry, managed := manifest.Entries[config]
		if !managed {
			return DeploymentResult{}, fmt.Errorf("reassign models in %q: config is not managed by Takt", config)
		}
		live, err := filemerge.ReadRegularFile(filepath.Join(rootDir, filepath.FromSlash(config)))
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return DeploymentResult{}, fmt.Errorf("read existing config %q: %w", config, err)
		default:
			if err := reassignableConfigFromBytes(config, after, changes, live); err != nil {
				return DeploymentResult{}, err
			}
			if manifest, err = adoptRequestedModels(rootDir, manifest, entry, after, changes, live); err != nil {
				return DeploymentResult{}, err
			}
			snapshots = map[string][]byte{config: live}
		}
		wins = map[string]filemerge.TaktWins{config: nil}
	}
	result, err := applyPipelineSnapshots(ctx, rootDir, after, skipSet(preserve), manifest, runtime, nil, wins, snapshots)
	if err != nil {
		if ctx.Err() != nil {
			return result, err
		}
		return DeploymentResult{}, err
	}
	if err := SaveInstalledConfig(rootDir, request); err != nil {
		return DeploymentResult{}, err
	}
	return result, nil
}

// adoptRequestedModels returns the ownership manifest with the fields Takt
// recorded in the config taking each requested agent's model as it stands
// in live, present or not: the request makes that field Takt's, so the merge
// sets or removes it whatever the user did to it, while every other user
// change stays.
func adoptRequestedModels(rootDir string, manifest *OwnershipManifest, entry OwnershipEntry, plans []TargetPlan, changes map[string]model.ModelAssignment, live []byte) (*OwnershipManifest, error) {
	config := opencode.ConfigPath()
	var artifact Artifact
	for _, plan := range plans {
		if at := slices.IndexFunc(plan.Artifacts, func(candidate Artifact) bool { return candidate.Path == config }); at >= 0 {
			artifact = plan.Artifacts[at]
		}
	}
	baseline, _, err := deployBaseline(rootDir, artifact, entry, live)
	if err != nil {
		return nil, err
	}
	agents := map[string]any{}
	for id := range changes {
		agents[id] = map[string]any{"model": true}
	}
	shape, err := json.Marshal(map[string]any{"agents": agents})
	if err != nil {
		return nil, err
	}
	requested, err := filemerge.ProjectFields(live, shape)
	if err != nil {
		return nil, fmt.Errorf("read the requested models in %q: %w", config, err)
	}
	recorded, err := filemerge.ProjectFields(baseline, shape)
	if err != nil {
		return nil, fmt.Errorf("read the recorded models in %q: %w", config, err)
	}
	adopted, _, err := filemerge.ApplyFields(baseline, recorded, requested, func(filemerge.FieldConflict) bool { return true })
	if err != nil {
		return nil, fmt.Errorf("adopt the requested models in %q: %w", config, err)
	}
	entry.Applied = maps.Clone(entry.Applied)
	if entry.Applied == nil {
		entry.Applied = map[string]json.RawMessage{}
	}
	entry.Applied[DeployWriter] = adopted
	manifest.Entries[config] = entry
	return manifest, nil
}

// reassignableConfigFromBytes refuses a reassignment the config snapshot
// cannot take without guessing: a file that is not a JSON object, or one where
// an agent Takt renders and the reassignment names is not an object to hold
// its model.
func reassignableConfigFromBytes(path string, after []TargetPlan, changes map[string]model.ModelAssignment, raw []byte) error {
	rendered := map[string]any{}
	for _, plan := range after {
		for _, artifact := range plan.Artifacts {
			if artifact.Path == path {
				if err := json.Unmarshal(artifact.Content, &rendered); err != nil {
					return fmt.Errorf("read rendered config %q: %w", path, err)
				}
			}
		}
	}
	renderedAgents, rendersAgents := rendered["agents"].(map[string]any)
	if !rendersAgents {
		return nil
	}
	config, err := filemerge.ParseJSONObject(raw)
	if err != nil {
		return fmt.Errorf("reassign models in %q (file left untouched): %w", path, err)
	}
	agents, hasAgents := config["agents"].(map[string]any)
	for _, id := range slices.Sorted(maps.Keys(changes)) {
		if _, rendersAgent := renderedAgents[id]; !rendersAgent {
			continue
		}
		if !hasAgents {
			return fmt.Errorf("reassign models in %q (file left untouched): agent %q is not an object", path, id)
		}
		if _, ok := agents[id].(map[string]any); !ok {
			return fmt.Errorf("reassign models in %q (file left untouched): agent %q is not an object", path, id)
		}
	}
	return nil
}

func unchangedPaths(paths []string, changed map[string]bool) []string {
	preserve := make([]string, 0, len(paths))
	for _, path := range paths {
		if !changed[path] {
			preserve = append(preserve, path)
		}
	}
	return preserve
}

// mergedOverrides copies the installed overrides and applies changes, with an
// empty Model clearing one, so a reassignment states only what changed and
// never discards the rest.
func mergedOverrides(existing, changes map[string]model.ModelAssignment) map[string]model.ModelAssignment {
	merged := make(map[string]model.ModelAssignment, len(existing)+len(changes))
	maps.Copy(merged, existing)
	for subAgentID, assignment := range changes {
		if assignment.Model == "" {
			delete(merged, subAgentID)
		} else {
			merged[subAgentID] = assignment
		}
	}
	return merged
}

// changedArtifactPathSet reports paths whose rendered content differs, so partial redeploys preserve the rest.
func changedArtifactPathSet(before, after []TargetPlan) map[string]bool {
	priorContent := make(map[string][]byte)
	for _, plan := range before {
		for _, artifact := range plan.Artifacts {
			priorContent[artifact.Path] = artifact.Content
		}
	}
	changed := make(map[string]bool)
	for _, plan := range after {
		for _, artifact := range plan.Artifacts {
			prior, existed := priorContent[artifact.Path]
			if !existed || !bytes.Equal(prior, artifact.Content) {
				changed[artifact.Path] = true
			}
		}
	}
	return changed
}
