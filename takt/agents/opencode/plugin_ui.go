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

package opencode

import (
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"sync"

	"go.yaml.in/yaml/v4"
)

//go:embed plugin_ui.yaml
var pluginUIYAML []byte

// ValidPluginUIOwners lists the OpenCode plugins permitted to own UI copy in
// plugin_ui.yaml.
var ValidPluginUIOwners = []string{
	"plugin/takt-dag",
	"plugin/takt-vfs",
	"plugin/takt-memory",
}

// PluginUIEntry is one human-facing UI text template owned by an OpenCode
// plugin (separate from LLM-facing runtime prompts in takt/prompts).
type PluginUIEntry struct {
	ID    string   `yaml:"id"`
	Owner string   `yaml:"owner"`
	Vars  []string `yaml:"vars,omitempty"`
	Text  string   `yaml:"text"`
}

// PluginUIRegistry is the validated set of human-facing OpenCode plugin UI
// copy templates.
type PluginUIRegistry struct {
	Entries []PluginUIEntry
}

type pluginUIFile struct {
	Entries []PluginUIEntry `yaml:"entries"`
}

var (
	pluginUIPlaceholderPattern = regexp.MustCompile(`\{\{([a-z0-9_]+)\}\}`)
	pluginUIVarPattern         = regexp.MustCompile(`^[a-z0-9_]+$`)
	pluginUIIDPattern          = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)+$`)
)

var (
	pluginUIOnce sync.Once
	pluginUIReg  PluginUIRegistry
	pluginUIErr  error
)

// LoadPluginUI parses and validates the embedded plugin_ui.yaml registry.
func LoadPluginUI() (PluginUIRegistry, error) {
	return ParsePluginUI(pluginUIYAML)
}

// ParsePluginUI validates raw plugin_ui.yaml content, rejecting unknown
// fields, duplicates, invalid owners, and undeclared or unused placeholders.
func ParsePluginUI(raw []byte) (PluginUIRegistry, error) {
	var doc pluginUIFile
	if err := yaml.Load(raw, &doc, yaml.WithKnownFields()); err != nil {
		return PluginUIRegistry{}, fmt.Errorf("parse plugin_ui.yaml: %w", err)
	}
	if len(doc.Entries) == 0 {
		return PluginUIRegistry{}, fmt.Errorf("plugin_ui.yaml: declares no entries")
	}
	seen := make(map[string]bool, len(doc.Entries))
	for _, e := range doc.Entries {
		if !pluginUIIDPattern.MatchString(e.ID) {
			return PluginUIRegistry{}, fmt.Errorf("invalid plugin UI id %q", e.ID)
		}
		if seen[e.ID] {
			return PluginUIRegistry{}, fmt.Errorf("duplicate plugin UI id %q", e.ID)
		}
		seen[e.ID] = true
		if !slices.Contains(ValidPluginUIOwners, e.Owner) {
			return PluginUIRegistry{}, fmt.Errorf("plugin UI %q: invalid owner %q", e.ID, e.Owner)
		}
		if e.Text == "" {
			return PluginUIRegistry{}, fmt.Errorf("plugin UI %q: empty text", e.ID)
		}
		if err := validatePluginUIVars(e.ID, e.Vars, e.Text); err != nil {
			return PluginUIRegistry{}, err
		}
	}
	return PluginUIRegistry{Entries: doc.Entries}, nil
}

func validatePluginUIVars(id string, declared []string, text string) error {
	declSet := make(map[string]bool, len(declared))
	for _, v := range declared {
		if !pluginUIVarPattern.MatchString(v) {
			return fmt.Errorf("plugin UI %q: invalid var name %q", id, v)
		}
		if declSet[v] {
			return fmt.Errorf("plugin UI %q: duplicate var %q", id, v)
		}
		declSet[v] = true
	}
	usedSet := make(map[string]bool)
	for _, m := range pluginUIPlaceholderPattern.FindAllStringSubmatch(text, -1) {
		name := m[1]
		if !declSet[name] {
			return fmt.Errorf("plugin UI %q: undeclared placeholder {{%s}}", id, name)
		}
		usedSet[name] = true
	}
	for _, v := range declared {
		if !usedSet[v] {
			return fmt.Errorf("plugin UI %q: declared var %q is not used", id, v)
		}
	}
	return nil
}

// DefaultPluginUI returns the validated embedded plugin UI registry, panicking
// if invalid because a build with broken UI templates must not run.
func DefaultPluginUI() PluginUIRegistry {
	pluginUIOnce.Do(func() {
		pluginUIReg, pluginUIErr = LoadPluginUI()
	})
	if pluginUIErr != nil {
		panic("load embedded OpenCode plugin UI texts: " + pluginUIErr.Error())
	}
	return pluginUIReg
}

// BundleForOwner returns the flat key-to-template map for one OpenCode plugin.
func (r PluginUIRegistry) BundleForOwner(owner string) map[string]string {
	bundle := make(map[string]string)
	for _, e := range r.Entries {
		if e.Owner == owner {
			bundle[e.ID] = e.Text
		}
	}
	return bundle
}
