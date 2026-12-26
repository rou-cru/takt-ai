// Package memory is Takt's own memory store: a SQLite database owned by the memory service.
package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// StoreFile names the store inside the memory directory, so every command
// finds it at the same path.
const StoreFile = "memory.db"

// storeFileMode keeps the store private to the local user.
const storeFileMode = 0o600

// sqliteResultMask strips the extended bits from a SQLite result code, so a
// busy or corruption check matches the primary code whatever extended code is
// set.
const sqliteResultMask = 0xff

var (
	// ErrNoStore reports that the memory directory holds no store file.
	ErrNoStore = errors.New(texts.MemoryNoStore)
	// ErrStoreExists reports that a store file already exists; init never replaces one.
	ErrStoreExists = errors.New(texts.MemoryStoreExists)
	// ErrCorrupt reports a store that fails its integrity check; the file is left unchanged.
	ErrCorrupt = errors.New(texts.MemoryCorrupt)
	// ErrBusy reports a write that could not take the write lock in time; it had no effect and can be retried.
	ErrBusy = errors.New(texts.MemoryBusy)
)

// Store is an open memory store: one writer connection serializes every write
// transaction, and a reader pool answers queries, so reads never wait on the
// write lock and writes never interleave.
type Store struct {
	writer *sql.DB
	reader *sql.DB
}

func storePath(dir string) string { return filepath.Join(dir, StoreFile) }

func dsn(path string, query url.Values) string {
	u := url.URL{Scheme: model.SQLiteDSNScheme, OmitHost: true, Path: path, RawQuery: query.Encode()}
	return u.String()
}

// openWriter opens the single writer connection in WAL mode; write transactions take the lock up front.
func openWriter(path string) (*sql.DB, error) {
	q := url.Values{}
	q.Add(dsnPragma, model.StateStoreBusyPragma)
	q.Add(dsnPragma, dsnJournalWAL)
	q.Set(dsnTxLock, dsnTxLockImmediate)
	db, err := sql.Open(model.SQLiteDriver, dsn(path, q))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func openReader(path string) (*sql.DB, error) {
	db, err := sql.Open(model.SQLiteDriver, model.ReadOnlyStoreDSN(path))
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// mapBusy turns SQLite's busy code into ErrBusy, so the caller knows the
// write had no effect and can retry it.
func mapBusy(err error) error {
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code()&sqliteResultMask == sqlite3.SQLITE_BUSY {
		return fmt.Errorf(texts.ErrorWrapFmt, ErrBusy, err)
	}
	return err
}

// write runs fn in a write transaction on the single writer connection. A busy lock fails as ErrBusy; any error rolls back.
func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	return writeTx(ctx, s.writer, fn)
}

func writeTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return mapBusy(err)
	}
	if err := fn(tx); err != nil {
		return mapBusy(errors.Join(err, tx.Rollback()))
	}
	return mapBusy(tx.Commit())
}

// asCorrupt reports the SQLite corruption codes as ErrCorrupt. Every other failure,
// such as a denied permission, an I/O error or a held lock, is not corruption: it
// passes through unchanged, so only a damaged store tells the user to restore a backup.
func asCorrupt(err error) error {
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() & sqliteResultMask {
		case sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_NOTADB:
			return fmt.Errorf(texts.ErrorWrapFmt, ErrCorrupt, err)
		}
	}
	return mapBusy(err)
}

// verify checks the store read-only, so a refused file is never modified.
func verify(path string) (err error) {
	db, err := openReader(path)
	if err != nil {
		return asCorrupt(err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	rows, err := db.Query(model.SQLiteQuickCheck)
	if err != nil {
		return asCorrupt(err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return asCorrupt(err)
		}
		if line != model.SQLiteQuickCheckOK {
			problems = append(problems, line)
		}
	}
	if err := rows.Err(); err != nil {
		return asCorrupt(err)
	}
	if len(problems) > 0 {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrCorrupt, strings.Join(problems, texts.ProblemListSep))
	}
	// An empty or foreign database passes the integrity check but holds no store.
	var table string
	err = db.QueryRow(sqlEntriesTable).Scan(&table)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf(texts.MemoryNoEntriesTableFmt, ErrCorrupt)
	}
	return asCorrupt(err)
}

// Open opens the existing store in the existing memory directory dir. It never creates the
// directory or the store: it returns ErrNoStore when there is no store file and ErrCorrupt
// when the integrity check fails, leaving the file unchanged.
func Open(dir string) (*Store, error) {
	path := storePath(dir)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoStore
		}
		return nil, err
	}
	if err := verify(path); err != nil {
		return nil, err
	}
	writer, err := openWriter(path)
	if err != nil {
		return nil, mapBusy(err)
	}
	reader, err := openReader(path)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	return &Store{writer: writer, reader: reader}, nil
}

// Init creates the store in the existing memory directory dir. It returns ErrStoreExists
// when a store file is already there and never replaces it.
func Init(dir string) error {
	path := storePath(dir)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, storeFileMode)
	if errors.Is(err, os.ErrExist) {
		return ErrStoreExists
	}
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	if err := initSchema(path); err != nil {
		for _, suffix := range []string{model.Empty, walSuffix, shmSuffix} {
			// The sidecar files exist only while the database was open.
			if rerr := os.Remove(path + suffix); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				err = errors.Join(err, rerr)
			}
		}
		return err
	}
	return nil
}

func initSchema(path string) (err error) {
	db, err := openWriter(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return writeTx(context.Background(), db, func(tx *sql.Tx) error {
		return applySchema(context.Background(), tx)
	})
}

// Backup writes a consistent copy of the store to path, which must be absolute
// and not yet exist, and returns its size. The copy stays as private as the
// store: the file is created exclusively with storeFileMode.
func (s *Store) Backup(ctx context.Context, path string) (string, int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, storeFileMode)
	if err != nil {
		return model.Empty, 0, err
	}
	if err := f.Close(); err != nil {
		return model.Empty, 0, errors.Join(err, os.Remove(path))
	}
	if _, err := s.reader.ExecContext(ctx, sqlBackup, path); err != nil {
		return model.Empty, 0, errors.Join(err, os.Remove(path))
	}
	info, err := os.Stat(path)
	if err != nil {
		return model.Empty, 0, err
	}
	return path, info.Size(), nil
}

// Close releases the writer and reader connections, reporting both failures
// together so one close never hides the other.
func (s *Store) Close() error {
	return errors.Join(s.reader.Close(), s.writer.Close())
}
