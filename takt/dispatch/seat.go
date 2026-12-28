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

package dispatch

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// UnprovenModelCause prefixes the refusal of an autonomous reassignment to a
// model this session has not seen complete work; the user may approve it.
const UnprovenModelCause = "seat/unproven-model"

// ErrUnprovenModel marks a seat restoration refused because the requested model
// has not completed work in this session and lacks user approval.
var ErrUnprovenModel = errors.New(UnprovenModelCause)

// Seat is what a delegation declares about the seat it fills (PR-CRW-13):
// the model it runs, its effective model before any override, and, when it restores
// an unavailable seat, the reason and whether a substitute fills it.
type Seat struct {
	Agent         string
	Model         string
	Previous      string
	Reason        string
	Substitute    bool
	UserConfirmed bool
}

// Restores reports whether the delegation restores the seat: another model
// than the effective one before the override, or a substitute.
func (s Seat) Restores() bool {
	return s.Substitute || (s.Model != model.Empty && s.Model != s.Previous)
}

// ValidateSeat refuses a restoration PR-CRW-13 does not admit, before any
// admission is spent: the orchestrator seat, a restoration without a reason
// or model, a substitute before any reassignment of that seat, and, without
// the user's approval, a model this session has not seen complete work.
func ValidateSeat(h *history.History, root string, s Seat) error {
	if !s.Restores() {
		if s.Reason != model.Empty {
			return errors.New(prompts.Default().MustRender(refusalSeatUnchangedModel, map[string]string{
				prompts.VarAgent: s.Agent,
			}))
		}
		return nil
	}
	role, e := interlocutorRole(s.Agent)
	if e != nil {
		return e
	}
	if role == model.RoleOrchestrator {
		return errors.New(prompts.Default().MustRender(refusalSeatOrchestrator, nil))
	}
	if strings.TrimSpace(s.Reason) == model.Empty || s.Model == model.Empty {
		return errors.New(prompts.Default().MustRender(refusalSeatMissingReasonOrModel, map[string]string{
			prompts.VarAgent: s.Agent,
		}))
	}
	p := h.Project()
	if s.Substitute && !reassignmentFailed(h.Entries(), root, s.Agent) {
		return errors.New(prompts.Default().MustRender(refusalSeatSubstituteBeforeReassignment, map[string]string{
			prompts.VarAgent: s.Agent,
		}))
	}
	if !s.UserConfirmed && !proven(p, root, s.Model) {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrUnprovenModel, prompts.Default().MustRender(refusalSeatUnprovenModel, map[string]string{
			prompts.VarModel: s.Model,
		}))
	}
	return nil
}

// reassignmentFailed reports whether the latest model reassignment of agent's
// seat in root ran and ended failed or interrupted: the recorded events that
// show no reassignment works (PR-CRW-13). A reassignment cancelled before
// launch ran no model, and a later reassignment replaces an earlier failure.
func reassignmentFailed(entries []history.Entry, root, agent string) bool {
	var unit, attempt string
	var launched, failed bool
	for _, e := range entries {
		if e.SessionID != root {
			continue
		}
		latest := unit != model.Empty && e.WorkUnitID == unit && e.AttemptID == attempt
		switch {
		case e.Kind == history.KindSeatRestored && e.Agent == agent && !e.Substitute:
			unit, attempt, launched, failed = e.WorkUnitID, e.AttemptID, false, false
		case e.Kind == history.KindLaunched && latest:
			launched = true
		case e.Kind == history.KindTerminated && latest:
			failed = launched && (e.Outcome == history.OutcomeFailed || e.Outcome == history.OutcomeInterrupted)
		}
	}
	return failed
}

// proven reports whether model completed a unit of root, so only a finished
// attempt counts as evidence that the model can do this session's work.
func proven(p history.Projection, root, modelID string) bool {
	for _, d := range p.Executions {
		if d.Root != root || d.Model != modelID {
			continue
		}
		if u, ok := p.Unit(root, d.Unit); ok && u.AttemptID == d.Attempt && u.Outcome == history.OutcomeCompleted {
			return true
		}
	}
	return false
}

// SeatEntry is the execution-history record of an admitted restoration;
// building it in one place keeps every restoration carrying the facts the
// projection reads.
func SeatEntry(root, unit, attempt string, s Seat) history.Entry {
	return history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindSeatRestored,
		SessionID: root, WorkUnitID: unit, AttemptID: attempt,
		Agent: s.Agent, Model: s.Model, Reason: s.Reason, Substitute: s.Substitute, Cause: history.CauseNone,
	}
}

// SubstituteIdentity returns the installed PERSONA and SOUL texts of agent's
// instance, so a substitute's composed prompt can omit the specialist
// identity it stands in for.
func SubstituteIdentity(agent string) ([]string, error) {
	pack, e := catalog.LoadPackages()
	if e != nil {
		return nil, e
	}
	for _, def := range pack.Agents {
		if !slices.Contains(def.Instances, agent) {
			continue
		}
		var texts []string
		for _, name := range []string{def.Context.Persona, def.Context.Soul} {
			if name == model.Empty {
				continue
			}
			raw, e := fs.ReadFile(catalog.AssetFS(), path.Join(catalog.AgentsDir, def.ID, name))
			if e != nil {
				return nil, e
			}
			resolved, e := catalog.ResolvePolicyPlaceholders(raw)
			if e != nil {
				return nil, e
			}
			texts = append(texts, strings.TrimSpace(string(resolved)))
		}
		return texts, nil
	}
	return nil, errors.New(prompts.Default().MustRender(refusalUnknownCrewMember, map[string]string{
		prompts.VarAgent: strconv.Quote(agent),
	}))
}
