package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/prompts"
)

// readBudgetBytes bounds one read at about 16k tokens, so a large body
// arrives as an outline and a section instead of flooding the caller.
const readBudgetBytes = 64 * 1024

// maxHeadingLevel is the deepest markdown ATX heading level, so a longer run
// of # stays body text and never opens a section.
const maxHeadingLevel = 6

// untitledSection names the text before the first heading in an outline.
const untitledSection = "(no heading)"

// section is one markdown section of a body: the single definition of what a section is.
// Heading is empty for the text before the first heading; Text includes the heading line.
type section struct {
	Heading string
	Text    string
}

// headingOf returns an ATX heading's text, requiring whitespace after the
// hashes, so a #hashtag is body text rather than a section boundary.
func headingOf(line string) (string, bool) {
	hashes := len(line) - len(strings.TrimLeft(line, "#"))
	if hashes == 0 || hashes > maxHeadingLevel {
		return "", false
	}
	rest := line[hashes:]
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

// splitSections splits a body at its markdown headings, ignoring headings inside fenced code.
// It always returns at least one section; text before the first heading is its own section.
func splitSections(body string) []section {
	var out []section
	cur := section{}
	var text strings.Builder
	fenced := false
	flush := func() {
		cur.Text = text.String()
		text.Reset()
		if len(out) > 0 || cur.Heading != "" || strings.TrimSpace(cur.Text) != "" {
			out = append(out, cur)
		}
	}
	for _, line := range strings.SplitAfter(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
		}
		if heading, ok := headingOf(strings.TrimRight(line, "\r\n")); ok && !fenced {
			flush()
			cur = section{Heading: heading}
		}
		text.WriteString(line)
	}
	flush()
	if len(out) == 0 {
		out = append(out, section{})
	}
	return out
}

// OutlineEntry is one section of an outline with its size in bytes, so a
// caller can choose the section that fits its budget.
type OutlineEntry struct {
	Heading string
	Size    int
}

// RelationView is one relation seen from the entry read; Outgoing tells
// whether this entry is the source or the target, so a reader can tell what
// it asserts from what others assert about it.
type RelationView struct {
	// Kind is the relation kind.
	Kind string
	// Outgoing is true when the entry is the source of the relation, false when it is the target.
	Outgoing bool
	// Other is the entry on the other end.
	Other      int64
	OtherTitle string
}

// SupplementView is the head version of an entry that supplements the one
// read, so a reader sees the added artifact without a second call; Body is
// empty in an outline read, which lists titles only.
type SupplementView struct {
	ID    int64
	Title string
	Body  string
}

// ReadResult is one entry as read (MEM-RET-8). In an outline read, Outline lists every
// section and Body holds only Section; otherwise Outline is nil and Body is the complete body.
type ReadResult struct {
	ID        int64
	Nature    string
	Tier      string
	Title     string
	Author    string
	Session   string
	Evidence  string
	UserOrder bool
	CreatedAt int64
	// CurrentID and CurrentTitle name the current version when the entry was corrected or superseded; CurrentID is 0 otherwise.
	CurrentID    int64
	CurrentTitle string
	Relations    []RelationView
	Supplements  []SupplementView
	Outline      []OutlineEntry
	Section      string
	Body         string
}

