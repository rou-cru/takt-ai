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

package obs

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	// modernc.org/sqlite registers the "sqlite" database/sql driver via init.
	_ "modernc.org/sqlite"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Telemetry modes keep the event database owner-only.
const (
	// PrivateTelemetryDirectoryMode protects the workspace telemetry directory.
	PrivateTelemetryDirectoryMode os.FileMode = 0o700
	// PrivateTelemetryFileMode protects the workspace telemetry database.
	PrivateTelemetryFileMode os.FileMode = 0o600
)

// StateDirName names Takt's state directory. The event store is never inside the workspace:
// like the execution history, it lives under <state>/workspaces/<hash>/.
const StateDirName = model.StateDirName

// StoreFileName is the single event database, so every session and process of a workspace shares one stream.
const StoreFileName = model.EventStoreFileName

const storeSchema = `
PRAGMA ` + model.StateStoreBusyPragma + `;
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL,
  written_at INTEGER NOT NULL,
  wall_timestamp INTEGER NOT NULL,
  source TEXT NOT NULL,
  acting_agent TEXT NOT NULL,
  event_class TEXT NOT NULL,
  work_unit_id TEXT NOT NULL,
  attempt_id TEXT NOT NULL,
  journal_entry_ref TEXT NOT NULL,
  attributes TEXT
);
CREATE INDEX IF NOT EXISTS events_session ON events(session_id, id);
CREATE TABLE IF NOT EXISTS control_actions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL,
  written_at INTEGER NOT NULL,
  action_class TEXT NOT NULL,
  triggering_condition TEXT NOT NULL,
  policy_ref TEXT NOT NULL,
  acting_agent TEXT NOT NULL,
  work_unit_id TEXT NOT NULL,
  attempt_id TEXT NOT NULL,
  journal_entry_ref TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS control_actions_session ON control_actions(session_id, id);`

// Store persists events and control actions in one workspace-local SQLite file so
// separate process invocations share a single stream. Row id is the order.
type Store struct {
	db *sql.DB
}

// StoredEvent is one persisted event with its row id and write time, so readers can resume by id.
type StoredEvent struct {
	ID        int64
	WrittenAt time.Time
	Envelope  Envelope
}

// StoredAction is one persisted control action with its row id and write time.
type StoredAction struct {
	ID        int64
	WrittenAt time.Time
	Record    ControlRecord
}

// StorePath returns where a workspace keeps its event database, outside the
// workspace tree, the only location the store ever uses.
func StorePath(workspace string) (string, error) {
	root, err := model.WorkspaceStateRoot(workspace)
	if err != nil {
		return model.Empty, err
	}
	return filepath.Join(root, StoreFileName), nil
}

// ErrUnsafeStore reports a telemetry path that is not a private regular file in
// a real state directory, such as a symlink planted in the workspace.
var ErrUnsafeStore = errors.New(texts.ObsUnsafeStore)

// ensurePrivateStore creates the database owner-only (modernc would create it
// 0644), or accepts an existing one only when it is a private regular file in
// a real directory: the workspace is lower-trust input, so a symlinked state
// directory or database must not redirect writes outside it.
func ensurePrivateStore(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, PrivateTelemetryDirectoryMode); err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err != nil {
		return err
	} else if !info.IsDir() {
		return fmt.Errorf(texts.ObsUnsafeNotDirFmt, ErrUnsafeStore, dir)
	} else if info.Mode().Perm()&0o022 != 0 {
		// Another user could unlink the database or its journal from a shared directory.
		return fmt.Errorf(texts.ObsUnsafeWritableFmt, ErrUnsafeStore, dir)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, PrivateTelemetryFileMode)
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&otherAccessBits != 0 {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrUnsafeStore, path)
	}
	return nil
}

