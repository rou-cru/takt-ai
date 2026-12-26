package opencode_test

import (
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// These tests keep the three layers in step: every tool the plugins register
// has an explicit rule for every agent, every tool the prose tells an agent to
// use is one that agent may call, and no edit allow reopens a secret.

type renderedCatalog struct {
	pack    catalog.Catalog
	specs   []opencode.AgentSpec
	config  v2Config
	loaders map[string][]string // asset path -> instance ids whose context carries it
}

func renderCatalog(t *testing.T) renderedCatalog {
	t.Helper()
	pack, err := catalog.LoadPackages()
	if err != nil {
		t.Fatal(err)
	}
	r := renderedCatalog{pack: pack, loaders: map[string][]string{}}
	for _, def := range pack.Agents {
		for _, id := range def.Instances {
			grants, _ := def.VFSCapabilities(id)
			r.specs = append(r.specs, opencode.AgentSpec{ID: id, Description: def.Description, Mode: opencode.AgentMode(def.Role), System: opencode.ComposePrompt(def, id), Role: def.Role, VFSCapabilities: grants, Skills: def.Skills})
			for _, p := range def.ContextPaths() {
				r.loaders[p] = append(r.loaders[p], id)
			}
			for _, skill := range def.Skills {
				p := path.Join("skills", skill, catalog.SkillFileName)
				r.loaders[p] = append(r.loaders[p], id)
			}
		}
	}
	artifact, err := opencode.RenderConfig(opencode.ConfigRequest{Agents: r.specs})
	if err != nil {
		t.Fatal(err)
	}
	r.config = decodeConfig(t, artifact.Content)
	return r
}

var toolRegistration = regexp.MustCompile(`(?:name: |\bgc\(|\bdispatch\()TOOL_NAMES\.([a-z]+_[a-z_]+)`)

func memoryToolName(tool string) string { return memory.PrefixedToolName(tool) }

// memoryToolNames lists the tools OpenCode exposes from the memory MCP server.
func memoryToolNames() []string {
	var names []string
	for _, tool := range memory.Tools {
		names = append(names, memoryToolName(tool.Name))
	}
	return names
}

// pluginTools lists every tool the Takt plugins register.
func pluginTools(t *testing.T) []string {
	t.Helper()
	source := string(opencode.TaktVFSPluginArtifact("/test/takt-ai").Content)
	// The memory tools are served by the memory MCP server, not registered by a plugin.
	tools := memoryToolNames()
	for _, m := range toolRegistration.FindAllStringSubmatch(source, -1) {
		if !slices.Contains(tools, m[1]) {
			tools = append(tools, m[1])
		}
	}
	for _, want := range []string{"dispatch_commit", "vfs_bind", "deliver_result", memoryToolName(memory.ToolRecord)} {
		if !slices.Contains(tools, want) {
			t.Fatalf("tool registration pattern no longer matches the plugins: %s missing from %v", want, tools)
		}
	}
	return tools
}

func TestEveryPluginToolHasExplicitRuleForEveryAgent(t *testing.T) {
	r := renderCatalog(t)
	for _, tool := range pluginTools(t) {
		for _, spec := range r.specs {
			if effectOf(r.config.Agents[spec.ID].Permissions, tool, "*") == "" {
				t.Errorf("%s has no explicit rule for plugin tool %s", spec.ID, tool)
			}
		}
	}
}

func TestNoEditAllowReopensASecret(t *testing.T) {
	r := renderCatalog(t)
	for _, spec := range r.specs {
		rules := r.config.Agents[spec.ID].Permissions
		if effectOf(rules, "edit", "*") != "allow" {
			continue
		}
		// Only the orchestrator edits sensitive data, once the user approves
		// (PR-HAR-39); every other role is denied it.
		want := "deny"
		if spec.Role == model.RoleOrchestrator {
			want = "ask"
		}
		for _, rule := range model.SensitivePathRules() {
			if got := effectOf(rules, "edit", "**/"+rule.Glob); !rule.Exempt && got != want {
				t.Errorf("%s (%s) edit %s: effect %q, want %q", spec.ID, spec.Role, rule.Glob, got, want)
			}
		}
		for _, p := range []string{"/w/.env", "/w/app/.env.production", "/w/docs/settings.env.d/.env", "/w/docs/settings.env.d/prod.key", "/w/repo/.aws/token.env.example"} {
			if got := pathEffect(rules, "edit", p); got != want {
				t.Errorf("%s (%s) edit %s: effect %q, want %q", spec.ID, spec.Role, p, got, want)
			}
		}
		for _, p := range []string{"/w/docs/settings.env.d/readme.md", "/w/config.env.example"} {
			if got := pathEffect(rules, "edit", p); got != "allow" {
				t.Errorf("%s cannot edit ordinary path %s: effect %q", spec.ID, p, got)
			}
		}
	}
}

// Only the orchestrator may ask to read a sensitive path. Templates stay
// readable for everyone outside credential stores.
func TestSensitiveReadsFollowTheRole(t *testing.T) {
	r := renderCatalog(t)
	global := r.config.Permissions
	for _, spec := range r.specs {
		rules := append(slices.Clone(global), r.config.Agents[spec.ID].Permissions...)
		want := "deny"
		if spec.Role == model.RoleOrchestrator {
			want = "ask"
		}
		for _, rule := range model.SensitivePathRules() {
			ruleWant := want
			if rule.Exempt {
				ruleWant = "allow"
			}
			if got := effectOf(rules, "read", "**/"+rule.Glob); got != ruleWant {
				t.Errorf("%s (%s) read %s: effect %q, want %q", spec.ID, spec.Role, rule.Glob, got, ruleWant)
			}
		}
		// The rendered rules decide a concrete path as the model's matcher
		// does, a template inside a credential store included.
		for _, p := range []string{"/w/.env", "/w/config.env.example", "/w/docs/settings.env.d/readme.md", "/w/docs/settings.env.d/.env", "/w/repo/.aws/token.env.example", "/w/certs/cacert.pem", "/home/u/.ssh/id_rsa"} {
			got := pathEffect(rules, "read", p)
			if model.MatchesSensitivePath(p) != (got == want) || (got != want && got != "allow") {
				t.Errorf("%s (%s) read %s: effect %q, model sensitive %v", spec.ID, spec.Role, p, got, model.MatchesSensitivePath(p))
			}
		}
	}
}

// pathEffect evaluates rules against a concrete resource with last-match-wins
// wildcard matching, "*" spanning any characters as in OpenCode's patterns.
func pathEffect(rules []rule, action, resource string) string {
	effect := ""
	for _, r := range rules {
		pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(r.Resource), regexp.QuoteMeta("*"), ".*") + "$"
		if r.Action == action && regexp.MustCompile(pattern).MatchString(resource) {
			effect = r.Effect
		}
	}
	return effect
}

