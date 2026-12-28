// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/internal/semver"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// MinimumVersion is the oldest OpenCode release Takt supports: v2.4.0 is the
// first that emits experimental.job.updated and serves job cancellation, which
// the VFS plugin and the CLI settle background work through. It also carries
// permission.assert and agent.transform, which the plugins ask the user's
// consent through.
const MinimumVersion = "2.4.0"

// OpenCode API routes the adapter calls.
const (
	routeInfo           = "/api/info"
	routeModel          = "/api/model"
	routeProvider       = "/api/provider"
	routeDefaultModel   = "/api/model/default"
	routeMCP            = "/api/mcp"
	routeAgent          = "/api/agent"
	routeSkill          = "/api/skill"
	routePlugin         = "/api/plugin"
	routeLocationReload = "/api/location/reload"
)

// Info returns the exact version of the server the CLI resolves; it is the
// cheapest call, so it doubles as the availability probe of the handshake.
//
// Route: GET /api/info (server.info).
func (c *Client) Info(ctx context.Context) (Info, error) {
	raw, err := c.do(ctx, http.MethodGet, routeInfo)
	if err != nil {
		return Info{}, err
	}
	var wire Info
	if err := decodeJSON(raw, &wire); err != nil {
		return Info{}, err
	}
	if wire.Version == model.Empty {
		return Info{}, fmt.Errorf(texts.OpenCodeAPIInfoNoVersionFmt, ErrInvalidResponse)
	}
	return wire, nil
}

// Models returns the models the server currently exposes, in API order. An
// empty list is returned as-is, no error: deciding whether "no models" is
// fatal belongs to the consumer.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	return list(ctx, c, routeModel, wireModel.toModel)
}

// Providers returns the model providers the server registered, in API order,
// so a caller shows providers as the server ranks them.
//
// Route: GET /api/provider.
func (c *Client) Providers(ctx context.Context) ([]Provider, error) {
	return list(ctx, c, routeProvider, wireProvider.toProvider)
}

// DefaultModel returns the model used when a session has no explicit model
// selection, or nil when the server has no default configured. The nil is a
// meaningful answer, so a server without a default is reported instead of
// hidden.
func (c *Client) DefaultModel(ctx context.Context) (*Model, error) {
	raw, err := c.do(ctx, http.MethodGet, routeDefaultModel)
	if err != nil {
		return nil, err
	}
	var wire envelope[*wireModel]
	if err := decodeJSON(raw, &wire); err != nil {
		return nil, err
	}
	if wire.Data == nil {
		return nil, nil
	}
	model, err := wire.Data.toModel()
	if err != nil {
		return nil, fmt.Errorf(texts.OpenCodeAPIDefaultModelFmt, ErrInvalidResponse, redactSensitiveText(err.Error()))
	}
	return &model, nil
}

// MCPStatus returns every configured MCP server with the connection state
// the server actually observes; failed or needs-auth servers never count as
// verified.
//
// Route: GET /api/mcp (mcp.list).
func (c *Client) MCPStatus(ctx context.Context) ([]MCPServer, error) {
	return list(ctx, c, routeMCP, wireMCPServer.toMCPServer)
}

// Agents returns the agents the server currently registered, in registration
// order; one written to disk but not registered never counts as ready.
//
// Route: GET /api/agent (agent.list).
func (c *Client) Agents(ctx context.Context) ([]Agent, error) {
	return list(ctx, c, routeAgent, wireAgent.toAgent)
}

// Skills returns the skills the server discovered and can load on demand; one
// it cannot load yet never appears, so the list is what is actually available.
//
// Route: GET /api/skill (skill.list).
func (c *Client) Skills(ctx context.Context) ([]Skill, error) {
	return list(ctx, c, routeSkill, wireSkill.toSkill)
}

// Plugins returns the enabled server plugins and whether each one loaded; the
// loading result is what verification reads, so an enabled plugin that failed
// never counts as installed.
//
// Route: GET /api/plugin (plugin.list).
func (c *Client) Plugins(ctx context.Context) ([]Plugin, error) {
	return list(ctx, c, routePlugin, wirePlugin.toPlugin)
}

