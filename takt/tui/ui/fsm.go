package ui

import tea "charm.land/bubbletea/v2"

// Event names a transition trigger shared by every flow's table.
type Event string

const (
	// EventConfirm applies the current step's primary action.
	EventConfirm Event = "confirm"
	// EventBack returns to the previous step.
	EventBack Event = "back"
	// EventResult shows the action outcome.
	EventResult Event = "result"
)

// TransitionKey names one rule in a transition table.
type TransitionKey[S comparable] struct {
	From  S
	Event Event
}

// Table holds a flow's transitions as data.
type Table[S comparable, M any] map[TransitionKey[S]]func(*M) (S, tea.Cmd)

// Apply runs the rule for (from, event); without one the state stays put and
// no command runs.
func (t Table[S, M]) Apply(m *M, from S, event Event) (S, tea.Cmd) {
	rule, exists := t[TransitionKey[S]{From: from, Event: event}]
	if !exists {
		return from, nil
	}
	return rule(m)
}
