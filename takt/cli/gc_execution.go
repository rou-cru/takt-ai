package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// gcPromptAllowedKey names the field of a prompt claim that says whether the lane may be prompted.
const gcPromptAllowedKey = "allowed"

func attachGCLane(h *history.History, c *gc.Coordinator, r cycleLaneRequest) (any, error) {
	if c.Cycle == nil || (r.Event != model.Empty && r.Event != c.Cycle.Plan.CycleID) || r.Child == model.Empty || (r.Role != model.LaneRoleCollector && r.Role != model.LaneRoleVerifier) {
		return nil, errors.New(texts.GCNoActiveCycleOrRole)
	}
	if r.Owner == model.Empty {
		return nil, errors.New(texts.GCLaneOwnerRequired)
	}
	err := h.AttachMaintenance(c.Cycle.Plan.SessionID, c.Cycle.Plan.CycleID, r.Role, r.Child, r.Owner)
	c.ObserveExecutions(h)
	return c, err
}
func claimGCPrompt(h *history.History, c *gc.Coordinator, r cyclePromptRequest) (any, error) {
	if c.Cycle == nil || (r.Event != model.Empty && r.Event != c.Cycle.Plan.CycleID) || (r.Phase != model.Empty && r.Phase != c.Cycle.Phase) {
		return map[string]any{gcPromptAllowedKey: false}, nil
	}
	d, ok := h.Project().ExecutionForChild(r.Child, model.Empty)
	if !ok || d.Terminated || d.Cycle != c.Cycle.Plan.CycleID {
		return nil, fmt.Errorf(texts.GCChildNotAttachedFmt, r.Child)
	}
	// Only the instance that attached the lane prompts it, unless its lease lapsed.
	if p := h.Project(); d.Owner != r.Owner && !p.Orphaned(d, time.Now()) {
		return map[string]any{gcPromptAllowedKey: false}, nil
	}
	phase := string(c.Cycle.Phase)
	if d.Prompted == phase {
		return map[string]any{gcPromptAllowedKey: false}, nil
	}
	err := h.ExecutionFact(d, history.KindPrompt, model.Empty, phase, nil)
	return map[string]any{gcPromptAllowedKey: err == nil}, err
}
