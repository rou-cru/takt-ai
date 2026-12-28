package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
)

// Item is one selectable row so checked state travels with its label.
type Item struct {
	Label   string
	Checked bool
	// Description is an optional muted line under the label (PR-UX-16).
	Description string
}

// Options renders labels with a focus marker so the cursor survives focus changes.
func Options(options []string, cursor int, focused bool) string {
	if !focused {
		cursor = -1
	}
	return optionList(options, cursor, theme.Label)
}

// optionList renders plain labels through one focus path so lists and footers agree.
func optionList(options []string, cursor int, base lipgloss.Style) string {
	var out strings.Builder
	for index, option := range options {
		out.WriteString(markedRow(model.Empty, option, index == cursor, base))
	}
	return out.String()
}

// Menu renders a single selection whose only visible description is the one
// under the cursor, in one fixed slot below the list. The block is as wide as
// its widest label or description, so moving the cursor never shifts it.
func Menu(items []Item, cursor int) string {
	return describedList(items, cursor, func(int) (string, lipgloss.Style) { return model.Empty, theme.Label })
}

// describedList renders rows (marker and style per index) with the focused
// item's description in one fixed slot below, as wide as the widest row or
// description so moving the cursor never shifts the block.
func describedList(items []Item, cursor int, row func(index int) (string, lipgloss.Style)) string {
	indent := strings.Repeat(model.Space, lipgloss.Width(theme.Icon.Cursor))
	width := 0
	var out strings.Builder
	for index, item := range items {
		marker, style := row(index)
		out.WriteString(markedRow(marker, item.Label, index == cursor, style))
		width = max(width, len(indent)+lipgloss.Width(marker)+lipgloss.Width(item.Label), len(indent)+lipgloss.Width(item.Description))
	}
	description := model.Empty
	if cursor >= 0 && cursor < len(items) {
		description = items[cursor].Description
	}
	out.WriteString(model.Newline + indent + theme.Caption.Render(description))
	return lipgloss.NewStyle().Width(width).Render(out.String())
}

// Selector renders one single-choice field on a screen that holds several:
// each field's chosen value stays visible (selection pair and • marker) while
// the cursor > moves elsewhere, so no decision is hidden by focus.
func Selector(options []string, cursor, chosen int, focused bool) string {
	if !focused {
		cursor = -1
	}
	var out strings.Builder
	for index, option := range options {
		marker, style := theme.Icon.Unchosen, theme.Label
		if index == chosen {
			marker, style = theme.Icon.Chosen, theme.Selected
		}
		out.WriteString(markedRow(theme.CheckMarker.Render(marker), option, index == cursor, style))
	}
	return out.String()
}

// SelectorDescribed is Selector for a screen holding one field: the chosen
// value and the cursor stay visible, and only the focused option's
// description shows, in a fixed slot below the list.
func SelectorDescribed(items []Item, cursor, chosen int) string {
	return describedList(items, cursor, func(index int) (string, lipgloss.Style) {
		if index == chosen {
			return theme.CheckMarker.Render(theme.Icon.Chosen), theme.Selected
		}
		return theme.CheckMarker.Render(theme.Icon.Unchosen), theme.Label
	})
}

// CheckList renders independently checked rows so multi-select stays visible.
func CheckList(items []Item, cursor int, focused bool) string {
	if !focused {
		cursor = -1
	}
	return markedList(items, cursor, theme.Icon.CheckboxOn, theme.Icon.CheckboxOff)
}

// markedList shows each row's [x]/[ ] in text.muted and a checked label in
// success.fg (PR-UX-16); focus stays in the gutter, never on the marker.
func markedList(items []Item, cursor int, on, off string) string {
	var out strings.Builder
	for index, item := range items {
		marker, label := off, theme.Label
		if item.Checked {
			marker, label = on, theme.Checked
		}
		markerCell := theme.CheckMarker.Render(marker) + model.Space
		out.WriteString(markedRow(markerCell, item.Label, index == cursor, label))
		if item.Description != model.Empty {
			indent := strings.Repeat(model.Space, lipgloss.Width(theme.Icon.Cursor)+lipgloss.Width(markerCell))
			out.WriteString(indent + theme.Caption.Render(item.Description) + model.Newline)
		}
	}
	return out.String()
}

// markedRow keeps focus in the gutter so labels keep their own meaning.
func markedRow(marker, label string, focused bool, base lipgloss.Style) string {
	prefix := strings.Repeat(model.Space, lipgloss.Width(theme.Icon.Cursor))
	if focused {
		prefix = theme.Focus.Render(theme.Icon.Cursor)
	}
	return prefix + marker + base.Render(label) + model.Newline
}
