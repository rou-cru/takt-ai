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

package setup

import "github.com/rou-cru/takt-ai/takt/texts"

// Reason says why a managed or preserved file differs from what Takt deployed.
type Reason string

// The closed set of conflict and preservation reasons.
const (
	// ReasonPreExisting: unmanaged content Takt would overwrite, or a user file Takt never owned.
	ReasonPreExisting Reason = "pre-existing"
	// ReasonUserEdited: a managed file whose content changed after installation.
	ReasonUserEdited Reason = "user-edited"
	// ReasonMissing: a managed file deleted after installation.
	ReasonMissing Reason = "missing"
	// ReasonTaktAdditions: a user-edited file that still holds settings Takt added.
	ReasonTaktAdditions Reason = "takt-additions"
	// ReasonUserContent: a JSON config left with only the user's settings.
	ReasonUserContent Reason = "user-content"
)

// Label maps the reason to one display label, severity, and explanation.
// CLI and TUI render from here so drift reasons always read the same.
func (r Reason) Label() (label, severity, explanation string) {
	switch r {
	case ReasonMissing:
		return texts.DriftLabelMissing, texts.DriftSeverityDanger, texts.DriftExplanationMissing
	case ReasonTaktAdditions:
		return texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationTaktAdditions
	case ReasonUserEdited:
		return texts.DriftLabelModified, texts.DriftSeverityWarning, texts.DriftExplanationUserEdited
	case ReasonUserContent:
		return texts.DriftLabelUserContent, texts.DriftSeverityInfo, texts.ReasonUserContent
	case ReasonPreExisting:
		fallthrough
	default:
		return texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting
	}
}
