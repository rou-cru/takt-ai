// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package catalog_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
)

func TestCapabilitiesReservedCore(t *testing.T) {
	manifest, err := catalog.LoadCapabilities()
	if err != nil {
		t.Fatalf("catalog.LoadCapabilities() error = %v", err)
	}
	reserved := map[model.ComponentID]bool{}
	for _, entry := range manifest.Components {
		assertCapabilityEntryReservation(t, entry, reserved)
	}
	for _, id := range []model.ComponentID{"skills", "specialists", "memory", "embeddings"} {
		if !reserved[id] {
			t.Errorf("missing reserved core entry %q", id)
		}
	}
}

// assertCapabilityEntryReservation checks one manifest entry's reserved/core
// status is consistent, and, for a reserved entry, records it in reserved and
// checks its name, description and deps meet the reserved-core shape.
func assertCapabilityEntryReservation(t *testing.T, entry catalog.Capability, reserved map[model.ComponentID]bool) {
	t.Helper()
	if entry.Selectable {
		if entry.Core {
			t.Errorf("selectable entry %q must not be core", entry.ID)
		}
		return
	}
	reserved[entry.ID] = entry.Core
	if !entry.Core {
		t.Errorf("reserved entry %q must be core", entry.ID)
	}
	if strings.TrimSpace(entry.Name) == "" || strings.TrimSpace(entry.Description) == "" {
		t.Errorf("reserved entry %q has no name and description", entry.ID)
	}
	if len(entry.Deps) != 0 {
		t.Errorf("reserved entry %q deps = %v, want empty", entry.ID, entry.Deps)
	}
}

func TestReconcile(t *testing.T) {
	m := catalog.Capabilities{Components: []catalog.Capability{
		{ID: "core", Core: true, Selectable: false},
		{ID: "a", Selectable: true, Deps: []string{"core"}},
		{ID: "b", Selectable: true, Deps: []string{"a"}},
		{ID: "c", Selectable: true},
	}}

	kept, removals := catalog.Reconcile(m, []model.ComponentID{"a", "b", "c"})
	if !slices.Equal(kept, []model.ComponentID{"a", "b", "c"}) || len(removals) != 0 {
		t.Fatalf("kept=%v removals=%v, want all three kept", kept, removals)
	}

	kept, removals = catalog.Reconcile(m, []model.ComponentID{"b", "c"})
	if !slices.Equal(kept, []model.ComponentID{"c"}) {
		t.Fatalf("kept = %v, want [c] (b needs a)", kept)
	}
	if len(removals) != 1 || removals[0].Component != "b" || !strings.Contains(removals[0].Reason, "a") {
		t.Fatalf("removals = %v, want b removed naming a", removals)
	}

	kept, removals = catalog.Reconcile(m, []model.ComponentID{"a"})
	if !slices.Equal(kept, []model.ComponentID{"a"}) || len(removals) != 0 {
		t.Fatalf("kept=%v removals=%v, want [a] kept (core satisfies dep)", kept, removals)
	}

	kept, removals = catalog.Reconcile(m, []model.ComponentID{"unknown"})
	if !slices.Equal(kept, []model.ComponentID{"unknown"}) || len(removals) != 0 {
		t.Fatalf("kept=%v removals=%v, want unknown passed through", kept, removals)
	}
}
