// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi

import (
	"errors"
	"fmt"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// This file holds the wire types of the OpenCode v2 API responses and their
// conversion to the public types. json tags follow the server's schemas
// (packages/schema/src/*.ts in the opencode repository). Unknown fields are
// left out and therefore ignored by encoding/json; validation is applied only
// to the values Takt's decisions actually depend on.

// costTierContext is the price tier type keyed by context size, the only one
// Takt understands.
const costTierContext = "context"

type wireModel struct {
	ID           string `json:"id"`
	ModelID      string `json:"modelID"`
	ProviderID   string `json:"providerID"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	Enabled      bool   `json:"enabled"`
	Capabilities struct {
		Tools  bool     `json:"tools"`
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"capabilities"`
	Limit struct {
		Context int   `json:"context"`
		Input   *int  `json:"input"`
		Output  int64 `json:"output"`
	} `json:"limit"`
	Variants []struct {
		ID string `json:"id"`
	} `json:"variants"`
	Time struct {
		Released float64 `json:"released"`
	} `json:"time"`
	Experimental struct {
		// Promotion is sent only while the server's model_promotions flag
		// is on, which Takt's rendered config turns on.
		Promotion *struct {
			Factor *float64 `json:"factor"`
			Until  string   `json:"until"`
		} `json:"promotion"`
	} `json:"experimental"`
	Cost []struct {
		Tier *struct {
			Type string `json:"type"`
			Size int    `json:"size"`
		} `json:"tier"`
		Input  float64 `json:"input"`
		Output float64 `json:"output"`
		Cache  struct {
			Read  float64 `json:"read"`
			Write float64 `json:"write"`
		} `json:"cache"`
	} `json:"cost"`
}

// toModel converts and validates, carrying the stated metadata into Model.
// A price tier of a type other than "context" is skipped: its meaning is not
// known, so it is never shown.
func (w wireModel) toModel() (Model, error) {
	if w.ProviderID == model.Empty || w.ID == model.Empty {
		return Model{}, fmt.Errorf(texts.OpenCodeAPIModelIncompleteFmt, w.ID)
	}
	// OpenCode reports a limit models.dev leaves out as 0: unknown, not an
	// invalid model.
	if w.Limit.Context < 0 || w.Limit.Output < 0 {
		return Model{}, fmt.Errorf(texts.OpenCodeAPIModelNegativeLimitsFmt,
			w.ProviderID, w.ModelID, w.Limit.Context, w.Limit.Output)
	}
	// The ref uses id, the model's key in the provider config, not modelID,
	// the upstream API name: variants such as "gpt-6-luna-fast" share
	// modelID with their base and are only distinguishable, and selectable,
	// by id.
	model := Model{
		Ref:          ModelRef{ProviderID: w.ProviderID, ModelID: w.ID},
		Name:         w.Name,
		ContextLimit: w.Limit.Context,
		OutputLimit:  int(w.Limit.Output),
		Input:        w.Capabilities.Input,
	}
	if w.Limit.Input != nil {
		model.InputLimit = *w.Limit.Input
	}
	for _, variant := range w.Variants {
		model.Variants = append(model.Variants, variant.ID)
	}
	if w.Time.Released > 0 {
		model.Released = time.UnixMilli(int64(w.Time.Released)).UTC()
	}
	model.Cost = w.costTiers()
	var err error
	if model.Promotion, err = w.toPromotion(); err != nil {
		return Model{}, err
	}
	return model, nil
}

// costTiers converts the price tiers, skipping any tier of a type other than
// "context".
func (w wireModel) costTiers() []CostTier {
	var tiers []CostTier
	for _, cost := range w.Cost {
		tier := CostTier{Input: cost.Input, Output: cost.Output, CacheRead: cost.Cache.Read, CacheWrite: cost.Cache.Write}
		if cost.Tier != nil {
			if cost.Tier.Type != costTierContext {
				continue
			}
			tier.AboveContext = cost.Tier.Size
		}
		tiers = append(tiers, tier)
	}
	return tiers
}

// toPromotion validates the stated promotion, nil when the model has none.
func (w wireModel) toPromotion() (*Promotion, error) {
	promotion := w.Experimental.Promotion
	if promotion == nil {
		return nil, nil
	}
	until, err := time.Parse(time.DateOnly, promotion.Until)
	if err != nil || promotion.Factor == nil || *promotion.Factor < 0 || *promotion.Factor > 1 {
		var factor any
		if promotion.Factor != nil {
			factor = *promotion.Factor
		}
		return nil, fmt.Errorf(texts.OpenCodeAPIModelPromotionFmt,
			w.ProviderID, w.ID, factor, promotion.Until)
	}
	// A base model keeps its regular price in cost while the promotion
	// runs; a mode or speed ("<modelID>-fast") already states today's
	// price (basePromotion and modeCost in OpenCode's models-dev.ts).
	return &Promotion{Until: until, Listed: w.ID == w.ModelID, InputShare: *promotion.Factor}, nil
}

type wireProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (w wireProvider) toProvider() (Provider, error) {
	if w.ID == model.Empty {
		return Provider{}, errors.New(texts.OpenCodeAPIProviderNoID)
	}
	return Provider(w), nil
}

type wireMCPServer struct {
	Name   string `json:"name"`
	Status struct {
		Status string  `json:"status"`
		Error  *string `json:"error"`
	} `json:"status"`
	IntegrationID *string `json:"integrationID"`
}

// toMCPServer validates the status against the known union. An unknown state
// must fail loudly: verification silently mapping it to "connected" (or to
// any assumed value) would defeat the whole point of asking the server.
func (w wireMCPServer) toMCPServer() (MCPServer, error) {
	if w.Name == model.Empty {
		return MCPServer{}, errors.New(texts.OpenCodeAPIMCPNoName)
	}
	state := MCPState(w.Status.Status)
	switch state {
	case MCPConnected, MCPPending, MCPDisabled, MCPFailed, MCPNeedsAuth:
	default:
		return MCPServer{}, fmt.Errorf(texts.OpenCodeAPIMCPUnknownStateFmt, w.Name, w.Status.Status)
	}
	server := MCPServer{Name: w.Name, State: state}
	if w.Status.Error != nil {
		server.Error = redactSensitiveText(*w.Status.Error)
	}
	return server, nil
}

type wireModelRef struct {
	ID         string  `json:"id"`
	ProviderID string  `json:"providerID"`
	Variant    *string `json:"variant"`
}

func (w wireModelRef) toModelRef() (ModelRef, error) {
	if w.ProviderID == model.Empty || w.ID == model.Empty {
		return ModelRef{}, errors.New(texts.OpenCodeAPIModelRefIncomplete)
	}
	ref := ModelRef{ProviderID: w.ProviderID, ModelID: w.ID}
	if w.Variant != nil {
		ref.Variant = *w.Variant
	}
	return ref, nil
}

type wireAgent struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description *string       `json:"description"`
	Mode        string        `json:"mode"`
	Hidden      bool          `json:"hidden"`
	Model       *wireModelRef `json:"model"`
}

