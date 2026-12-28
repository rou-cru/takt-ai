// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

// Package catalog is the single declarative source of Takt's installable
// content: agent definitions, skill packages, shared files and the versioned
// install manifest. Loaders validate before any deployment can be planned.
package catalog

import (
	// Required blank import: the embed directive below depends on this package.
	_ "embed"
	"fmt"
	"strings"
	"sync"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"go.yaml.in/yaml/v4"
)

// capabilitiesYAML embeds the install manifest with the binary, so installers
// reconcile selections against the manifest the build shipped.
//
//go:embed capabilities.yaml
var capabilitiesYAML []byte

// loadCapabilities shares one parsed manifest because the embedded content never changes at runtime.
var loadCapabilities = sync.OnceValues(func() (Capabilities, error) {
	return parseCapabilities(capabilitiesYAML)
})

// Capability describes one installable unit and its dependencies so installers can explain choices.
type Capability struct {
	ID          model.ComponentID `yaml:"id"`
	Name        string            `yaml:"name"`
	Description string            `yaml:"description"`
	Core        bool              `yaml:"core"`
	Selectable  bool              `yaml:"selectable"`
	Deps        []string          `yaml:"deps"`
}

// Capabilities is the install manifest installers reconcile user selections
// against.
type Capabilities struct {
	Components []Capability `yaml:"components"`
}

// LoadCapabilities returns the shared parsed manifest; callers must not mutate the result.
func LoadCapabilities() (Capabilities, error) {
	return loadCapabilities()
}

// parseCapabilities rejects unknown fields and invalid manifests so broken builds fail early.
func parseCapabilities(data []byte) (Capabilities, error) {
	var manifest Capabilities
	if err := yaml.Load(data, &manifest, yaml.WithKnownFields()); err != nil {
		return Capabilities{}, fmt.Errorf(texts.CatalogCapabilitiesYAMLFmt, err)
	}
	if err := validateCapabilities(manifest); err != nil {
		return Capabilities{}, err
	}
	return manifest, nil
}

// validateCapabilities rejects a manifest no installer may act on: empty or
// duplicate component identities, missing names and descriptions and unknown dependencies.
func validateCapabilities(m Capabilities) error {
	if len(m.Components) == 0 {
		return fmt.Errorf(texts.CatalogCapabilitiesNone)
	}
	seen := make(map[model.ComponentID]struct{}, len(m.Components))
	for i, entry := range m.Components {
		if strings.TrimSpace(string(entry.ID)) == model.Empty {
			return fmt.Errorf(texts.CatalogCapabilityMissingIDFmt, i)
		}
		if _, exists := seen[entry.ID]; exists {
			return fmt.Errorf(texts.CatalogCapabilityDuplicateIDFmt, i, entry.ID)
		}
		seen[entry.ID] = struct{}{}
		if strings.TrimSpace(entry.Name) == model.Empty {
			return fmt.Errorf(texts.CatalogCapabilityMissingNameFmt, entry.ID)
		}
		if strings.TrimSpace(entry.Description) == model.Empty {
			return fmt.Errorf(texts.CatalogCapabilityMissingDescFmt, entry.ID)
		}
	}
	return validateDependencyClosure(m)
}

// validateDependencyClosure rejects dependencies on components the manifest
// does not declare.
func validateDependencyClosure(m Capabilities) error {
	declared := make(map[model.ComponentID]bool, len(m.Components))
	for _, entry := range m.Components {
		declared[entry.ID] = true
	}
	for _, entry := range m.Components {
		for _, dep := range entry.Deps {
			if !declared[model.ComponentID(dep)] {
				return fmt.Errorf(texts.CatalogCapabilityUnknownDepFmt, entry.ID, dep)
			}
		}
	}
	return nil
}

// SelectableOrder lists user-choosable capabilities in manifest order so prompts stay stable.
func SelectableOrder() ([]Capability, error) {
	manifest, err := LoadCapabilities()
	if err != nil {
		return nil, err
	}
	order := make([]Capability, 0, len(manifest.Components))
	for _, entry := range manifest.Components {
		if !entry.Selectable {
			continue
		}
		order = append(order, entry)
	}
	if len(order) == 0 {
		return nil, fmt.Errorf(texts.CatalogCapabilitiesNoneSelectable)
	}
	return order, nil
}

// Removal explains why a chosen capability was dropped so users can fix their selection.
type Removal struct {
	Component model.ComponentID
	Reason    string
}

// Reconcile drops selected capabilities whose dependencies are missing, without re-adding anything the user removed.
func Reconcile(m Capabilities, selected []model.ComponentID) ([]model.ComponentID, []Removal) {
	selectedSet := make(map[model.ComponentID]bool, len(selected))
	for _, c := range selected {
		selectedSet[c] = true
	}
	kept := make([]model.ComponentID, 0, len(selected))
	var removals []Removal
	for _, c := range selected {
		capability, ok := capByID(m, c)
		if !ok {
			kept = append(kept, c)
			continue
		}
		var missing []string
		for _, dep := range capability.Deps {
			if selectedSet[model.ComponentID(dep)] || isCore(m, model.ComponentID(dep)) {
				continue
			}
			missing = append(missing, dep)
		}
		if len(missing) > 0 {
			removals = append(removals, Removal{
				Component: c,
				Reason:    fmt.Sprintf(texts.CatalogCapabilityRequiresFmt, strings.Join(missing, model.ListSeparator)),
			})
			continue
		}
		kept = append(kept, c)
	}
	return kept, removals
}

// ReconcileSelection reconciles a selection against the embedded manifest for callers that hold no manifest.
func ReconcileSelection(selected []model.ComponentID) ([]model.ComponentID, []Removal, error) {
	m, err := LoadCapabilities()
	if err != nil {
		return nil, nil, err
	}
	kept, removals := Reconcile(m, selected)
	return kept, removals, nil
}

// capByID finds one capability by ID for dependency checks.
func capByID(m Capabilities, id model.ComponentID) (Capability, bool) {
	for _, c := range m.Components {
		if c.ID == id {
			return c, true
		}
	}
	return Capability{}, false
}

// isCore reports whether an ID is mandatory so its dependents are never dropped.
func isCore(m Capabilities, id model.ComponentID) bool {
	c, ok := capByID(m, id)
	return ok && c.Core
}
