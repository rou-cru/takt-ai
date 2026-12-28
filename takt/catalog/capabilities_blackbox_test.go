package catalog_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
)

func TestSelectableOrder(t *testing.T) {
	order, err := catalog.SelectableOrder()
	if err != nil {
		t.Fatalf("SelectableOrder() error = %v", err)
	}
	if len(order) == 0 {
		t.Fatal("SelectableOrder() returned no components")
	}
	manifest, err := catalog.LoadCapabilities()
	if err != nil {
		t.Fatalf("LoadCapabilities() error = %v", err)
	}
	selectable := make(map[model.ComponentID]bool)
	for _, c := range manifest.Components {
		if c.Selectable {
			selectable[c.ID] = true
		}
	}
	for _, c := range order {
		if !selectable[c.ID] {
			t.Errorf("SelectableOrder() returned %q, which the manifest does not mark selectable", c.ID)
		}
	}
}

func TestReconcileSelection(t *testing.T) {
	order, err := catalog.SelectableOrder()
	if err != nil || len(order) == 0 {
		t.Fatalf("SelectableOrder() = %v, %v", order, err)
	}
	ids := make([]model.ComponentID, 0, len(order))
	for _, c := range order {
		ids = append(ids, c.ID)
	}
	kept, removals, err := catalog.ReconcileSelection(ids)
	if err != nil {
		t.Fatalf("ReconcileSelection() error = %v", err)
	}
	if len(kept) != len(order) {
		t.Errorf("ReconcileSelection() with every selectable component selected kept %d, want %d (removals: %+v)", len(kept), len(order), removals)
	}
	wantOrder := []model.ComponentID{model.ComponentContext7, model.ComponentArchify}
	if len(ids) != len(wantOrder) || ids[0] != wantOrder[0] || ids[1] != wantOrder[1] {
		t.Errorf("SelectableOrder() = %v, want %v", ids, wantOrder)
	}
}
