// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package verify_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/skills"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// Drive the installed-inventory entry point through an isolated CLI environment.
func collectInventory(t *testing.T, responses map[string]string) []verify.CheckResult {
	t.Helper()
	root, bin := t.TempDir(), t.TempDir()
	writeManifest(t, root, `{"entries":{"a.txt":{"path":"a.txt","sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","mode":420,"targets":["opencode"]}}}`)
	if err := setup.RecordInstallation(root, setup.PlanRequest{}); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$*\" in\n"
	for path, body := range responses {
		script += "'api GET " + path + "') cat <<'RESPONSE'\n" + body + "\nRESPONSE\n;;\n"
	}
	script += "*) exit 1 ;;\nesac\n"
	testutil.WriteFakeTool(t, bin, "opencode", script)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return verify.Collect(context.Background(), root).Checks
}

// envelope wraps items in the OpenCode list envelope.
func envelope(items ...string) string {
	return `{"location":{},"data":[` + strings.Join(items, ",") + `]}`
}

func pluginEntry(id, status string) string {
	return fmt.Sprintf(`{"id":%q,"source":{"type":"local"},"features":{"server":true},"state":{"status":%q}}`, id, status)
}

func agentEntry(id, mode string) string {
	return fmt.Sprintf(`{"id":%q,"mode":%q,"hidden":false}`, id, mode)
}

// catalogSubagents returns the native subagent IDs the catalog expects.
func catalogSubagents(t *testing.T) []string {
	t.Helper()
	content, err := catalog.LoadNativeContent()
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(content))
	for id := range content {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func checkByID(t *testing.T, checks []verify.CheckResult, id string) verify.CheckResult {
	t.Helper()
	for _, check := range checks {
		if check.ID == id {
			return check
		}
	}
	t.Fatalf("no check %q in %+v", id, checks)
	return verify.CheckResult{}
}

// healthyResponses serves a full roster and every Takt plugin as active.
func healthyResponses(t *testing.T) map[string]string {
	t.Helper()
	agents := []string{agentEntry("takt", "primary")}
	for _, id := range catalogSubagents(t) {
		agents = append(agents, agentEntry(id, "subagent"))
	}
	return map[string]string{
		"/api/agent": envelope(agents...),
		// Server API IDs, observed independently of the expected inventory.
		"/api/plugin": envelope(pluginEntry("takt.memory", "active"), pluginEntry("takt.vfs", "active")),
	}
}

func TestNativePluginsCheckRequiresTaktPlugins(t *testing.T) {
	for _, tc := range []struct {
		name    string
		plugins []string
		want    verify.State
		detail  string
	}{
		{name: "all present", want: verify.Verified},
		{name: "memory absent", plugins: []string{pluginEntry("takt.vfs", "active")}, want: verify.NotVerified, detail: "takt.memory"},
		{name: "vfs absent", plugins: []string{pluginEntry("takt.memory", "active")}, want: verify.NotVerified, detail: "takt.vfs"},
		{name: "empty inventory", plugins: []string{}, want: verify.NotVerified, detail: "takt.memory, takt.vfs"},
		{name: "file stems are not IDs", plugins: []string{pluginEntry("takt-memory", "active"), pluginEntry("takt-vfs", "active")}, want: verify.NotVerified},
		{name: "failed plugin", plugins: []string{pluginEntry("takt.vfs", "failed")}, want: verify.NotVerified, detail: "OpenCode reports a failed plugin: takt.vfs"},
		{name: "unrelated failure", plugins: []string{pluginEntry("takt.memory", "active"), pluginEntry("takt.vfs", "active"), pluginEntry("other", "failed")}, want: verify.NotVerified, detail: "other"},
		{name: "invalid status", plugins: []string{pluginEntry("takt.vfs", "unknown")}, want: verify.NotVerifiable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			responses := healthyResponses(t)
			if tc.plugins != nil {
				responses["/api/plugin"] = envelope(tc.plugins...)
			}
			check := checkByID(t, collectInventory(t, responses), "plugins:opencode")
			if check.State != tc.want {
				t.Fatalf("State = %q, want %q (%s)", check.State, tc.want, check.Explanation)
			}
			if tc.detail != "" && !strings.Contains(check.Explanation, tc.detail) {
				t.Fatalf("Explanation = %q, want it to contain %q", check.Explanation, tc.detail)
			}
		})
	}
}

func TestNativeAgentsCheckReportsMissingSubagents(t *testing.T) {
	missing := catalogSubagents(t)[0]
	responses := healthyResponses(t)
	var agents []string
	for _, id := range catalogSubagents(t)[1:] {
		agents = append(agents, agentEntry(id, "subagent"))
	}
	responses["/api/agent"] = envelope(append(agents, agentEntry("takt", "primary"))...)

	check := checkByID(t, collectInventory(t, responses), "agents:opencode")
	if check.State != verify.NotVerified {
		t.Fatalf("State = %q, want %q (%s)", check.State, verify.NotVerified, check.Explanation)
	}
	if !strings.Contains(check.Explanation, missing) {
		t.Fatalf("Explanation = %q, want it to name the missing agent %q", check.Explanation, missing)
	}
}

