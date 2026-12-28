package opencode_test

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
)

// pluginConfirmationPrefix is the consent action prefix both rendered plugins
// assert, which must agree.
func pluginConfirmationPrefix(t *testing.T) string {
	t.Helper()
	declared := regexp.MustCompile(`const CONFIRMATION_PREFIX = ("[^"]+")`)
	var prefixes []string
	for _, artifact := range []opencode.Artifact{opencode.TaktMemoryPluginArtifact("takt-ai"), opencode.TaktVFSPluginArtifact("takt-ai")} {
		match := declared.FindSubmatch(artifact.Content)
		if match == nil {
			t.Fatalf("%s declares no rendered confirmation prefix", artifact.Path)
		}
		var prefix string
		if err := json.Unmarshal(match[1], &prefix); err != nil {
			t.Fatal(err)
		}
		prefixes = append(prefixes, prefix)
	}
	if prefixes[0] != prefixes[1] || prefixes[0] == "" {
		t.Fatalf("confirmation prefixes = %q, want one shared prefix", prefixes)
	}
	return prefixes[0]
}

func vfsCaps(capabilities ...model.VFSCapability) []model.VFSCapability {
	return append([]model.VFSCapability{}, capabilities...)
}

// Native automations fire a shell no tool call started, which the VFS plugin
// lets run as the user's own, so no agent, crew or not, may schedule one.
func TestNoAgentSchedulesAutomations(t *testing.T) {
	r := renderCatalog(t)
	for _, tool := range []string{"automation_create", "automation_update"} {
		if got := effectOf(r.config.Permissions, tool, "*"); got != "deny" {
			t.Errorf("unrendered agents get %s = %q, want deny", tool, got)
		}
		for _, spec := range r.specs {
			if got := effectOf(r.config.Agents[spec.ID].Permissions, tool, "*"); got != "deny" {
				t.Errorf("%s %s = %q, want deny", spec.ID, tool, got)
			}
		}
	}
}

func TestAnalystDocumentEditsKeepSensitiveDenies(t *testing.T) {
	r := renderCatalog(t)
	rules := r.config.Agents["analyst"].Permissions
	allowIndex := -1
	for i, rule := range rules {
		if rule.Action == "edit" && rule.Resource == "*" {
			if rule.Effect != "allow" {
				t.Fatalf("analyst document edits overridden by %+v", rule)
			}
			allowIndex = i
		}
	}
	if allowIndex < 0 {
		t.Fatal("analyst lacks native document edit permission")
	}
	for _, rule := range model.SensitivePathRules() {
		if rule.Exempt {
			continue
		}
		resource := "**/" + rule.Glob
		if got := effectOf(rules[allowIndex+1:], "edit", resource); got != "deny" {
			t.Errorf("sensitive path %s must be denied after the edit allow, got %q", resource, got)
		}
	}
	for _, ordinary := range []string{"*.pem", "secrets/**", "credentials.json", ".env.example"} {
		resource := "**/" + ordinary
		if got := effectOf(rules[allowIndex+1:], "edit", resource); got == "deny" {
			t.Errorf("non-secret glob %s must not be denied after edit allow", resource)
		}
	}
	for _, tool := range []string{"vfs_bind", "vfs_write", "vfs_delete", "subagent"} {
		if got := effectOf(rules, tool, "*"); got != "deny" {
			t.Errorf("document author gained %s permission: %q", tool, got)
		}
	}
	for _, id := range []string{"analyst", "pm", "architect", "product-designer", "spec", "tpm"} {
		// Designed skills inherit native access; only excluded skills get a rule.
		if got := effectOf(r.config.Agents[id].Permissions, "skill", "takt-invariant-authoring"); got == "deny" {
			t.Errorf("%s cannot access its invariant authoring skill", id)
		}
	}
}

// TestCatalogProjectionEnforcesResponsibilityBoundaries checks that catalog agents
// receive delegation, handoff, and skill access appropriate to their responsibilities.
func TestCatalogProjectionEnforcesResponsibilityBoundaries(t *testing.T) {
	pack, err := catalog.LoadPackages()
	if err != nil {
		t.Fatal(err)
	}
	var specs []opencode.AgentSpec
	for _, def := range pack.Agents {
		for _, id := range def.Instances {
			grants, _ := def.VFSCapabilities(id)
			specs = append(specs, opencode.AgentSpec{ID: id, Description: def.Description, Mode: opencode.AgentMode(def.Role), System: opencode.ComposePrompt(def, id), Role: def.Role, VFSCapabilities: grants, Skills: def.Skills})
		}
	}
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: specs})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, artifact.Content)
	confirmation := pluginConfirmationPrefix(t)
	autonomous, err := opencode.RenderAutonomousConfig(specs)
	if err != nil {
		t.Fatal(err)
	}
	granted := decodeConfig(t, autonomous.Content)
	if len(granted.Agents) != len(specs) {
		t.Errorf("autonomous layer covers %d agents, want the %d Takt agents", len(granted.Agents), len(specs))
	}
	for _, spec := range specs {
		t.Run(spec.ID, func(t *testing.T) {
			rules := config.Agents[spec.ID].Permissions
			// Loaded after opencode.json, the autonomous layer's last rule
			// grants every consent.
			autoRules := granted.Agents[spec.ID].Permissions
			if want := (rule{Action: confirmation + "*", Resource: "*", Effect: "allow"}); len(autoRules) == 0 || autoRules[len(autoRules)-1] != want {
				t.Errorf("autonomous last rule = %+v, want %+v", autoRules, want)
			}
			if spec.Role != model.RoleOrchestrator && effectOf(rules, "subagent", "*") != "deny" {
				t.Error("specialist may delegate")
			}
			// OpenCode's native interrupt stops sibling sessions without asking;
			// only the orchestrator keeps it.
			interrupt := "deny"
			if spec.Role == model.RoleOrchestrator {
				interrupt = ""
			}
			if got := effectOf(rules, "interrupt", "*"); got != interrupt {
				t.Errorf("interrupt = %q, want %q", got, interrupt)
			}
			// Every consent a plugin asks for reaches the user, whatever the
			// agent's broader rules allow.
			if want := (rule{Action: confirmation + "*", Resource: "*", Effect: "ask"}); rules[len(rules)-1] != want {
				t.Errorf("last rule = %+v, want %+v", rules[len(rules)-1], want)
			}
			for _, tool := range []string{"dispatch_switch"} {
				want := "deny"
				if spec.Role == model.RoleOrchestrator {
					want = "allow"
				}
				if got := effectOf(rules, tool, "*"); got != want {
					t.Errorf("%s = %q, want %q", tool, got, want)
				}
			}
			want := "deny"
			if spec.Role == model.RoleDirectInterlocutor {
				want = "allow"
			}
			if got := effectOf(rules, "dispatch_handoff", "*"); got != want {
				t.Errorf("handoff = %q, want %q", got, want)
			}
			if !slices.Contains(spec.Skills, "takt-memory-contract") || effectOf(rules, "skill", "takt-memory-contract") == "deny" {
				t.Error("missing accessible takt-memory-contract")
			}
			producer := spec.Role == model.RolePlanningAuthor || spec.Role == model.RoleDirectInterlocutor
			// Every delegated specialist delivers through the one handoff: an artifact, or the
			// blocker that ends an execution unit (PR-HAR-38).
			delivers := producer || spec.Role == model.RoleVerification || spec.Role == model.RoleQualityAssurance || spec.Role == model.RoleExecution
			if slices.Contains(spec.Skills, "takt-result-handoff") != delivers {
				t.Error("incorrect takt-result-handoff assignment")
			}
			if (effectOf(rules, "deliver_result", "*") == "allow") != delivers {
				t.Error("deliver_result follows the handoff skill")
			}
			for skill, owner := range map[string]bool{
				"takt-interlocutor-handoff":    spec.Role == model.RoleDirectInterlocutor,
				"takt-interlocutor-exceptions": spec.Role == model.RoleDirectInterlocutor,
				"takt-interlocutor-lending":    spec.Role == model.RoleOrchestrator,
			} {
				if slices.Contains(spec.Skills, skill) != owner {
					t.Errorf("incorrect %s assignment", skill)
				}
			}
		})
	}
}

