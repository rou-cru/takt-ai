package memory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Nature is what an entry is. It is fixed for the entry's life, so a later
// entry, never an edit, changes what it is. A decoded Nature is always one of
// Natures.
type Nature string

const (
	NatureProposal    Nature = "proposal"
	NatureDecision    Nature = "decision"
	NatureObservation Nature = "observation"
	NatureHypothesis  Nature = "hypothesis"
)

// Scope names the tier an entry lives in, and the tier decides its partition
// and where it is visible, so a search never crosses tiers. A decoded Scope is
// always one of scopes.
type Scope string

const (
	ScopeWorkspace Scope = "workspace"
	ScopeGlobal    Scope = "global"
)

// Relation is the kind of a link between entries (MEM-SCP-4); the kind decides
// whether the entry becomes the new current version or stands beside it, so a
// caller revises and annotates by choosing a kind. A decoded Relation is always
// one of Relations.
type Relation string

const (
	RelationCorrects    Relation = "corrects"
	RelationSupersedes  Relation = "supersedes"
	RelationSupplements Relation = "supplements"
	RelationExceptionTo Relation = "exception-to"
	RelationDisputes    Relation = "disputes"
)

// Principals that reach the service. The principal decides where a caller's
// identity comes from and which session it may close.
const (
	PrincipalCrew     = "crew"
	PrincipalExternal = "external"
)

// authorExternal is the author every external record carries, so a reader can
// tell an adapter-written entry from a crew agent's.
const authorExternal = "external"

// workspaceFlag is the flag an external client passes to get the workspace tier.
const workspaceFlag = "--" + model.FlagWorkspace

// Identity is what the service resolved for a call: the server fills it from MCP
// _meta, never the model (MEM-AUT-7). For the crew, HostSession is the host
// session and Workspace comes from its binding; an external principal uses the
// adapter's session key and the --workspace flag, empty without it.
type Identity struct {
	Principal   string
	HostSession string
	Workspace   string
}

// RelatesTo names the entry a record relates to and how.
type RelatesTo struct {
	ID       int64    `json:"id"`
	Relation Relation `json:"relation"`
}

// RecordArgs are the arguments of a record. Content is the complete body, also for a revision.
// Grants carry these same arguments.
type RecordArgs struct {
	Nature    Nature     `json:"nature"`
	Scope     Scope      `json:"scope"`
	Title     string     `json:"title"`
	Content   string     `json:"content,omitempty"`
	Evidence  string     `json:"evidence,omitempty"`
	RelatesTo *RelatesTo `json:"relates_to,omitempty"`
	UserOrder bool       `json:"user_order,omitempty"`
}

// RecordResult is the outcome of a record; its ID is what a later entry or a
// caller cites, so it is returned at once. Title is the title the entry carries,
// and Retitled says the harness set it instead of the one the author gave.
type RecordResult struct {
	ID       int64
	Title    string
	Retitled bool
}

// RefusalError is a refused call. Its message names the correction, and
// classify returns it as a tool error so the model reads the correction
// instead of an internal failure.
type RefusalError struct{ Message string }

func (e *RefusalError) Error() string { return e.Message }

func refuse(format string, args ...any) error {
	return &RefusalError{Message: fmt.Sprintf(format, args...)}
}

func refusePrompt(id string, vars map[string]string) error {
	return &RefusalError{Message: prompts.Default().MustRender(id, vars)}
}

// sessionKey namespaces a session by principal, so a crew session cannot be addressed as external.
func sessionKey(principal, id string) string { return principal + sessionKeySeparator + id }

func partitionKey(tier Scope, workspace string) string {
	if tier == ScopeGlobal {
		return model.Empty
	}
	return workspace
}

// Natures, scopes and Relations list every valid value; the MCP input schema
// enums, the decoders and the store's CHECK constraints are built from them, so
// the tool schema, the accepted set and the stored set cannot drift.
var (
	Natures   = []Nature{NatureProposal, NatureDecision, NatureObservation, NatureHypothesis}
	scopes    = []Scope{ScopeWorkspace, ScopeGlobal}
	Relations = []Relation{RelationCorrects, RelationSupersedes, RelationSupplements, RelationExceptionTo, RelationDisputes}
)

func (n *Nature) UnmarshalJSON(data []byte) error   { return unmarshalEnum(n, Natures, data) }
func (s *Scope) UnmarshalJSON(data []byte) error    { return unmarshalEnum(s, scopes, data) }
func (r *Relation) UnmarshalJSON(data []byte) error { return unmarshalEnum(r, Relations, data) }

// unmarshalEnum decodes a JSON string into dst only when it is one of valid, so
// an unknown value is refused where it enters and no typed value is invalid.
func unmarshalEnum[T ~string](dst *T, valid []T, data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if !slices.Contains(valid, T(raw)) {
		return fmt.Errorf(texts.MemoryEnumInvalidFmt, raw, valid)
	}
	*dst = T(raw)
	return nil
}

