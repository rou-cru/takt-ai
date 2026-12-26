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

package gc

import (
	"fmt"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// AcceptancePolicyRef names the rule closing a cycle, so every closure record
// names the policy that closed it.
const AcceptancePolicyRef = "gc.acceptance"

// ReasonAcceptanceRegression explains a cycle undone after it consolidated.
const ReasonAcceptanceRegression = "acceptance_regression"

// AcceptanceResult is how the closing checks stood; regress discards the
// cycle, so the value decides whether consolidated work stands.
type AcceptanceResult string

// Acceptance results are the closed set of closing outcomes, so a cycle either
// stands on passing checks or is undone on a regression.
const (
	// AcceptancePass means the checks held, so the cycle stands.
	AcceptancePass AcceptanceResult = "pass"
	// AcceptanceRegress means previously passing checks now fail.
	AcceptanceRegress AcceptanceResult = "regress"
)

// acceptanceResults is the closed set, in stable order for errors.
var acceptanceResults = []AcceptanceResult{AcceptancePass, AcceptanceRegress}

// ParseAcceptanceResult rejects anything outside the closed set, so a typo
// never reads as a passing cycle.
func ParseAcceptanceResult(value string) (AcceptanceResult, error) {
	for _, r := range acceptanceResults {
		if AcceptanceResult(value) == r {
			return r, nil
		}
	}
	return model.Empty, fmt.Errorf(texts.GCUnknownAcceptanceResultFmt, value, joinResults())
}

// joinResults renders the closed set for an error message.
func joinResults() string {
	names := make([]string, 0, len(acceptanceResults))
	for _, r := range acceptanceResults {
		names = append(names, string(r))
	}
	return strings.Join(names, model.ListSeparator)
}

// Closure is how a cycle ended once acceptance ran; Restored is populated
// only when regress discards the cycle, so a standing cycle never claims to
// have undone anything.
type Closure struct {
	CycleID string       `json:"cycle_id"`
	Mandate MandateClass `json:"mandate_class,omitempty"`
	// Result is how the closing checks stood.
	Result AcceptanceResult `json:"acceptance"`
	// Restored names the paths put back, empty when the cycle stands.
	Restored []string `json:"restored,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

// Discarded reports whether the cycle has to be undone in full.
func (c Closure) Discarded() bool { return c.Result == AcceptanceRegress }

// ControlRecord renders the end of a cycle for the control bus.
func (c Closure) ControlRecord(agent string) obs.ControlRecord {
	class, outcome := obs.ActionObserve, closureCompleted
	if c.Discarded() {
		class, outcome = obs.ActionEscalate, closureDiscarded
	}
	cond := fmt.Sprintf(texts.GCClosureRecordFmt, outcome, c.CycleID, c.Mandate, c.Result)
	if c.Reason != model.Empty {
		cond += texts.GCRecordReasonPrefix + c.Reason
	}
	if n := len(c.Restored); n > 0 {
		cond += fmt.Sprintf(texts.GCRecordRestoredFmt, n)
	}
	return obs.ControlRecord{ActionClass: class, TriggeringCondition: cond, PolicyRef: AcceptancePolicyRef, ActingAgent: agent}
}
