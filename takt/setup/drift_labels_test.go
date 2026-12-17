package setup_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

func TestDriftLabel(t *testing.T) {
	tests := []struct {
		reason          string
		wantLabel       string
		wantSeverity    string
		wantExplanation string
	}{
		{"missing", texts.DriftLabelMissing, texts.DriftSeverityDanger, texts.DriftExplanationMissing},
		{"takt-additions", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationTaktAdditions},
		{"user-edited", texts.DriftLabelModified, texts.DriftSeverityWarning, texts.DriftExplanationUserEdited},
		{"user-content", texts.DriftLabelUserContent, texts.DriftSeverityInfo, texts.ReasonUserContent},
		{"something-unknown", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting},
		{"", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting},
	}
	for _, tc := range tests {
		t.Run(tc.reason, func(t *testing.T) {
			label, severity, explanation := setup.DriftLabel(tc.reason)
			if label != tc.wantLabel || severity != tc.wantSeverity || explanation != tc.wantExplanation {
				t.Errorf("DriftLabel(%q) = (%q, %q, %q), want (%q, %q, %q)",
					tc.reason, label, severity, explanation, tc.wantLabel, tc.wantSeverity, tc.wantExplanation)
			}
		})
	}
}
