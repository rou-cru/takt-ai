package memory

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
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
	if strings.TrimSpace(objective) == model.Empty || strings.TrimSpace(state) == model.Empty {
		return RecordedClose{}, refusePrompt(promptCloseFieldsRequired, nil)
	}
	var c RecordedClose
	err := s.write(ctx, func(tx *sql.Tx) error {
		w, err := resolveWriter(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireRoot(id, w.root); err != nil {
			return err
		}
		var first, last sql.NullInt64
		err = tx.QueryRowContext(ctx, sqlCloseRange, w.session, w.session).Scan(&first, &last)
		if err != nil {
			return err
		}
		if !first.Valid {
			return refusePrompt(promptCloseNothingNew, nil)
		}
		res, err := tx.ExecContext(ctx, sqlInsertClose, w.session, first.Int64, last.Int64, objective, state)
		if err != nil {
			return err
		}
		rowid, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, sqlInsertCloseFTS, rowid, objective, state); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, sqlClearRootGrants, emptyGrants, w.root); err != nil {
			return err
		}
		c = RecordedClose{Session: w.session, FirstSequence: first.Int64, LastSequence: last.Int64, Objective: objective, State: state}
		return nil
	})
	return c, err
}

// requireRoot refuses a crew caller that is not the root of its own binding; an external
// caller always acts on its own session.
func requireRoot(id Identity, root string) error {
	if id.Principal == PrincipalCrew && root != id.HostSession {
		return refusePrompt(promptRootOnly, nil)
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
		if err := requireRoot(id, w.root); err != nil {
			return err
		}
		var exists int
		err = tx.QueryRowContext(ctx, sqlSessionExists, w.session).Scan(&exists)
		if err == nil {
			return refusePrompt(promptContinueAlreadyFixed, nil)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if previousID != model.Empty {
			if err := checkContinuationTarget(ctx, tx, id, previousID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, sqlUpsertContinuity,
			w.host, w.root, w.agent, w.workspace, previousID, emptyGrants)
		return err
	})
	if err != nil {
		return model.Empty, err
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
	crewPrefix := sessionKey(PrincipalCrew, model.Empty)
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
	err := tx.QueryRowContext(ctx, sqlContinuityTarget, sessionKey(PrincipalCrew, root)).Scan(&target)
	if err == nil {
		return target, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return model.Empty, err
	}
	pending, _, err := loadBinding(ctx, tx, root)
	return pending.continuity, err
}

func checkContinuationTarget(ctx context.Context, tx *sql.Tx, id Identity, target string) error {
	if id.Principal == PrincipalExternal && strings.HasPrefix(target, sessionKey(PrincipalCrew, model.Empty)) {
		return refusePrompt(promptContinueCrewFromExternal, map[string]string{
			prompts.VarTarget: strconv.Quote(target),
			prompts.VarTool:   ToolSessions,
		})
	}
	var lastClose, lastEntry int64
	err := tx.QueryRowContext(ctx, sqlCloseAndEntryHeads, target, target).Scan(&lastClose, &lastEntry)
	if err != nil {
		return err
	}
	if lastEntry == 0 {
		return refusePrompt(promptContinueTargetMissing, map[string]string{
			prompts.VarTarget: strconv.Quote(target),
			prompts.VarTool:   ToolSessions,
		})
	}
	if !isClosed(lastClose, lastEntry) {
		return refusePrompt(promptContinueTargetNotClosed, map[string]string{
			prompts.VarTarget: strconv.Quote(target),
			prompts.VarTool:   ToolSessions,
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
	Nature  Nature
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
	hit := sqlNoHit
	where := model.Empty
	var args []any
	args = append(args, all, workspace)
	if len(words) > 0 {
		titles := make([]string, len(words))
		var likes []any
		for i, word := range words {
			titles[i] = sqlTitleLike
			likes = append(likes, likeWildcard+likeEscaper.Replace(word)+likeWildcard)
		}
		hit = sqlCloseHit
		where = sqlSessionMatchOpen + strings.Join(titles, andOperator) + sqlSessionMatchClose
		args = append([]any{ftsQuery(words, andOperator)}, args...)
		args = append(args, strings.TrimSpace(query))
		args = append(args, likes...)
	}
	args = append(args, limit)
	return sqlSessionsSelect + hit + sqlSessionsFrom + where + sqlSessionsTail, args
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// fillSession loads a listed session's closes and bounded chronology and
// derives its state, so Sessions never returns an ID without what a caller
// needs to choose it.
func fillSession(ctx context.Context, tx *sql.Tx, info *SessionInfo, lastEntry int64, own string) error {
	var lastClose int64
	rows, err := tx.QueryContext(ctx, sqlSessionCloses, info.ID)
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
	rows, err = tx.QueryContext(ctx, sqlSessionChronology, info.ID, chronologyLimit)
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
	if err := tx.QueryRowContext(ctx, sqlSessionEntryCount, info.ID).Scan(&total); err != nil {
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
		return reg.MustRender(promptSessionsEmpty, nil)
	}
	var b strings.Builder
	for _, info := range list {
		workspace := model.Empty
		if info.Workspace != model.Empty {
			workspace = reg.MustRender(promptSessionWorkspace, map[string]string{
				prompts.VarWorkspace: info.Workspace,
			})
		}
		b.WriteString(reg.MustRender(promptSessionHeader, map[string]string{
			prompts.VarID:        info.ID,
			prompts.VarState:     info.State,
			prompts.VarWorkspace: workspace,
		}))
		for _, c := range info.Closes {
			b.WriteString(reg.MustRender(promptSessionCloseLine, map[string]string{
				prompts.VarObjective: c.Objective,
				prompts.VarState:     c.State,
			}))
		}
		if info.Omitted > 0 {
			b.WriteString(reg.MustRender(promptSessionOmitted, map[string]string{
				prompts.VarCount: strconv.Itoa(info.Omitted),
			}))
		}
		for _, l := range info.Chronology {
			applicability := kindCurrent
			if !l.Current {
				applicability = kindSuperseded
			}
			b.WriteString(reg.MustRender(promptSessionEntryLine, map[string]string{
				prompts.VarID:            strconv.FormatInt(l.ID, 10),
				prompts.VarTitle:         l.Title,
				prompts.VarNature:        string(l.Nature),
				prompts.VarAuthor:        l.Author,
				prompts.VarApplicability: applicability,
			}))
		}
	}
	return strings.TrimRight(b.String(), model.Newline)
}
