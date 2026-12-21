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

package vfs_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

func TestSeatbeltDeniesLaterSessionScratch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, _, _ := newStore(t)
	first := vfs.Caller{SessionID: testSession, HostSession: "first", Agent: "analyst"}
	second := vfs.Caller{SessionID: testSession, HostSession: "second", Agent: "analyst"}
	plan, err := f.PrepareShell(first, "read", `printf ready; IFS= read -r target && cat "$target"`)
	if err != nil {
		t.Fatal(err)
	}
	in, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close(); _ = send.Close() }()
	recv, out := io.Pipe()
	defer func() { _ = recv.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, err := vfs.ExecShell(ctx, plan.SpecPath, in, out, &stderr)
		_ = out.Close()
		done <- err
	}()
	ready := make([]byte, 5)
	if _, err := io.ReadFull(recv, ready); err != nil || string(ready) != "ready" {
		t.Fatalf("shell startup: %q, %v", ready, err)
	}
	later, err := f.PrepareShell(second, "write", "true")
	if err != nil {
		t.Fatal(err)
	}
	writeProjected(t, "note", "private")(later.Scratch)
	if _, err := io.WriteString(send, filepath.Join(later.Scratch, "note")+"\n"); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(recv)
	if execErr := <-done; execErr != nil || err != nil || len(data) != 0 || !strings.Contains(stderr.String(), "Operation not permitted") {
		t.Fatalf("sibling read: %q, %v, %v; stderr %q", data, err, execErr, stderr.String())
	}
}
