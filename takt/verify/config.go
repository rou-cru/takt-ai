// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// serverConfig decodes the MCP fields validateServerConfig checks.
type serverConfig struct {
	Command json.RawMessage `json:"command"`
	Type    string          `json:"type"`
}

// Check IDs: one per probe the report lists.
const (
	// MemoryServiceCheckID names the memory service status probe.
	MemoryServiceCheckID = "memory:service"
	// mcpCheckIDFmt names one managed MCP server probe by target and server.
	mcpCheckIDFmt = "mcp:%s:%s"
	// installationCheckID names the ownership manifest probe.
	installationCheckID = "installation"
	// reloadCheckID names the post-deployment OpenCode reload probe.
	reloadCheckID = "reload:opencode"
	// orchestratorCheckIDPrefix prefixes the native orchestrator probe with the orchestrator ID.
	orchestratorCheckIDPrefix = "orchestrator:opencode:"
	// orchestratorUnbuiltCheckID names the orchestrator probe when no OpenCode target is installed.
	orchestratorUnbuiltCheckID = orchestratorCheckIDPrefix + "takt"
	// agentsCheckID names the delegatable subagent inventory probe.
	agentsCheckID = "agents:opencode"
	// defaultModelCheckID names the default model probe.
	defaultModelCheckID = "model:opencode:default"
	// skillsCheckID names the skill inventory probe.
	skillsCheckID = "skills:opencode:takt"
	// pluginsCheckID names the server plugin inventory probe.
	pluginsCheckID = "plugins:opencode"
)

// openCodeDocument is the slice of opencode.json openCodeServers reads.
type openCodeDocument struct {
	MCP json.RawMessage `json:"mcp"`
}

// memoryServiceCheck probes the memory service's status without starting it (PR-MSV-33), so an
// unreachable service stays distinguishable from one that is not ready.
func memoryServiceCheck(ctx context.Context) CheckResult {
	dir, err := memory.ResolveDir()
	if err != nil {
		return CheckResult{MemoryServiceCheckID, NotVerifiable, fmt.Sprintf(texts.MemoryDirResolveFailedFmt, err)}
	}
	status, health, err := memory.Assess(ctx, dir)
	switch health {
	case memory.HealthUnreachable:
		return CheckResult{MemoryServiceCheckID, NotVerified, fmt.Sprintf(texts.MemoryServiceUnreachableFmt, dir)}
	case memory.HealthMalformed:
		return CheckResult{MemoryServiceCheckID, NotVerified, fmt.Sprintf(texts.MemoryServiceMalformedFmt, dir, err)}
	case memory.HealthNotReady:
		return CheckResult{MemoryServiceCheckID, NotVerified, fmt.Sprintf(texts.MemoryServiceNotReadyFmt, status.Version, status.State, status.Reason)}
	case memory.HealthUncovered:
		// Setup has just acquired the model, so entries still without a vector, or a failed
		// embedding run, mean the service did not get that capability.
		var details []string
		if status.Covered < status.Total {
			details = append(details, fmt.Sprintf(texts.MemoryServiceUncoveredFmt, status.Version, status.Total-status.Covered, status.Total))
		}
		if status.EmbeddingError != model.Empty {
			details = append(details, fmt.Sprintf(texts.MemoryServiceEmbeddingFailedFmt, status.Version, status.EmbeddingError))
		}
		return CheckResult{MemoryServiceCheckID, NotVerified, strings.Join(details, model.Space)}
	case memory.HealthReady:
	}
	return CheckResult{MemoryServiceCheckID, Verified, fmt.Sprintf(texts.MemoryServiceReadyFmt, status.Version, status.Total)}
}

