package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// saveRecord atomically replaces one setup record, syncing its contents before
// rename and its directory afterward. A failed rename leaves the prior record.
func saveRecord(rootDir, filename, label string, record any) error {
	_, err := saveRecordCommitted(rootDir, filename, label, record)
	return err
}

// saveRecordCommitted atomically replaces one setup record and reports whether
// the new record has already been renamed into place, so callers can distinguish
// a pre-rename failure from a post-rename directory sync failure.
func saveRecordCommitted(rootDir, filename, label string, record any) (bool, error) {
	if strings.TrimSpace(rootDir) == model.Empty {
		return false, fmt.Errorf(texts.SetupRootRequired)
	}
	content, err := json.MarshalIndent(record, model.Empty, model.JSONIndent)
	if err != nil {
		return false, fmt.Errorf(texts.SetupRecordMarshalFmt, label, err)
	}
	destination := filepath.Join(rootDir, filename)
	directory := filepath.Dir(destination)
	if err := os.MkdirAll(directory, ManagedDirectoryMode); err != nil {
		return false, fmt.Errorf(texts.SetupRecordPrepareDirFmt, label, err)
	}
	staged, err := stageFile(directory, append(content, '\n'), ManagedFileMode)
	if err != nil {
		return false, fmt.Errorf(texts.SetupRecordWriteFmt, label, err)
	}
	if err := renameFile(staged, destination); err != nil {
		_ = os.Remove(staged)
		return false, fmt.Errorf(texts.SetupRecordWriteFmt, label, err)
	}
	if err := syncDir(directory); err != nil {
		return true, fmt.Errorf(texts.SetupRecordWriteFmt, label, err)
	}
	return true, nil
}