func TestArchifyProjectionRespectsComponentSelectionAndRoleBoundaries(t *testing.T) {
	pack, err := catalog.LoadPackages()
	if err != nil {
		t.Fatal(err)
	}

	buildSpecs := func(components ...model.ComponentID) []opencode.AgentSpec {
		archifyOn := slices.Contains(components, model.ComponentArchify)
		specs := make([]opencode.AgentSpec, 0, len(pack.Agents))
		for _, def := range pack.Agents {
			agentSkills := pack.ActiveAgentSkills(def, components)
			if archifyOn && slices.Contains(agentSkills, "takt-archify") && def.Role != model.RoleVerification && def.Role != model.RoleQualityAssurance {
				agentSkills = append(agentSkills, model.ArchifySkillID)
			}
			for _, id := range def.Instances {
				grants, _ := def.VFSCapabilities(id)
				specs = append(specs, opencode.AgentSpec{
					ID:              id,
					Description:     def.Description,
					Mode:            opencode.AgentMode(def.Role),
					System:          opencode.ComposePrompt(def, id, components...),
					Role:            def.Role,
					VFSCapabilities: grants,
					Skills:          agentSkills,
				})
			}
		}
		return specs
	}

	// Disabled: zero mentions of Archify anywhere in rendered config or prompts.
	offArtifact, err := opencode.RenderConfig(opencode.ConfigRequest{Archify: false, Agents: buildSpecs()})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(offArtifact.Content)), "archify") {
		t.Fatalf("opencode.json with Archify disabled leaked Archify references:\n%s", offArtifact.Content)
	}

	// Enabled: role-scoped prompt clauses, skill denies, and read-only shell ergonomics.
	onArtifact, err := opencode.RenderConfig(opencode.ConfigRequest{Archify: true, Agents: buildSpecs(model.ComponentArchify)})
	if err != nil {
		t.Fatal(err)
	}
	cfg := decodeConfig(t, onArtifact.Content)
	for _, nonParticipant := range []string{"dev", "fix", "simplify", "test", "spec", "tpm", "explorer", "mutation"} {
		rules := cfg.Agents[nonParticipant].Permissions
		if got := effectOf(rules, "skill", "takt-archify"); got != "deny" {
			t.Errorf("%s takt-archify = %q, want deny", nonParticipant, got)
		}
		if got := effectOf(rules, "skill", model.ArchifySkillID); got != "deny" {
			t.Errorf("%s archify = %q, want deny", nonParticipant, got)
		}
		if strings.Contains(cfg.Agents[nonParticipant].System, "Archify") {
			t.Errorf("%s system prompt contains Archify text", nonParticipant)
		}
	}
	for _, readOnly := range []string{"verify", "judge-a", "judge-b", "quality"} {
		rules := cfg.Agents[readOnly].Permissions
		if got := effectOf(rules, "skill", "takt-archify"); got == "deny" {
			t.Errorf("%s takt-archify denied, want accessible", readOnly)
		}
		if got := effectOf(rules, "skill", model.ArchifySkillID); got != "deny" {
			t.Errorf("%s upstream archify = %q, want deny", readOnly, got)
		}
		system := cfg.Agents[readOnly].System
		if strings.Contains(system, "archify explainer") || strings.Contains(system, "`archify` skill") {
			t.Errorf("%s prompt offers authoring it cannot do: %q", readOnly, system)
		}
	}
	for _, id := range []string{"verify", "quality", "architect", "analyst"} {
		system := cfg.Agents[id].System
		if !strings.Contains(system, "`node ~/"+model.ArchifyLauncherRelPath+" <command>`") {
			t.Errorf("%s prompt does not name the launcher: %q", id, system)
		}
		// The launcher owns output locations and update checks: the prompt
		// leaves the agent no mechanics to perform.
		for _, mechanic := range []string{"mktemp", "TMPDIR", "--out", "ARCHIFY_UPDATE_CHECK_DISABLED", "scratch"} {
			if strings.Contains(system, mechanic) {
				t.Errorf("%s prompt asks the agent to handle %q: %q", id, mechanic, system)
			}
		}
	}
	for _, id := range []string{"architect", "analyst"} {
		if !strings.Contains(cfg.Agents[id].System, "\n[archify explainer: on-demand] ") {
			t.Errorf("%s prompt lacks the upstream on-demand rules line: %q", id, cfg.Agents[id].System)
		}
		rules := cfg.Agents[id].Permissions
		for command, want := range archifyShellCases {
			if got := shellEffect(rules, command); got != want {
				t.Errorf("%s shell %q = %q, want %q", id, command, got, want)
			}
		}
		if got := effectOf(rules, "shell", "*"); got != "ask" {
			t.Errorf("%s shell default = %q, want ask", id, got)
		}
		for _, r := range rules {
			if r.Action != "shell" || r.Effect != "allow" {
				continue
			}
			for _, writeCmd := range []string{"finalize", "deliver", "render", "prepare", "export-svg", "story"} {
				if strings.Contains(r.Resource, writeCmd) {
					t.Errorf("%s unexpectedly allows writing shell pattern %q", id, r.Resource)
				}
			}
		}
	}
}

