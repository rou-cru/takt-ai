package gc

import "testing"

// TestParseTriggerPolicy rejects broken policy data. It stays internal:
// LoadTriggerPolicy only parses the embedded YAML, so malformed input is
// reachable solely through the unexported parser.
func TestParseTriggerPolicy(t *testing.T) {
	for name, y := range map[string]string{
		"zero param":  "cadence: {units_per_cycle: 0, mutations_per_cycle: 1, max_deferrals: 1}",
		"unknown key": "cadence: {units_per_cycle: 1, mutations_per_cycle: 1, max_deferrals: 1, error_rate: 1}",
	} {
		if _, err := parseTriggerPolicy([]byte(y)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