func TestNativeAgentsCheckVerifiesFullRoster(t *testing.T) {
	check := checkByID(t, collectInventory(t, healthyResponses(t)), "agents:opencode")
	if check.State != verify.Verified {
		t.Fatalf("State = %q, want %q (%s)", check.State, verify.Verified, check.Explanation)
	}
}

func TestNativeInventoryUnavailableIsNotVerifiable(t *testing.T) {
	checks := collectInventory(t, nil)
	for _, id := range []string{"agents:opencode", "plugins:opencode"} {
		if check := checkByID(t, checks, id); check.State != verify.NotVerifiable {
			t.Fatalf("%s: %+v", id, check)
		}
	}
}

func TestNativeAgentsMustBeDelegatable(t *testing.T) {
	responses := healthyResponses(t)
	id := catalogSubagents(t)[0]
	responses["/api/agent"] = strings.Replace(responses["/api/agent"], agentEntry(id, "subagent"), agentEntry(id, "primary"), 1)
	check := checkByID(t, collectInventory(t, responses), "agents:opencode")
	if check.State != verify.NotVerified || !strings.Contains(check.Explanation, id) {
		t.Fatalf("non-delegatable agent accepted: %+v", check)
	}
}

func TestServerInventoryMatchesDeployedPluginIDs(t *testing.T) {
	artifacts := []opencode.Artifact{opencode.TaktMemoryPluginArtifact("/bin/takt-ai"), opencode.TaktVFSPluginArtifact("/bin/takt-ai")}
	ids := opencode.TaktPluginIDs()
	if len(ids) != len(artifacts) {
		t.Fatalf("server inventory: %v", ids)
	}
	for i, artifact := range artifacts {
		if !strings.Contains(string(artifact.Content), `id: "`+ids[i]+`"`) {
			t.Fatalf("%s does not declare %s", artifact.Path, ids[i])
		}
	}
}

// coreSkillEntries lists every core skill, once per name, as /api/skill entries.
func coreSkillEntries(t *testing.T) []string {
	t.Helper()
	defs, err := skills.LoadSkills()
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	seen := map[string]bool{}
	for _, d := range defs {
		if !seen[d.Name] {
			seen[d.Name] = true
			entries = append(entries, fmt.Sprintf(`{"id":%q,"name":%q}`, d.Name, d.Name))
		}
	}
	return entries
}

func TestNativeSkillsCheckTracksArchifySelection(t *testing.T) {
	skillEntries := coreSkillEntries(t)

	// Without Archify recorded, core-only skills verify without archify or takt-archify.
	responses := healthyResponses(t)
	responses["/api/skill"] = envelope(skillEntries...)
	check := checkByID(t, collectInventory(t, responses), "skills:opencode:takt")
	if check.State != verify.Verified {
		t.Fatalf("core-only skills State = %q, want %q (%s)", check.State, verify.Verified, check.Explanation)
	}

	// With Archify recorded in .takt-installed-config.json, missing archify/takt-archify must fail.
	root, bin := t.TempDir(), t.TempDir()
	writeManifest(t, root, `{"entries":{"a.txt":{"path":"a.txt","sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","mode":420,"targets":["opencode"]}}}`)
	if err := setup.RecordInstallation(root, setup.PlanRequest{Components: []string{string(model.ComponentArchify)}}); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$*\" in\n"
	for p, body := range responses {
		script += "'api GET " + p + "') cat <<'RESPONSE'\n" + body + "\nRESPONSE\n;;\n"
	}
	script += "*) exit 1 ;;\nesac\n"
	testutil.WriteFakeTool(t, bin, "opencode", script)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	got := checkByID(t, verify.Collect(context.Background(), root).Checks, "skills:opencode:takt")
	missingPrefix := texts.VerifySkillsMissingPrefix
	if got.State != verify.NotVerified || !strings.HasPrefix(got.Explanation, missingPrefix) {
		t.Fatalf("with Archify recorded: %+v, want NotVerified listing the missing skills", got)
	}
	if missing := strings.Split(strings.TrimPrefix(got.Explanation, missingPrefix), ", "); !slices.Equal(missing, []string{"archify", "takt-archify"}) {
		t.Fatalf("missing skills = %q, want exactly [archify takt-archify]", missing)
	}

	// A malformed installed record cannot say whether Archify belongs to the inventory.
	if err := os.WriteFile(filepath.Join(root, setup.InstalledConfigFilename), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	malformed := checkByID(t, verify.Collect(context.Background(), root).Checks, "skills:opencode:takt")
	if malformed.State != verify.NotVerifiable || !strings.Contains(malformed.Explanation, "installed component selection") {
		t.Fatalf("with a malformed installed record: %+v, want NotVerifiable naming the configuration error", malformed)
	}
}

func TestNativeDefaultModelCheckUnresolvedUsesUserFacingCopy(t *testing.T) {
	responses := healthyResponses(t)
	responses["/api/model/default"] = `{"location":{},"data":null}`
	check := checkByID(t, collectInventory(t, responses), "model:opencode:default")
	if check.State != verify.NotVerified || check.Explanation != texts.VerifyDefaultModelUnresolved {
		t.Fatalf("check = %+v, want NotVerified with %q", check, texts.VerifyDefaultModelUnresolved)
	}
	if strings.Contains(check.Explanation, "PR-SET") {
		t.Fatalf("Explanation leaked internal PRD ID: %q", check.Explanation)
	}
}
