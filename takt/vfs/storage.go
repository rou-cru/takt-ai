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

package vfs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/internal/flock"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"

	// modernc.org/sqlite registers the "sqlite" database/sql driver via init.
	_ "modernc.org/sqlite"
)

const (
	// stateDirectoryMode prevents group and other users from inspecting VFS state.
	stateDirectoryMode os.FileMode = 0700
	// stateFileMode prevents group and other users from reading the VFS database.
	stateFileMode os.FileMode = 0600
	// StateDBFile is the VFS database's name inside the private state directory.
	StateDBFile = "vfs.sqlite"
)

// MaxJournalPageSize bounds one journal page and aliases history's limit, so
// the VFS and its callers agree on the largest page.
const MaxJournalPageSize = history.MaxPageSize

type storedDelta struct {
	Files        map[string][]byte
	Bases        map[string]baseFile
	PendingBases map[string]baseFile `json:",omitempty"`
	Verdicts     map[AgentID]*VerificationVerdict
	Revision     uint64
}

type storedState struct {
	Maintenance  json.RawMessage `json:",omitempty"`
	JournalCount int
	Workspace    string
	Deltas       map[BindingKey]storedDelta
	Owners       map[string]BindingKey
	Bindings     map[BindingKey]Identity
	Calls        map[string]bool
	Recovery     *recoveryManifest
	Interrupted  map[string]interruptedEvidence `json:",omitempty"`
	Cycles       map[string]*cycleSnapshot
	ShellCalls   map[string]shellCall `json:",omitempty"`
}

// workspaceLockWait bounds how long Open waits for another process holding the
// workspace lock: long enough to queue behind any single harness command,
// short enough that a stuck holder surfaces as a retryable refusal.
var workspaceLockWait = 30 * time.Second

// ErrWorkspaceBusy is returned when another process held the workspace lock
// for longer than the bounded wait.
var ErrWorkspaceBusy = errors.New(texts.VFSWorkspaceBusy)

// Open opens durable staging under an advisory lock on the workspace directory,
// waiting a bounded time for another process holding it.
func Open(rootDir, stateDir string) (_ *FS, err error) {
	f, err := newFS(rootDir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, f.Close())
		}
	}()
	if err = f.lockWorkspace(); err != nil {
		return nil, err
	}
	if stateDir, err = resolveStateDir(stateDir, f.rootDir); err != nil {
		return nil, err
	}
	f.stateDir = stateDir
	if err = f.openStateDB(stateDir); err != nil {
		return nil, err
	}
	if err = f.loadState(); err != nil {
		return nil, err
	}
	return f, nil
}

// lockWorkspace canonicalizes the workspace root and takes the exclusive
// advisory lock, waiting workspaceLockWait for another holder to release it.
func (f *FS) lockWorkspace() (err error) {
	canonical, err := filepath.EvalSymlinks(f.rootDir)
	if err != nil {
		return err
	}
	f.rootDir = canonical
	if f.workspaceLock, err = f.root.Open(model.CurrentDir); err != nil {
		return err
	}
	return lockWithin(f.workspaceLock)
}

// lockWithin takes the exclusive advisory lock on held, waiting
// workspaceLockWait for another holder to release it.
func lockWithin(held *os.File) error {
	err := flock.Exclusive(context.Background(), held, workspaceLockWait)
	if errors.Is(err, flock.ErrTimeout) {
		seconds := strconv.FormatFloat(workspaceLockWait.Seconds(), 'f', -1, 64)
		return fmt.Errorf(texts.VFSLockHeldTooLongFmt, ErrWorkspaceBusy, seconds)
	}
	return err
}

// resolveStateDir resolves the private state directory and refuses one inside
// the workspace or readable by others, so VFS state never leaks into the
// repository or to another user.
func resolveStateDir(stateDir, workspace string) (string, error) {
	abs, err := filepath.Abs(stateDir)
	if err != nil {
		return model.Empty, err
	}
	// Resolve the existing ancestor before creating anything, so a state path
	// through a symlink into the workspace cannot mutate it during setup.
	ancestor, err := nearestExistingAncestor(abs)
	if err != nil {
		return model.Empty, err
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return model.Empty, err
	}
	suffix, err := filepath.Rel(ancestor, abs)
	if err != nil {
		return model.Empty, err
	}
	dir := filepath.Join(resolved, suffix)
	if err := ensureOutsideWorkspace(workspace, dir); err != nil {
		return model.Empty, err
	}
	if err = os.MkdirAll(dir, stateDirectoryMode); err != nil {
		return model.Empty, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return model.Empty, err
	}
	if info.Mode().Perm()&0077 != 0 {
		return model.Empty, fmt.Errorf(texts.VFSStateDirNotPrivate)
	}
	return dir, nil
}

