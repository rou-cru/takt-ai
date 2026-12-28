// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package history_test

import (
	"sync"
	"testing"

	"github.com/rou-cru/takt-ai/takt/history"
)

// TestConcurrentReadersNeverFailAppends drives appends while other
// connections read the store, the way a dag status runs beside the harness:
// every append and every read waits for the lock instead of failing.
func TestConcurrentReadersNeverFailAppends(t *testing.T) {
	state := t.TempDir()
	h, err := history.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	done := make(chan struct{})
	readErrs := make(chan error, 4)
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				if _, err := history.ReadEntries(state); err != nil {
					readErrs <- err
					return
				}
			}
		})
	}
	for i := range 300 {
		e := history.Entry{Author: history.AuthorOrchestrator, Kind: history.KindInterlocutorSwitched, SessionID: "root", HolderSession: "child", Cause: history.CauseNone, Agent: "architect"}
		if err := h.Append(e); err != nil {
			close(done)
			readers.Wait()
			t.Fatalf("append %d failed beside concurrent readers: %v", i, err)
		}
	}
	close(done)
	readers.Wait()
	close(readErrs)
	for err := range readErrs {
		t.Fatalf("read failed beside a concurrent writer: %v", err)
	}
}
