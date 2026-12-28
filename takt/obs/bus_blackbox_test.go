package obs_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
)

func TestBusAttachStorePersistsPublishedEvents(t *testing.T) {
	t.Setenv(model.EnvStateDir, t.TempDir())
	store, err := obs.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	bus := obs.NewBus("session-1")
	bus.AttachStore(store)

	env := obs.NewEnvelope(obs.PlaneVFS, "agent-a")
	env.EventClass = obs.EventVFSDelta
	env.Correlations = obs.CorrelationIDs{SessionID: "session-1", WorkUnitID: "wu-1"}
	if err := bus.Publish(env); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}

	events, err := store.Events("session-1", obs.EventVFSDelta, 0, 0, 0)
	if err != nil {
		t.Fatalf("store.Events() error = %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("store.Events() = %d, want 1 persisted event", len(events))
	}
}

func TestBusDegradeRecordsLivenessEventVisibleInHealth(t *testing.T) {
	t.Setenv(model.EnvStateDir, t.TempDir())
	ws := t.TempDir()
	store, err := obs.OpenStore(ws)
	if err != nil {
		t.Fatalf("OpenStore() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bus := obs.NewBus("session-1")
	bus.AttachStore(store)

	if err := bus.Degrade(); err != nil {
		t.Fatalf("Degrade() error = %v", err)
	}

	events, err := store.Events("session-1", obs.EventStreamLiveness, 0, 0, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("liveness events = %d, err = %v, want 1", len(events), err)
	}
	if got := events[0].Envelope.Attributes; got["stream"] != obs.ControlBusStream || got["state"] != obs.StreamDisconnected {
		t.Errorf("attributes = %v, want a disconnected %s stream", got, obs.ControlBusStream)
	}
	health, err := obs.InspectStore(ws)
	if err != nil {
		t.Fatalf("InspectStore() error = %v", err)
	}
	if health.Degradations != 1 {
		t.Errorf("Degradations = %d, want 1", health.Degradations)
	}
}

func TestBusDegradeFailsWhenLivenessEventCannotBeRecorded(t *testing.T) {
	t.Setenv(model.EnvStateDir, t.TempDir())
	store, err := obs.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore() error = %v", err)
	}
	bus := obs.NewBus("session-1")
	bus.AttachStore(store)
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := bus.Degrade(); err == nil {
		t.Fatal("Degrade() error = nil on a closed store, want the failure")
	}
}

func TestBusDegradeFailsWithoutAStore(t *testing.T) {
	if err := obs.NewBus("session-1").Degrade(); err == nil {
		t.Fatal("Degrade() error = nil without a store, want the failure")
	}
}
