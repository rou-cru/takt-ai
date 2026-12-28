// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package setup

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// AllComponents returns every selectable component in display and planning
// order from the capability manifest. It is the single source of truth for
// "install everything applicable"; skills are not selectable.
func AllComponents() ([]model.ComponentID, error) {
	selectable, err := catalog.SelectableOrder()
	if err != nil {
		return nil, fmt.Errorf(texts.SetupComponentOrderLoadFmt, err)
	}
	order := make([]model.ComponentID, 0, len(selectable))
	for _, capability := range selectable {
		order = append(order, capability.ID)
	}
	return order, nil
}

// ValidateComponents validates custom-setup component names: every name must
// be known, non-empty, and unique. The returned list follows the canonical
// component order regardless of input order.
func ValidateComponents(names []string) ([]model.ComponentID, error) {
	order, err := AllComponents()
	if err != nil {
		return nil, err
	}
	seen := make(map[model.ComponentID]struct{}, len(order))
	for _, name := range names {
		if strings.TrimSpace(name) == model.Empty {
			return nil, fmt.Errorf(texts.SetupComponentNameEmpty)
		}
		component := model.ComponentID(name)
		if !slices.Contains(order, component) {
			return nil, fmt.Errorf(texts.SetupComponentUnknownFmt, name)
		}
		if _, exists := seen[component]; exists {
			return nil, fmt.Errorf(texts.SetupComponentDuplicateFmt, name)
		}
		seen[component] = struct{}{}
	}
	ordered := make([]model.ComponentID, 0, len(seen))
	for _, component := range order {
		if _, ok := seen[component]; ok {
			ordered = append(ordered, component)
		}
	}
	return ordered, nil
}

// ResolveComponents validates custom-setup names and drops components whose dependencies are unsatisfied.
// A dependency the user explicitly deselected is never re-added.
func ResolveComponents(names []string) ([]model.ComponentID, []catalog.Removal, error) {
	components, err := ValidateComponents(names)
	if err != nil {
		return nil, nil, err
	}
	kept, removals, err := catalog.ReconcileSelection(components)
	if err != nil {
		return nil, nil, fmt.Errorf(texts.SetupComponentReconcileFmt, err)
	}
	return kept, removals, nil
}

// openCodeComponentArtifacts applies the selected components to the OpenCode
// plan: config merges plus the standalone DAG, memory and VFS plugin
// artifacts and the helper module they import. The artifacts are home-rooted.
func openCodeComponentArtifacts(components []model.ComponentID, config *opencode.ConfigRequest) ([]Artifact, error) {
	binary, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf(texts.SetupExecutableResolveFmt, err)
	}
	for _, component := range components {
		switch component {
		case model.ComponentContext7:
			config.Context7 = true
		case model.ComponentArchify:
			config.Archify = true
		case model.ComponentCodegraph:
			// Mandatory core integration: it adds nothing to the OpenCode config here.
		}
	}
	rendered := opencode.PluginArtifacts(binary)
	artifacts := make([]Artifact, 0, len(rendered))
	for _, r := range rendered {
		artifacts = append(artifacts, Artifact{Path: r.Path, Content: r.Content})
	}
	return artifacts, nil
}
