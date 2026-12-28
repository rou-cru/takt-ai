package gc

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/rou-cru/takt-ai/takt/texts"
)

// Default execution timeouts used when gc.json omits them, so a hung check,
// analyzer or version probe is stopped instead of stalling a cycle.
const (
	// DefaultCheckTimeout bounds one acceptance check command.
	DefaultCheckTimeout = 15 * time.Minute
	// DefaultAnalyzerTimeout bounds one analyzer run.
	DefaultAnalyzerTimeout = 10 * time.Minute
	// DefaultVersionTimeout bounds one tool-version probe.
	DefaultVersionTimeout = 30 * time.Second
	// DefaultASTTimeout bounds one AST extraction pass.
	DefaultASTTimeout = 30 * time.Second
)

// Timeout is an execution time limit written in Go duration syntax (e.g.
// "20m"). Decoding accepts only positive durations, so a consumer never
// receives an invalid one; zero is an omitted field and takes the default.
type Timeout time.Duration

// UnmarshalJSON decodes and validates the duration where the configuration is acquired.
func (t *Timeout) UnmarshalJSON(b []byte) error {
	var value string
	if err := json.Unmarshal(b, &value); err != nil {
		return err
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return fmt.Errorf(texts.GCInvalidTimeoutFmt, value)
	}
	*t = Timeout(d)
	return nil
}

// MarshalJSON writes the duration back in Go syntax.
func (t Timeout) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(t).String())
}

// orDefault is the limit to apply: the configured one, or fallback when omitted.
func (t Timeout) orDefault(fallback time.Duration) time.Duration {
	if t == 0 {
		return fallback
	}
	return time.Duration(t)
}
