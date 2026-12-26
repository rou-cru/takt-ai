// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package modelpicker

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

const (
	// sideBySideMinWidth is the terminal width from which the detail sits
	// beside the list: a list of at least 32 columns and a detail of at least
	// 48, plus margins (PR-UX-2). Narrower terminals open it as a nested view.
	sideBySideMinWidth = 100
	// detailMinWidth is the narrowest detail pane beside the list.
	detailMinWidth = 48
	// paneGap separates the list from the detail pane.
	paneGap = 2
	// tabGap separates the provider tabs.
	tabGap = "   "
	// detailLabelWidth aligns the detail values in one column.
	detailLabelWidth = 11
	// priceGap separates the price table's columns.
	priceGap = 2
	// Money shows at least minMoneyDecimals and at most maxMoneyDecimals; the
	// cap keeps float noise out of a price.
	minMoneyDecimals = 2
	maxMoneyDecimals = 4
	// tokensPerK and tokensPerM convert token counts to the k and M suffixes.
	tokensPerK = 1000
	tokensPerM = 1000 * tokensPerK
	// providerAccountSep splits the account OpenCode prefixes to a provider
	// name ("Default / OpenCode") from the provider itself.
	providerAccountSep = " / "
	// valueGap separates the values of one detail line.
	valueGap = "  "
	// labelColumnFmt pads a label to the detail column; amountColumnFmt
	// right-aligns an amount in its price column.
	labelColumnFmt, amountColumnFmt = "%-*s", "%*s"
	// decimalPoint splits an amount's decimals; wholeDecimal is the fraction
	// a whole million drops, so 1.0M reads 1M.
	decimalPoint, wholeDecimal = ".", ".0"
)

// providerOf returns the provider id of a provider/model reference.
func providerOf(ref string) string {
	id, _, _ := strings.Cut(ref, model.Slash)
	return id
}

