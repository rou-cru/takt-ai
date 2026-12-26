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
	"strconv"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// StartActivity records non-work-unit orchestrator activity. Its identity lives
// in ActivityID, never WorkUnitID, because delegated work keeps the ordinary
// unit lifecycle. owner names the capturing harness instance so a takeover is
// visible; empty when none captures.
func StartActivity(h *history.History, session, activityID, owner string) error {
	if session == model.Empty || activityID == model.Empty {
		return errors.New(prompts.Default().MustRender(refusalActivityStartIdentityRequired, nil))
	}
	if prior, exists := h.Project().Activities[activityID]; exists {
		if prior.SessionID != session || prior.State != history.StateInFlight {
			return errors.New(prompts.Default().MustRender(refusalActivityAlreadyRecorded, map[string]string{
				prompts.VarActivityID: strconv.Quote(activityID),
			}))
		}
		// A repeat from the capturing instance is a no-op; one from another
		// instance records that it now captures the activity.
		if owner == model.Empty || owner == prior.Owner {
			return nil
		}
	}
	return h.Append(history.Entry{
		Author: history.AuthorOf(history.KindActivityStarted), Kind: history.KindActivityStarted, SessionID: session, ActivityID: activityID,
		Owner: owner, Cause: history.CauseNone,
	})
}

// FinishActivity settles a prior non-work-unit activity without creating a
// work-unit identity or affecting delegated admission accounting.
func FinishActivity(h *history.History, session, activityID string, outcome history.Outcome) error {
	if session == model.Empty || activityID == model.Empty {
		return errors.New(prompts.Default().MustRender(refusalActivityFinishIdentityRequired, nil))
	}
	prior, exists := h.Project().Activities[activityID]
	if !exists || prior.SessionID != session {
		return errors.New(prompts.Default().MustRender(refusalActivityNotActive, map[string]string{
			prompts.VarActivityID: strconv.Quote(activityID),
		}))
	}
	if prior.State == history.StateSettled {
		if prior.Outcome == outcome {
			return nil
		}
		return errors.New(prompts.Default().MustRender(refusalActivityAlreadyFinished, map[string]string{
			prompts.VarActivityID: strconv.Quote(activityID),
			prompts.VarOutcome:    strconv.Quote(string(prior.Outcome)),
		}))
	}
	return h.Append(history.Entry{
		Author: history.AuthorOf(history.KindActivityFinished), Kind: history.KindActivityFinished, SessionID: session, ActivityID: activityID,
		Cause: history.CauseNone, Outcome: outcome,
	})
}

// MarkActivityUnmonitored records that capture of an in-flight orchestrator
// activity was lost. The activity stays in flight: it is neither finished nor
// failed, and no agent is blamed (PR-OBS-BUS-5). A repeat, or a loss reported
// after the activity settled, changes nothing.
func MarkActivityUnmonitored(h *history.History, session, activityID string) error {
	if session == model.Empty || activityID == model.Empty {
		return errors.New(prompts.Default().MustRender(refusalActivityUnmonitoredIdentityRequired, nil))
	}
	prior, exists := h.Project().Activities[activityID]
	if !exists || prior.SessionID != session {
		return errors.New(prompts.Default().MustRender(refusalActivityOrchestratorNotActive, map[string]string{
			prompts.VarActivityID: strconv.Quote(activityID),
		}))
	}
	if prior.State == history.StateSettled || prior.Flight == history.FlightUnmonitored {
		return nil
	}
	return h.Append(history.Entry{
		Author: history.AuthorOf(history.KindUnmonitored), Kind: history.KindUnmonitored, SessionID: session,
		ActivityID: activityID, Cause: history.CauseNone,
	})
}