var toolMention = regexp.MustCompile(`\b([a-z]+_[a-z_]+)\b`)

// TestProseNamesOnlyToolsItsReadersMayCall fails when a text tells its readers
// to use a plugin tool that any agent carrying that text is denied.
func TestProseNamesOnlyToolsItsReadersMayCall(t *testing.T) {
	r := renderCatalog(t)
	tools := pluginTools(t)
	checked := 0
	for p, readers := range r.loaders {
		text, err := fs.ReadFile(catalog.AssetFS(), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range toolMention.FindAllStringSubmatch(string(text), -1) {
			tool := m[1]
			if !slices.Contains(tools, tool) {
				continue
			}
			checked++
			for _, id := range readers {
				if effectOf(r.config.Agents[id].Permissions, tool, "*") != "allow" {
					t.Errorf("%s tells %s to use denied tool %s", p, id, tool)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no prose tool reference was checked; the pattern no longer matches the catalog")
	}
	if _, ok := r.loaders[catalog.BaselinePath]; !ok {
		t.Fatalf("BASELINE is not in any agent's context: %v", slices.Sorted(maps.Keys(r.loaders)))
	}
}

func TestMemoryPermissionsMatchEveryInstanceRole(t *testing.T) {
	r := renderCatalog(t)
	for _, spec := range r.specs {
		t.Run(spec.ID, func(t *testing.T) {
			rules := r.config.Agents[spec.ID].Permissions
			for _, name := range []string{memory.ToolRecord, memory.ToolSearch, memory.ToolRead, memory.ToolSessions} {
				if got := effectOf(rules, memoryToolName(name), "*"); got != "allow" {
					t.Errorf("%s = %s, want allow", name, got)
				}
			}
			want := "deny"
			if spec.Role == model.RoleOrchestrator || spec.Role.HoldsInterface() {
				want = "allow"
			}
			for _, name := range []string{memory.ToolContinueSession, memory.ToolCloseSession} {
				if got := effectOf(rules, memoryToolName(name), "*"); got != want {
					t.Errorf("%s = %s, want %s", name, got, want)
				}
			}
		})
	}
}

func resolveAudience(t *testing.T, r renderedCatalog, selectors []string) []string {
	t.Helper()
	var ids []string
	add := func(id string) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, sel := range selectors {
		switch sel {
		case "all":
			for _, spec := range r.specs {
				add(spec.ID)
			}
		case "orchestrator":
			for _, spec := range r.specs {
				if spec.Role == model.RoleOrchestrator {
					add(spec.ID)
				}
			}
		case "interlocutors":
			for _, spec := range r.specs {
				if spec.Role.HoldsInterface() {
					add(spec.ID)
				}
			}
		case "delegated":
			for _, spec := range r.specs {
				if spec.Role != model.RoleOrchestrator {
					add(spec.ID)
				}
			}
		case "vfs_authors":
			for _, id := range r.pack.VFSAuthors() {
				add(id)
			}
		case "verifiers":
			for _, spec := range r.specs {
				if slices.Contains(spec.VFSCapabilities, model.VFSCapabilityVerify) {
					add(spec.ID)
				}
			}
		case "result_agents":
			for _, spec := range r.specs {
				if slices.Contains(spec.Skills, "takt-result-handoff") {
					add(spec.ID)
				}
			}
		default:
			if _, ok := r.config.Agents[sel]; !ok {
				t.Fatalf("unknown prompt audience selector %q", sel)
			}
			add(sel)
		}
	}
	return ids
}

func TestHarnessPromptsCorrelateWithExistingCatalogProse(t *testing.T) {
	reg := prompts.Default()
	catFS := catalog.AssetFS()
	for _, entry := range reg.Entries {
		for _, p := range entry.CorrelatesWith {
			if _, err := fs.Stat(catFS, p); err != nil {
				t.Errorf("prompt %s correlates_with missing catalog file %q: %v", entry.ID, p, err)
			}
		}
	}
	for _, tool := range reg.Tools {
		for _, p := range tool.CorrelatesWith {
			if _, err := fs.Stat(catFS, p); err != nil {
				t.Errorf("tool %s correlates_with missing catalog file %q: %v", tool.Name, p, err)
			}
		}
	}
}

func TestHarnessPromptsNameOnlyPermittedToolsForAudience(t *testing.T) {
	r := renderCatalog(t)
	tools := pluginTools(t)
	reg := prompts.Default()
	checkText := func(label string, audience []string, text string, ignoreTools []string) {
		readers := resolveAudience(t, r, audience)
		for _, m := range toolMention.FindAllStringSubmatch(text, -1) {
			tool := m[1]
			if slices.Contains(ignoreTools, tool) || !slices.Contains(tools, tool) {
				continue
			}
			for _, id := range readers {
				if effectOf(r.config.Agents[id].Permissions, tool, "*") != "allow" {
					t.Errorf("%s tells %s to use denied tool %s", label, id, tool)
				}
			}
		}
	}
	// Refusals that deliberately name a tool forbidden to the caller (either to
	// explain why the caller cannot run it or to instruct returning to the
	// orchestrator, which owns that tool).
	crossRoleRefusalMentions := map[string][]string{
		"refusal.vfs.vfs_bind_verifier":                {"vfs_bind"},
		"refusal.vfs.held_with_other_scope":            {"claim_assign"},
		"refusal.vfs.no_active_binding":                {"claim_assign"},
		"refusal.vfs.unit_holds_other_specialist":      {"claim_assign"},
		"refusal.vfs.unit_holds_other_scope":           {"claim_assign"},
		"refusal.vfs.path_outside_scope":               {"claim_assign"},
		"refusal.vfs.claim_mutation_orchestrator_only": {"claim_assign", "claim_release"},
	}
	for _, entry := range reg.Entries {
		checkText("prompt "+entry.ID, entry.Audience, entry.Text, crossRoleRefusalMentions[entry.ID])
	}
	for _, tool := range reg.Tools {
		if tool.Description != "" {
			checkText("tool "+tool.Name+".description", tool.Audience, tool.Description, nil)
		}
		for param, desc := range tool.Params {
			checkText("tool "+tool.Name+".param."+param, tool.Audience, desc, nil)
		}
	}
}

func readOwnerSources(t *testing.T, paths []string) string {
	t.Helper()
	var b strings.Builder
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat owner path %s: %v", p, err)
		}
		if !info.IsDir() {
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read owner file %s: %v", p, err)
			}
			b.Write(raw)
			b.WriteByte('\n')
			continue
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			t.Fatalf("read owner dir %s: %v", p, err)
		}
		for _, de := range entries {
			if de.IsDir() || !strings.HasSuffix(de.Name(), ".go") || strings.HasSuffix(de.Name(), "_test.go") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(p, de.Name()))
			if err != nil {
				t.Fatalf("read owner file %s: %v", filepath.Join(p, de.Name()), err)
			}
			b.Write(raw)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// pluginNameRef matches a plugin reference to a tool or parameter name through a constant record whose
// keys are its values: TOOL_NAMES is rendered that way from Go, and TEXT_ID.param and NATIVE_INPUT are
// checked to be by resolvePluginNames.
var pluginNameRef = regexp.MustCompile(`\b(TOOL_NAMES|TEXT_ID\.param|NATIVE_INPUT)\.(\w+)`)

// resolvePluginNames replaces each pluginNameRef in src with the quoted name it stands for.
func resolvePluginNames(t *testing.T, src string) string {
	t.Helper()
	shared, err := os.ReadFile(filepath.Join("assets", "takt-lib", "shared.ts"))
	if err != nil {
		t.Fatal(err)
	}
	return pluginNameRef.ReplaceAllStringFunc(src, func(ref string) string {
		m := pluginNameRef.FindStringSubmatch(ref)
		if m[1] != "TOOL_NAMES" && !strings.Contains(src+string(shared), m[2]+`: "`+m[2]+`"`) {
			t.Errorf("%s does not name %q", ref, m[2])
		}
		return `"` + m[2] + `"`
	})
}

func TestEveryHarnessPromptHasAConsumer(t *testing.T) {
	reg := prompts.Default()
	ownerPaths := map[string][]string{
		"opencode/layout":    {"layout.go"},
		"dispatch":           {filepath.Join("..", "..", "dispatch")},
		"history":            {filepath.Join("..", "..", "history")},
		"cli/dispatch":       {filepath.Join("..", "..", "cli", "dispatch.go"), filepath.Join("..", "..", "cli", "execution.go")},
		"cli/vfs":            {filepath.Join("..", "..", "cli", "vfs.go")},
		"cli/gc":             {filepath.Join("..", "..", "cli", "gc_coordinate.go")},
		"vfs":                {filepath.Join("..", "..", "vfs")},
		"memory/mcp":         {filepath.Join("..", "..", "memory")},
		"gc":                 {filepath.Join("..", "..", "gc")},
		"plugin/takt-vfs":    {filepath.Join("assets", "takt-vfs.ts")},
		"plugin/takt-memory": {filepath.Join("assets", "takt-memory.ts")},
		"plugin/takt-dag":    {filepath.Join("assets", "takt-dag", "tui.tsx")},
	}
	sources := make(map[string]string, len(ownerPaths))
	for owner, paths := range ownerPaths {
		sources[owner] = resolvePluginNames(t, readOwnerSources(t, paths))
	}
	for _, entry := range reg.Entries {
		src, ok := sources[entry.Owner]
		if !ok {
			t.Errorf("prompt %s has unmapped owner %q", entry.ID, entry.Owner)
			continue
		}
		if !strings.Contains(src, `"`+entry.ID+`"`) {
			t.Errorf("orphan prompt %s is not referenced in %v", entry.ID, ownerPaths[entry.Owner])
		}
	}
	for _, tool := range reg.Tools {
		src, ok := sources[tool.Owner]
		if !ok {
			t.Errorf("tool %s has unmapped owner %q", tool.Name, tool.Owner)
			continue
		}
		if tool.Owner == "memory/mcp" {
			if !slices.ContainsFunc(memory.Tools, func(mt memory.Tool) bool {
				return mt.Name == tool.Name && mt.Description != ""
			}) {
				t.Errorf("orphan memory tool spec %s is not registered in memory.Tools", tool.Name)
			}
			continue
		}
		if tool.Description != "" && !strings.Contains(src, `toolDesc("`+tool.Name+`"`) {
			t.Errorf("orphan tool description %s is not referenced in %v", tool.Name, ownerPaths[tool.Owner])
		}
		for param := range tool.Params {
			if !strings.Contains(src, `paramDesc("`+tool.Name+`", "`+param+`"`) {
				t.Errorf("orphan tool param %s.%s is not referenced in %v", tool.Name, param, ownerPaths[tool.Owner])
			}
		}
	}
}