func ensureOutsideWorkspace(workspace, dir string) error {
	if rel, err := filepath.Rel(workspace, dir); err == nil && (rel == model.CurrentDir || filepath.IsLocal(rel)) {
		return fmt.Errorf(texts.VFSStateDirInsideWorkspace)
	}
	return nil
}

func nearestExistingAncestor(p string) (string, error) {
	for {
		if _, err := os.Lstat(p); err == nil {
			return p, nil
		}
		parent := filepath.Dir(p)
		if parent == p {
			return model.Empty, ErrInvalidPath
		}
		p = parent
	}
}

// SQLite driver, DSN scheme and statements of the VFS store.
const (
	selectStateSQL   = "SELECT data FROM state WHERE id=1"
	selectJournalSQL = "SELECT data FROM journal ORDER BY seq"
	upsertStateSQL   = "INSERT INTO state(id,data) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data"
	insertJournalSQL = "INSERT INTO journal(seq,data) VALUES(?,?)"
)

// busy_timeout comes first so a write waits, bounded, for another process's
// reader to release the file instead of failing the store.
const stateSchema = `PRAGMA ` + model.StateStoreBusyPragma + `; PRAGMA journal_mode=DELETE; PRAGMA synchronous=EXTRA;
 CREATE TABLE IF NOT EXISTS state (id INTEGER PRIMARY KEY CHECK(id=1), data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS journal (seq INTEGER PRIMARY KEY, data BLOB NOT NULL);
 CREATE TRIGGER IF NOT EXISTS journal_no_update BEFORE UPDATE ON journal BEGIN SELECT RAISE(ABORT,'append-only journal'); END;
 CREATE TRIGGER IF NOT EXISTS journal_no_delete BEFORE DELETE ON journal BEGIN SELECT RAISE(ABORT,'append-only journal'); END;`

// openStateDB opens the private SQLite store on one connection with the
// schema installed, so every writer serializes on the same handle.
func (f *FS) openStateDB(stateDir string) (err error) {
	dbPath := filepath.Join(stateDir, StateDBFile)
	if err = ensurePrivateFile(dbPath); err != nil {
		return err
	}
	if f.db, err = sql.Open(model.SQLiteDriver, (&url.URL{Scheme: model.SQLiteDSNScheme, Path: dbPath}).String()); err != nil {
		return err
	}
	f.db.SetMaxOpenConns(1)
	_, err = f.db.Exec(stateSchema)
	return err
}

// ensurePrivateFile creates path with mode 0600, or accepts an existing
// regular file that is not accessible to group or others.
func ensurePrivateFile(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, stateFileMode)
	if err == nil {
		return file.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return ErrInvalidPath
	}
	return nil
}

// loadState adopts the stored state and journal, refusing a store of another
// workspace, so a VFS never adopts state that describes different files.
func (f *FS) loadState() error {
	var data []byte
	err := f.db.QueryRow(selectStateSQL).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return f.persistLocked()
	}
	if err != nil {
		return err
	}
	var s storedState
	if err = json.Unmarshal(data, &s); err != nil {
		return err
	}
	if s.Workspace != f.rootDir {
		return fmt.Errorf(texts.VFSStoreOtherWorkspace)
	}
	f.staged = make(map[BindingKey]*agentDelta)
	for key, d := range s.Deltas {
		f.staged[key] = &agentDelta{files: d.Files, bases: d.Bases, pendingBases: d.PendingBases, verdicts: d.Verdicts, revision: d.Revision}
	}
	f.owners = s.Owners
	f.bindings = s.Bindings
	f.maintenance = s.Maintenance
	f.shellCalls = s.ShellCalls
	if f.shellCalls == nil {
		f.shellCalls = make(map[string]shellCall)
	}
	f.calls = s.Calls
	f.recovery = s.Recovery
	f.interrupted = s.Interrupted
	if f.interrupted == nil {
		f.interrupted = make(map[string]interruptedEvidence)
	}
	f.cycles = s.Cycles
	if err = f.replayJournal(s.JournalCount); err != nil {
		return err
	}
	f.persisted = len(f.journal)
	return nil
}