// providerIDs lists the providers that have models, in list order.
func (p Model) providerIDs() []string {
	var ids []string
	for _, ref := range p.available {
		if id := providerOf(ref); !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// activeTab is the provider whose models are listed: the chosen tab while it
// still has models, else the first provider.
func (p Model) activeTab() string {
	ids := p.providerIDs()
	if slices.Contains(ids, p.tab) || len(ids) == 0 {
		return p.tab
	}
	return ids[0]
}

// providerLabel is the name OpenCode gives the provider without its account
// prefix, or its id when it has none. A short name that two providers share
// keeps its account prefix so the tabs stay distinguishable.
func (p Model) providerLabel(id string) string {
	short := func(id string) string {
		name := p.providers[id]
		if name == model.Empty {
			return id
		}
		if index := strings.LastIndex(name, providerAccountSep); index >= 0 {
			return name[index+len(providerAccountSep):]
		}
		return name
	}
	label := short(id)
	for _, other := range p.providerIDs() {
		if other != id && short(other) == label && p.providers[id] != model.Empty {
			return p.providers[id]
		}
	}
	return label
}

// moveTab switches to the neighbouring provider tab, wrapping around.
func (p *Model) moveTab(delta int) {
	tabs := p.providerIDs()
	if len(tabs) == 0 {
		return
	}
	p.tab = tabs[ui.MoveCursor(max(0, slices.Index(tabs, p.activeTab())), len(tabs), delta)]
	p.modelCursor = 0
}

// tabsView draws the provider tabs with the count of models each lists under
// the current search, scrolled so the active tab stays visible. One provider
// needs no tabs.
func (p Model) tabsView(width int) string {
	tabs := p.providerIDs()
	if len(tabs) < 2 {
		return model.Empty
	}
	labels := make([]string, len(tabs))
	for index, id := range tabs {
		labels[index] = fmt.Sprintf(texts.PickerTabFmt, p.providerLabel(id), len(p.modelsIn(id)))
	}
	active := max(0, slices.Index(tabs, p.activeTab()))
	// Drop leading tabs until the active one fits.
	start := 0
	for start < active && lipgloss.Width(strings.Join(labels[start:active+1], tabGap)) > width-lipgloss.Width(theme.Icon.Ellipsis+tabGap) {
		start++
	}
	var out strings.Builder
	if start > 0 {
		out.WriteString(theme.Caption.Render(theme.Icon.Ellipsis + tabGap))
	}
	for index := start; index < len(labels); index++ {
		style := theme.Secondary
		if index == active {
			style = theme.FocusStrong
		}
		out.WriteString(style.Render(labels[index]))
		if index < len(labels)-1 {
			out.WriteString(tabGap)
		}
	}
	return out.String()
}

// formatTokens writes a token count as 128k or 1M.
func formatTokens(tokens int) string {
	if tokens >= tokensPerM {
		return strings.TrimSuffix(strconv.FormatFloat(float64(tokens)/tokensPerM, 'f', 1, 64), wholeDecimal) + texts.PickerMillionSuffix
	}
	return strconv.Itoa((tokens+tokensPerK/2)/tokensPerK) + texts.PickerThousandSuffix
}

// moneyDecimals is the precision one amount needs, within the money bounds.
func moneyDecimals(amount float64) int {
	_, decimals, _ := strings.Cut(strconv.FormatFloat(amount, 'f', -1, 64), decimalPoint)
	return min(max(len(decimals), minMoneyDecimals), maxMoneyDecimals)
}

// priceTable lays out the price tiers per 1M tokens, right-aligned to the
// precision the most precise amount needs. A cache column that is zero in
// every tier is omitted; input and output always show.
func priceTable(tiers []opencodeapi.CostTier) []string {
	type column struct {
		header string
		amount func(opencodeapi.CostTier) float64
	}
	columns := []column{
		{texts.PickerPriceInput, func(t opencodeapi.CostTier) float64 { return t.Input }},
		{texts.PickerPriceOutput, func(t opencodeapi.CostTier) float64 { return t.Output }},
	}
	cache := []column{
		{texts.PickerCacheRead, func(t opencodeapi.CostTier) float64 { return t.CacheRead }},
		{texts.PickerCacheWrite, func(t opencodeapi.CostTier) float64 { return t.CacheWrite }},
	}
	for _, c := range cache {
		if slices.ContainsFunc(tiers, func(t opencodeapi.CostTier) bool { return c.amount(t) > 0 }) {
			columns = append(columns, c)
		}
	}
	decimals := minMoneyDecimals
	for _, tier := range tiers {
		for _, c := range columns {
			decimals = max(decimals, moneyDecimals(c.amount(tier)))
		}
	}
	cells := make([][]string, len(tiers))
	widths := make([]int, len(columns))
	for index, c := range columns {
		widths[index] = lipgloss.Width(c.header)
	}
	for row, tier := range tiers {
		for index, c := range columns {
			cell := texts.PickerCurrency + strconv.FormatFloat(c.amount(tier), 'f', decimals, 64)
			cells[row] = append(cells[row], cell)
			widths[index] = max(widths[index], len(cell))
		}
	}
	line := func(label string, values []string, style lipgloss.Style) string {
		var b strings.Builder
		b.WriteString(theme.Secondary.Render(fmt.Sprintf(labelColumnFmt, detailLabelWidth, label)))
		for index, value := range values {
			if index > 0 {
				b.WriteString(strings.Repeat(model.Space, priceGap))
			}
			b.WriteString(style.Render(fmt.Sprintf(amountColumnFmt, widths[index], value)))
		}
		return b.String()
	}
	headers := make([]string, len(columns))
	for index, c := range columns {
		headers[index] = c.header
	}
	lines := []string{theme.Secondary.Render(texts.PickerPriceTitle), line(model.Empty, headers, theme.Caption)}
	for row, tier := range tiers {
		lines = append(lines, line(tierLabel(tiers, row, tier), cells[row], theme.Label))
	}
	return lines
}

// tierLabel names a price tier by the context size it applies to; a single
// tier applies everywhere and needs no name.
func tierLabel(tiers []opencodeapi.CostTier, row int, tier opencodeapi.CostTier) string {
	switch {
	case len(tiers) < 2:
		return model.Empty
	case tier.AboveContext > 0:
		return fmt.Sprintf(texts.PickerTierAboveFmt, formatTokens(tier.AboveContext))
	case row+1 < len(tiers) && tiers[row+1].AboveContext > 0:
		return fmt.Sprintf(texts.PickerTierUpToFmt, theme.Icon.AtMost, formatTokens(tiers[row+1].AboveContext))
	}
	return model.Empty
}

// promotionNote says what a running promotion charges against the price
// table, claiming no more than OpenCode states: the input share when the
// table keeps the regular price, else that the table is the promotional one.
func promotionNote(promotion *opencodeapi.Promotion) string {
	if promotion == nil {
		return model.Empty
	}
	from := promotion.Until.Format(time.DateOnly)
	switch {
	case !promotion.Listed:
		return fmt.Sprintf(texts.PickerPromoCurrentFmt, from)
	case promotion.InputShare == 0:
		return fmt.Sprintf(texts.PickerPromoFreeFmt, from)
	}
	return fmt.Sprintf(texts.PickerPromoShareFmt, promotion.InputShare*100, from)
}

// detailView describes one model with the facts OpenCode states; a fact the
// API leaves out gets no line.
func (p Model) detailView(ref string, width int) string {
	info, ok := p.info[ref]
	name := p.label(ref)
	if ok && info.Name != model.Empty {
		name = info.Name
	}
	var b strings.Builder
	b.WriteString(theme.Title.Render(name) + model.Newline + theme.Caption.Render(ref) + model.Newline)
	if !ok {
		return strings.TrimRight(b.String(), model.Newline)
	}
	b.WriteString(model.Newline)
	if len(info.Cost) > 0 {
		b.WriteString(strings.Join(priceTable(info.Cost), model.Newline) + model.Newline)
		if promotion := promotionNote(info.Promotion); promotion != model.Empty {
			b.WriteString(theme.Caption.Render(promotion) + model.Newline)
		}
		b.WriteString(model.Newline)
	}
	line := func(label, value string) {
		// Long values wrap under their own column, not under the label.
		wrapped := lipgloss.NewStyle().Width(max(1, width-detailLabelWidth)).Render(theme.Label.Render(value))
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, theme.Secondary.Render(fmt.Sprintf(labelColumnFmt, detailLabelWidth, label)), wrapped) + model.Newline)
	}
	var limits []string
	if info.ContextLimit > 0 {
		limits = append(limits, fmt.Sprintf(texts.PickerContextLimitFmt, formatTokens(info.ContextLimit)))
	}
	if info.OutputLimit > 0 {
		limits = append(limits, fmt.Sprintf(texts.PickerOutputLimitFmt, formatTokens(info.OutputLimit)))
	}
	if info.InputLimit > 0 {
		limits = append(limits, fmt.Sprintf(texts.PickerInputLimitFmt, formatTokens(info.InputLimit)))
	}
	if len(limits) > 0 {
		line(texts.PickerLimitsLabel, strings.Join(limits, theme.Icon.Separator))
	}
	if len(info.Input) > 0 {
		line(texts.PickerInputLabel, strings.Join(info.Input, valueGap))
	}
	if len(info.Variants) > 0 {
		line(texts.PickerVariantLabel, strings.Join(info.Variants, valueGap))
	}
	if !info.Released.IsZero() {
		line(texts.PickerReleaseLabel, info.Released.Format(time.DateOnly))
	}
	return strings.TrimRight(b.String(), model.Newline)
}
