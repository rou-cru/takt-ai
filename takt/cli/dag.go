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

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// continuityWait bounds the question to the memory service about which sessions the
// shown one continued; the view polls, so a service that does not answer is unavailable
// for this poll, never a wait that stacks up.
const continuityWait = 5 * time.Second

// The `takt-ai dag status` flag set and the key of its unavailable answer.
const (
	dagStatusFlagSet = model.IPCCommandDag + model.Space + model.IPCDagStatus
	dagKeyCapture    = "capture"
)

// runDag serves the read-only DAG snapshot; it never selects, admits or
// mutates work (PRD_DAG_TUI.md §2).
func runDag(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != model.IPCDagStatus {
		return errors.New(texts.DagUsage)
	}
	flags := flag.NewFlagSet(dagStatusFlagSet, flag.ContinueOnError)
	flags.SetOutput(stderr)
	workspace := flags.String(model.FlagWorkspace, model.Empty, texts.DagFlagWorkspaceUsage)
	state := flags.String(model.IPCFlagState, model.Empty, stateFlagUsage)
	// The state directory is per workspace, so its history spans every session
	// that ever worked there; --session narrows the projection to the one
	// root session the caller is showing.
	session := flags.String(model.IPCFlagSession, model.Empty, texts.DagFlagSessionUsage)
	format := flags.String(model.IPCFlagFormat, model.IPCFormatJSON, texts.DagFlagFormatUsage)
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *workspace == model.Empty {
		return errors.New(texts.DagWorkspaceRequired)
	}
	if *format != model.IPCFormatJSON {
		return fmt.Errorf(texts.DagUnsupportedFormatFmt, *format)
	}
	snap, err := readSnapshot(*workspace, *state, *session)
	if err != nil {
		// A control-plane query failure MUST NOT be rendered as an empty or
		// completed DAG (PRD_DAG_TUI.md §11): the TUI plugin only has this
		// process's combined stdout+stderr to parse as JSON, so a read
		// failure here still writes one clean JSON value and exits 0, rather
		// than the nonzero-exit/stderr-message convention the rest of this
		// CLI uses for a caller's usage mistake. A missing --workspace
		// flag above is still a hard usage error: that is a caller mistake,
		// not a control-plane read failure.
		return json.NewEncoder(stdout).Encode(map[string]string{dagKeyCapture: history.CaptureUnavailable})
	}
	return json.NewEncoder(stdout).Encode(snap)
}

// readSnapshot reads the workspace's execution history read-only and derives
// its DAG snapshot. It runs outside the workspace lock, so it never opens the
// store for writing. An absent history is a read failure, not an empty plan.
func readSnapshot(workspace, state, session string) (snap history.Snapshot, err error) {
	if info, statErr := os.Stat(workspace); statErr != nil || !info.IsDir() {
		return history.Snapshot{}, fmt.Errorf(texts.DagWorkspaceNotDirFmt, workspace)
	}
	if state, err = resolveStateDir(workspace, state); err != nil {
		return history.Snapshot{}, err
	}
	if _, statErr := os.Stat(filepath.Join(state, history.File)); statErr != nil {
		return history.Snapshot{}, fmt.Errorf(texts.DagHistoryRequiredFmt, statErr)
	}
	entries, err := history.ReadEntries(state)
	if err != nil {
		return history.Snapshot{}, err
	}
	var scope []string
	if session != model.Empty {
		earlier, err := continuedSessions(session)
		if err != nil {
			return history.Snapshot{}, err
		}
		scope = append(earlier, session)
		entries = slices.DeleteFunc(slices.Clone(entries), func(e history.Entry) bool { return !slices.Contains(scope, e.SessionID) })
	}
	// A requested session that has recorded nothing yet still names itself,
	// so the response always identifies the root it is scoped to (PR-DTUI-17).
	snap = history.BuildSnapshot(entries, scope...)
	// The wire names each admitted agent by its catalog label, the form the
	// sidebar shows; an instance the catalog does not know keeps its own name.
	crew, err := catalog.LoadNativeContent()
	if err != nil {
		return history.Snapshot{}, err
	}
	for i, n := range snap.Nodes {
		if member, ok := crew[n.Agent]; ok {
			snap.Nodes[i].Agent = member.Label
		}
	}
	return snap, nil
}

// continuedSessions asks the owner of the continuity declarations, the memory
// service, which crew root sessions session continued, oldest first
// (PR-DAG-USE-1). The execution history keeps no copy of that link.
func continuedSessions(session string) (_ []string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), continuityWait)
	defer cancel()
	dir, err := memory.ResolveDir()
	if err != nil {
		return nil, err
	}
	admin, err := memory.DialAdmin(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, admin.Close()) }()
	return admin.Continuations(ctx, session)
}
