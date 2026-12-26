package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rou-cru/takt-ai/takt/memory/embed"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// Search modes. Lexical matches the full-text index and always works; semantic
// matches vectors and needs the loaded model.
type Mode string

const (
	ModeLexical  Mode = "lexical"
	ModeSemantic Mode = "semantic"
)

// modes lists every valid mode; the MCP input schema enum and the decoder are built from it.
var modes = []Mode{ModeLexical, ModeSemantic}

func (m *Mode) UnmarshalJSON(data []byte) error { return unmarshalEnum(m, modes, data) }

// dateLayout is the one date format of hit and read lines, so both outputs
// agree.
const dateLayout = "2006-01-02"

// Kinds of full-text index and of candidate set: the current set a caller gets
// by default, and the superseded history only when asked for, so retired
// guidance never ranks with current guidance.
const (
	kindCurrent    = "current"
	kindSuperseded = "superseded"
)

// SearchArgs are the arguments of a search. Scope is required; Mode defaults to lexical and
// Limit to defaultSearchLimit.
type SearchArgs struct {
	Query          string `json:"query"`
	Mode           Mode   `json:"mode,omitempty"`
	Scope          Scope  `json:"scope"`
	Limit          int    `json:"limit,omitempty"`
	IncludeHistory bool   `json:"include_history,omitempty"`
	AllWorkspaces  bool   `json:"all_workspaces,omitempty"`
}

// Hit is one search result, carrying the metadata a caller needs to choose an
// entry without reading it; SupersededBy points a retired entry at its
// current version.
type Hit struct {
	ID        int64
	Nature    Nature
	Tier      Scope
	Title     string
	Author    string
	CreatedAt int64
	Disputed  bool
	Exception bool
	// SupersededBy is the current version of a corrected or superseded entry; 0 for a current entry.
	SupersededBy int64
}

// SearchResult is the outcome of a search. Uncovered is meaningful in semantic mode only: the entries in
// scope with no semantic representation, which lexical mode still finds by their terms (MEM-RET-9).
type SearchResult struct {
	Semantic  bool
	Hits      []Hit
	Uncovered int64
}

// candidate is one ranked entry; a higher score is better, and scores are comparable only among
// candidates of one search (see rankCandidates).
type candidate struct {
	id    int64
	score float64
	// superseded marks a candidate of the history set, which ranks after every current one.
	superseded bool
}

// rrfK is the damping constant of reciprocal rank fusion (Cormack et al., SIGIR 2009); 60 is the value
// the method was published with.
const rrfK = 60

func formatDate(ms int64) string { return time.UnixMilli(ms).UTC().Format(dateLayout) }

