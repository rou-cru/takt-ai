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

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/internal/flock"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// OperationRecordFilename marks a mutating operation in progress on disk.
// Written before the first change and removed on return; a leftover means the process ended mid-operation.
const OperationRecordFilename = ".takt-operation.json"

// OperationRecord describes the mutating operation that was in progress, so a
// leftover record can tell the user what stopped and which build ran it.
type OperationRecord struct {
	// Action is the operation that was running: install, sync, uninstall, correct-drift, or reassign-models.
	Action string `json:"action"`
	// Started is when the operation began, shown in the recovery notice.
	Started time.Time `json:"started"`
	// TaktVersion is the build that ran the operation, for diagnosing version skew.
	TaktVersion string `json:"takt_version"`
}

// operationLockWait bounds how long BeginOperation waits for another
// operation on the same root before refusing.
const operationLockWait = 2 * time.Second

// ErrOperationBusy is returned when another operation held the root for the whole wait.
var ErrOperationBusy = errors.New(texts.SetupOperationBusy)

// BeginOperation takes the root's exclusive operation lock, writes the record
// before the first change and returns the func that clears the record and
// releases the lock, so a leftover record means the process ended
// mid-operation and the caller knows to check files. Another operation on the
// root is waited for a bounded time, then refused with ErrOperationBusy: two
// operations never run on one root together.
func BeginOperation(rootDir, action string) (func(), error) {
	data, err := json.Marshal(OperationRecord{Action: action, Started: time.Now(), TaktVersion: BuildVersion})
	if err != nil {
		return nil, err
	}
	file := filepath.Join(rootDir, OperationRecordFilename)
	if err := os.MkdirAll(rootDir, ManagedDirectoryMode); err != nil {
		return nil, err
	}
	// The root directory itself carries the lock, so no lock file is left behind.
	lock, err := os.Open(rootDir)
	if err != nil {
		return nil, err
	}
	if err := flock.Exclusive(context.Background(), lock, operationLockWait); err != nil {
		_ = lock.Close()
		if errors.Is(err, flock.ErrTimeout) {
			return nil, fmt.Errorf(texts.SetupOperationBusyErrFmt, ErrOperationBusy, rootDir)
		}
		return nil, err
	}
	// The atomic write refuses a symlink planted at the record instead of
	// writing through it outside the root.
	if _, err := filemerge.WriteFileAtomic(file, data, ManagedFileMode); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return func() {
		_ = os.Remove(file)
		_ = lock.Close()
	}, nil
}

// IncompleteOperation returns the record an abruptly ended operation left
// under rootDir; an unreadable record still reports an unfinished operation,
// because a corrupt record is evidence of an interrupted write, not of no
// operation. A record is read only under the root's operation lock: while
// another process holds it, its record belongs to a live operation.
func IncompleteOperation(rootDir string) (OperationRecord, bool) {
	lock, err := os.Open(rootDir)
	if err != nil {
		return OperationRecord{}, false
	}
	defer func() { _ = lock.Close() }()
	if err := flock.Exclusive(context.Background(), lock, flock.PollInterval); err != nil {
		return OperationRecord{}, false
	}
	data, err := os.ReadFile(filepath.Join(rootDir, OperationRecordFilename))
	if err != nil {
		return OperationRecord{}, false
	}
	var record OperationRecord
	_ = json.Unmarshal(data, &record)
	return record, true
}

// Notice explains an unfinished operation: what stopped, that files are checked first, and how to recover replaced content.
func (record OperationRecord) Notice(rootDir string) []string {
	action := texts.OperationActionLabel(record.Action)
	started := model.Empty
	if !record.Started.IsZero() {
		started = fmt.Sprintf(texts.OperationStartedFmt, record.Started.Local().Format(operationStartedLayout))
	}
	recovery := texts.OperationNoticeNoBackup
	backups := filepath.Join(rootDir, BackupDir)
	if _, err := os.Stat(backups); err == nil {
		recovery = fmt.Sprintf(texts.OperationNoticeRestoreFmt, rootDir, backups)
	}
	return []string{fmt.Sprintf(texts.OperationNoticeUnfinishedFmt, action, started), recovery}
}

// BackupsSince returns rootDir's backup directory when it holds a copy
// written at or after since, or "" otherwise.
func BackupsSince(rootDir string, since time.Time) string {
	dir := filepath.Join(rootDir, BackupDir)
	found := false
	since = since.Truncate(time.Second) // filesystem mtimes are only second-precise
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || found || entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil && !info.ModTime().Before(since) {
			found = true
		}
		return nil
	})
	if !found {
		return model.Empty
	}
	return dir
}
