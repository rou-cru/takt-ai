package memory

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/prompts"
)

// States of a listed session, so a caller can tell a closed session from one it
// can still add to, and its own session from another's.
const (
	SessionClosed  = "closed"
	SessionOpen    = "open"
	SessionCurrent = "current" // the caller's own open session
)

// chronologyLimit bounds the entry lines listed per session, so a long session never floods a listing;
// the most recent entries are shown and the earlier ones are counted.
const chronologyLimit = 20

// defaultSearchLimit is the limit a caller gets when it sends none, so an
// unbounded query never returns the whole store.
const defaultSearchLimit = 10

// RecordedClose is a recorded close and the sequence range it covers, so a
// caller can see which entries its objective and state describe.
type RecordedClose struct {
	Session       string
	FirstSequence int64
	LastSequence  int64
	Objective     string
	State         string
}

// isClosed defines a closed session: it was closed and committed nothing after its last close,
// so a new entry reopens it.
func isClosed(lastClose, lastEntry int64) bool { return lastClose > 0 && lastClose >= lastEntry }

// CloseSession records the objective, state and sequence range of entries
// committed since the previous close, and clears its bindings' unconsumed
// grants. A crew caller must be its own binding's root; an external caller
// closes its own session. Nothing new to close is refused.
func (s *Store) CloseSession(ctx context.Context, id Identity, objective, state string) (RecordedClose, error) {
	if strings.TrimSpace(objective) == "" || strings.TrimSpace(state) == "" {
		return RecordedClose{}, refusePrompt("refusal.memory.close_fields_required", nil)
	}
	var c RecordedClose
	err := s.write(ctx, func(tx *sql.Tx) error {
		w, err := resolveWriter(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireRoot(id, w); err != nil {
			return err
		}
		var first, last sql.NullInt64
		err = tx.QueryRowContext(ctx, `SELECT MIN(id), MAX(id) FROM entries WHERE session = ?
			AND id > (SELECT COALESCE(MAX(last_sequence), 0) FROM closes WHERE session = ?)`, w.session, w.session).Scan(&first, &last)
		if err != nil {
			return err
		}
		if !first.Valid {
			return refusePrompt("refusal.memory.close_nothing_new", nil)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO closes (session, first_sequence, last_sequence, objective, state)
			VALUES (?, ?, ?, ?, ?)`, w.session, first.Int64, last.Int64, objective, state)
		if err != nil {
			return err
		}
		rowid, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO closes_fts (rowid, objective, state) VALUES (?, ?, ?)`, rowid, objective, state); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE bindings SET pending_grants = ? WHERE root = ?`, emptyGrants, w.root); err != nil {
			return err
		}
		c = RecordedClose{Session: w.session, FirstSequence: first.Int64, LastSequence: last.Int64, Objective: objective, State: state}
		return nil
	})
	return c, err
}

// requireRoot refuses a crew caller that is not the root of its own binding; an external
// caller always acts on its own session.
func requireRoot(id Identity, w writer) error {
	if id.Principal == PrincipalCrew && w.root != id.HostSession {
		return refusePrompt("tool.memory.root_only", nil)
	}
	return nil
}

// ContinueSession declares, replaces, or (with an empty previousID) withdraws
// the pending continuity of the caller's session and returns the pending
// declaration (MEM-OPS-5). The target must be a closed session, of any
// workspace, and an external principal cannot name a crew session. Once the
// caller's session has its first entry the declaration is fixed; an external
// caller keeps it in a bindings row keyed by its own session.
func (s *Store) ContinueSession(ctx context.Context, id Identity, previousID string) (string, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		w, err := resolveWriter(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireRoot(id, w); err != nil {
			return err
		}
		var exists int
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, w.session).Scan(&exists)
		if err == nil {
			return refusePrompt("refusal.memory.continue_already_fixed", nil)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if previousID != "" {
			if err := checkContinuationTarget(ctx, tx, id, previousID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO bindings (host_session, root, agent, workspace, pending_continuity, pending_grants)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_session) DO UPDATE SET pending_continuity = excluded.pending_continuity`,
			w.host, w.root, w.agent, w.workspace, previousID, emptyGrants)
		return err
	})
	if err != nil {
		return "", err
	}
	return previousID, nil
}

