package memory

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// readBudgetBytes bounds one read at about 16k tokens, so a large body
// arrives as an outline and a section instead of flooding the caller.
const readBudgetBytes = 64 * 1024

// maxHeadingLevel is the deepest markdown ATX heading level, so a longer run
// of # stays body text and never opens a section.
const maxHeadingLevel = 6

// section is one markdown section of a body: the single definition of what a section is.
// Heading is empty for the text before the first heading; Text includes the heading line.
type section struct {
	Heading string
	Text    string
}

// headingOf returns an ATX heading's text, requiring whitespace after the
// hashes, so a #hashtag is body text rather than a section boundary.
func headingOf(line string) (string, bool) {
	hashes := len(line) - len(strings.TrimLeft(line, headingMarker))
	if hashes == 0 || hashes > maxHeadingLevel {
		return model.Empty, false
	}
	rest := line[hashes:]
	if rest != model.Empty && rest[0] != ' ' && rest[0] != '\t' {
		return model.Empty, false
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
		if len(out) > 0 || cur.Heading != model.Empty || strings.TrimSpace(cur.Text) != model.Empty {
			out = append(out, cur)
		}
	}
	for _, line := range strings.SplitAfter(body, model.Newline) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, fenceBacktick) || strings.HasPrefix(trimmed, fenceTilde) {
			fenced = !fenced
		}
		if heading, ok := headingOf(strings.TrimRight(line, lineEndCutset)); ok && !fenced {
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
	Kind Relation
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
	Nature    Nature
	Tier      Scope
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
	r, err := readEntry(ctx, tx, id)
	if err != nil {
		return ReadResult{}, err
	}
	sections := splitSections(r.Body)
	picked, err := pickSection(sections, id, sectionHeading)
	if err != nil {
		return ReadResult{}, err
	}
	if err = r.loadCurrent(ctx, tx); err != nil {
		return ReadResult{}, err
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
		r.Supplements[i].Body = model.Empty
	}
	return r, nil
}

// readEntry loads the entry row of a read; an unknown ID is refused.
func readEntry(ctx context.Context, tx *sql.Tx, id int64) (ReadResult, error) {
	r := ReadResult{ID: id}
	err := tx.QueryRowContext(ctx, sqlReadEntry, id).
		Scan(&r.Nature, &r.Tier, &r.Title, &r.Author, &r.Session, &r.Evidence, &r.UserOrder, &r.CreatedAt, &r.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return ReadResult{}, refusePrompt(promptReadNotFound, map[string]string{prompts.VarID: strconv.FormatInt(id, 10)})
	}
	return r, err
}

// pickSection returns the index of the named section, or of the first one when
// no heading is named; an unknown heading is refused with the outline.
func pickSection(sections []section, id int64, heading string) (int, error) {
	if heading == model.Empty {
		return 0, nil
	}
	i := slices.IndexFunc(sections, func(sec section) bool { return sec.Heading == strings.TrimSpace(heading) })
	if i < 0 {
		return 0, refusePrompt(promptReadSectionNotFound, map[string]string{
			prompts.VarID:      strconv.FormatInt(id, 10),
			prompts.VarSection: strconv.Quote(heading),
			prompts.VarOutline: outlineHeadings(sections),
		})
	}
	return i, nil
}

// loadCurrent points a corrected or superseded entry at its current version.
func (r *ReadResult) loadCurrent(ctx context.Context, tx *sql.Tx) error {
	head, err := chainHead(ctx, tx, r.ID)
	if err != nil || head == r.ID {
		return err
	}
	r.CurrentID = head
	return tx.QueryRowContext(ctx, sqlEntryTitle, head).Scan(&r.CurrentTitle)
}

func outlineHeadings(sections []section) string {
	names := make([]string, len(sections))
	for i, sec := range sections {
		names[i] = strconv.Quote(headingLabel(sec.Heading))
	}
	return strings.Join(names, model.ListSeparator)
}

func headingLabel(heading string) string {
	if heading == model.Empty {
		return prompts.Default().MustRender(promptReadUntitledSection, nil)
	}
	return heading
}

func loadRelations(ctx context.Context, tx *sql.Tx, id int64) ([]RelationView, error) {
	var out []RelationView
	for _, q := range []struct {
		outgoing bool
		sql      string
	}{
		{true, sqlRelationsOutgoing},
		{false, sqlRelationsIncoming},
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
		err := tx.QueryRowContext(ctx, sqlChainPrior,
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
		rows, err := tx.QueryContext(ctx, sqlSupplementSources, v, RelationSupplements)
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
			err = tx.QueryRowContext(ctx, sqlSupplementEntry, head).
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
	b.WriteString(reg.MustRender(promptReadHeader, map[string]string{
		prompts.VarID:      strconv.FormatInt(r.ID, 10),
		prompts.VarNature:  string(r.Nature),
		prompts.VarTier:    string(r.Tier),
		prompts.VarTitle:   r.Title,
		prompts.VarAuthor:  r.Author,
		prompts.VarSession: r.Session,
		prompts.VarDate:    formatDate(r.CreatedAt),
	}))
	if r.Evidence != model.Empty {
		b.WriteString(reg.MustRender(promptReadEvidence, map[string]string{
			prompts.VarEvidence: r.Evidence,
		}))
	}
	if r.UserOrder {
		b.WriteString(reg.MustRender(promptReadUserOrder, nil))
	}
	if r.CurrentID != 0 {
		b.WriteString(reg.MustRender(promptReadSuperseded, map[string]string{
			prompts.VarCurrentID:    strconv.FormatInt(r.CurrentID, 10),
			prompts.VarCurrentTitle: r.CurrentTitle,
		}))
	}
	for _, rel := range r.Relations {
		vars := map[string]string{
			prompts.VarKind:       string(rel.Kind),
			prompts.VarOtherID:    strconv.FormatInt(rel.Other, 10),
			prompts.VarOtherTitle: rel.OtherTitle,
		}
		if rel.Outgoing {
			b.WriteString(reg.MustRender(promptReadRelationOutgoing, vars))
		} else {
			b.WriteString(reg.MustRender(promptReadRelationIncoming, vars))
		}
	}
	if r.Outline != nil {
		var items strings.Builder
		for _, o := range r.Outline {
			items.WriteString(reg.MustRender(promptReadOutlineItem, map[string]string{
				prompts.VarHeading: headingLabel(o.Heading),
				prompts.VarSize:    strconv.Itoa(o.Size),
			}))
		}
		b.WriteString(reg.MustRender(promptReadOutline, map[string]string{
			prompts.VarBudgetBytes: strconv.Itoa(readBudgetBytes),
			prompts.VarItems:       items.String(),
			prompts.VarSection:     headingLabel(r.Section),
		}))
	}
	b.WriteString(model.Newline)
	b.WriteString(r.Body)
	for _, sup := range r.Supplements {
		b.WriteString(reg.MustRender(promptReadSupplementHeader, map[string]string{
			prompts.VarID:    strconv.FormatInt(sup.ID, 10),
			prompts.VarTitle: sup.Title,
		}))
		b.WriteString(sup.Body)
	}
	return b.String()
}
