// Package testutil provides shared test helpers for the TUI test suites.
package testutil

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
)

// ActionRequest extracts a runtime request from a command so tests share one unwrapping rule.
func ActionRequest(t *testing.T, cmd tea.Cmd) runtime.ActionRequest {
	t.Helper()
	if cmd == nil {
		t.Fatal("nil command")
	}
	if request, ok := cmd().(runtime.ActionRequest); ok {
		return request
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, sub := range batch {
			if request, ok := sub().(runtime.ActionRequest); ok {
				return request
			}
		}
	}
	t.Fatalf("command did not emit runtime.ActionRequest")
	return runtime.ActionRequest{}
}

// ViewText renders m at a 120x40 terminal without styling.
func ViewText(m tea.Model) string {
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return ansi.Strip(sized.View().Content)
}

// Shows reports whether a rendered view shows want: verbatim, or across the
// line breaks a panel's stable width wraps it into.
func Shows(view, want string) bool {
	if strings.Contains(view, want) {
		return true
	}
	flat := unwrap(view)
	if strings.Contains(flat, strings.Join(strings.Fields(want), " ")) {
		return true
	}
	// Words longer than the panel (paths) wrap mid-word, so compare spaceless.
	spaceless := func(s string) string { return strings.Join(strings.Fields(s), "") }
	return strings.Contains(spaceless(flat), spaceless(want))
}

// unwrap joins a view's text as one line: ANSI, panel borders and the
// whitespace the shell adds around wrapped lines are dropped.
func unwrap(view string) string {
	var words []string
	for _, line := range strings.Split(ansi.Strip(view), "\n") {
		words = append(words, strings.Fields(strings.Trim(line, " │┌┐└┘─"))...)
	}
	return strings.Join(words, " ")
}

// InstalledRoot returns a fresh root recorded as installed with request's choices.
func InstalledRoot(t *testing.T, request setup.PlanRequest) string {
	t.Helper()
	root := t.TempDir()
	if err := setup.RecordInstallation(root, request); err != nil {
		t.Fatalf("RecordInstallation() error = %v", err)
	}
	return root
}

// Key is the key press a name stands for: enter, up, down, left, right, esc,
// tab or space; any other text is typed as it is.
func Key(name string) tea.KeyPressMsg {
	switch name {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	code := tea.KeyExtended
	if runes := []rune(name); len(runes) == 1 {
		code = runes[0]
	}
	return tea.KeyPressMsg{Code: code, Text: name}
}

// Press feeds messages to the model in order and returns the resulting model;
// a string message is the key it names (see Key).
func Press[M tea.Model](t *testing.T, m M, messages ...tea.Msg) M {
	t.Helper()
	for _, message := range messages {
		if name, ok := message.(string); ok {
			message = Key(name)
		}
		next, _ := m.Update(message)
		updated, ok := next.(M)
		if !ok {
			t.Fatalf("Update returned %T, want %T", next, m)
		}
		m = updated
	}
	return m
}

// As asserts that next, a model returned by Update, is the concrete model M.
func As[M tea.Model](t *testing.T, next tea.Model) M {
	t.Helper()
	m, ok := next.(M)
	if !ok {
		t.Fatalf("model is %T, want %T", next, m)
	}
	return m
}

// Sized applies a window size so the model renders a full frame.
func Sized[M tea.Model](m M, width, height int) M {
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	sized, ok := next.(M)
	if !ok {
		panic(fmt.Sprintf("testutil.Sized: Update returned %T, want %T", next, m))
	}
	return sized
}