func managedMCPChecks(ctx context.Context, root string, target setup.OwnershipTarget) []CheckResult {
	var checks []CheckResult
	var status map[string]opencodeapi.MCPServer
	var statusErr error
	statusLoaded := false
	// The memory server and Codegraph are unconditional; Context7 is the only selectable MCP component.
	for _, name := range []string{memory.ServerKey, string(model.ComponentCodegraph), string(model.ComponentContext7)} {
		id := fmt.Sprintf(mcpCheckIDFmt, target, name)
		present, err := serverInstalled(root, target, name)
		switch {
		case err != nil:
			checks = append(checks, CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyMCPConfigReadFailedFmt, err)})
		case !present && name != string(model.ComponentContext7):
			checks = append(checks, CheckResult{id, NotVerified, fmt.Sprintf(texts.VerifyMCPIntegrationAbsentFmt, name)})
		case present:
			if !statusLoaded {
				status, statusErr = managedMCPStatus(ctx, root)
				statusLoaded = true
			}
			if statusErr != nil {
				checks = append(checks, CheckResult{id, NotVerifiable, fmt.Sprintf(texts.VerifyMCPStatusQueryFailedFmt, statusErr)})
				continue
			}
			server, ok := status[name]
			if !ok {
				checks = append(checks, CheckResult{id, NotVerified, texts.VerifyMCPNotRegistered})
				continue
			}
			checks = append(checks, mcpResult(id, server))
		}
	}
	return append(checks, memoryServiceCheck(ctx))
}

func serverInstalled(root string, target setup.OwnershipTarget, name string) (bool, error) {
	if target != setup.TargetOpenCode {
		return false, fmt.Errorf(texts.VerifyUnsupportedMCPTargetFmt, target)
	}
	servers, err := openCodeServers(root)
	if err != nil {
		return false, err
	}
	_, present := servers[name]
	return present, nil
}

// openCodeServers reads and validates the managed OpenCode MCP servers. A
// config without mcp.servers has no servers.
func openCodeServers(root string) (map[string]serverConfig, error) {
	data, err := os.ReadFile(model.OpenCodeConfigPath(root))
	if err != nil {
		return nil, err
	}
	var document openCodeDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	if len(document.MCP) == 0 {
		return nil, nil
	}
	var mcp map[string]json.RawMessage
	if err := json.Unmarshal(document.MCP, &mcp); err != nil {
		return nil, fmt.Errorf(texts.VerifyMCPNotObjectFmt, err)
	}
	serversRaw, ok := mcp[model.MCPServersKeyOpenCode]
	if !ok {
		return nil, nil
	}
	if bytes.Equal(bytes.TrimSpace(serversRaw), []byte(model.JSONNull)) {
		return nil, fmt.Errorf(texts.VerifyMCPServersNullFmt, model.MCPServersKeyOpenCode)
	}
	var servers map[string]serverConfig
	if err := json.Unmarshal(serversRaw, &servers); err != nil {
		return nil, fmt.Errorf(texts.VerifyMCPServersNotObjectFmt, model.MCPServersKeyOpenCode, err)
	}
	for serverName, server := range servers {
		if err := validateServerConfig(serverName, server); err != nil {
			return nil, err
		}
	}
	return servers, nil
}

func validateServerConfig(name string, config serverConfig) error {
	if strings.TrimSpace(config.Type) == model.Empty {
		return fmt.Errorf(texts.VerifyMCPServerMissingTypeFmt, name)
	}
	if config.Type != model.MCPTypeLocal {
		return nil
	}
	if len(config.Command) == 0 || bytes.Equal(bytes.TrimSpace(config.Command), []byte(model.JSONNull)) {
		return fmt.Errorf(texts.VerifyMCPCommandMissingFmt, name)
	}
	var command []string
	if err := json.Unmarshal(config.Command, &command); err != nil {
		return fmt.Errorf(texts.VerifyMCPCommandNotArrayFmt, name, err)
	}
	if len(command) == 0 {
		return fmt.Errorf(texts.VerifyMCPCommandEmptyFmt, name)
	}
	for index, part := range command {
		if strings.TrimSpace(part) == model.Empty {
			return fmt.Errorf(texts.VerifyMCPCommandPartEmptyFmt, name, index)
		}
	}
	return nil
}