// Read returns an entry's metadata, relations, body and each supplement's head
// version, with a pointer to the current version when it is superseded. Past the
// read budget it returns the outline, the named section and the supplement
// titles instead. An unknown ID or section is refused, never substituted
// (MEM-RET-8).
func (s *Store) Read(ctx context.Context, id int64, sectionHeading string) (ReadResult, error) {
	tx, err := s.reader.BeginTx(ctx, nil)
	if err != nil {
		return ReadResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	r := ReadResult{ID: id}
	err = tx.QueryRowContext(ctx, `SELECT e.nature, e.tier, e.title, e.author, e.session, e.evidence, e.user_order, e.created_at, e.body
		FROM entries e WHERE e.id = ?`, id).
		Scan(&r.Nature, &r.Tier, &r.Title, &r.Author, &r.Session, &r.Evidence, &r.UserOrder, &r.CreatedAt, &r.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return ReadResult{}, refusePrompt("refusal.memory.read_not_found", map[string]string{"id": strconv.FormatInt(id, 10)})
	}
	if err != nil {
		return ReadResult{}, err
	}
	sections := splitSections(r.Body)
	picked := 0
	if sectionHeading != "" {
		picked = -1
		for i, sec := range sections {
			if sec.Heading == strings.TrimSpace(sectionHeading) {
				picked = i
				break
			}
		}
		if picked < 0 {
			return ReadResult{}, refusePrompt("refusal.memory.read_section_not_found", map[string]string{
				"id":      strconv.FormatInt(id, 10),
				"section": strconv.Quote(sectionHeading),
				"outline": outlineHeadings(sections),
			})
		}
	}
	head, err := chainHead(ctx, tx, id)
	if err != nil {
		return ReadResult{}, err
	}
	if head != id {
		r.CurrentID = head
		if err := tx.QueryRowContext(ctx, `SELECT title FROM entries WHERE id = ?`, head).Scan(&r.CurrentTitle); err != nil {
			return ReadResult{}, err
		}
	}
	if r.Relations, err = loadRelations(ctx, tx, id); err != nil {
		return ReadResult{}, err
	}
	if r.Supplements, err = loadSupplements(ctx, tx, id); err != nil {
		return ReadResult{}, err
	}
	size := len(r.Body)
	for _, sup := range r.Supplements {
		size += len(sup.Body)
	}
	if size <= readBudgetBytes {
		return r, nil
	}
	for _, sec := range sections {
		r.Outline = append(r.Outline, OutlineEntry{Heading: sec.Heading, Size: len(sec.Text)})
	}
	r.Section = sections[picked].Heading
	r.Body = sections[picked].Text
	for i := range r.Supplements {
		r.Supplements[i].Body = ""
	}
	return r, nil
}

func outlineHeadings(sections []section) string {
	names := make([]string, len(sections))
	for i, sec := range sections {
		names[i] = fmt.Sprintf("%q", headingLabel(sec.Heading))
	}
	return strings.Join(names, ", ")
}

func headingLabel(heading string) string {
	if heading == "" {
		return untitledSection
	}
	return heading
}

func loadRelations(ctx context.Context, tx *sql.Tx, id int64) ([]RelationView, error) {
	var out []RelationView
	for _, q := range []struct {
		outgoing bool
		sql      string
	}{
		{true, `SELECT r.kind, r.target, e.title FROM relations r JOIN entries e ON e.id = r.target WHERE r.source = ? ORDER BY r.target, r.kind`},
		{false, `SELECT r.kind, r.source, e.title FROM relations r JOIN entries e ON e.id = r.source WHERE r.target = ? ORDER BY r.source, r.kind`},
	} {
		rows, err := tx.QueryContext(ctx, q.sql, id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			v := RelationView{Outgoing: q.outgoing}
			if err := rows.Scan(&v.Kind, &v.Other, &v.OtherTitle); err != nil {
				return nil, errors.Join(err, rows.Close())
			}
			out = append(out, v)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// artifactVersions returns the entry and every version it transitively corrects or supersedes: the
// versions of one artifact up to this one.
func artifactVersions(ctx context.Context, tx *sql.Tx, id int64) ([]int64, error) {
	versions := []int64{id}
	for {
		var prior int64
		err := tx.QueryRowContext(ctx, `SELECT target FROM relations WHERE source = ? AND kind IN (?, ?) LIMIT 1`,
			id, RelationCorrects, RelationSupersedes).Scan(&prior)
		if errors.Is(err, sql.ErrNoRows) {
			return versions, nil
		}
		if err != nil {
			return nil, err
		}
		versions = append(versions, prior)
		id = prior
	}
}

// loadSupplements returns each entry that supplements any version of the artifact read, resolved to its
// own head and listed once (MEM-RET-8).
func loadSupplements(ctx context.Context, tx *sql.Tx, id int64) ([]SupplementView, error) {
	versions, err := artifactVersions(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	var out []SupplementView
	seen := map[int64]bool{}
	for _, v := range versions {
		rows, err := tx.QueryContext(ctx, `SELECT source FROM relations WHERE target = ? AND kind = ? ORDER BY source`, v, RelationSupplements)
		if err != nil {
			return nil, err
		}
		var sources []int64
		for rows.Next() {
			var src int64
			if err := rows.Scan(&src); err != nil {
				return nil, errors.Join(err, rows.Close())
			}
			sources = append(sources, src)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		for _, src := range sources {
			head, err := chainHead(ctx, tx, src)
			if err != nil {
				return nil, err
			}
			if seen[head] {
				continue
			}
			seen[head] = true
			sup := SupplementView{ID: head}
			err = tx.QueryRowContext(ctx, `SELECT e.title, e.body FROM entries e WHERE e.id = ?`, head).
				Scan(&sup.Title, &sup.Body)
			if err != nil {
				return nil, err
			}
			out = append(out, sup)
		}
	}
	return out, nil
}

// Text renders a read as the text the read tool returns, so a caller never
// sees a raw struct and a superseded entry always points at its head.
func (r ReadResult) Text() string {
	reg := prompts.Default()
	var b strings.Builder
	b.WriteString(reg.MustRender("directive.memory.read_header", map[string]string{
		"id":      strconv.FormatInt(r.ID, 10),
		"nature":  r.Nature,
		"tier":    r.Tier,
		"title":   r.Title,
		"author":  r.Author,
		"session": r.Session,
		"date":    formatDate(r.CreatedAt),
	}))
	if r.Evidence != "" {
		b.WriteString(reg.MustRender("directive.memory.read_evidence", map[string]string{
			"evidence": r.Evidence,
		}))
	}
	if r.UserOrder {
		b.WriteString(reg.MustRender("directive.memory.read_user_order", nil))
	}
	if r.CurrentID != 0 {
		b.WriteString(reg.MustRender("directive.memory.read_superseded", map[string]string{
			"current_id":    strconv.FormatInt(r.CurrentID, 10),
			"current_title": r.CurrentTitle,
		}))
	}
	for _, rel := range r.Relations {
		vars := map[string]string{
			"kind":        rel.Kind,
			"other_id":    strconv.FormatInt(rel.Other, 10),
			"other_title": rel.OtherTitle,
		}
		if rel.Outgoing {
			b.WriteString(reg.MustRender("directive.memory.read_relation_outgoing", vars))
		} else {
			b.WriteString(reg.MustRender("directive.memory.read_relation_incoming", vars))
		}
	}
	if r.Outline != nil {
		var items strings.Builder
		for _, o := range r.Outline {
			items.WriteString(reg.MustRender("directive.memory.read_outline_item", map[string]string{
				"heading": headingLabel(o.Heading),
				"size":    strconv.Itoa(o.Size),
			}))
		}
		b.WriteString(reg.MustRender("directive.memory.read_outline", map[string]string{
			"budget_bytes": strconv.Itoa(readBudgetBytes),
			"items":        items.String(),
			"section":      headingLabel(r.Section),
		}))
	}
	b.WriteString("\n")
	b.WriteString(r.Body)
	for _, sup := range r.Supplements {
		b.WriteString(reg.MustRender("directive.memory.read_supplement_header", map[string]string{
			"id":    strconv.FormatInt(sup.ID, 10),
			"title": sup.Title,
		}))
		b.WriteString(sup.Body)
	}
	return b.String()
}