// enumValues lists valid as the untyped values a JSON Schema enum holds.
func enumValues[T ~string](valid []T) []any {
	out := make([]any, len(valid))
	for i, v := range valid {
		out[i] = v
	}
	return out
}

// sqlList renders valid as the body of a SQL IN list.
func sqlList[T ~string](valid []T) string {
	quoted := make([]string, len(valid))
	for i, v := range valid {
		quoted[i] = sqlQuote + string(v) + sqlQuote
	}
	return strings.Join(quoted, model.ListSeparator)
}

func revises(r *RelatesTo) bool {
	return r != nil && (r.Relation == RelationCorrects || r.Relation == RelationSupersedes)
}

// validateArgs applies the argument rules that need no stored fact, so a
// malformed call is refused before it takes the write lock.
func validateArgs(a RecordArgs) error {
	if strings.TrimSpace(a.Title) == model.Empty {
		return refusePrompt(promptTitleRequired, nil)
	}
	if (a.Nature == NatureObservation || a.Nature == NatureDecision) && strings.TrimSpace(a.Evidence) == model.Empty {
		return refusePrompt(promptEvidenceRequired, map[string]string{prompts.VarNature: string(a.Nature)})
	}
	if a.Content == model.Empty {
		return refusePrompt(promptContentRequired, nil)
	}
	return nil
}

// Record writes one entry as the identity in a single write transaction. Every
// refusal is a *RefusalError naming the correction, and a busy store fails as ErrBusy.
func (s *Store) Record(ctx context.Context, id Identity, a RecordArgs) (RecordResult, error) {
	if err := validateArgs(a); err != nil {
		return RecordResult{}, err
	}
	var res RecordResult
	err := s.write(ctx, func(tx *sql.Tx) error {
		w, err := resolveWriter(ctx, tx, id)
		if err != nil {
			return err
		}
		title := a.Title
		if id.Principal != PrincipalExternal {
			if title, err = checkMatrix(ctx, tx, w.agent, a); err != nil {
				return err
			}
		}
		// A crew binding always has a workspace (Bind refuses an empty one); only external can lack it.
		if a.Scope == ScopeWorkspace && w.workspace == model.Empty {
			return refusePrompt(promptRecordWorkspaceRequired, map[string]string{prompts.VarFlag: workspaceFlag})
		}
		var target *entryRef
		if a.RelatesTo != nil {
			if target, err = loadTarget(ctx, tx, a.RelatesTo.ID, a.Scope, w.workspace); err != nil {
				return err
			}
		}
		if revises(a.RelatesTo) {
			if err := checkHead(ctx, tx, a.RelatesTo); err != nil {
				return err
			}
		}
		if err := consumeGrant(ctx, tx, id, a); err != nil {
			return err
		}
		stored := a
		stored.Title = title
		res.Title, res.Retitled = title, title != a.Title
		res.ID, err = insertEntry(ctx, tx, w, stored, target)
		return err
	})
	if err != nil {
		return RecordResult{}, err
	}
	return res, nil
}

// writer is the identity the service resolved for a record.
type writer struct {
	session   string // memory session key, namespaced by principal
	host      string // writer host session stored on the entry; the external key is namespaced
	root      string // binding key of the session's root: the crew root host session, or the external session key itself
	agent     string
	workspace string
}

func resolveWriter(ctx context.Context, tx *sql.Tx, id Identity) (writer, error) {
	if id.Principal == PrincipalExternal {
		key := sessionKey(id.Principal, id.HostSession)
		return writer{session: key, host: key, root: key, agent: authorExternal, workspace: id.Workspace}, nil
	}
	b, found, err := loadBinding(ctx, tx, id.HostSession)
	if err != nil {
		return writer{}, err
	}
	if !found {
		return writer{}, refusePrompt(promptNoBinding, nil)
	}
	return writer{session: sessionKey(PrincipalCrew, b.root), host: id.HostSession, root: b.root, agent: b.agent, workspace: b.workspace}, nil
}

type entryRef struct {
	id        int64
	tier      Scope
	title     string
	partition sql.NullInt64 // set while the entry is in the current set
}

func loadTarget(ctx context.Context, tx *sql.Tx, id int64, scope Scope, writerWorkspace string) (*entryRef, error) {
	t := &entryRef{id: id}
	var workspace string
	err := tx.QueryRowContext(ctx, sqlLoadTarget, t.id).
		Scan(&t.tier, &workspace, &t.title, &t.partition)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, refusePrompt(promptRelatesTargetMissing, map[string]string{prompts.VarID: strconv.FormatInt(t.id, 10)})
	}
	if err != nil {
		return nil, err
	}
	if t.tier != scope {
		return nil, refusePrompt(promptRelatesTargetTier, map[string]string{
			prompts.VarID:    strconv.FormatInt(t.id, 10),
			prompts.VarTier:  string(t.tier),
			prompts.VarScope: string(scope),
		})
	}
	if scope == ScopeWorkspace && workspace != writerWorkspace {
		return nil, refusePrompt(promptRelatesTargetWorkspace, map[string]string{prompts.VarID: strconv.FormatInt(t.id, 10)})
	}
	return t, nil
}