// replayJournal reads the append-only journal.
func (f *FS) replayJournal(count int) (err error) {
	rows, err := f.db.Query(selectJournalSQL)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var e JournalEntry
		if err = json.Unmarshal(raw, &e); err != nil {
			return err
		}
		if e.Seq != len(f.journal) {
			return fmt.Errorf(texts.VFSJournalSequenceCorrupt)
		}
		f.journal = append(f.journal, e)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	// A negative count is a read-only reader, which has no recorded count to check.
	if count >= 0 && len(f.journal) != count {
		return fmt.Errorf(texts.VFSJournalIncomplete)
	}
	return nil
}

func (f *FS) persistLocked() (err error) {
	s := storedState{JournalCount: len(f.journal), Workspace: f.rootDir, Deltas: make(map[BindingKey]storedDelta), Owners: f.owners, Bindings: f.bindings, Calls: f.calls, Recovery: f.recovery, Interrupted: f.interrupted, Cycles: f.cycles, ShellCalls: f.shellCalls, Maintenance: f.maintenance}
	for key, d := range f.staged {
		s.Deltas[key] = storedDelta{Files: d.files, Bases: d.bases, PendingBases: d.pendingBases, Verdicts: d.verdicts, Revision: d.revision}
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tx, err := f.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	if _, err = tx.Exec(upsertStateSQL, data); err != nil {
		return err
	}
	for _, e := range f.journal[f.persisted:] {
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(insertJournalSQL, e.Seq, raw); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (f *FS) readyLocked() error {
	if f.fault != nil {
		return fmt.Errorf(texts.ErrorWrapFmt, ErrStoreFailed, f.fault)
	}
	if f.recovery != nil {
		return ErrRecoveryRequired
	}
	return nil
}

func (f *FS) finishLocked(result *error) {
	if f.fault != nil {
		*result = errors.Join(*result, ErrStoreFailed)
		return
	}
	if err := f.persistLocked(); err != nil {
		f.fault = err
		*result = errors.Join(*result, ErrStoreFailed, err)
		return
	}
	if f.journalHandler != nil {
		for _, e := range f.journal[f.persisted:] {
			f.journalHandler(e)
		}
	}
	if f.collisionHandler != nil {
		for _, e := range f.collisions {
			f.collisionHandler(e)
		}
	}
	f.persisted = len(f.journal)
	f.collisions = nil
}

// Close releases all handles. It never discards staged state or recovery data.
func (f *FS) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var err error
	if f.db != nil {
		err = errors.Join(err, f.db.Close())
		f.db = nil
	}
	if f.workspaceLock != nil {
		err = errors.Join(err, f.workspaceLock.Close())
		f.workspaceLock = nil
	}
	if f.root != nil {
		err = errors.Join(err, f.root.Close())
		f.root = nil
	}
	f.fault = os.ErrClosed
	return err
}

// JournalPage returns bounded, content-free entries from the persisted
// prefix, so a caller reads a consistent slice without seeing entries this
// process has not committed.
func (f *FS) JournalPage(sessionID, unitID string, after, limit int) []JournalEntry {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return journalPage(f.journal[:f.persisted], sessionID, unitID, after, limit)
}

// journalPage is the one definition of what a page holds; entries are ordered
// by Seq, so a page starts past after without rescanning and every caller
// filters identically.
func journalPage(entries []JournalEntry, sessionID, unitID string, after, limit int) []JournalEntry {
	limit = max(1, min(limit, MaxJournalPageSize))
	result := make([]JournalEntry, 0, limit)
	// Seq increases along the journal, so the page starts past after without
	// rescanning the entries before it.
	start := sort.Search(len(entries), func(i int) bool { return entries[i].Seq > after })
	for _, e := range entries[start:] {
		if e.Seq > after && (sessionID == model.Empty || e.SessionID == sessionID) && (unitID == model.Empty || e.WorkUnitID == unitID) {
			result = append(result, e)
			if len(result) == limit {
				break
			}
		}
	}
	return result
}

// ReadJournal pages the recorded journal read-only, without taking the
// workspace lock or creating a store, so a reader never blocks or writes. An
// absent store has no entries; a malformed existing journal is an error.
func ReadJournal(stateDir, sessionID, unitID string, after, limit int) (_ []JournalEntry, err error) {
	path, err := filepath.Abs(filepath.Join(stateDir, StateDBFile))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return []JournalEntry{}, nil
	} else if err != nil {
		return nil, err
	}
	db, err := sql.Open(model.SQLiteDriver, model.ReadOnlyStoreDSN(path))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	f := &FS{db: db}
	if err = f.replayJournal(-1); err != nil {
		return nil, err
	}
	return journalPage(f.journal, sessionID, unitID, after, limit), nil
}