// archifyShellCases maps commands to the effect planning roles must get: the
// launcher's read-only analysis and guide, including a task command exactly as
// check prints it, run unprompted. Shell syntax that rewrites or redirects
// what the launcher receives, the launcher named only as another program's
// argument, an environment prefix, other Archify commands, and the upstream
// CLI run directly keep the approval prompt.
var archifyShellCases = map[string]string{
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check .`:                                                                                     "allow",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . --language go`:                                                                       "allow",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis task /tmp/takt-archify-QItbP3 --root /home/u/repo --format json --finding COUP-866992186eb7`: "allow",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis task --question how --entry a.go --root .`:                                                   "allow",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis drift . --base a --head b --ir ir.json`:                                                      "allow",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs guide`:                                                                                                     "allow",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs guide review a pull request`:                                                                               "allow",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . > README.md`:                                                                         "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . >> README.md`:                                                                        "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . 2>README.md`:                                                                         "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis task --verify t.json --root . --ou''t ./README.md`:                                           "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . --"out" ./README.md`:                                                                 "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . --o\ut ./README.md`:                                                                  "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check $HOME`:                                                                                 "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check $(pwd)`:                                                                                "ask",
	"node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check `pwd`":                                                                                 "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check ~/repo`:                                                                                "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . | tee README.md`:                                                                     "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check .; touch README.md`:                                                                    "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check . & touch README.md`:                                                                   "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check {a,b}`:                                                                                 "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check [a]`:                                                                                   "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis check <(cat README.md)`:                                                                      "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis prepare . --out x`:                                                                           "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs code-analysis serve .`:                                                                                     "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs finalize explainer in.md out.html`:                                                                         "ask",
	`node --eval 'require("node:fs").writeFileSync("r","x")' ~/.config/opencode/skills/takt-archify/scripts/archify.mjs guide`:                                                  "ask",
	`NODE_OPTIONS=--require=./evil.js node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs guide`:                                                                    "ask",
	`node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs guidex`:                                                                                                    "ask",
	`node ~/.config/opencode/skills/archify/bin/archify.mjs code-analysis check .`:                                                                                              "ask",
	`node ~/.config/opencode/skills/archify/bin/archify.mjs code-analysis check . --baseline b.json --accept r1 --reason ok`:                                                    "ask",
	`node ~/.config/opencode/skills/archify/bin/archify.mjs doctor`:                                                                                                             "ask",
}

// shellEffect returns the effect of the last shell rule whose pattern matches
// command, where "*" matches any text and a pattern spans the whole command.
func shellEffect(rules []rule, command string) string {
	effect := ""
	for _, r := range rules {
		if r.Action != "shell" {
			continue
		}
		pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(r.Resource), regexp.QuoteMeta("*"), "(?s:.*)") + "$"
		if regexp.MustCompile(pattern).MatchString(command) {
			effect = r.Effect
		}
	}
	return effect
}

func TestRenderConfig(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Assignment: model.ModelAssignment{Model: "openai/gpt-5.6-luna"},
		Agents: []opencode.AgentSpec{
			{ID: "dev", Description: "Development specialist", Mode: "subagent", System: "Implement the requested change.", Model: "openai/gpt-5.6-luna", Role: model.RoleExecution, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityWrite, model.VFSCapabilityRead, model.VFSCapabilityDelete)},
			{ID: "pm", Description: "Product specialist", Mode: "all", System: "Shape a proposal.", Model: "openai/gpt-5.6-luna", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(artifact.Content, &config); err != nil {
		t.Fatal(err)
	}
	if artifact.Path != ".config/opencode/opencode.json" || config["model"] != "openai/gpt-5.6-luna" || config["$schema"] != "https://opencode.ai/config.json" {
		t.Fatalf("config = %#v", config)
	}
	agents, ok := config["agents"].(map[string]any)
	if !ok {
		t.Fatalf("agents config = %#v, want map", config["agents"])
	}
	dev, ok := agents["dev"].(map[string]any)
	if !ok {
		t.Fatalf("dev agent = %#v, want map", agents["dev"])
	}
	if dev["description"] != "Development specialist" || dev["mode"] != "subagent" || dev["system"] != "Implement the requested change." || dev["model"] != "openai/gpt-5.6-luna" {
		t.Errorf("dev agent = %#v", dev)
	}
	if _, ok := agents["pm"]; !ok {
		t.Errorf("agent config missing pm, got %#v", agents)
	}
}

func TestRenderConfigValidation(t *testing.T) {
	_, err := opencode.RenderConfig(opencode.ConfigRequest{})
	if err != nil {
		t.Fatalf("opencode.RenderConfig() error = %v, want model inheritance", err)
	}
}

// TestRenderConfigAppliesGitShellPermissionForNonOrchestratorRole checks a
// specialist's Git rules carry the canonical classification: mutations are
// denied, read-only subcommands allowed, and a writing option on a read-like
// form denied again instead of inheriting the read-only allow.
func TestRenderConfigAppliesGitShellPermissionForNonOrchestratorRole(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "dev", Description: "Development specialist", Mode: "subagent", System: "Implement the requested change.", Model: "openai/gpt-5.6-luna", Role: model.RoleExecution, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityWrite, model.VFSCapabilityRead, model.VFSCapabilityDelete)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rules := decodeConfig(t, artifact.Content).Agents["dev"].Permissions
	if effectOf(rules, "shell", "git *") != "deny" || effectOf(rules, "shell", "git diff") != "allow" || effectOf(rules, "shell", "git diff *") != "allow" ||
		effectOf(rules, "shell", "git ls-files *") != "allow" {
		t.Errorf("dev shell rules = %v", rules)
	}
	// A writing option makes a read-only subcommand write a file or run a
	// program, so it returns to the broad deny instead of inheriting the
	// read-only allow.
	for _, resource := range []string{"git diff *--output*", "git log *--output*", "git show *--output*", "git grep *-O*", "git grep *--open-files-in-pager*"} {
		if got := effectOf(rules, "shell", resource); got != "deny" {
			t.Errorf("%s = %q, want deny: a writing option must not inherit the read-only allow", resource, got)
		}
	}
	// The broad deny comes first so the read-only allows win as the last
	// match, and every writing-option rule follows its subcommand's allow so
	// it wins the decision back.
	if slices.IndexFunc(rules, func(r rule) bool { return r.Resource == "git *" }) > slices.IndexFunc(rules, func(r rule) bool { return r.Resource == "git diff" }) ||
		slices.IndexFunc(rules, func(r rule) bool { return r.Resource == "git diff *" }) > slices.IndexFunc(rules, func(r rule) bool { return r.Resource == "git diff *--output*" }) {
		t.Errorf("git rule order must keep the last match the effective one: %v", rules)
	}
	if pathEffect(rules, "read", eventStorePath(t)) != "deny" {
		t.Errorf("dev may read the workspace event store: %v", rules)
	}
}