// terms splits a query into the words the full-text index tokenizes it into,
// so an FTS5 operator a caller types is matched as a word.
func terms(query string) []string {
	return strings.FieldsFunc(query, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// ftsQuery quotes every word, so none of them acts as an FTS5 operator, and joins them with op: " OR "
// matches any of them, " AND " all of them.
func ftsQuery(words []string, op string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = ftsQuote + strings.ReplaceAll(w, ftsQuote, ftsQuoteEscaped) + ftsQuote
	}
	return strings.Join(quoted, op)
}

func validateSearch(a SearchArgs) error {
	if strings.TrimSpace(a.Query) == model.Empty {
		return refusePrompt(promptSearchQueryRequired, nil)
	}
	if a.Mode != ModeSemantic && len(terms(a.Query)) == 0 {
		return refusePrompt(promptSearchNoTerms, nil)
	}
	if a.Limit < 0 {
		return refusePrompt(promptSearchInvalidLimit, map[string]string{
			prompts.VarLimit:        strconv.Itoa(a.Limit),
			prompts.VarDefaultLimit: strconv.Itoa(defaultSearchLimit),
		})
	}
	if a.AllWorkspaces && a.Scope != ScopeWorkspace {
		return refusePrompt(promptSearchAllWorkspacesScope, nil)
	}
	return nil
}

// Search ranks the entries visible to the identity, with scope and
// applicability selecting the candidate set before any ranking or body read
// (MEM-RET-6) and ties broken by higher sequence (MEM-AUT-5). Semantic mode
// requires the loaded model; without it the refusal names lexical mode. Every
// refusal is a *RefusalError.
func (s *Store) Search(ctx context.Context, id Identity, a SearchArgs, model *embed.Model) (SearchResult, error) {
	if err := validateSearch(a); err != nil {
		return SearchResult{}, err
	}
	semantic := a.Mode == ModeSemantic
	if semantic && model == nil {
		return SearchResult{}, refusePrompt(promptSearchSemanticUnavailable, nil)
	}
	limit := a.Limit
	if limit == 0 {
		limit = defaultSearchLimit
	}
	tx, err := s.reader.BeginTx(ctx, nil)
	if err != nil {
		return SearchResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	w, err := resolveWriter(ctx, tx, id)
	if err != nil {
		return SearchResult{}, err
	}
	partitions, err := selectPartitions(ctx, tx, a.Scope, w.workspace, a.AllWorkspaces)
	if err != nil {
		return SearchResult{}, err
	}
	kinds := []string{kindCurrent}
	if a.IncludeHistory {
		kinds = append(kinds, kindSuperseded)
	}
	found, uncovered, err := rankCandidates(ctx, tx, partitions, kinds, a, model, limit)
	if err != nil {
		return SearchResult{}, err
	}
	res := SearchResult{Semantic: semantic, Uncovered: uncovered}
	for _, c := range found {
		h, err := loadHit(ctx, tx, c.id)
		if err != nil {
			return SearchResult{}, err
		}
		res.Hits = append(res.Hits, h)
	}
	return res, nil
}

// rankCandidates gathers the candidates of every partition and kind in the
// mode of the search, orders them current before superseded and then best first, ties to the higher ID, and cuts
// them to limit. In semantic mode it also counts the candidates the model
// cannot rank (MEM-RET-9). Cosine distance is comparable across partitions, but BM25 is not: it
// depends on the statistics of its own index, so lexical lists are fused by reciprocal rank.
func rankCandidates(ctx context.Context, tx *sql.Tx, partitions []int64, kinds []string, a SearchArgs, model *embed.Model, limit int) (found []candidate, uncovered int64, err error) {
	semantic := a.Mode == ModeSemantic
	var vector []byte
	if semantic {
		vector = encodeVector(model.Embed(a.Query))
	}
	for _, p := range partitions {
		for _, kind := range kinds {
			var part []candidate
			if semantic {
				part, err = semanticCandidates(ctx, tx, p, kind, vector, limit)
			} else {
				part, err = lexicalCandidates(ctx, tx, p, kind, ftsQuery(terms(a.Query), orOperator), limit)
				reciprocalRank(part)
			}
			if err != nil {
				return nil, 0, err
			}
			for i := range part {
				part[i].superseded = kind == kindSuperseded
			}
			found = append(found, part...)
			if semantic {
				n, err := countUncovered(ctx, tx, p, kind)
				if err != nil {
					return nil, 0, err
				}
				uncovered += n
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].superseded != found[j].superseded {
			return !found[i].superseded
		}
		if found[i].score != found[j].score {
			return found[i].score > found[j].score
		}
		return found[i].id > found[j].id
	})
	if len(found) > limit {
		found = found[:limit]
	}
	return found, uncovered, nil
}

// reciprocalRank replaces the scores of one best-first list with 1/(rrfK+rank), a measure that
// means the same in every list.
func reciprocalRank(list []candidate) {
	for i := range list {
		list[i].score = 1 / float64(rrfK+i+1)
	}
}

// selectPartitions returns the partitions the scope selects for the writer's workspace; the global tier
// has one, the workspace tier one per workspace unless all_workspaces is set.
func selectPartitions(ctx context.Context, tx *sql.Tx, scope Scope, workspace string, allWorkspaces bool) (ids []int64, err error) {
	q := sqlPartitionsOfTier
	args := []any{scope}
	if scope == ScopeWorkspace && !allWorkspaces {
		if workspace == model.Empty {
			return nil, refusePrompt(promptSearchWorkspaceRequired, map[string]string{prompts.VarFlag: workspaceFlag})
		}
		q += sqlAndWorkspaceKey
		args = append(args, workspace)
	}
	rows, err := tx.QueryContext(ctx, q+sqlOrderByID, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func scanCandidates(rows *sql.Rows, err error) (out []candidate, scanErr error) {
	if err != nil {
		return nil, err
	}
	defer func() { scanErr = errors.Join(scanErr, rows.Close()) }()
	for rows.Next() {
		var c candidate
		var score sql.NullFloat64
		if err := rows.Scan(&c.id, &score); err != nil {
			return nil, err
		}
		if score.Valid {
			c.score = score.Float64
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// lexicalCandidates ranks one full-text index by BM25 and negates it, so a
// higher score is better and a tie falls to the newer entry.
func lexicalCandidates(ctx context.Context, tx *sql.Tx, partition int64, kind, match string, limit int) ([]candidate, error) {
	table := fmt.Sprintf(ftsTableFmt, kind, partition)
	q := fmt.Sprintf(sqlLexicalCandidates, table)
	rows, err := tx.QueryContext(ctx, q, match, limit)
	return scanCandidates(rows, err)
}

// candidateSource names the entry IDs of a partition's current set or its
// superseded history, so semantic ranking and coverage count the same set the
// lexical index holds.
func candidateSource(kind string, partition int64) string {
	if kind == kindCurrent {
		return fmt.Sprintf(sqlCurrentSource, partition)
	}
	return fmt.Sprintf(sqlSupersededSource, partition)
}

// semanticCandidates scores each candidate entry by its best chunk of the current model: negated cosine
// distance, so a higher score is better. Entries with no usable chunk are not candidates here.
func semanticCandidates(ctx context.Context, tx *sql.Tx, partition int64, kind string, vector []byte, limit int) ([]candidate, error) {
	q := fmt.Sprintf(sqlSemanticCandidates, candidateSource(kind, partition))
	rows, err := tx.QueryContext(ctx, q, vector, embed.ModelIdentity, limit)
	return scanCandidates(rows, err)
}

// countUncovered counts the candidate entries with no chunk of the model, so
// semantic mode can report what it cannot rank and point to lexical
// (MEM-RET-9).
func countUncovered(ctx context.Context, tx *sql.Tx, partition int64, kind string) (int64, error) {
	q := fmt.Sprintf(sqlCountUncovered, candidateSource(kind, partition))
	var n int64
	err := tx.QueryRowContext(ctx, q, embed.ModelIdentity).Scan(&n)
	return n, err
}

// loadHit reads a ranked entry's metadata; it runs only for entries that made the limit.
func loadHit(ctx context.Context, tx *sql.Tx, id int64) (Hit, error) {
	h := Hit{ID: id}
	var current bool
	err := tx.QueryRowContext(ctx, sqlLoadHit, RelationDisputes, RelationExceptionTo, id).
		Scan(&h.Nature, &h.Tier, &h.Title, &h.Author, &h.CreatedAt, &current, &h.Disputed, &h.Exception)
	if err != nil {
		return Hit{}, err
	}
	if !current {
		if h.SupersededBy, err = chainHead(ctx, tx, id); err != nil {
			return Hit{}, err
		}
	}
	return h, nil
}

// Text formats the result as the text the search tool returns: one line per hit and, in semantic mode,
// the count of entries in scope without a semantic representation.
func (r SearchResult) Text() string {
	reg := prompts.Default()
	var b strings.Builder
	if len(r.Hits) == 0 {
		b.WriteString(reg.MustRender(promptSearchEmpty, nil))
	}
	for _, h := range r.Hits {
		var markers strings.Builder
		if h.Disputed {
			markers.WriteString(reg.MustRender(promptSearchMarkerDisputed, nil))
		}
		if h.Exception {
			markers.WriteString(reg.MustRender(promptSearchMarkerException, nil))
		}
		if h.SupersededBy != 0 {
			markers.WriteString(reg.MustRender(promptSearchMarkerSuperseded, map[string]string{
				prompts.VarID: strconv.FormatInt(h.SupersededBy, 10),
			}))
		}
		b.WriteString(reg.MustRender(promptSearchHit, map[string]string{
			prompts.VarID:      strconv.FormatInt(h.ID, 10),
			prompts.VarNature:  string(h.Nature),
			prompts.VarTier:    string(h.Tier),
			prompts.VarTitle:   h.Title,
			prompts.VarAuthor:  h.Author,
			prompts.VarDate:    formatDate(h.CreatedAt),
			prompts.VarMarkers: markers.String(),
		}))
	}
	if r.Semantic {
		b.WriteString(reg.MustRender(promptSearchSemanticUncovered, map[string]string{
			prompts.VarCount: strconv.FormatInt(r.Uncovered, 10),
		}))
	}
	return b.String()
}
