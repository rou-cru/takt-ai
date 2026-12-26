// Package keys defines the global keyboard grammar for TUI flows.
package keys

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// Binding is an action and its equivalent key names.
type Binding struct {
	Keys []string
}

// Matches reports whether msg activates this binding.
func (b Binding) Matches(msg tea.Msg) bool {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return false
	}
	return slices.Contains(b.Keys, key.String())
}

// Key names as tea.KeyPressMsg.String reports them.
const (
	Up        = "up"
	VimUp     = "k"
	Down      = "down"
	VimDown   = "j"
	Left      = "left"
	VimLeft   = "h"
	Right     = "right"
	VimRight  = "l"
	Enter     = "enter"
	Space     = "space"
	Tab       = "tab"
	ShiftTab  = "shift+tab"
	Esc       = "esc"
	Backspace = "backspace"
	Delete    = "delete"
	PgUp      = "pgup"
	PgDown    = "pgdown"
	CtrlB     = "ctrl+b"
	CtrlC     = "ctrl+c"
	Quit      = "q"
)

// KeyMap is the full interaction grammar.
type KeyMap struct {
	Up, Down, Left, Right, Confirm, Toggle, NextSection, PrevSection, Back, Reset Binding
}

// Default returns the shared navigation bindings.
func Default() KeyMap {
	return KeyMap{
		Up:          Binding{Keys: []string{Up, VimUp}},
		Down:        Binding{Keys: []string{Down, VimDown}},
		Left:        Binding{Keys: []string{Left, VimLeft}},
		Right:       Binding{Keys: []string{Right, VimRight}},
		Confirm:     Binding{Keys: []string{Enter}},
		Toggle:      Binding{Keys: []string{Space}},
		NextSection: Binding{Keys: []string{Tab}},
		PrevSection: Binding{Keys: []string{ShiftTab}},
		Back:        Binding{Keys: []string{Esc}},
		Reset:       Binding{Keys: []string{Backspace, Delete}},
	}
}