// checkHead refuses a corrects or supersedes whose target is no longer the head of its chain.
func checkHead(ctx context.Context, tx *sql.Tx, r *RelatesTo) error {
	head, err := chainHead(ctx, tx, r.ID)
	if err != nil {
		return err
	}
	if head != r.ID {
		return refusePrompt(promptRelatesNotHead, map[string]string{
			prompts.VarID:   strconv.FormatInt(r.ID, 10),
			prompts.VarHead: strconv.FormatInt(head, 10),
		})
	}
	return nil
}

// consumeGrant requires and consumes the one pending grant that matches these
// exact arguments, so a global-tier or user-order record can only follow the
// user's confirmation of that same call.
func consumeGrant(ctx context.Context, tx *sql.Tx, id Identity, a RecordArgs) error {
	if id.Principal == PrincipalExternal || (a.Scope != ScopeGlobal && !a.UserOrder) {
		return nil
	}
	b, _, err := loadBinding(ctx, tx, id.HostSession)
	if err != nil {
		return err
	}
	grants, err := decodeGrants(b.grants)
	if err != nil {
		return err
	}
	want, err := json.Marshal(a)
	if err != nil {
		return err
	}
	for i, g := range grants {
		have, err := json.Marshal(g)
		if err != nil {
			return err
		}
		if !bytes.Equal(have, want) {
			continue
		}
		rest, err := json.Marshal(append(grants[:i:i], grants[i+1:]...))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, sqlUpdatePendingGrants, string(rest), id.HostSession)
		return err
	}
	return refusePrompt(promptGrantRequired, map[string]string{prompts.VarTool: ToolRecord})
}

func insertEntry(ctx context.Context, tx *sql.Tx, w writer, a RecordArgs, target *entryRef) (int64, error) {
	partition, err := partitionFor(ctx, tx, a.Scope, partitionKey(a.Scope, w.workspace))
	if err != nil {
		return 0, err
	}
	if err := openSession(ctx, tx, w); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, sqlInsertEntry,
		w.session, w.host, w.agent, w.workspace, a.Scope, a.Nature,
		a.Title, a.Content, a.Evidence, a.UserOrder, time.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	entry, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, sqlInsertCurrent, entry, partition); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(sqlInsertCurrentFTS, partition),
		entry, a.Title, a.Content); err != nil {
		return 0, err
	}
	if a.RelatesTo != nil {
		if _, err := tx.ExecContext(ctx, sqlInsertRelation,
			entry, a.RelatesTo.ID, a.RelatesTo.Relation); err != nil {
			return 0, err
		}
	}
	if revises(a.RelatesTo) {
		if err := retire(ctx, tx, target); err != nil {
			return 0, err
		}
	}
	return entry, nil
}

// retire removes a revised entry from the current set and moves its text row to the superseded index.
func retire(ctx context.Context, tx *sql.Tx, t *entryRef) error {
	var title, body string
	p := t.partition.Int64
	err := tx.QueryRowContext(ctx, fmt.Sprintf(sqlSelectCurrentFTS, p), t.id).Scan(&title, &body)
	if err != nil {
		return err
	}
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{fmt.Sprintf(sqlDeleteCurrentFTS, p), []any{t.id}},
		{fmt.Sprintf(sqlInsertSupersededFTS, p), []any{t.id, title, body}},
		{sqlDeleteCurrent, []any{t.id}},
	} {
		if _, err := tx.ExecContext(ctx, stmt.sql, stmt.args...); err != nil {
			return err
		}
	}
	return nil
}

// partitionFor returns the partition of a tier and workspace key, creating it
// on the first entry, so partitions exist only where entries do and every
// search selects one set.
func partitionFor(ctx context.Context, tx *sql.Tx, tier Scope, key string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, sqlSelectPartition, tier, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return createPartition(ctx, tx, tier, key)
	}
	return id, err
}

// openSession creates the session record with its first entry; on that first entry, the pending
// continuity of the root's binding (crew binding, or the external session's own row) becomes the session's target and is cleared (MEM-OPS-5).
func openSession(ctx context.Context, tx *sql.Tx, w writer) error {
	var exists int
	err := tx.QueryRowContext(ctx, sqlSessionExists, w.session).Scan(&exists)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	target := model.Empty
	root, found, err := loadBinding(ctx, tx, w.root)
	if err != nil {
		return err
	}
	if found && root.continuity != model.Empty {
		target = root.continuity
		if _, err := tx.ExecContext(ctx, sqlClearPendingContinuity, w.root); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, sqlInsertSession,
		w.session, w.workspace, target)
	return err
}
