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
	"slices"
	"strconv"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// CauseNoFailure denies a contest of work with no recorded terminal failure;
// the cause records why a contest was refused instead of dropping it
// silently.
const CauseNoFailure = "control/no-terminal-failure"

// Contest records the contest of an attempt that ended without a result,
// admitting at most the policy's distinct contests per session, upheld ones
// included; judging the work belongs to the orchestrator's Verify delegation.
// A transport duplicate returns its recorded disposition without consuming
// again (PR-HAR-17, PR-HAR-20).
func Contest(h *history.History, p catalog.AdmissionPolicy, journalRef, event, session, attempt string) error {
	if event == model.Empty || session == model.Empty {
		return errors.New(texts.DispatchContestIdentityRequired)
	}
	budgets := h.Project().Budgets(session)
	if budgets.Contests[event+model.Slash+attempt] {
		return nil
	}
	entry := history.Entry{
		Author: history.AuthorOrchestrator, Kind: history.KindContested, SessionID: session,
		WorkUnitID: event, AttemptID: attempt, Cause: history.CauseUncaptured,
		JournalRef: journalRef, PolicyRef: catalog.AdmissionPolicyRef,
	}
	var e error
	failure, failed := terminalFailure(h.Entries(), session, event, attempt)
	switch {
	case !failed:
		entry.Author, entry.Kind, entry.Cause = history.AuthorHarness, history.KindDenied, CauseNoFailure
		e = errors.New(prompts.Default().MustRender(refusalContestNoFailure, map[string]string{
			prompts.VarUnit: strconv.Quote(event),
		}))
	case len(budgets.Contests) >= p.Budgets.Contests+budgets.Allowance[history.BoundContests]:
		entry.Author, entry.Kind, entry.Cause = history.AuthorHarness, history.KindDenied, history.BoundContests
		e = errors.New(prompts.Default().MustRender(refusalContestAllowanceExhausted, map[string]string{
			prompts.VarLimit: strconv.Itoa(p.Budgets.Contests),
			prompts.VarBound: history.BoundContests,
		}))
	}
	if e == nil {
		entry = causedBy(entry, failure)
	}
	return errors.Join(h.Append(entry), e)
}

// terminalFailure finds the entry that recorded session's unit's attempt
// ending without a result: failed, backtracked or interrupted. A completed
// attempt has nothing to contest.
func terminalFailure(entries []history.Entry, session, event, attempt string) (int, bool) {
	i := slices.IndexFunc(entries, func(e history.Entry) bool {
		return e.Kind == history.KindTerminated && e.SessionID == session && e.WorkUnitID == event && e.AttemptID == attempt &&
			e.Outcome != history.OutcomeCompleted
	})
	return i, i >= 0
}