func (w wireAgent) toAgent() (Agent, error) {
	if w.ID == model.Empty {
		return Agent{}, errors.New(texts.OpenCodeAPIAgentNoID)
	}
	if w.Model != nil {
		if _, err := w.Model.toModelRef(); err != nil {
			return Agent{}, fmt.Errorf(texts.OpenCodeAPIAgentFmt, w.ID, err)
		}
	}
	return Agent{ID: w.ID, Mode: w.Mode, Hidden: w.Hidden}, nil
}

type wireSkill struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Path        string  `json:"path"`
}

func (w wireSkill) toSkill() (Skill, error) {
	if w.ID == model.Empty {
		return Skill{}, errors.New(texts.OpenCodeAPISkillNoID)
	}
	return Skill{ID: w.ID}, nil
}

type wirePlugin struct {
	ID     *string `json:"id"`
	Source struct {
		Type string `json:"type"`
	} `json:"source"`
	State struct {
		Status string  `json:"status"`
		Error  *string `json:"error"`
	} `json:"state"`
}

func (w wirePlugin) toPlugin() (Plugin, error) {
	if w.State.Status != PluginActive && w.State.Status != PluginFailed {
		return Plugin{}, fmt.Errorf(texts.OpenCodeAPIPluginUnknownStatusFmt, w.State.Status)
	}
	plugin := Plugin{Type: w.Source.Type, Status: w.State.Status}
	if w.ID != nil {
		plugin.ID = *w.ID
	}
	if w.State.Error != nil {
		plugin.Error = redactSensitiveText(*w.State.Error)
	}
	return plugin, nil
}
