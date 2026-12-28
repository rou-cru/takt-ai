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

// Package prompts is the single canonical registry of runtime prompts,
// tool descriptions, output directives, and agent-facing refusal guidance
// injected by the Takt harness.
package prompts

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

//go:embed assets/*.yaml
var assetsFS embed.FS

// Asset layout: the embedded directory and the prompt file extension.
const (
	assetsDir = "assets"
	assetExt  = ".yaml"
)

// Flat bundle key parts: tool.<name>.description and tool.<name>.param.<param>.
const (
	bundleToolPrefix        = "tool."
	bundleDescriptionSuffix = ".description"
	bundleParamInfix        = ".param."
)

// AssetFS exposes the embedded harness prompt YAML files without the assets/ prefix.
func AssetFS() fs.FS {
	sub, _ := fs.Sub(assetsFS, assetsDir)
	return sub
}

// Surface names the mechanism a prompt reaches the model through;
// validateEntry admits only the declared set, so a template cannot claim a
// channel the harness does not render.
type Surface string

const (
	SurfaceSystemClause        Surface = "system_clause"
	SurfaceContextInjection    Surface = "context_injection"
	SurfaceInterlocutorTurn    Surface = "interlocutor_turn"
	SurfaceToolContract        Surface = "tool_contract"
	SurfaceToolOutputDirective Surface = "tool_output_directive"
	SurfaceRefusalGuidance     Surface = "refusal_guidance"
)

var validSurfaces = []Surface{
	SurfaceSystemClause,
	SurfaceContextInjection,
	SurfaceInterlocutorTurn,
	SurfaceToolContract,
	SurfaceToolOutputDirective,
	SurfaceRefusalGuidance,
}

// ValidOwners lists the harness components permitted to own prompt entries.
var ValidOwners = []string{
	"opencode/layout",
	"dispatch",
	"history",
	"cli/dispatch",
	"cli/vfs",
	"cli/gc",
	"vfs",
	"memory/mcp",
	"gc",
	"plugin/takt-vfs",
	"plugin/takt-memory",
	"plugin/takt-dag",
}

// Entry is one runtime prompt with the metadata validation checks: surface,
// owner, audience, correlates_with and declared variables.
type Entry struct {
	ID             string   `yaml:"id"`
	Surface        Surface  `yaml:"surface"`
	Owner          string   `yaml:"owner"`
	Audience       []string `yaml:"audience"`
	CorrelatesWith []string `yaml:"correlates_with"`
	Vars           []string `yaml:"vars,omitempty"`
	Text           string   `yaml:"text"`
}

// ToolSpec keeps a tool's description and parameter descriptions together, so
// one registry validates and renders both.
type ToolSpec struct {
	Name           string            `yaml:"name"`
	Owner          string            `yaml:"owner"`
	Audience       []string          `yaml:"audience"`
	CorrelatesWith []string          `yaml:"correlates_with"`
	Vars           []string          `yaml:"vars,omitempty"`
	Description    string            `yaml:"description,omitempty"`
	Params         map[string]string `yaml:"params,omitempty"`
}

// Registry is the validated prompt and tool set; LoadFS rejects duplicates
// and undeclared placeholders before any render.
type Registry struct {
	Entries []Entry
	Tools   []ToolSpec

	byID   map[string]Entry
	byTool map[string]ToolSpec
}

type assetFile struct {
	Entries []Entry    `yaml:"entries,omitempty"`
	Tools   []ToolSpec `yaml:"tools,omitempty"`
}

// uiFile is the document LoadUI reads: entries only.
type uiFile struct {
	Entries []Entry `yaml:"entries"`
}

