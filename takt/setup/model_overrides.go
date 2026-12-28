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
	"github.com/rou-cru/takt-ai/takt/texts"
)

// ApplyModelOverrideChanges reassigns every changed sub-agent in one
// deployment, starting from the real installed configuration and redeploying
// only the artifacts the changes touch. An empty Model clears an override.
func ApplyModelOverrideChanges(ctx context.Context, rootDir string, changes map[string]model.ModelAssignment) (DeploymentResult, error) {
	request, err := LoadInstalledConfig(rootDir)
	if err != nil {
		return DeploymentResult{}, err
	}
	components, _, err := ResolveComponents(request.Components)
	if err != nil {
		return DeploymentResult{}, err
	}
	before, err := BuildTargetPlans(request, components)
	if err != nil {
		return DeploymentResult{}, err
	}
	manifest, err := loadOrCreateManifest(rootDir)
	if err != nil {
		return DeploymentResult{}, err
	}

	request.OpenCodeModelOverrides = mergedOverrides(request.OpenCodeModelOverrides, changes)

	after, err := BuildTargetPlans(request, components)
	if err != nil {
		return DeploymentResult{}, err
	}

	managedPaths, _, _, err := flattenPlans(after)
	if err != nil {
		return DeploymentResult{}, err
	}
	changed := changedArtifactPathSet(before, after)
	if err := markDisagreeingModels(rootDir, request, changes, changed); err != nil {
		return DeploymentResult{}, err
	}
	preserve := unchangedPaths(managedPaths, changed)

	// A reassignment overrides only the models asked for; every other change
	// the user made to the config stays.
	var wins map[string]filemerge.TaktWins
	var snapshots map[string][]byte
	if config := opencode.ConfigPath(); changed[config] {
		if manifest, snapshots, err = reassignInConfig(rootDir, manifest, after, changes); err != nil {
			return DeploymentResult{}, err
		}
		wins = map[string]filemerge.TaktWins{config: nil}
	}
	result, err := applyPlans(ctx, rootDir, after, skipSet(preserve), manifest, nil, wins, snapshots)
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

// markDisagreeingModels marks the config as changed when the model the
// installed record holds for a reassigned agent differs from the one the
// request wants. The record can disagree with the file (edits made outside
// Takt), so a request the record already satisfies may still change it.
func markDisagreeingModels(rootDir string, request PlanRequest, changes map[string]model.ModelAssignment, changed map[string]bool) error {
	deployed, err := LoadDeployedModels(rootDir)
	if err != nil {
		return err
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
	return nil
}

// reassignInConfig prepares the managed config for a reassignment: it refuses
// one the live file cannot take and returns the manifest adopting the
// requested models, with the live bytes as the snapshot the merge starts from
// (none when the file does not exist).
func reassignInConfig(rootDir string, manifest *OwnershipManifest, after []TargetPlan, changes map[string]model.ModelAssignment) (*OwnershipManifest, map[string][]byte, error) {
	config := opencode.ConfigPath()
	entry, managed := manifest.Entries[config]
	if !managed {
		return nil, nil, fmt.Errorf(texts.SetupModelsUnmanagedFmt, config)
	}
	live, err := filemerge.ReadRegularFile(filepath.Join(rootDir, filepath.FromSlash(config)))
	if errors.Is(err, os.ErrNotExist) {
		return manifest, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf(texts.SetupConfigReadExistingFmt, config, err)
	}
	if err := reassignableConfigFromBytes(config, after, changes, live); err != nil {
		return nil, nil, err
	}
	manifest, err = adoptRequestedModels(manifest, entry, changes, live)
	if err != nil {
		return nil, nil, err
	}
	return manifest, map[string][]byte{config: live}, nil
}

// adoptRequestedModels returns the ownership manifest with the fields Takt
// recorded in the config taking each requested agent's model as it stands
// in live, present or not: the request makes that field Takt's, so the merge
// sets or removes it whatever the user did to it, while every other user
// change stays.
func adoptRequestedModels(manifest *OwnershipManifest, entry OwnershipEntry, changes map[string]model.ModelAssignment, live []byte) (*OwnershipManifest, error) {
	config := opencode.ConfigPath()
	baseline := entry.Applied[DeployWriter]
	agents := map[string]any{}
	for id := range changes {
		agents[id] = map[string]any{openCodeModelKey: true}
	}
	shape, err := json.Marshal(map[string]any{openCodeAgentsKey: agents})
	if err != nil {
		return nil, err
	}
	requested, err := filemerge.ProjectFields(live, shape)
	if err != nil {
		return nil, fmt.Errorf(texts.SetupModelsReadRequestedFmt, config, err)
	}
	recorded, err := filemerge.ProjectFields(baseline, shape)
	if err != nil {
		return nil, fmt.Errorf(texts.SetupModelsReadRecordedFmt, config, err)
	}
	adopted, _, err := filemerge.ApplyFields(baseline, recorded, requested, func(filemerge.FieldConflict) bool { return true })
	if err != nil {
		return nil, fmt.Errorf(texts.SetupModelsAdoptFmt, config, err)
	}
	entry.Applied = maps.Clone(entry.Applied)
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
					return fmt.Errorf(texts.SetupRenderedConfigReadFmt, path, err)
				}
			}
		}
	}
	renderedAgents, rendersAgents := rendered[openCodeAgentsKey].(map[string]any)
	if !rendersAgents {
		return nil
	}
	config, err := filemerge.ParseJSONObject(raw)
	if err != nil {
		return fmt.Errorf(texts.SetupModelsReassignFmt, path, err)
	}
	agents, hasAgents := config[openCodeAgentsKey].(map[string]any)
	for _, id := range slices.Sorted(maps.Keys(changes)) {
		if _, rendersAgent := renderedAgents[id]; !rendersAgent {
			continue
		}
		if !hasAgents {
			return fmt.Errorf(texts.SetupModelsAgentNotObjectFmt, path, id)
		}
		if _, ok := agents[id].(map[string]any); !ok {
			return fmt.Errorf(texts.SetupModelsAgentNotObjectFmt, path, id)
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
		if assignment.Model == model.Empty {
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