// Continuations lists the crew root sessions that root continued, oldest first (MEM-OPS-5), following
// each session's continuity: the declaration fixed by its first entry, or, before it has one, the pending
// declaration. A target that is not a crew session ends the chain, since it has no execution history.
func (s *Store) Continuations(ctx context.Context, root string) ([]string, error) {
	tx, err := s.reader.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	crewPrefix := sessionKey(PrincipalCrew, "")
	seen := map[string]bool{root: true}
	var chain []string
	for current := root; ; {
		target, err := continuityOf(ctx, tx, current)
		if err != nil {
			return nil, err
		}
		previous, crew := strings.CutPrefix(target, crewPrefix)
		if !crew || seen[previous] {
			return chain, nil
		}
		seen[previous] = true
		chain = append([]string{previous}, chain...)
		current = previous
	}
}

// continuityOf is the session a crew root continues: the target its first
// entry fixed, else its pending declaration, else none. The first entry wins,
// so a declared link cannot change once the session has history.
func continuityOf(ctx context.Context, tx *sql.Tx, root string) (string, error) {
	var target string
	err := tx.QueryRowContext(ctx, `SELECT continuity_target FROM sessions WHERE id = ?`, sessionKey(PrincipalCrew, root)).Scan(&target)
	if err == nil {
		return target, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	pending, _, err := loadBinding(ctx, tx, root)
	return pending.continuity, err
}

func checkContinuationTarget(ctx context.Context, tx *sql.Tx, id Identity, target string) error {
	if id.Principal == PrincipalExternal && strings.HasPrefix(target, sessionKey(PrincipalCrew, "")) {
		return refusePrompt("refusal.memory.continue_crew_from_external", map[string]string{
			"target": strconv.Quote(target),
			"tool":   ToolSessions,
		})
	}
	var lastClose, lastEntry int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT MAX(last_sequence) FROM closes WHERE session = ?), 0),
		COALESCE((SELECT MAX(id) FROM entries WHERE session = ?), 0)`, target, target).Scan(&lastClose, &lastEntry)
	if err != nil {
		return err
	}
	if lastEntry == 0 {
		return refusePrompt("refusal.memory.continue_target_missing", map[string]string{
			"target": strconv.Quote(target),
			"tool":   ToolSessions,
		})
	}
	if !isClosed(lastClose, lastEntry) {
		return refusePrompt("refusal.memory.continue_target_not_closed", map[string]string{
			"target": strconv.Quote(target),
			"tool":   ToolSessions,
		})
	}
	return nil
}

// SessionClose is one close of a listed session: the objective and state
// recorded then, which the listing shows before the chronology.
type SessionClose struct {
	Objective string
	State     string
}

// SessionLine is one entry of a session chronology; it never carries a body (MEM-AUT-5).
type SessionLine struct {
	ID      int64
	Title   string
	Nature  string
	Author  string
	Current bool // false when a corrects or supersedes relation retired the entry
}

// SessionInfo is one session of a listing. ID is the value ContinueSession
// accepts, and Chronology is bounded to the most recent entries with Omitted
// counting the rest, so a long session never floods the listing.
type SessionInfo struct {
	ID         string
	Workspace  string
	State      string
	Closes     []SessionClose
	Omitted    int // earlier entries not shown in Chronology
	Chronology []SessionLine
}

// Sessions lists the sessions with records in the caller's workspace, or in
// every workspace, most recent first. A query keeps the session it names by ID
// and those whose close objectives, states or entry titles match, close matches
// first. Bindings, pending continuity and grants are never listed.
func (s *Store) Sessions(ctx context.Context, id Identity, query string, allWorkspaces bool, limit int) ([]SessionInfo, error) {
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	tx, err := s.reader.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	w, err := resolveWriter(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	q, args := sessionsQuery(query, allWorkspaces, w.workspace, limit)
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var out []SessionInfo
	lastEntries := map[string]int64{}
	for rows.Next() {
		var info SessionInfo
		var hit, last int64
		if err := rows.Scan(&info.ID, &info.Workspace, &hit, &last); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		lastEntries[info.ID] = last
		out = append(out, info)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range out {
		if err := fillSession(ctx, tx, &out[i], lastEntries[out[i].ID], w.session); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sessionsQuery builds the listing query so a close match outranks a title
// match, which keeps the sessions a caller described by its objective at the
// top; columns are session, workspace, close-match flag, last entry.
func sessionsQuery(query string, all bool, workspace string, limit int) (string, []any) {
	words := strings.Fields(query)
	hit := "0"
	where := ""
	var args []any
	args = append(args, all, workspace)
	if len(words) > 0 {
		titles := make([]string, len(words))
		var likes []any
		for i, word := range words {
			titles[i] = `t.title LIKE ? ESCAPE '\'`
			likes = append(likes, "%"+likeEscaper.Replace(word)+"%")
		}
		hit = `CASE WHEN s.id IN (SELECT c.session FROM closes c WHERE c.rowid IN
			(SELECT rowid FROM closes_fts WHERE closes_fts MATCH ?)) THEN 1 ELSE 0 END`
		where = ` AND (hit = 1 OR s.id = ? OR EXISTS (SELECT 1 FROM entries t WHERE t.session = s.id AND ` + strings.Join(titles, " AND ") + `))`
		args = append([]any{ftsQuery(words, " AND ")}, args...)
		args = append(args, strings.TrimSpace(query))
		args = append(args, likes...)
	}
	args = append(args, limit)
	return `SELECT s.id, s.workspace, ` + hit + ` AS hit, MAX(e.id) AS last FROM sessions s JOIN entries e ON e.session = s.id
		WHERE (? OR s.workspace = ?)` + where + ` GROUP BY s.id ORDER BY hit DESC, last DESC LIMIT ?`, args
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// fillSession loads a listed session's closes and bounded chronology and
// derives its state, so Sessions never returns an ID without what a caller
// needs to choose it.
func fillSession(ctx context.Context, tx *sql.Tx, info *SessionInfo, lastEntry int64, own string) error {
	var lastClose int64
	rows, err := tx.QueryContext(ctx, `SELECT objective, state, last_sequence FROM closes WHERE session = ? ORDER BY rowid`, info.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c SessionClose
		if err := rows.Scan(&c.Objective, &c.State, &lastClose); err != nil {
			return errors.Join(err, rows.Close())
		}
		info.Closes = append(info.Closes, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	switch {
	case isClosed(lastClose, lastEntry):
		info.State = SessionClosed
	case info.ID == own:
		info.State = SessionCurrent
	default:
		info.State = SessionOpen
	}
	rows, err = tx.QueryContext(ctx, `SELECT e.id, e.title, e.nature, e.author, c.entry_id IS NOT NULL
		FROM entries e LEFT JOIN current c ON c.entry_id = e.id WHERE e.session = ? ORDER BY e.id DESC LIMIT ?`, info.ID, chronologyLimit)
	if err != nil {
		return err
	}
	for rows.Next() {
		var l SessionLine
		if err := rows.Scan(&l.ID, &l.Title, &l.Nature, &l.Author, &l.Current); err != nil {
			return errors.Join(err, rows.Close())
		}
		info.Chronology = append([]SessionLine{l}, info.Chronology...)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE session = ?`, info.ID).Scan(&total); err != nil {
		return err
	}
	info.Omitted = total - len(info.Chronology)
	return nil
}

// FormatSessions renders a listing as the text the sessions tool returns,
// including the count of omitted entries, so a caller knows the chronology is
// partial.
func FormatSessions(list []SessionInfo) string {
	reg := prompts.Default()
	if len(list) == 0 {
		return reg.MustRender("directive.memory.sessions_empty", nil)
	}
	var b strings.Builder
	for _, info := range list {
		workspace := ""
		if info.Workspace != "" {
			workspace = reg.MustRender("directive.memory.session_workspace", map[string]string{
				"workspace": info.Workspace,
			})
		}
		b.WriteString(reg.MustRender("directive.memory.session_header", map[string]string{
			"id":        info.ID,
			"state":     info.State,
			"workspace": workspace,
		}))
		for _, c := range info.Closes {
			b.WriteString(reg.MustRender("directive.memory.session_close_line", map[string]string{
				"objective": c.Objective,
				"state":     c.State,
			}))
		}
		if info.Omitted > 0 {
			b.WriteString(reg.MustRender("directive.memory.session_omitted", map[string]string{
				"count": strconv.Itoa(info.Omitted),
			}))
		}
		for _, l := range info.Chronology {
			applicability := "current"
			if !l.Current {
				applicability = "superseded"
			}
			b.WriteString(reg.MustRender("directive.memory.session_entry_line", map[string]string{
				"id":            strconv.FormatInt(l.ID, 10),
				"title":         l.Title,
				"nature":        l.Nature,
				"author":        l.Author,
				"applicability": applicability,
			}))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
