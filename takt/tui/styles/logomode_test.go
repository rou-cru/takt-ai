package styles_test

import (
	"os"
	"testing"

	"github.com/rou-cru/takt-ai/takt/tui/styles"
)

// logoModeEnv overrides the measurement.
const logoModeEnv = "TAKT_LOGO"

// The override wins over measuring, and a terminal-less run never probes.
func TestProbeLogoModeOverrideAndNonTerminal(t *testing.T) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = devNull.Close() })

	t.Setenv(logoModeEnv, "image")
	if got := styles.ProbeLogoMode(devNull, devNull); got != styles.ModeImage {
		t.Errorf("ProbeLogoMode() with override = %q, want image", got)
	}
	t.Setenv(logoModeEnv, "bogus")
	if got := styles.ProbeLogoMode(devNull, devNull); got != styles.ModeQuadrants {
		t.Errorf("ProbeLogoMode() on a non-terminal = %q, want quadrants", got)
	}
}
