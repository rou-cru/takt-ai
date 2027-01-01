package dispatch_test

import (
	"maps"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
)

// controlBus is the control bus of a workspace the tests record tool executions
// on, as the plugin's tool_activity events do.
type controlBus struct {
	t         *testing.T
	workspace string
	store     *obs.Store
}

func newControlBus(t *testing.T) *controlBus {
	t.Helper()
	// The event store lives under the user's state root; a host test reaches
	// only a directory of its own.
	t.Setenv(model.EnvStateDir, t.TempDir())
	b := &controlBus{t: t, workspace: t.TempDir()}
	store, err := b.open()
	if err != nil {
		t.Fatalf("obs.OpenStore() error = %v", err)
	}
	b.store = store
	t.Cleanup(func() { _ = store.Close() })
	return b
}

// open is what Account is given to reach the bus; it hands out a handle of its
// own, which Account closes.
func (b *controlBus) open() (*obs.Store, error) { return obs.OpenStore(b.workspace) }

// toolCall records one tool execution of unit in session; an empty call omits
// the call identity, as an event of an older plugin does.
func (b *controlBus) toolCall(session, unit, call string) {
	b.t.Helper()
	b.toolCallWith(session, unit, call, nil)
}

// scriptCall records a script that ran inner calls, each recorded on its own.
func (b *controlBus) scriptCall(session, unit, call string, inner int) {
	b.t.Helper()
	b.toolCallWith(session, unit, call, map[string]any{"tool": "execute", "inner_calls": inner})
}

func (b *controlBus) toolCallWith(session, unit, call string, attributes map[string]any) {
	b.t.Helper()
	env := obs.NewEnvelope(obs.PlanePlatform, "dev")
	env.EventClass = obs.EventToolActivity
	env.Correlations = obs.CorrelationIDs{SessionID: session, WorkUnitID: unit}
	env.Attributes = map[string]any{"platform": "opencode", "tool": "read", "phase": "after"}
	if call != "" {
		env.Attributes["call_id"] = call
	}
	maps.Copy(env.Attributes, attributes)
	if _, err := b.store.AppendEvent(env); err != nil {
		b.t.Fatalf("AppendEvent() error = %v", err)
	}
}

func (b *controlBus) head() int64 {
	b.t.Helper()
	head, err := b.store.Head()
	if err != nil {
		b.t.Fatalf("Head() error = %v", err)
	}
	return head
}
