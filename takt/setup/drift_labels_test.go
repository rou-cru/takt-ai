package setup_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

func TestReasonLabel(t *testing.T) {
	tests := []struct {
		reason          setup.Reason
		wantLabel       string
		wantSeverity    string
		wantExplanation string
	}{
		{setup.ReasonMissing, texts.DriftLabelMissing, texts.DriftSeverityDanger, texts.DriftExplanationMissing},
		{setup.ReasonTaktAdditions, texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationTaktAdditions},
		{setup.ReasonUserEdited, texts.DriftLabelModified, texts.DriftSeverityWarning, texts.DriftExplanationUserEdited},
		{setup.ReasonUserContent, texts.DriftLabelUserContent, texts.DriftSeverityInfo, texts.ReasonUserContent},
		{"something-unknown", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting},
		{setup.ReasonPreExisting, texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting},
		{"", texts.DriftLabelPreExisting, texts.DriftSeverityWarning, texts.DriftExplanationPreExisting},
	}
	for _, tc := range tests {
		t.Run(string(tc.reason), func(t *testing.T) {
			label, severity, explanation := tc.reason.Label()
			if label != tc.wantLabel || severity != tc.wantSeverity || explanation != tc.wantExplanation {
				t.Errorf("Reason(%q).Label() = (%q, %q, %q), want (%q, %q, %q)",
					tc.reason, label, severity, explanation, tc.wantLabel, tc.wantSeverity, tc.wantExplanation)
			}
		})
	}
}