// list preserves API order and leaves endpoint-specific validation to convert.
func list[W, T any](ctx context.Context, c *Client, path string, convert func(W) (T, error)) ([]T, error) {
	raw, err := c.do(ctx, http.MethodGet, path)
	if err != nil {
		return nil, err
	}
	var wire envelope[[]W]
	if err := decodeJSON(raw, &wire); err != nil {
		return nil, err
	}
	items := make([]T, 0, len(wire.Data))
	for i, entry := range wire.Data {
		item, err := convert(entry)
		if err != nil {
			return nil, fmt.Errorf(texts.OpenCodeAPIListEntryFmt, ErrInvalidResponse, path, i, redactSensitiveText(err.Error()))
		}
		items = append(items, item)
	}
	return items, nil
}

// Reload restarts the background server, then asks it to rebuild every loaded
// location; a failure is an error, never a silent success. A location reload
// alone is not enough after a deployment: the server process is replaced first
// so it loads the deployed plugins.
func (c *Client) Reload(ctx context.Context) error {
	if _, err := c.invoke(ctx, restartLabel, []string{serviceCommand, restartCommand}); err != nil {
		return err
	}
	_, err := c.do(ctx, http.MethodPost, routeLocationReload)
	return err
}

// Handshake proves the local OpenCode is functional for Takt, walking the
// failure ladder from binary to API to version to model routes; the error
// type names the layer that failed.
func (c *Client) Handshake(ctx context.Context) (Handshake, error) {
	info, err := c.Info(ctx)
	if err != nil {
		return Handshake{}, err
	}
	major, err := parseMajor(info.Version)
	if err != nil {
		return Handshake{}, fmt.Errorf(texts.ErrorDetailFmt, ErrInvalidResponse, redactSensitiveText(err.Error()))
	}
	if !semver.AtLeast(info.Version, MinimumVersion) {
		return Handshake{}, fmt.Errorf(
			texts.OpenCodeAPIVersionTooOldFmt,
			ErrVersion, info.Version, MinimumVersion,
		)
	}
	// The model routes are the V2 mechanism Takt needs right now.
	// Any failure there — unreachable, 503, drift — collapses into
	// ErrUnavailable so consumers see one story: "not functional yet".
	if _, err := c.Models(ctx); err != nil {
		return Handshake{}, fmt.Errorf(texts.OpenCodeAPIModelsProbeFmt, ErrUnavailable, redactSensitiveText(err.Error()))
	}
	return Handshake{Version: info.Version, Major: major}, nil
}

// parseMajor reads the leading integer of the first version-like token, so a
// prefix such as "opencode " or a build suffix never changes the answer.
func parseMajor(version string) (int, error) {
	for field := range strings.FieldsSeq(version) {
		digits := strings.TrimPrefix(field, semver.Prefix)
		major, _, _ := strings.Cut(digits, semver.Separator)
		if n, err := strconv.Atoi(major); err == nil {
			return n, nil
		}
	}
	return 0, fmt.Errorf(texts.OpenCodeAPINoVersionFmt, redactSensitiveText(strings.TrimSpace(version)))
}

// envelope is the location wrapper the experimental /api/* routes put around
// their payloads: {"location": {"directory": ...}, "data": <payload>}. One
// wrapper keeps every endpoint's decoding on the same shape.
type envelope[T any] struct {
	Data T `json:"data"`
}

// decodeJSON unmarshals leniently on purpose: unknown fields are ignored so
// additive changes in OpenCode never break Takt. Strictness is reserved for
// the fields consumers actually branch on, validated in the wire types.
func decodeJSON(raw []byte, target any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf(texts.OpenCodeAPIEmptyBodyFmt, ErrInvalidResponse)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf(texts.ErrorWrapFmt, ErrInvalidResponse, err)
	}
	return nil
}
