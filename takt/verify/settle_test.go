// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package verify_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/memory/embed"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// reloadedInstall makes every check but the managed MCP servers verified: a ready memory service, the
// crew's MCP registrations, and a healthy fake OpenCode. Its /api/mcp route logs each request to the
// returned file, reports both servers pending until the connectAt-th request and connected from then on
// (never when connectAt is 0), and fails every request when connectAt is negative.
func reloadedInstall(t *testing.T, connectAt int) (root, requests string) {
	t.Helper()
	dir := serveMemory(t)
	if err := memory.Init(dir); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	testutil.WriteTinyModel(t, embed.ModelDir(home))
	t.Setenv("HOME", home)
	startService(t, dir, "test-version")

	root, bin := t.TempDir(), t.TempDir()
	requests = filepath.Join(t.TempDir(), "mcp-requests")
	writeManifest(t, root, ownerManifest)
	if err := setup.RecordInstallation(root, setup.PlanRequest{}); err != nil {
		t.Fatal(err)
	}
	config := `{"mcp":{"servers":{` +
		`"` + memory.ServerKey + `":{"type":"local","command":["/bin/takt-ai","memory","mcp","--crew"]},` +
		`"` + string(model.ComponentCodegraph) + `":{"type":"local","command":["codegraph","serve"]}}}}`
	path := model.OpenCodeConfigPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}

	mcp := func(status string) string {
		return envelope(
			`{"name":"`+memory.ServerKey+`","status":{"status":"`+status+`"}}`,
			`{"name":"`+string(model.ComponentCodegraph)+`","status":{"status":"`+status+`"}}`,
		)
	}
	responses := healthyResponses(t)
	responses["/api/skill"] = envelope(coreSkillEntries(t)...)
	responses["/api/model/default"] = `{"location":{},"data":{"id":"m","providerID":"p"}}`
	script := "#!/bin/sh\ncase \"$*\" in\n"
	for route, body := range responses {
		script += "'api GET " + route + "') cat <<'RESPONSE'\n" + body + "\nRESPONSE\n;;\n"
	}
	script += "'api GET /api/mcp')\necho request >> '" + requests + "'\n"
	switch {
	case connectAt < 0:
		script += "exit 1\n"
	default:
		script += "if [ " + strconv.Itoa(connectAt) + " -gt 0 ] && [ \"$(wc -l < '" + requests + "')\" -ge " + strconv.Itoa(connectAt) + " ]; then\ncat <<'RESPONSE'\n" +
			mcp("connected") + "\nRESPONSE\nelse\ncat <<'RESPONSE'\n" + mcp("pending") + "\nRESPONSE\nfi\n"
	}
	script += ";;\n*) exit 1 ;;\nesac\n"
	testutil.WriteFakeTool(t, bin, "opencode", script)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return root, requests
}

// mcpRequests counts the /api/mcp requests OpenCode served, one per check round.
func mcpRequests(t *testing.T, requests string) int {
	t.Helper()
	data, err := os.ReadFile(requests)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

func reloaded(ctx context.Context, root string) verify.Report {
	return verify.CollectWithReload(ctx, root, verify.ReloadStatus{Attempted: true})
}

func TestReloadedInstallIsSampledOnceWhenVerified(t *testing.T) {
	root, requests := reloadedInstall(t, 1)
	report := reloaded(context.Background(), root)
	if !report.Ready {
		t.Fatalf("Ready = false, want true: %+v", report.Checks)
	}
	if got := mcpRequests(t, requests); got != 1 {
		t.Fatalf("checked %d times, want 1 (no retry once verified)", got)
	}
}

func TestReloadedInstallSettlesWithinTheWindow(t *testing.T) {
	root, requests := reloadedInstall(t, 3)
	report := reloaded(context.Background(), root)
	if !report.Ready {
		t.Fatalf("Ready = false, want true: %+v", report.Checks)
	}
	if got := mcpRequests(t, requests); got != 3 {
		t.Fatalf("checked %d times, want 3 (stop as soon as it settles)", got)
	}
}

func TestReloadedInstallKeepsTheLastNotVerifiedAtTimeout(t *testing.T) {
	root, requests := reloadedInstall(t, 0)
	// The settle window is bounded by the caller's context.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	report := reloaded(ctx, root)
	if got := mcpRequests(t, requests); got < 2 {
		t.Fatalf("checked %d times, want at least 2 (must retry, not give up on the first sample)", got)
	}
	if check := checkByID(t, report.Checks, memoryServerID); check.State != verify.NotVerified {
		t.Fatalf("check = %+v, want the last observed NotVerified result", check)
	}
	if report.Ready {
		t.Fatal("Ready = true, want false")
	}
}

func TestReloadedInstallDoesNotRetryAnUnverifiableCheck(t *testing.T) {
	root, requests := reloadedInstall(t, -1)
	report := reloaded(context.Background(), root)
	if check := checkByID(t, report.Checks, memoryServerID); check.State != verify.NotVerifiable {
		t.Fatalf("check = %+v, want NotVerifiable", check)
	}
	if got := mcpRequests(t, requests); got != 1 {
		t.Fatalf("checked %d times, want 1 (a fast retry will not fix a query error)", got)
	}
}
