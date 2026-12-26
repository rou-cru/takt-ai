// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi

import (
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
)

// Info is the identity of the running OpenCode server; only the fields the
// handshake needs are surfaced from the API payload.
type Info struct {
	Version  string
	PID      int
	Hostname string
}

// ModelRef names a model the way OpenCode does everywhere: provider plus
// model id, optionally pinned to a reasoning variant ("provider/model#variant").
type ModelRef struct {
	ProviderID string
	ModelID    string
	Variant    string // empty when the model is not pinned to a variant
}

// VariantSeparator joins a model reference and its reasoning variant.
const VariantSeparator = "#"

// String renders the reference in OpenCode's canonical "provider/model" or
// "provider/model#variant" form; one rendering keeps it identical to what the
// CLI prints and configuration accepts.
func (r ModelRef) String() string {
	if r.Variant == model.Empty {
		return r.ProviderID + model.Slash + r.ModelID
	}
	return r.ProviderID + model.Slash + r.ModelID + VariantSeparator + r.Variant
}

// Model is the structured replacement for parsing "opencode models" text:
// the identity plus the metadata the API states about the model. Anything the
// API leaves out stays zero or empty; nothing here is derived.
type Model struct {
	Ref ModelRef
	// Name is the human label OpenCode shows ("GPT-6 Luna Fast").
	Name string
	// Cost lists the price tiers per million tokens; empty when the API
	// reports no pricing for the model. Promotion says whether a running
	// promotion is already in it.
	Cost []CostTier
	// Promotion is the price promotion running today; nil when none runs.
	Promotion *Promotion
	// ContextLimit and OutputLimit are the token limits; InputLimit is zero
	// when the API gives no separate input cap.
	ContextLimit, InputLimit, OutputLimit int
	// Input names the modalities the model accepts ("text", "image", ...).
	Input []string
	// Variants names the reasoning variants the model offers, in API order.
	Variants []string
	// Released is the model's release date; zero when the API omits it.
	Released time.Time
}

// Promotion is a temporary price. OpenCode states only the share of the
// input price it charges, rounded to two decimals; a promotion may price
// output and cache differently, so no other price is derived from it.
type Promotion struct {
	// Until is the first UTC day back at the regular price.
	Until time.Time
	// Listed reports that Cost keeps the regular price, of whose first tier's
	// input price InputShare is charged until Until. Otherwise Cost already
	// states today's promotional price.
	Listed bool
	// InputShare is the charged share of the regular input price: 0.5 is
	// half price, 0 is free.
	InputShare float64
}

// CostTier is one price tier in dollars per million tokens. AboveContext is
// zero for the base tier and the context size the tier starts at otherwise.
type CostTier struct {
	AboveContext                         int
	Input, Output, CacheRead, CacheWrite float64
}

// Provider is a model provider the server registered, with its display label,
// so a listing shows the provider's own name rather than its id.
type Provider struct {
	ID, Name string
}

// MCPState is the connection state OpenCode reports for an MCP server. An
// unknown state fails parsing so verification never mistakes a half-connected
// server for a working one.
type MCPState string

// MCP states as reported by GET /api/mcp; the set is closed, so an
// unrecognized state fails parsing instead of reading as healthy.
const (
	// MCPConnected means the server responded to OpenCode.
	MCPConnected MCPState = "connected"
	// MCPPending means the server is still being brought up.
	MCPPending MCPState = "pending"
	// MCPDisabled means configuration turned the server off.
	MCPDisabled MCPState = "disabled"
	// MCPFailed means the server could not start or respond.
	MCPFailed MCPState = "failed"
	// MCPNeedsAuth means the server requires credentials before it connects.
	MCPNeedsAuth MCPState = "needs_auth"
)

// Plugin loading statuses as reported by GET /api/plugin; the set is closed,
// so an unrecognized status fails parsing instead of reading as loaded.
const (
	// PluginActive means the plugin loaded.
	PluginActive = "active"
	// PluginFailed means the plugin could not load.
	PluginFailed = "failed"
)

// MCPServer is one configured MCP server with the connection state OpenCode
// actually observes, so a configured but unreachable server never reads as
// ready.
type MCPServer struct {
	Name  string
	State MCPState
	Error string // why the server failed or needs auth; empty when healthy
}

// Agent is one agent OpenCode has registered; registration is what counts, so
// an agent written to disk but not registered never reads as ready.
type Agent struct {
	ID     string
	Mode   string // "subagent", "primary" or "all"
	Hidden bool
}

// OpenCode agent modes an Agent's Mode takes.
const (
	AgentModePrimary  = "primary"
	AgentModeSubagent = "subagent"
	AgentModeAll      = "all"
)

// Skill is one skill OpenCode has discovered and can load; it appears only
// once the server can load it, so a skill merely present on disk is not
// counted.
type Skill struct {
	ID string
}

// Plugin is one server plugin with its loading result. Status is a decision
// input for verification, so an unknown status fails parsing instead of being
// mapped to something optimistic.
type Plugin struct {
	ID     string
	Type   string // "builtin", "package", "local" or "sdk"
	Status string // "active" or "failed"
	Error  string // why the plugin failed; empty when active
}

// Handshake is the outcome of checking that the local OpenCode is functional
// for Takt before anything is installed or mutated.
type Handshake struct {
	Version string
	Major   int
}