var (
	placeholderPattern = regexp.MustCompile(`\{\{([a-z0-9_]+)\}\}`)
	varNamePattern     = regexp.MustCompile(`^[a-z0-9_]+$`)
	entryIDPattern     = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)+$`)
	toolNamePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

var (
	defaultOnce sync.Once
	defaultReg  Registry
	defaultErr  error
)

// Default returns the embedded registry, panicking if it fails validation,
// because a build with broken prompts must not run.
func Default() Registry {
	defaultOnce.Do(func() {
		defaultReg, defaultErr = Load()
	})
	if defaultErr != nil {
		panic(fmt.Sprintf(texts.PromptsLoadPanicFmt, defaultErr.Error()))
	}
	return defaultReg
}

// Load validates the embedded YAML through LoadFS, so the shipped prompts are
// checked at first use.
func Load() (Registry, error) {
	return LoadFS(AssetFS())
}

// LoadFS reads every *.yaml in fsys and rejects duplicates, unknown fields
// and undeclared placeholders, so an invalid template never reaches a render.
func LoadFS(fsys fs.FS) (Registry, error) {
	dirEntries, err := fs.ReadDir(fsys, model.CurrentDir)
	if err != nil {
		return Registry{}, fmt.Errorf(texts.PromptsReadDirFmt, err)
	}
	reg := Registry{
		byID:   make(map[string]Entry),
		byTool: make(map[string]ToolSpec),
	}
	yamlCount := 0
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), assetExt) {
			continue
		}
		yamlCount++
		raw, err := fs.ReadFile(fsys, de.Name())
		if err != nil {
			return Registry{}, fmt.Errorf(texts.PromptsReadFileFmt, de.Name(), err)
		}
		if err := addFile(&reg, de.Name(), raw); err != nil {
			return Registry{}, err
		}
	}
	if yamlCount == 0 {
		return Registry{}, errors.New(texts.PromptsNoFiles)
	}
	return reg, nil
}

// addFile parses one prompt YAML file into reg, prefixing each refusal with the
// file name.
func addFile(reg *Registry, name string, raw []byte) error {
	var doc assetFile
	if err := yaml.Load(raw, &doc, yaml.WithKnownFields()); err != nil {
		return fmt.Errorf(texts.PromptsParseFileFmt, name, err)
	}
	if len(doc.Entries) == 0 && len(doc.Tools) == 0 {
		return fmt.Errorf(texts.PromptsFileEmptyFmt, name)
	}
	for _, e := range doc.Entries {
		if err := addEntry(reg, e, false); err != nil {
			return fmt.Errorf(texts.PathErrorFmt, name, err)
		}
	}
	for _, t := range doc.Tools {
		if err := validateTool(t); err != nil {
			return fmt.Errorf(texts.PathErrorFmt, name, err)
		}
		if _, dup := reg.byTool[t.Name]; dup {
			return fmt.Errorf(texts.PromptsDuplicateToolFmt, name, t.Name)
		}
		reg.byTool[t.Name] = t
		reg.Tools = append(reg.Tools, t)
	}
	return nil
}

// addEntry validates e and registers it, rejecting a duplicate id.
func addEntry(reg *Registry, e Entry, ui bool) error {
	if err := validateEntry(e, ui); err != nil {
		return err
	}
	if _, dup := reg.byID[e.ID]; dup {
		return fmt.Errorf(texts.PromptsDuplicateIDFmt, e.ID)
	}
	reg.byID[e.ID] = e
	reg.Entries = append(reg.Entries, e)
	return nil
}

// LoadUI validates raw entries as texts for humans, which declare no surface,
// audience or correlates_with, and rejects duplicates and undeclared placeholders.
func LoadUI(raw []byte) (Registry, error) {
	var doc uiFile
	if err := yaml.Load(raw, &doc, yaml.WithKnownFields()); err != nil {
		return Registry{}, fmt.Errorf(texts.PromptsParseUIFmt, err)
	}
	if len(doc.Entries) == 0 {
		return Registry{}, errors.New(texts.PromptsUINoEntries)
	}
	reg := Registry{byID: make(map[string]Entry, len(doc.Entries))}
	for _, e := range doc.Entries {
		if err := addEntry(&reg, e, true); err != nil {
			return Registry{}, err
		}
	}
	return reg, nil
}

func validateEntry(e Entry, ui bool) error {
	if !entryIDPattern.MatchString(e.ID) {
		return fmt.Errorf(texts.PromptsInvalidIDFmt, e.ID)
	}
	if !ui && !slices.Contains(validSurfaces, e.Surface) {
		return fmt.Errorf(texts.PromptsInvalidSurfaceFmt, e.ID, e.Surface)
	}
	if !slices.Contains(ValidOwners, e.Owner) {
		return fmt.Errorf(texts.PromptsInvalidOwnerFmt, e.ID, e.Owner)
	}
	if !ui {
		if err := validateMetadata(e.ID, e.Audience, e.CorrelatesWith); err != nil {
			return err
		}
	}
	if e.Text == model.Empty {
		return fmt.Errorf(texts.PromptsEmptyTextFmt, e.ID)
	}
	return validateVars(e.ID, e.Vars, []string{e.Text})
}

func validateTool(t ToolSpec) error {
	if !toolNamePattern.MatchString(t.Name) {
		return fmt.Errorf(texts.PromptsInvalidToolNameFmt, t.Name)
	}
	if !slices.Contains(ValidOwners, t.Owner) {
		return fmt.Errorf(texts.PromptsToolOwnerFmt, t.Name, t.Owner)
	}
	if err := validateMetadata(texts.PromptsToolLabel+t.Name, t.Audience, t.CorrelatesWith); err != nil {
		return err
	}
	if t.Description == model.Empty && len(t.Params) == 0 {
		return fmt.Errorf(texts.PromptsToolEmptyFmt, t.Name)
	}
	bodies := make([]string, 0, 1+len(t.Params))
	if t.Description != model.Empty {
		bodies = append(bodies, t.Description)
	}
	for param, desc := range t.Params {
		if strings.TrimSpace(param) == model.Empty || desc == model.Empty {
			return fmt.Errorf(texts.PromptsToolParamEmptyFmt, t.Name, param)
		}
		bodies = append(bodies, desc)
	}
	return validateVars(texts.PromptsToolLabel+t.Name, t.Vars, bodies)
}

func validateMetadata(label string, audience, correlates []string) error {
	if len(audience) == 0 {
		return fmt.Errorf(texts.PromptsAudienceEmptyFmt, label)
	}
	for _, a := range audience {
		if strings.TrimSpace(a) == model.Empty {
			return fmt.Errorf(texts.PromptsAudienceBlankFmt, label)
		}
	}
	if len(correlates) == 0 {
		return fmt.Errorf(texts.PromptsCorrelatesEmptyFmt, label)
	}
	for _, p := range correlates {
		if !fs.ValidPath(p) || !strings.HasSuffix(p, model.MarkdownExt) {
			return fmt.Errorf(texts.PromptsCorrelatesInvalidFmt, label, p)
		}
	}
	return nil
}

func validateVars(label string, declared []string, bodies []string) error {
	declSet := make(map[string]bool, len(declared))
	for _, v := range declared {
		if !varNamePattern.MatchString(v) {
			return fmt.Errorf(texts.PromptsVarInvalidFmt, label, v)
		}
		if declSet[v] {
			return fmt.Errorf(texts.PromptsVarDuplicateFmt, label, v)
		}
		declSet[v] = true
	}
	usedSet := make(map[string]bool)
	for _, text := range bodies {
		for _, m := range placeholderPattern.FindAllStringSubmatch(text, -1) {
			name := m[1]
			if !declSet[name] {
				return fmt.Errorf(texts.PromptsPlaceholderUndeclFmt, label, name)
			}
			usedSet[name] = true
		}
	}
	for _, v := range declared {
		if !usedSet[v] {
			return fmt.Errorf(texts.PromptsVarUnusedFmt, label, v)
		}
	}
	return nil
}

// Entry returns the template and whether it exists; an unknown id is not an
// error here, so callers must handle absence.
func (r Registry) Entry(id string) (Entry, bool) {
	e, ok := r.byID[id]
	return e, ok
}

// Tool returns the spec and whether it exists, for the same absence handling
// as Entry.
func (r Registry) Tool(name string) (ToolSpec, bool) {
	t, ok := r.byTool[name]
	return t, ok
}

// Render fills only the entry's declared variables and rejects unknown or
// missing ones, so a typo or unfilled placeholder never ships. Inserted
// values are never rescanned.
func (r Registry) Render(id string, vars map[string]string) (string, error) {
	e, ok := r.byID[id]
	if !ok {
		return model.Empty, fmt.Errorf(texts.PromptsUnknownIDFmt, id)
	}
	return renderTemplate(id, e.Text, e.Vars, vars)
}

// MustRender is like Render but panics on error. Use only with compile-time known IDs.
func (r Registry) MustRender(id string, vars map[string]string) string {
	out, err := r.Render(id, vars)
	if err != nil {
		panic(fmt.Sprintf(texts.PromptsRenderPanicFmt, id, err.Error()))
	}
	return out
}

// RenderToolDescription renders a tool's description with the variables it
// uses, refusing a missing description.
func (r Registry) RenderToolDescription(name string, vars map[string]string) (string, error) {
	t, ok := r.byTool[name]
	if !ok {
		return model.Empty, fmt.Errorf(texts.PromptsUnknownToolFmt, name)
	}
	if t.Description == model.Empty {
		return model.Empty, fmt.Errorf(texts.PromptsToolNoDescriptionFmt, name)
	}
	return renderTemplate(texts.PromptsToolLabel+name, t.Description, extractVars(t.Description), vars)
}

// RenderToolParam renders one parameter's description on a tool spec with the
// variables it uses, refusing unknown tools or parameters.
func (r Registry) RenderToolParam(name, param string, vars map[string]string) (string, error) {
	t, ok := r.byTool[name]
	if !ok {
		return model.Empty, fmt.Errorf(texts.PromptsUnknownToolFmt, name)
	}
	desc, ok := t.Params[param]
	if !ok || desc == model.Empty {
		return model.Empty, fmt.Errorf(texts.PromptsToolNoParamFmt, name, param)
	}
	return renderTemplate(texts.PromptsToolLabel+name+texts.PromptsToolParamLabel+param, desc, extractVars(desc), vars)
}

// MustRenderToolParam is like RenderToolParam but panics on error. Use only
// with compile-time known tool and parameter names.
func (r Registry) MustRenderToolParam(name, param string, vars map[string]string) string {
	out, err := r.RenderToolParam(name, param, vars)
	if err != nil {
		panic(fmt.Sprintf(texts.PromptsRenderToolParamPanicFmt, name, param, err.Error()))
	}
	return out
}

func extractVars(text string) []string {
	var out []string
	for _, m := range placeholderPattern.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

func renderTemplate(label, text string, expected []string, vars map[string]string) (string, error) {
	for k := range vars {
		if !slices.Contains(expected, k) {
			return model.Empty, fmt.Errorf(texts.PromptsVarUnexpectedFmt, label, k)
		}
	}
	for _, k := range expected {
		if _, ok := vars[k]; !ok {
			return model.Empty, fmt.Errorf(texts.PromptsVarMissingFmt, label, k)
		}
	}
	// One pass over the template: inserted values are never rescanned, so a
	// value that contains a placeholder stays literal.
	return placeholderPattern.ReplaceAllStringFunc(text, func(m string) string {
		return vars[m[2:len(m)-2]]
	}), nil
}

// ToolDescriptionKey returns the flat bundle key for a tool's description.
func ToolDescriptionKey(tool string) string {
	return bundleToolPrefix + tool + bundleDescriptionSuffix
}

// ToolParamKey returns the flat bundle key for a tool parameter's description.
func ToolParamKey(tool, param string) string {
	return bundleToolPrefix + tool + bundleParamInfix + param
}

// BundleForOwner exports every prompt template owned by owner as a flat map
// suitable for JSON injection into an OpenCode plugin.
func (r Registry) BundleForOwner(owner string) map[string]string {
	bundle := make(map[string]string)
	for _, e := range r.Entries {
		if e.Owner == owner {
			bundle[e.ID] = e.Text
		}
	}
	for _, t := range r.Tools {
		if t.Owner != owner {
			continue
		}
		if t.Description != model.Empty {
			bundle[ToolDescriptionKey(t.Name)] = t.Description
		}
		for param, desc := range t.Params {
			bundle[ToolParamKey(t.Name, param)] = desc
		}
	}
	return bundle
}
