package ui_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

type fsmState int

const (
	stateA fsmState = iota
	stateB
)

type fsmModel struct{ visited int }

func TestTableApplyRunsTheMatchingRule(t *testing.T) {
	table := ui.Table[fsmState, fsmModel]{
		{From: stateA, Event: "go"}: func(m *fsmModel) (fsmState, tea.Cmd) {
			m.visited++
			return stateB, nil
		},
	}
	m := fsmModel{}
	next, _ := table.Apply(&m, stateA, "go")
	if next != stateB || m.visited != 1 {
		t.Fatalf("Apply() = %v, model = %+v", next, m)
	}
}

func TestTableApplyKeepsTheStateWithoutARule(t *testing.T) {
	table := ui.Table[fsmState, fsmModel]{}
	m := fsmModel{}
	next, cmd := table.Apply(&m, stateA, "go")
	if next != stateA || cmd != nil || m.visited != 0 {
		t.Fatalf("Apply() = (%v, cmd=%v), model = %+v, want unchanged state, no command, untouched model", next, cmd, m)
	}
}