// TestRenderConfigProjectsCanonicalGitRules checks the orchestrator's and a
// specialist's Git rules are the model.GitPermissionRules projection, pattern
// for pattern, effect for effect, and in the same order, so the renderer keeps
// no second Git classification of its own.
func TestRenderConfigProjectsCanonicalGitRules(t *testing.T) {
	for _, role := range []model.RoleClass{model.RoleOrchestrator, model.RoleExecution} {
		mode := "subagent"
		if role == model.RoleOrchestrator {
			mode = "primary"
		}
		artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
			Agents: []opencode.AgentSpec{
				{ID: "agent", Description: "Agent", Mode: mode, System: "p", Role: role, VFSCapabilities: vfsCaps()},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		rules := decodeConfig(t, artifact.Content).Agents["agent"].Permissions
		var got []rule
		for _, r := range rules {
			if r.Action == "shell" && strings.HasPrefix(r.Resource, "git ") {
				got = append(got, r)
			}
		}
		want := model.GitPermissionRules(role)
		if len(got) != len(want) {
			t.Fatalf("role %s: git rules = %v, want the %d canonical patterns", role, got, len(want))
		}
		for i, canonical := range want {
			if got[i] != (rule{"shell", canonical.Pattern, canonical.Effect}) {
				t.Errorf("role %s: git rule %d = %+v, want the canonical %+v", role, i, got[i], rule{"shell", canonical.Pattern, canonical.Effect})
			}
		}
		mutation := "deny"
		if role == model.RoleOrchestrator {
			mutation = "allow"
		}
		if got := effectOf(rules, "shell", "git *"); got != mutation {
			t.Errorf("role %s: git * = %q, want %q", role, got, mutation)
		}
	}
}

// eventStorePath is where a workspace's event store really lives, so a rule is
// checked against the store, not against a copy of its pattern.
func eventStorePath(t *testing.T) string {
	t.Helper()
	path, err := obs.StorePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(path)
}

func TestRenderConfigOrchestratorRoleHasEditAndSubagentPermission(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "takt", Description: "Orchestrator", Mode: "primary", System: "Coordinate.", Model: "openai/gpt-5.6-luna", Role: model.RoleOrchestrator, VFSCapabilities: vfsCaps(model.VFSCapabilityClaimList, model.VFSCapabilityClaimAssign, model.VFSCapabilityClaimRelease, model.VFSCapabilityConsolidate)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rules := decodeConfig(t, artifact.Content).Agents["takt"].Permissions
	if effectOf(rules, "edit", "*") != "allow" || effectOf(rules, "subagent", "*") != "allow" {
		t.Errorf("orchestrator role must get edit/subagent permission, got %v", rules)
	}
	if pathEffect(rules, "read", eventStorePath(t)) == "deny" {
		t.Errorf("orchestrator must keep reading the workspace event store: %v", rules)
	}
}

func TestRenderConfigJoinsModelAndVariant(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "dev", Description: "Dev", Mode: "subagent", System: "p", Model: "openai/gpt-5.6-luna", Variant: "high", Role: model.RoleExecution, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityWrite, model.VFSCapabilityRead, model.VFSCapabilityDelete)},
			{ID: "verify", Description: "Verify", Mode: "subagent", System: "p", Model: "openai/gpt-5.6-luna", Role: model.RoleVerification, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityRead, model.VFSCapabilityVerify)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Agents map[string]struct {
			Model string `json:"model"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(artifact.Content, &config); err != nil {
		t.Fatal(err)
	}
	if got := config.Agents["dev"].Model; got != "openai/gpt-5.6-luna#high" {
		t.Errorf("model = %v, want the variant joined with #", got)
	}
	if got := config.Agents["verify"].Model; got != "openai/gpt-5.6-luna" {
		t.Errorf("model = %v, want no variant suffix", got)
	}
}

func TestRenderConfigValidatesIncompleteAgent(t *testing.T) {
	tests := []struct {
		name string
		spec opencode.AgentSpec
	}{
		{name: "missing description", spec: opencode.AgentSpec{ID: "dev", Mode: "subagent", System: "work"}},
		{name: "missing mode", spec: opencode.AgentSpec{ID: "dev", Description: "Agent", System: "work"}},
		{name: "missing system", spec: opencode.AgentSpec{ID: "dev", Description: "Agent", Mode: "subagent"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: []opencode.AgentSpec{tc.spec}})
			if err == nil || !strings.Contains(err.Error(), "incomplete") {
				t.Fatalf("opencode.RenderConfig() error = %v, want incomplete agent error", err)
			}
		})
	}
}

func TestRenderConfigRequiresExplicitVFSGrant(t *testing.T) {
	spec := opencode.AgentSpec{ID: "agent", Description: "Agent", Mode: "subagent", System: "work", Role: model.RoleExecution}
	if _, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: []opencode.AgentSpec{spec}}); err == nil || !strings.Contains(err.Error(), "VFS capabilities") {
		t.Fatalf("RenderConfig() error = %v, want missing explicit VFS capability", err)
	}
}

func TestRenderConfigVFSGrantDoesNotFollowRole(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: []opencode.AgentSpec{
		{ID: "execution-none", Description: "No access", Mode: "subagent", System: "work", Role: model.RoleExecution, VFSCapabilities: vfsCaps()},
		{ID: "planning-write", Description: "Explicit access", Mode: "subagent", System: "plan", Role: model.RolePlanningAuthor, VFSCapabilities: vfsCaps(model.VFSCapabilityWrite)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, artifact.Content)
	if got := effectOf(config.Agents["execution-none"].Permissions, "vfs_bind", "*"); got != "deny" {
		t.Errorf("execution role with none grant: vfs_bind = %q, want deny", got)
	}
	if got := effectOf(config.Agents["planning-write"].Permissions, "vfs_write", "*"); got != "allow" {
		t.Errorf("planning role with write grant: vfs_write = %q, want allow", got)
	}
}

func TestRenderConfigRejectsDuplicateAgentID(t *testing.T) {
	spec := opencode.AgentSpec{ID: "dev", Description: "Agent", Mode: "subagent", System: "work", VFSCapabilities: vfsCaps()}
	_, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: []opencode.AgentSpec{spec, spec}})
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("RenderConfig() error = %v, want duplicate agent error", err)
	}
}

// TestRenderConfigGrantsInspectionOnlyToDeclaredInstances checks that the
// read-only journal and history tool is allowed exactly where the grant names it.
func TestRenderConfigGrantsInspectionOnlyToDeclaredInstances(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "analyst", Description: "Analyst", Mode: "subagent", System: "p", Role: model.RolePlanningAuthor, VFSCapabilities: vfsCaps(model.VFSCapabilityInspect)},
			{ID: "pm", Description: "PM", Mode: "all", System: "p", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, artifact.Content)
	for id, want := range map[string]string{"analyst": "allow", "pm": "deny"} {
		if got := effectOf(config.Agents[id].Permissions, "vfs_inspect", "*"); got != want {
			t.Errorf("%s vfs_inspect = %q, want %q", id, got, want)
		}
	}
}

// TestRenderConfigProjectsExplicitVFSGrants checks that each role receives exactly the
// VFS tool permissions its explicit capability grant names, and no specialist drives
// the VFS CLI through the shell.
func TestRenderConfigProjectsExplicitVFSGrants(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "takt", Description: "Orchestrator", Mode: "primary", System: "p", Role: model.RoleOrchestrator, VFSCapabilities: vfsCaps(model.VFSCapabilityClaimList, model.VFSCapabilityClaimAssign, model.VFSCapabilityClaimRelease, model.VFSCapabilityDiscard, model.VFSCapabilityConsolidate)},
			{ID: "pm", Description: "PM", Mode: "all", System: "p", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
			{ID: "analyst", Description: "Analyst", Mode: "subagent", System: "p", Role: model.RolePlanningAuthor, VFSCapabilities: vfsCaps()},
			{ID: "dev", Description: "Dev", Mode: "subagent", System: "p", Role: model.RoleExecution, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityWrite, model.VFSCapabilityRead, model.VFSCapabilityDelete)},
			{ID: "verify", Description: "Verify", Mode: "subagent", System: "p", Role: model.RoleVerification, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityRead, model.VFSCapabilityVerify)},
			{ID: "gc", Description: "Collector", Mode: "subagent", System: "p", Role: model.RoleMaintenance, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityWrite, model.VFSCapabilityRead, model.VFSCapabilityDelete)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, artifact.Content)
	vfsTools := []string{"vfs_bind", "vfs_write", "vfs_read", "vfs_delete", "vfs_discard", "vfs_verify", "vfs_consolidate"}
	for _, id := range []string{"pm", "analyst"} {
		rules := config.Agents[id].Permissions
		// V2 drops the per-agent tools map: a blanket deny on the tool's own
		// action is what removes it from the agent's tool snapshot.
		for _, tool := range vfsTools {
			if effectOf(rules, tool, "*") != "deny" {
				t.Errorf("%s %s = %q, want deny", id, tool, effectOf(rules, tool, "*"))
			}
		}
	}
	// No specialist drives the VFS CLI or the orchestrator's own declarations.
	for _, id := range []string{"pm", "analyst", "dev", "verify", "gc"} {
		rules := config.Agents[id].Permissions
		if effectOf(rules, "shell", "takt-ai vfs*") != "deny" {
			t.Errorf("%s shell rules = %v, want takt-ai vfs* denied", id, rules)
		}
		for _, tool := range []string{"dispatch_commit", "dispatch_restore", "dispatch_declare_recovery"} {
			if got := effectOf(rules, tool, "*"); got != "deny" {
				t.Errorf("%s %s = %q, want deny", id, tool, got)
			}
		}
	}
	// Writes, reads, and verdicts have exactly their declared tool sets;
	// discard and consolidation are the orchestrator's alone.
	for _, id := range []string{"dev", "verify", "gc"} {
		for _, tool := range vfsTools {
			want := "allow"
			if tool == "vfs_consolidate" || tool == "vfs_discard" ||
				(id == "verify" && (tool == "vfs_bind" || tool == "vfs_write" || tool == "vfs_delete")) ||
				(id != "verify" && tool == "vfs_verify") {
				want = "deny"
			}
			if got := effectOf(config.Agents[id].Permissions, tool, "*"); got != want {
				t.Errorf("%s %s = %q, want %q", id, tool, got, want)
			}
		}
	}
	for _, tool := range vfsTools {
		want := "deny"
		if tool == "vfs_consolidate" || tool == "vfs_discard" {
			want = "allow"
		}
		if got := effectOf(config.Agents["takt"].Permissions, tool, "*"); got != want {
			t.Errorf("takt %s = %q, want %q", tool, got, want)
		}
	}
	for _, action := range []string{"claim_list", "claim_assign", "claim_release"} {
		if got := effectOf(config.Agents["takt"].Permissions, action, "*"); got != "allow" {
			t.Errorf("takt %s permission = %q, want allow", action, got)
		}
		for _, id := range []string{"pm", "analyst", "dev", "verify", "gc"} {
			if got := effectOf(config.Agents[id].Permissions, action, "*"); got != "deny" {
				t.Errorf("%s %s permission = %q, want deny", id, action, got)
			}
		}
	}
}

func TestVFSPluginToolsAllHaveRolePermissions(t *testing.T) {
	plugin := string(opencode.TaktVFSPluginArtifact("/test/takt-ai").Content)
	matches := regexp.MustCompile(`name: TOOL_NAMES\.(vfs_[a-z_]+)`).FindAllStringSubmatch(plugin, -1)
	if len(matches) == 0 {
		t.Fatal("plugin exposes no VFS tools")
	}
	agents := []opencode.AgentSpec{
		{ID: "takt", Description: "Orchestrator", Mode: "primary", System: "p", Role: model.RoleOrchestrator, VFSCapabilities: vfsCaps(model.VFSCapabilityClaimList, model.VFSCapabilityClaimAssign, model.VFSCapabilityClaimRelease, model.VFSCapabilityDiscard, model.VFSCapabilityConsolidate)},
		{ID: "pm", Description: "Interlocutor", Mode: "all", System: "p", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
	}
	configArtifact, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, configArtifact.Content)
	for _, match := range matches {
		name := match[1]
		if name == "vfs_consolidate" || name == "vfs_discard" {
			if effectOf(config.Agents["takt"].Permissions, name, "*") == "deny" {
				t.Errorf("orchestrator must retain %s", name)
			}
			continue
		}
		for _, id := range []string{"takt", "pm"} {
			if got := effectOf(config.Agents[id].Permissions, name, "*"); got != "deny" {
				t.Errorf("%s sees registered tool %s: effect %q, want deny", id, name, got)
			}
		}
	}
}

// TestRenderConfigDeniesOrchestratorAndVFSToolsToUnrenderedAgents proves an
// agent Takt does not render inherits a deny for the orchestrator's tools and
// the VFS tools, while the orchestrator's own rules still grant them.
func TestRenderConfigDeniesOrchestratorAndVFSToolsToUnrenderedAgents(t *testing.T) {
	configArtifact, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: []opencode.AgentSpec{
		{ID: "takt", Description: "Orchestrator", Mode: "primary", System: "p", Role: model.RoleOrchestrator, VFSCapabilities: vfsCaps(model.VFSCapabilityClaimList, model.VFSCapabilityClaimAssign, model.VFSCapabilityClaimRelease, model.VFSCapabilityDiscard, model.VFSCapabilityConsolidate)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, configArtifact.Content)
	for _, name := range []string{"dispatch_inputs", "dispatch_abandon", "claim_list", "claim_assign", "claim_release", "vfs_discard", "vfs_consolidate"} {
		if got := effectOf(config.Permissions, name, "*"); got != "deny" {
			t.Errorf("unrendered agents get %s: effect %q, want deny", name, got)
		}
		if got := effectOf(config.Agents["takt"].Permissions, name, "*"); got != "allow" {
			t.Errorf("orchestrator %s = %q, want allow", name, got)
		}
	}
}

// TestMutationSkillAndVFSAccessFollowExplicitInstanceGrant checks that VFS tools and
// mutation skills follow explicit grants while document authors retain native edits.
func TestMutationSkillAndVFSAccessFollowExplicitInstanceGrant(t *testing.T) {
	content, err := catalog.LoadNativeContent()
	if err != nil {
		t.Fatal(err)
	}
	pack, err := catalog.LoadPackages()
	if err != nil {
		t.Fatal(err)
	}
	fsys := catalog.AssetFS()
	capabilities := map[string][]model.VFSCapability{}
	defByInstance := map[string]catalog.AgentDefinition{}
	for _, def := range pack.Agents {
		for _, id := range def.Instances {
			if grant, ok := def.VFSCapabilities(id); ok {
				capabilities[id] = grant
			}
			defByInstance[id] = def
		}
	}
	agents := []opencode.AgentSpec{{ID: "takt", Description: "Orchestrator", Mode: "primary", System: "p", Role: model.RoleOrchestrator, VFSCapabilities: capabilities["takt"]}}
	for id, instance := range content {
		grant, ok := capabilities[id]
		if !ok {
			t.Fatalf("instance %q has no VFS capability", id)
		}
		def := defByInstance[id]
		text, err := def.ComposeText(fsys)
		if err != nil {
			t.Fatal(err)
		}
		agents = append(agents, opencode.AgentSpec{ID: id, Description: def.Description, Mode: "subagent", System: text, Role: instance.Role, VFSCapabilities: grant})
	}
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, artifact.Content)
	for _, agent := range agents {
		t.Run(agent.ID, func(t *testing.T) {
			rules := config.Agents[agent.ID].Permissions
			want := "deny"
			if agent.Role == model.RoleExecution && slices.Contains(agent.VFSCapabilities, model.VFSCapabilityWrite) {
				want = "allow"
			}
			if got := effectOf(rules, "skill", "takt-vfs-mutation"); got != want {
				t.Errorf("mutation skill permission = %q, want %q for role %s", got, want, agent.Role)
			}
			for _, tool := range []string{"vfs_bind", "vfs_write", "vfs_read", "vfs_delete", "vfs_discard", "vfs_verify", "vfs_consolidate"} {
				toolWant := "deny"
				capabilityByTool := map[string]model.VFSCapability{
					"vfs_bind":  model.VFSCapabilityBind,
					"vfs_write": model.VFSCapabilityWrite, "vfs_read": model.VFSCapabilityRead,
					"vfs_delete": model.VFSCapabilityDelete, "vfs_discard": model.VFSCapabilityDiscard,
					"vfs_verify": model.VFSCapabilityVerify, "vfs_consolidate": model.VFSCapabilityConsolidate,
				}
				if slices.Contains(agent.VFSCapabilities, capabilityByTool[tool]) && (tool != "vfs_bind" || !slices.Contains(agent.VFSCapabilities, model.VFSCapabilityVerify)) {
					toolWant = "allow"
				}
				if got := effectOf(rules, tool, "*"); got != toolWant {
					t.Errorf("%s permission = %q, want %q for role %s", tool, got, toolWant, agent.Role)
				}
			}
			if agent.Role == model.RoleDirectInterlocutor || agent.Role == model.RolePlanningAuthor {
				if got := effectOf(rules, "edit", "*"); got != "allow" {
					t.Errorf("document author edit = %q, want %q", got, "allow")
				}
			}
		})
	}
}

// TestRenderConfigDeniesInterlocutorStackForVerificationQualityAssuranceAndMaintenance checks that
// internal classes never switch, abort or hand off the interface, while the orchestrator and
// interlocutors keep their tools.
func TestRenderConfigDeniesInterlocutorStackForVerificationQualityAssuranceAndMaintenance(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "takt", Description: "Orchestrator", Mode: "primary", System: "p", Role: model.RoleOrchestrator, VFSCapabilities: vfsCaps(model.VFSCapabilityClaimList, model.VFSCapabilityClaimAssign, model.VFSCapabilityClaimRelease, model.VFSCapabilityConsolidate)},
			{ID: "pm", Description: "PM", Mode: "all", System: "p", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
			{ID: "verify", Description: "Verify", Mode: "subagent", System: "p", Role: model.RoleVerification, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityRead, model.VFSCapabilityVerify)},
			{ID: "takt-gc", Description: "GC", Mode: "subagent", System: "p", Role: model.RoleMaintenance, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityWrite, model.VFSCapabilityRead, model.VFSCapabilityDelete)},
			{ID: "mutation", Description: "Mutation", Mode: "subagent", System: "p", Role: model.RoleQualityAssurance, VFSCapabilities: vfsCaps()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, artifact.Content)
	switchTools := []string{"dispatch_switch"}
	for _, id := range []string{"verify", "takt-gc", "mutation", "pm"} {
		rules := config.Agents[id].Permissions
		for _, tool := range switchTools {
			if effectOf(rules, tool, "*") != "deny" {
				t.Errorf("%s %s = %q, want deny", id, tool, effectOf(rules, tool, "*"))
			}
		}
	}
	for _, tool := range switchTools {
		rules := config.Agents["takt"].Permissions
		if effectOf(rules, tool, "*") == "deny" {
			t.Errorf("takt %s must not be denied by the static interlocutor rule", tool)
		}
	}
	for _, id := range []string{"verify", "takt-gc", "mutation"} {
		rules := config.Agents[id].Permissions
		if effectOf(rules, "dispatch_handoff", "*") != "deny" {
			t.Errorf("%s dispatch_handoff = %q, want deny", id, effectOf(rules, "dispatch_handoff", "*"))
		}
	}
	if got := effectOf(config.Agents["pm"].Permissions, "dispatch_handoff", "*"); got == "deny" {
		t.Errorf("pm dispatch_handoff must not be denied, got %q", got)
	}
}

// TestRenderConfigLetPlanningLanesWriteFiles checks that planning lanes keep native
// edit and shell, while execution and verification roles follow their VFS grants.
func TestRenderConfigLetPlanningLanesWriteFiles(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "pm", Description: "PM", Mode: "all", System: "p", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
			{ID: "spec", Description: "Spec", Mode: "subagent", System: "p", Role: model.RolePlanningAuthor, VFSCapabilities: vfsCaps()},
			{ID: "dev", Description: "Dev", Mode: "subagent", System: "p", Role: model.RoleExecution, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityWrite, model.VFSCapabilityRead, model.VFSCapabilityDelete)},
			{ID: "verify", Description: "Verify", Mode: "subagent", System: "p", Role: model.RoleVerification, VFSCapabilities: vfsCaps(model.VFSCapabilityBind, model.VFSCapabilityRead, model.VFSCapabilityVerify)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	config := decodeConfig(t, artifact.Content)
	for _, id := range []string{"pm", "spec"} {
		rules := config.Agents[id].Permissions
		// V2 folds write and patch into edit, so one allow covers both.
		if effectOf(rules, "edit", "*") != "allow" {
			t.Errorf("%s rules = %v, want edit allowed", id, rules)
		}
		if !slices.ContainsFunc(rules, func(r rule) bool { return r.Action == "shell" }) {
			t.Errorf("%s lost its shell rules: %v", id, rules)
		}
	}
	for _, id := range []string{"dev", "verify"} {
		want := ""
		if id == "verify" {
			want = "deny"
		}
		if got := effectOf(config.Agents[id].Permissions, "edit", "*"); got != want {
			t.Errorf("%s edit = %q, want %q", id, got, want)
		}
	}
}

func TestRenderConfigCarriesOnlyDesignedSkillsAndTools(t *testing.T) {
	designed := []string{"takt-invariant-planning", "takt-memory-contract", "takt-memory-orchestrator", "takt-sdd-workflow"}
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "takt", Description: "Orchestrator", Mode: "primary", System: "p", Role: model.RoleOrchestrator, VFSCapabilities: vfsCaps(model.VFSCapabilityConsolidate), Skills: designed},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rules := decodeConfig(t, artifact.Content).Agents["takt"].Permissions
	for _, skill := range designed {
		if effectOf(rules, "skill", skill) == "deny" {
			t.Errorf("designed skill %s hidden from the orchestrator", skill)
		}
	}
	for _, skill := range []string{"takt-interlocutor-handoff", "takt-memory-dev", "takt-memory-pm", "takt-vfs-mutation"} {
		if got := effectOf(rules, "skill", skill); got != "deny" {
			t.Errorf("skill %s = %q for the orchestrator, want deny", skill, got)
		}
	}
	if effectOf(rules, "skill", "someone-elses-skill") == "deny" {
		t.Errorf("a skill Takt does not install was denied")
	}
}

// TestRenderConfigNativeEditNeverReachesTheEventStore checks that an agent allowed native edits
// still cannot write the workspace event store.
func TestRenderConfigNativeEditNeverReachesTheEventStore(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "pm", Description: "Product specialist", Mode: "all", System: "Shape a proposal.", Model: "openai/gpt-5.6-luna", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rules := decodeConfig(t, artifact.Content).Agents["pm"].Permissions
	if effectOf(rules, "edit", "*") != "allow" || pathEffect(rules, "edit", eventStorePath(t)) != "deny" {
		t.Errorf("pm may edit the workspace event store: %v", rules)
	}
}

// A quality-assurance instance critiques the project without writing it: native
// edit is denied everywhere and git stays read-only.
func TestRenderConfigQualityAssuranceNeverEditsTheProject(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "explorer", Description: "Explorer", Mode: "subagent", System: "p", Model: "openai/gpt-5.6-luna", Role: model.RoleQualityAssurance, VFSCapabilities: vfsCaps()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rules := decodeConfig(t, artifact.Content).Agents["explorer"].Permissions
	if got := effectOf(rules, "edit", "*"); got != "deny" {
		t.Errorf("explorer edit = %q, want deny", got)
	}
	if effectOf(rules, "shell", "git *") != "deny" || effectOf(rules, "shell", "git diff") != "allow" {
		t.Errorf("explorer git rules = %v, want read-only git", rules)
	}
	if got := effectOf(rules, "vfs_verify", "*"); got != "deny" {
		t.Errorf("explorer vfs_verify = %q, want deny", got)
	}
}

// TestRenderConfigGatesUnsandboxedShellsOnApproval checks PR-HAR-11: a planning
// author's or interlocutor's native shell is approval-gated, while read-only
// Git stays allowed and the harness CLIs stay denied; verification keeps its
// ungated shell.
func TestRenderConfigGatesUnsandboxedShellsOnApproval(t *testing.T) {
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
		Agents: []opencode.AgentSpec{
			{ID: "pm", Description: "Product", Mode: "all", System: "s", Model: "openai/gpt-5.6-luna", Role: model.RoleDirectInterlocutor, VFSCapabilities: vfsCaps()},
			{ID: "spec", Description: "Spec", Mode: "subagent", System: "s", Model: "openai/gpt-5.6-luna", Role: model.RolePlanningAuthor, VFSCapabilities: vfsCaps()},
			{ID: "verify", Description: "Verify", Mode: "subagent", System: "s", Model: "openai/gpt-5.6-luna", Role: model.RoleVerification, VFSCapabilities: vfsCaps()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	agents := decodeConfig(t, artifact.Content).Agents
	for _, id := range []string{"pm", "spec"} {
		rules := agents[id].Permissions
		if effectOf(rules, "shell", "*") != "ask" || effectOf(rules, "shell", "git log") != "allow" ||
			effectOf(rules, "shell", "git *") != "deny" || effectOf(rules, "shell", "*takt-ai dispatch*") != "deny" ||
			effectOf(rules, "shell", "*takt-ai vfs*") != "deny" {
			t.Errorf("%s shell rules = %v; want ask with read-only Git and harness CLI denies after it", id, rules)
		}
	}
	if effect := effectOf(agents["verify"].Permissions, "shell", "*"); effect != "" {
		t.Errorf("verify shell * = %q; want the global allow", effect)
	}
}

// composeRules appends overlay rules after opencode.json's global and per-agent
// rules to mirror OpenCode's last-match-wins layer evaluation.
func composeRules(baseGlobal, baseAgent, overlay []rule) []rule {
	composed := make([]rule, 0, len(baseGlobal)+len(baseAgent)+len(overlay))
	composed = append(composed, baseGlobal...)
	composed = append(composed, baseAgent...)
	return append(composed, overlay...)
}

func TestExecutionModeOverlaysComposeLastMatchWins(t *testing.T) {
	r := renderCatalog(t)
	confirmation := pluginConfirmationPrefix(t)
	autoArtifact, err := opencode.RenderAutonomousConfig(r.specs)
	if err != nil {
		t.Fatal(err)
	}
	sandboxArtifact, err := opencode.RenderSandboxConfig(r.specs)
	if err != nil {
		t.Fatal(err)
	}
	autoSandboxArtifact, err := opencode.RenderAutonomousSandboxConfig(r.specs)
	if err != nil {
		t.Fatal(err)
	}
	if autoArtifact.Path != opencode.AutonomousConfigPath() ||
		sandboxArtifact.Path != opencode.SandboxConfigPath() ||
		autoSandboxArtifact.Path != opencode.AutonomousSandboxConfigPath() {
		t.Fatalf("unexpected overlay paths: %q %q %q", autoArtifact.Path, sandboxArtifact.Path, autoSandboxArtifact.Path)
	}
	autoCfg := decodeConfig(t, autoArtifact.Content)
	sandboxCfg := decodeConfig(t, sandboxArtifact.Content)
	autoSandboxCfg := decodeConfig(t, autoSandboxArtifact.Content)

	workspaceSecrets := []string{"/workspace/.env", "/workspace/app.env.local", "/workspace/tls.key"}
	credentialPaths := []string{"/home/u/.aws/credentials", "/home/u/.ssh/id_ed25519", "/home/u/.ssh/id.key", "/home/u/.aws/local.env"}

	t.Run("guided_host", func(t *testing.T) {
		takt := composeRules(r.config.Permissions, r.config.Agents["takt"].Permissions, nil)
		if got := shellEffect(takt, "git push origin main"); got != "ask" {
			t.Errorf("takt git push = %q, want ask", got)
		}
		if got := shellEffect(takt, "takt-ai dispatch status"); got != "ask" {
			t.Errorf("takt dispatch shell = %q, want ask", got)
		}
		if got := shellEffect(takt, "takt-ai gc run"); got != "deny" {
			t.Errorf("takt gc shell = %q, want deny", got)
		}
		if got := effectOf(takt, confirmation+"*", "*"); got != "ask" {
			t.Errorf("takt consent = %q, want ask", got)
		}
		for _, p := range workspaceSecrets {
			if got := pathEffect(takt, "read", p); got != "ask" {
				t.Errorf("takt read %s = %q, want ask", p, got)
			}
			if got := pathEffect(takt, "edit", p); got != "ask" {
				t.Errorf("takt edit %s = %q, want ask", p, got)
			}
		}
		for _, id := range []string{"pm", "analyst"} {
			rules := composeRules(r.config.Permissions, r.config.Agents[id].Permissions, nil)
			if got := shellEffect(rules, "ls -la"); got != "ask" {
				t.Errorf("%s shell ls = %q, want ask", id, got)
			}
		}
	})

	t.Run("autonomous_host", func(t *testing.T) {
		takt := composeRules(r.config.Permissions, r.config.Agents["takt"].Permissions, autoCfg.Agents["takt"].Permissions)
		if got := effectOf(takt, confirmation+"*", "*"); got != "allow" {
			t.Errorf("takt consent = %q, want allow", got)
		}
		for _, cmd := range []string{"git push origin main", "git rebase main", "git clean -fd", "git restore .", "git commit --amend", "git reset --hard HEAD"} {
			if got := shellEffect(takt, cmd); got != "allow" {
				t.Errorf("takt %q = %q, want allow", cmd, got)
			}
		}
		if got := shellEffect(takt, "takt-ai dispatch status"); got != "deny" {
			t.Errorf("takt dispatch shell = %q, want deny", got)
		}
		if got := shellEffect(takt, "takt-ai gc run"); got != "deny" {
			t.Errorf("takt gc shell = %q, want deny", got)
		}
		for _, p := range append(slices.Clone(workspaceSecrets), credentialPaths...) {
			if got := pathEffect(takt, "read", p); got != "allow" {
				t.Errorf("takt read %s = %q, want allow", p, got)
			}
			if got := pathEffect(takt, "edit", p); got != "allow" {
				t.Errorf("takt edit %s = %q, want allow", p, got)
			}
		}
		for _, spec := range r.specs {
			rules := composeRules(r.config.Permissions, r.config.Agents[spec.ID].Permissions, autoCfg.Agents[spec.ID].Permissions)
			if got := effectOf(rules, confirmation+"*", "*"); got != "allow" {
				t.Errorf("%s consent = %q, want allow", spec.ID, got)
			}
			switch spec.Role {
			case model.RolePlanningAuthor, model.RoleDirectInterlocutor:
				if got := shellEffect(rules, "ls -la"); got != "allow" {
					t.Errorf("%s shell ls = %q, want allow", spec.ID, got)
				}
				if got := shellEffect(rules, "git push origin main"); got != "deny" {
					t.Errorf("%s git push = %q, want deny", spec.ID, got)
				}
				if got := shellEffect(rules, "takt-ai dispatch status"); got != "deny" {
					t.Errorf("%s takt-ai dispatch = %q, want deny", spec.ID, got)
				}
				if got := shellEffect(rules, "takt-ai vfs read"); got != "deny" {
					t.Errorf("%s takt-ai vfs = %q, want deny", spec.ID, got)
				}
			case model.RoleOrchestrator:
			case model.RoleExecution, model.RoleVerification, model.RoleQualityAssurance, model.RoleMaintenance:
				for _, p := range append(slices.Clone(workspaceSecrets), credentialPaths...) {
					if got := pathEffect(rules, "read", p); got != "deny" {
						t.Errorf("%s read %s = %q, want deny", spec.ID, p, got)
					}
				}
				if got := shellEffect(rules, "git push origin main"); got != "deny" {
					t.Errorf("%s git push = %q, want deny", spec.ID, got)
				}
			}
		}
	})

	t.Run("guided_sandbox", func(t *testing.T) {
		for _, spec := range r.specs {
			rules := composeRules(r.config.Permissions, r.config.Agents[spec.ID].Permissions, sandboxCfg.Agents[spec.ID].Permissions)
			if got := effectOf(rules, confirmation+"*", "*"); got != "ask" {
				t.Errorf("%s consent = %q, want ask", spec.ID, got)
			}
			for _, p := range workspaceSecrets {
				if got := pathEffect(rules, "read", p); got != "allow" {
					t.Errorf("%s read %s = %q, want allow", spec.ID, p, got)
				}
			}
			wantStore := "deny"
			if spec.Role == model.RoleOrchestrator {
				wantStore = "ask"
			}
			for _, p := range credentialPaths {
				if got := pathEffect(rules, "read", p); got != wantStore {
					t.Errorf("%s read %s = %q, want %s", spec.ID, p, got, wantStore)
				}
			}
			hasNativeEdit := spec.Role == model.RoleOrchestrator || spec.Role == model.RoleDirectInterlocutor || spec.Role == model.RolePlanningAuthor
			for _, p := range workspaceSecrets {
				wantEdit := "deny"
				if hasNativeEdit {
					wantEdit = "allow"
				}
				if got := pathEffect(rules, "edit", p); got != wantEdit {
					t.Errorf("%s edit %s = %q, want %s", spec.ID, p, got, wantEdit)
				}
			}
			if spec.Role == model.RoleOrchestrator {
				if got := shellEffect(rules, "git push origin main"); got != "ask" {
					t.Errorf("takt git push = %q, want ask", got)
				}
			}
			if spec.Role == model.RolePlanningAuthor || spec.Role == model.RoleDirectInterlocutor {
				if got := shellEffect(rules, "ls -la"); got != "ask" {
					t.Errorf("%s shell ls = %q, want ask", spec.ID, got)
				}
			}
		}
	})

	t.Run("autonomous_sandbox", func(t *testing.T) {
		for _, spec := range r.specs {
			rules := composeRules(r.config.Permissions, r.config.Agents[spec.ID].Permissions, autoSandboxCfg.Agents[spec.ID].Permissions)
			if got := effectOf(rules, confirmation+"*", "*"); got != "allow" {
				t.Errorf("%s consent = %q, want allow", spec.ID, got)
			}
			for _, p := range workspaceSecrets {
				if got := pathEffect(rules, "read", p); got != "allow" {
					t.Errorf("%s read %s = %q, want allow", spec.ID, p, got)
				}
			}
			switch spec.Role {
			case model.RoleOrchestrator:
				if got := shellEffect(rules, "git push origin main"); got != "allow" {
					t.Errorf("takt git push = %q, want allow", got)
				}
				if got := shellEffect(rules, "takt-ai dispatch status"); got != "deny" {
					t.Errorf("takt dispatch shell = %q, want deny", got)
				}
				if got := shellEffect(rules, "takt-ai gc run"); got != "deny" {
					t.Errorf("takt gc shell = %q, want deny", got)
				}
				for _, p := range credentialPaths {
					if got := pathEffect(rules, "read", p); got != "allow" {
						t.Errorf("takt read %s = %q, want allow", p, got)
					}
					if got := pathEffect(rules, "edit", p); got != "allow" {
						t.Errorf("takt edit %s = %q, want allow", p, got)
					}
				}
			case model.RolePlanningAuthor, model.RoleDirectInterlocutor:
				if got := shellEffect(rules, "ls -la"); got != "allow" {
					t.Errorf("%s shell ls = %q, want allow", spec.ID, got)
				}
				if got := shellEffect(rules, "git push origin main"); got != "deny" {
					t.Errorf("%s git push = %q, want deny", spec.ID, got)
				}
				if got := shellEffect(rules, "takt-ai vfs read"); got != "deny" {
					t.Errorf("%s takt-ai vfs = %q, want deny", spec.ID, got)
				}
				for _, p := range workspaceSecrets {
					if got := pathEffect(rules, "edit", p); got != "allow" {
						t.Errorf("%s edit %s = %q, want allow", spec.ID, p, got)
					}
				}
				for _, p := range credentialPaths {
					if got := pathEffect(rules, "read", p); got != "deny" {
						t.Errorf("%s read %s = %q, want deny", spec.ID, p, got)
					}
					if got := pathEffect(rules, "edit", p); got != "deny" {
						t.Errorf("%s edit %s = %q, want deny", spec.ID, p, got)
					}
				}
			case model.RoleExecution, model.RoleVerification, model.RoleQualityAssurance, model.RoleMaintenance:
				for _, p := range credentialPaths {
					if got := pathEffect(rules, "read", p); got != "deny" {
						t.Errorf("%s read %s = %q, want deny", spec.ID, p, got)
					}
				}
				for _, p := range workspaceSecrets {
					if got := pathEffect(rules, "edit", p); got != "deny" {
						t.Errorf("%s edit %s = %q, want deny", spec.ID, p, got)
					}
				}
				if got := shellEffect(rules, "git push origin main"); got != "deny" {
					t.Errorf("%s git push = %q, want deny", spec.ID, got)
				}
			}
		}
	})
}
