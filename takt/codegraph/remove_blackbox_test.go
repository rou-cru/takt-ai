package codegraph_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/codegraph"
)

func TestManagedMarkerKeyIsStable(t *testing.T) {
	first := codegraph.ManagedMarkerKey()
	if first == "" {
		t.Fatal("ManagedMarkerKey() = \"\", want a stable non-empty ownership-manifest key")
	}
	if second := codegraph.ManagedMarkerKey(); first != second {
		t.Fatal("ManagedMarkerKey() is not stable across calls")
	}
}
