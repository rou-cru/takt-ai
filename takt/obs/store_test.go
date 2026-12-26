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

package obs_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"

	// modernc.org/sqlite registers the "sqlite" database/sql driver via init.
	_ "modernc.org/sqlite"
)

func openStore(t *testing.T, ws string) *obs.Store {
	t.Helper()
	if os.Getenv(model.EnvStateDir) == "" {
		t.Setenv(model.EnvStateDir, t.TempDir())
	}
	s, err := obs.OpenStore(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// queryEvents reads one session's events back with raw SQL (id order, same
// semantics the store's write path is verified against).
func queryEvents(t *testing.T, workspace, sessionID string, afterID int64, limit int) []obs.StoredEvent {
	t.Helper()
	path, err := obs.StorePath(workspace)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	arg := limit
	if arg <= 0 {
		arg = -1
	}
	rows, err := db.Query(`SELECT id, written_at, wall_timestamp, source, acting_agent, event_class,
		work_unit_id, attempt_id, journal_entry_ref, attributes FROM events WHERE session_id=? AND id>? ORDER BY id LIMIT ?`,
		sessionID, afterID, arg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rows.Close(); err != nil {
			t.Errorf("close rows: %v", err)
		}
	})
	var out []obs.StoredEvent
	for rows.Next() {
		var (
			ev            obs.StoredEvent
			written, wall int64
			source, class string
			attrs         sql.NullString
		)
		e := &ev.Envelope
		if err := rows.Scan(&ev.ID, &written, &wall, &source, &e.Authority, &class,
			&e.Correlations.WorkUnitID, &e.Correlations.AttemptID, &e.Correlations.JournalEntryRef, &attrs); err != nil {
			t.Fatal(err)
		}
		ev.WrittenAt = time.Unix(0, written)
		if wall != 0 {
			e.WallTimestamp = time.Unix(0, wall)
		}
		e.Source, e.EventClass, e.Correlations.SessionID = obs.SourcePlane(source), obs.EventClass(class), sessionID
		if attrs.Valid {
			if err := json.Unmarshal([]byte(attrs.String), &e.Attributes); err != nil {
				t.Fatal(err)
			}
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStorePersistsAcrossReopenInIDOrder(t *testing.T) {
	ws := t.TempDir()
	s := openStore(t, ws)
	var want []obs.Envelope
	for _, unit := range []string{"a", "b", "c"} {
		e := newEnv(obs.PlaneVFS, "agent-a")
		e.Correlations = obs.CorrelationIDs{SessionID: "s1", WorkUnitID: unit, AttemptID: "2", JournalEntryRef: "j-" + unit}
		e.Attributes = map[string]any{"operation": "create"}
		if _, err := s.AppendEvent(e); err != nil {
			t.Fatal(err)
		}
		want = append(want, e)
	}
	// An invalid envelope must not be written.
	bad := newEnv(obs.PlaneVFS, "agent-a")
	bad.Correlations.SessionID = "s1"
	bad.Attributes = map[string]any{"content": "x"}
	if _, err := s.AppendEvent(bad); !errors.Is(err, obs.ErrContentForbidden) {
		t.Fatalf("err = %v; want ErrContentForbidden", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	got := queryEvents(t, ws, "s1", 0, 0)
	if len(got) != len(want) {
		t.Fatalf("read %d events; want %d", len(got), len(want))
	}
	for i, g := range got {
		w := want[i]
		if i > 0 && g.ID <= got[i-1].ID {
			t.Errorf("ids not increasing: %d then %d", got[i-1].ID, g.ID)
		}
		if g.Envelope.Correlations != w.Correlations || g.Envelope.Authority != w.Authority || g.Envelope.Source != w.Source ||
			g.Envelope.EventClass != w.EventClass ||
			!g.Envelope.WallTimestamp.Equal(w.WallTimestamp) || !reflect.DeepEqual(g.Envelope.Attributes, w.Attributes) {
			t.Errorf("event %d differs:\n got %+v\nwant %+v", i, g.Envelope, w)
		}
	}
	// Resume from an id, with a limit.
	page := queryEvents(t, ws, "s1", got[0].ID, 1)
	if len(page) != 1 || page[0].ID != got[1].ID {
		t.Fatalf("page = %+v", page)
	}
	// Other sessions are isolated.
	if other := queryEvents(t, ws, "s2", 0, 0); len(other) != 0 {
		t.Fatalf("session s2 saw %d events", len(other))
	}
	// The file lives in the external workspace state dir, never inside ws.
	p, err := obs.StorePath(ws)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != obs.StoreFileName {
		t.Errorf("StorePath = %q; want filename %q", p, obs.StoreFileName)
	}
	if rel, relErr := filepath.Rel(ws, p); relErr == nil && (rel == "." || filepath.IsLocal(rel)) {
		t.Errorf("StorePath = %q must reside outside workspace %q", p, ws)
	}
	if _, statErr := os.Stat(filepath.Join(ws, obs.StateDirName)); !os.IsNotExist(statErr) {
		t.Errorf("OpenStore created %s inside workspace: stat err = %v", obs.StateDirName, statErr)
	}
}

func TestStoreTwoOpensShareStream(t *testing.T) {
	ws := t.TempDir()
	first := openStore(t, ws)
	_ = openStore(t, ws) // a second handle shares the same stream
	e := newEnv(obs.PlaneVFS, "agent-a")
	e.Correlations.SessionID = "s1"
	if _, err := first.AppendEvent(e); err != nil {
		t.Fatal(err)
	}
	if got := queryEvents(t, ws, "s1", 0, 0); len(got) != 1 {
		t.Fatalf("second open saw %d events", len(got))
	}
}

// TestStoreEventsFilterAndRange checks the read API: filtering by class and
// bounding by id range (never wall time, per PR-MNT-9/PR-MNT-11).
func TestStoreEventsFilterAndRange(t *testing.T) {
	ws := t.TempDir()
	s := openStore(t, ws)

	mk := func(class obs.EventClass) obs.Envelope {
		e := newEnv(obs.PlaneVFS, "agent-a")
		e.EventClass = class
		e.Correlations.SessionID = "s1"
		return e
	}
	var ids []int64
	for _, class := range []obs.EventClass{obs.EventVFSDelta, obs.EventDispatch, obs.EventVFSDelta, obs.EventDispatch, obs.EventVFSDelta} {
		id, err := s.AppendEvent(mk(class))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	// Other sessions never leak into a count or a list.
	if _, err := s.AppendEvent(func() obs.Envelope { e := mk(obs.EventVFSDelta); e.Correlations.SessionID = "s2"; return e }()); err != nil {
		t.Fatal(err)
	}

	assertEventCount(t, s, eventCountCase{"s1", obs.EventVFSDelta, 0, 0, 3, "VFSDelta"})
	assertEventCount(t, s, eventCountCase{"s1", obs.EventDispatch, 0, 0, 2, "Dispatch"})
	assertEventCount(t, s, eventCountCase{"s1", "", 0, 0, 5, "any class"})
	// Bounded to a work-registered range (the first two ids only).
	assertEventCount(t, s, eventCountCase{"s1", "", 0, ids[1], 2, "bounded"})
	assertEventCount(t, s, eventCountCase{"s2", obs.EventVFSDelta, 0, 0, 1, "other session"})

	assertEventsAllOfClass(t, s, "s1", obs.EventVFSDelta, 3)
	if page, err := s.Events("s1", "", ids[0], 0, 1); err != nil || len(page) != 1 || page[0].ID != ids[1] {
		t.Fatalf("Events paged from %d limit 1 = %+v, %v", ids[0], page, err)
	}
}

// eventCountCase is one Events count assertion: the session and class filter,
// the bounded range, the expected count, and a label identifying which case
// regressed on failure.
type eventCountCase struct {
	Session string
	Class   obs.EventClass
	From    int64
	To      int64
	Want    int64
	Label   string
}

// assertEventCount checks s.Events(c.Session, c.Class, c.From, c.To) returns
// c.Want rows, failing with c.Label identifying which case regressed.
func assertEventCount(t *testing.T, s *obs.Store, c eventCountCase) {
	t.Helper()
	if got, err := s.Events(c.Session, c.Class, c.From, c.To, 0); err != nil || int64(len(got)) != c.Want {
		t.Fatalf("Events %s = %d, %v; want %d, nil", c.Label, len(got), err, c.Want)
	}
}

// assertEventsAllOfClass checks s.Events returns exactly want rows for
// session and class, and that every returned row is actually that class.
func assertEventsAllOfClass(t *testing.T, s *obs.Store, session string, class obs.EventClass, want int) {
	t.Helper()
	got, err := s.Events(session, class, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != want {
		t.Fatalf("Events %s returned %d rows; want %d", class, len(got), want)
	}
	for _, e := range got {
		if e.Envelope.EventClass != class {
			t.Errorf("Events leaked class %q", e.Envelope.EventClass)
		}
	}
}

func TestNewClassesRejectAttributesOutsideAllowlist(t *testing.T) {
	for _, class := range []obs.EventClass{obs.EventDispatch, obs.EventUnitLifecycle, obs.EventToolActivity,
		obs.EventGCFindingUnapplied, obs.EventProblemRate} {
		e := obs.NewEnvelope(obs.PlaneOrchestration, "agent-a")
		e.EventClass = class
		e.Attributes = map[string]any{"note": "free text"}
		if err := e.Validate(); err == nil {
			t.Errorf("%s accepted an unlisted attribute", class)
		}
		e.Attributes = map[string]any{"count": map[string]any{"nested": "x"}}
		if err := e.Validate(); err == nil {
			t.Errorf("%s accepted a nested value", class)
		}
	}
	e := obs.NewEnvelope(obs.PlanePlatform, "agent-a")
	e.EventClass = obs.EventToolActivity
	e.Attributes = map[string]any{"tool": "edit", "duration_ms": 12, "call_id": "call-7"}
	if err := e.Validate(); err != nil {
		t.Errorf("listed attributes, with the identity of the tool execution, rejected: %v", err)
	}
}

// Head is where the bus stands across every session: zero while it holds nothing,
// then the latest event's id, so a position taken at Head lies before whatever is
// recorded next.
func TestHeadIsTheLatestEventAcrossSessions(t *testing.T) {
	store := openStore(t, t.TempDir())
	if head, err := store.Head(); err != nil || head != 0 {
		t.Fatalf("Head() of an empty store = %d, %v; want 0", head, err)
	}
	var last int64
	for _, session := range []string{"s1", "s2", "s1"} {
		e := obs.NewEnvelope(obs.PlanePlatform, "agent-a")
		e.EventClass, e.Correlations.SessionID = obs.EventToolActivity, session
		id, err := store.AppendEvent(e)
		if err != nil {
			t.Fatal(err)
		}
		last = id
	}
	if head, err := store.Head(); err != nil || head != last {
		t.Fatalf("Head() = %d, %v; want the latest event %d", head, err, last)
	}
}

func TestEnvelopeContractCoversLivenessCallIDAndProblemRate(t *testing.T) {
	valid := func(class obs.EventClass, attrs map[string]any) error {
		e := obs.NewEnvelope(obs.PlanePlatform, "agent-a")
		e.EventClass = class
		e.Attributes = attrs
		return e.Validate()
	}
	for _, state := range []string{obs.StreamEOF, obs.StreamInactive, obs.StreamDisconnected, obs.StreamClosed} {
		if err := valid(obs.EventStreamLiveness, map[string]any{"stream": "child-session-1", "state": state}); err != nil {
			t.Errorf("state %q rejected: %v", state, err)
		}
	}
	for name, attrs := range map[string]map[string]any{
		"unknown state":     {"stream": "child-session-1", "state": "hung"},
		"missing state":     {"stream": "child-session-1"},
		"missing stream":    {"state": obs.StreamEOF},
		"unlisted":          {"stream": "child-session-1", "state": obs.StreamEOF, "reason": "x"},
		"non-string stream": {"stream": 1, "state": obs.StreamEOF},
	} {
		if err := valid(obs.EventStreamLiveness, attrs); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := valid(obs.EventProblemRate, map[string]any{"signal": "cycle_reedit", "count": int64(2), "denominator": int64(8), "rate": 0.25}); err != nil {
		t.Errorf("problem rate with count, denominator and rate rejected: %v", err)
	}
	if err := valid(obs.EventProblemRate, map[string]any{"signal": "cycle_reedit", "count": 2, "window_seconds": 60, "rate": 0.25}); err == nil {
		t.Error("a time window was accepted as a problem rate attribute")
	}
}

func TestPublishRecordsNeitherEventNorWatchWhenOneFails(t *testing.T) {
	ws := t.TempDir()
	store := openStore(t, ws)
	path, err := obs.StorePath(ws)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_watch BEFORE INSERT ON control_actions BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	bus := obs.NewBus("session-1")
	bus.AttachStore(store)
	env := obs.NewEnvelope(obs.PlaneVFS, "agent-a")
	env.EventClass = obs.EventVFSDelta
	env.Correlations = obs.CorrelationIDs{SessionID: "session-1"}
	if err := bus.Publish(env); err == nil {
		t.Fatal("Publish() error = nil, want the injected watch failure")
	}
	if events := queryEvents(t, ws, "session-1", 0, 0); len(events) != 0 {
		t.Fatalf("events = %d, want 0 after the watch failed", len(events))
	}
}