// OpenStore opens (creating if absent) the workspace event database in WAL mode with a busy timeout, so
// concurrent invocations wait for each other instead of failing.
func OpenStore(workspace string) (*Store, error) {
	path, err := StorePath(workspace)
	if err != nil {
		return nil, err
	}
	if err = ensurePrivateStore(path); err != nil {
		return nil, err
	}
	db, err := sql.Open(model.SQLiteDriver, (&url.URL{Scheme: model.SQLiteDSNScheme, Path: path}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// busy_timeout first so the WAL switch itself waits when another invocation holds the file.
	if _, err = db.Exec(storeSchema); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Store{db: db}, nil
}

// Close releases the database handle.
func (s *Store) Close() error { return s.db.Close() }

// AppendEvent validates then writes one event under its own session and returns its id; row id is the order.
func (s *Store) AppendEvent(e Envelope) (int64, error) {
	if err := e.Validate(); err != nil {
		return 0, err
	}
	return insertEvent(s.db.Exec, e)
}

// appendObserved writes an event Publish validated and its watch record in one
// transaction, so neither lands without the other.
func (s *Store) appendObserved(e Envelope, watch ControlRecord) (err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	if _, err = insertEvent(tx.Exec, e); err != nil {
		return err
	}
	if _, err = insertAction(tx.Exec, watch); err != nil {
		return err
	}
	return tx.Commit()
}

func insertEvent(exec func(string, ...any) (sql.Result, error), e Envelope) (int64, error) {
	if e.Correlations.SessionID == model.Empty {
		return 0, errors.New(texts.ObsEventSessionRequired)
	}
	var attrs any
	if len(e.Attributes) > 0 {
		b, err := json.Marshal(e.Attributes)
		if err != nil {
			return 0, err
		}
		attrs = string(b)
	}
	var wall int64
	if !e.WallTimestamp.IsZero() {
		wall = e.WallTimestamp.UnixNano()
	}
	res, err := exec(sqlInsertEvent,
		e.Correlations.SessionID, time.Now().UnixNano(), wall, string(e.Source), e.Authority,
		string(e.EventClass), e.Correlations.WorkUnitID, e.Correlations.AttemptID, e.Correlations.JournalEntryRef, attrs)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// eventRowColumns lists the columns Events scans, in the order scanEventRow
// expects them.
const eventRowColumns = `id, written_at, wall_timestamp, source, acting_agent, event_class,
	work_unit_id, attempt_id, journal_entry_ref, attributes`

// Events returns up to limit persisted events for sessionID with id in
// (afterID, beforeID], in AppendEvent's id order — registration order, never
// wall-clock time (PR-MNT-9/PR-MNT-11). class filters to one EventClass, the
// zero value matching all; beforeID or limit of 0 means unbounded.
func (s *Store) Events(sessionID string, class EventClass, afterID, beforeID int64, limit int) (out []StoredEvent, err error) {
	query := sqlSelectEvents
	args := []any{sessionID, afterID}
	if beforeID > 0 {
		query += sqlAndBeforeID
		args = append(args, beforeID)
	}
	if class != model.Empty {
		query += sqlAndEventClass
		args = append(args, string(class))
	}
	query += sqlOrderByIDLimit
	if limit <= 0 {
		limit = -1
	}
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		ev, err := scanEventRow(rows, sessionID)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Head is the id of the latest persisted event across all sessions; zero when
// there is none, so every recorded event lies after it.
func (s *Store) Head() (head int64, err error) {
	err = s.db.QueryRow(sqlHead).Scan(&head)
	return head, err
}

// scanEventRow decodes one row shaped like eventRowColumns into a StoredEvent.
func scanEventRow(rows *sql.Rows, sessionID string) (StoredEvent, error) {
	var (
		ev            StoredEvent
		written, wall int64
		source, class string
		attrs         sql.NullString
	)
	e := &ev.Envelope
	if err := rows.Scan(&ev.ID, &written, &wall, &source, &e.Authority, &class,
		&e.Correlations.WorkUnitID, &e.Correlations.AttemptID, &e.Correlations.JournalEntryRef, &attrs); err != nil {
		return StoredEvent{}, err
	}
	ev.WrittenAt = time.Unix(0, written)
	if wall != 0 {
		e.WallTimestamp = time.Unix(0, wall)
	}
	e.Source, e.EventClass, e.Correlations.SessionID = SourcePlane(source), EventClass(class), sessionID
	if attrs.Valid {
		if err := json.Unmarshal([]byte(attrs.String), &e.Attributes); err != nil {
			return StoredEvent{}, err
		}
	}
	return ev, nil
}

// AppendAction validates then writes one control action and returns its id.
func (s *Store) AppendAction(r ControlRecord) (int64, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	return insertAction(s.db.Exec, r)
}

func insertAction(exec func(string, ...any) (sql.Result, error), r ControlRecord) (int64, error) {
	if r.Correlations.SessionID == model.Empty {
		return 0, errors.New(texts.ObsActionSessionRequired)
	}
	res, err := exec(sqlInsertAction,
		r.Correlations.SessionID, time.Now().UnixNano(), string(r.ActionClass), r.TriggeringCondition, r.PolicyRef,
		r.ActingAgent, r.Correlations.WorkUnitID, r.Correlations.AttemptID, r.Correlations.JournalEntryRef)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
