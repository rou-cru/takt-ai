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

package skills_test

import (
	"bytes"
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/skills"
)

// References are part of a skill's public deployment, including distinct files
// below the same directory. Compare with the embedded assets, not LoadPackages,
// so dropping a reference in either loading layer cannot pass unnoticed.
func TestLoadSkillsPreservesAllEmbeddedFiles(t *testing.T) {
	definitions, err := skills.LoadSkills(model.ComponentArchify)
	if err != nil {
		t.Fatal(err)
	}
	loaded := make(map[string][]byte)
	for _, definition := range definitions {
		key := path.Join("skills", definition.Name, definition.FileName)
		if _, duplicate := loaded[key]; duplicate {
			t.Fatalf("duplicate skill file %s", key)
		}
		loaded[key] = definition.Content
	}
	references := 0
	err = fs.WalkDir(catalog.AssetFS(), "skills", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		want, err := fs.ReadFile(catalog.AssetFS(), name)
		if err != nil {
			return err
		}
		if want, err = catalog.ResolvePolicyPlaceholders(want); err != nil {
			return err
		}
		got, ok := loaded[name]
		if !ok {
			t.Errorf("missing embedded skill file %s", name)
		} else if !bytes.Equal(got, want) {
			t.Errorf("content changed while loading %s", name)
		}
		if strings.Contains(name, "/references/") {
			references++
		}
		delete(loaded, name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if references == 0 {
		t.Fatal("no reference files exercised")
	}
	for name := range loaded {
		t.Errorf("unexpected loaded file %s", name)
	}
}

func TestLoadSkillsExcludesInactiveOptionalComponents(t *testing.T) {
	coreOnly, err := skills.LoadSkills()
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range coreOnly {
		if def.Name == "takt-archify" {
			t.Fatal("LoadSkills() without ComponentArchify loaded takt-archify")
		}
	}
	withArchify, err := skills.LoadSkills(model.ComponentArchify)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(withArchify, func(d skills.SkillDefinition) bool { return d.Name == "takt-archify" }) {
		t.Fatal("LoadSkills(ComponentArchify) omitted takt-archify")
	}
}

func TestBuildSkillPlanManagesReferenceFiles(t *testing.T) {
	plan, err := skills.BuildSkillPlan()
	if err != nil {
		t.Fatal(err)
	}
	artifacts := make(map[string][]byte)
	var paths []string
	for _, artifact := range plan.Artifacts {
		if _, duplicate := artifacts[artifact.Path]; duplicate {
			t.Fatalf("duplicate artifact %s", artifact.Path)
		}
		artifacts[artifact.Path] = artifact.Content
		paths = append(paths, artifact.Path)
	}
	slices.Sort(paths)
	if !slices.Equal(plan.ManagedPaths, paths) {
		t.Error("managed paths must contain every artifact exactly once in sorted order")
	}
	// Two references from one skill catch flattening/overwriting by skill name;
	// shared references catch implementations limited to planning role templates.
	for _, name := range []string{
		"takt-memory-pm/SKILL.md",
		"takt-memory-pm/references/brief.md",
		"takt-memory-pm/references/prd.md",
		"takt-invariant-authoring/references/generic-artifact.md",
		"takt-invariant-planning/references/planning-dag-examples.md",
		"takt-sdd-workflow/references/topology-reference.md",
	} {
		t.Run(name, func(t *testing.T) {
			want, err := fs.ReadFile(catalog.AssetFS(), "skills/"+name)
			if err != nil {
				t.Fatal(err)
			}
			// Markdown skill files deploy with admission placeholders resolved
			// (LoadSkills), so compare against the resolved embedded content.
			if strings.HasSuffix(name, ".md") {
				if want, err = catalog.ResolvePolicyPlaceholders(want); err != nil {
					t.Fatal(err)
				}
			}
			deployed := model.OpenCodeSkillsDir + "/" + name
			if got, ok := artifacts[deployed]; !ok || !bytes.Equal(got, want) {
				t.Errorf("%s missing or content differs from embedded reference", deployed)
			}
		})
	}
}

func TestLoadSkills(t *testing.T) {
	definitions, err := skills.LoadSkills()
	if err != nil {
		t.Fatalf("LoadSkills() error = %v", err)
	}
	if len(definitions) == 0 {
		t.Fatal("LoadSkills() returned no skills")
	}

	// Verify each skill has required fields.
	for _, skill := range definitions {
		if skill.Name == "" {
			t.Error("skill has empty name")
		}
		if skill.FileName == "" {
			t.Error("skill has empty filename")
		}
		if len(skill.Content) == 0 {
			t.Errorf("skill %q has empty content", skill.Name)
		}
	}
}

func TestLoadSkillsSorted(t *testing.T) {
	definitions, err := skills.LoadSkills()
	if err != nil {
		t.Fatalf("LoadSkills() error = %v", err)
	}
	if len(definitions) < 2 {
		t.Skip("need at least 2 skills to test sorting")
	}

	// Verify skills are sorted by deployment path.
	artifacts := skills.BuildSkillArtifacts(definitions)
	for i, curr := range artifacts[1:] {
		if artifacts[i].Path > curr.Path {
			t.Errorf("skills not sorted: %s > %s", artifacts[i].Path, curr.Path)
		}
	}
}

func TestBuildSkillArtifacts(t *testing.T) {
	definitions := []skills.SkillDefinition{
		{Name: "takt-test-skill", FileName: "SKILL.md", Content: []byte("# Test Skill\n")},
	}

	artifacts := skills.BuildSkillArtifacts(definitions)
	if len(artifacts) != 1 {
		t.Fatalf("BuildSkillArtifacts() returned %d artifacts, want 1", len(artifacts))
	}

	artifact := artifacts[0]
	expectedPath := model.OpenCodeSkillsDir + "/takt-test-skill/SKILL.md"
	if artifact.Path != expectedPath {
		t.Errorf("artifact path = %q, want %q", artifact.Path, expectedPath)
	}
	if string(artifact.Content) != "# Test Skill\n" {
		t.Errorf("artifact content = %q, want %q", string(artifact.Content), "# Test Skill\n")
	}
}

func TestBuildSkillManagedPaths(t *testing.T) {
	artifacts := []setup.Artifact{
		{Path: model.OpenCodeSkillsDir + "/b-skill/SKILL.md"},
		{Path: model.OpenCodeSkillsDir + "/a-skill/SKILL.md"},
	}

	paths := skills.BuildSkillManagedPaths(artifacts)
	if len(paths) != 2 {
		t.Fatalf("BuildSkillManagedPaths() returned %d paths, want 2", len(paths))
	}

	// Verify paths are sorted.
	if paths[0] != model.OpenCodeSkillsDir + "/a-skill/SKILL.md" {
		t.Errorf("paths[0] = %q, want %q", paths[0], model.OpenCodeSkillsDir + "/a-skill/SKILL.md")
	}
	if paths[1] != model.OpenCodeSkillsDir + "/b-skill/SKILL.md" {
		t.Errorf("paths[1] = %q, want %q", paths[1], model.OpenCodeSkillsDir + "/b-skill/SKILL.md")
	}
}

func TestBuildSkillPlan(t *testing.T) {
	plan, err := skills.BuildSkillPlan()
	if err != nil {
		t.Fatalf("BuildSkillPlan() error = %v", err)
	}

	if plan.Target != setup.TargetSkills {
		t.Errorf("plan.Target = %q, want %q", plan.Target, setup.TargetSkills)
	}
	if len(plan.ManagedPaths) == 0 {
		t.Error("plan.ManagedPaths is empty")
	}
	if len(plan.Artifacts) == 0 {
		t.Error("plan.Artifacts is empty")
	}
	if len(plan.ManagedPaths) != len(plan.Artifacts) {
		t.Errorf("ManagedPaths count %d != Artifacts count %d", len(plan.ManagedPaths), len(plan.Artifacts))
	}
}

// memorySkills indexes deployed memory skills by path so tests check what agents actually read.
func memorySkills(t *testing.T) map[string]string {
	t.Helper()
	definitions, err := skills.LoadSkills()
	if err != nil {
		t.Fatal(err)
	}
	artifacts := skills.BuildSkillArtifacts(definitions)
	byPath := map[string]string{}
	for i, definition := range definitions {
		if !strings.HasPrefix(definition.Name, "takt-memory-") || definition.FileName != "SKILL.md" {
			continue
		}
		byPath[artifacts[i].Path] = string(definition.Content)
	}
	return byPath
}

// TestEveryAuthorHasExactlyOneMemoryRoleSkill verifies no specialist ships without memory rules and no role skill is orphaned.
func TestEveryAuthorHasExactlyOneMemoryRoleSkill(t *testing.T) {
	skills := memorySkills(t)
	deployedPath := func(id string) string { return path.Join(model.OpenCodeSkillsDir, id, catalog.SkillFileName) }
	contractPath := deployedPath(shared.ContractSkillID)
	if _, ok := skills[contractPath]; !ok {
		t.Fatalf("contract skill missing at %s", contractPath)
	}
	content, err := catalog.LoadNativeContent()
	if err != nil {
		t.Fatal(err)
	}
	authors := []string{shared.OrchestratorID}
	for id := range content {
		authors = append(authors, id)
	}
	used := map[string]bool{contractPath: true}
	for _, author := range authors {
		rolePath := deployedPath(shared.MemorySkillID(author))
		if _, ok := skills[rolePath]; !ok {
			t.Errorf("author %s has no memory skill at %s", author, rolePath)
		}
		used[rolePath] = true
	}
	for deployed := range skills {
		if !used[deployed] {
			t.Errorf("memory skill %s belongs to no author", deployed)
		}
	}
}
