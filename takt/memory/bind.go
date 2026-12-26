package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// emptyGrants is the stored form of a binding with no pending grants, so a
// binding always holds decodable JSON.
const emptyGrants = "[]"

// BindArgs is one crew bind. The hook sends it before every memory call.
type BindArgs struct {
	// HostSession is the runtime's session ID of the caller.
	HostSession string `json:"host_session"`
	// Agent is the caller's current agent; it is refreshed on every bind.
	Agent string `json:"agent"`
	// ClaimedRoot is the top of the parentID chain, or the session itself.
	ClaimedRoot string `json:"claimed_root"`
	// Workspace is the workspace key the binding is created with.
	Workspace string `json:"workspace"`
	// Grants are the record arguments the user approved for this call.
	Grants []RecordArgs `json:"grants,omitempty"`
	// Record is a record the caller is about to ask the user to approve: Bind checks it
	// against the traceability matrix and answers the title it will carry.
	Record *RecordArgs `json:"record,omitempty"`
}

// BindResult is what a bind answers.
type BindResult struct {
	// Title is the title the bind's Record will carry; empty without a Record.
	Title string `json:"title,omitempty"`
}

// Bind upserts the crew binding of a host session and appends the approved grants to its
// pending grants. An existing binding keeps its root; for a new one, a claimed root that is
// itself bound resolves to that binding's root. The record and every grant must pass the
// traceability matrix Record applies, so a record the matrix refuses is never put to the
// user and leaves no grant.
func (s *Store) Bind(ctx context.Context, a BindArgs) (BindResult, error) {
	if a.HostSession == model.Empty || a.ClaimedRoot == model.Empty || a.Workspace == model.Empty || a.Agent == model.Empty {
		return BindResult{}, refuse(texts.MemoryBindFieldsRequired)
	}
	var res BindResult
	err := s.write(ctx, func(tx *sql.Tx) error {
		var err error
		if res.Title, err = checkBindMatrix(ctx, tx, a); err != nil {
			return err
		}
		b, found, err := loadBinding(ctx, tx, a.HostSession)
		if err != nil {
			return err
		}
		pending := []RecordArgs{}
		if found {
			if pending, err = decodeGrants(b.grants); err != nil {
				return err
			}
		}
		pending = append(pending, a.Grants...)
		grants, err := json.Marshal(pending)
		if err != nil {
			return err
		}
		if found {
			_, err = tx.ExecContext(ctx, sqlUpdateBindingAgent,
				a.Agent, string(grants), a.HostSession)
		} else {
			root := a.ClaimedRoot
			claimed, ok, lerr := loadBinding(ctx, tx, a.ClaimedRoot)
			if lerr != nil {
				return lerr
			}
			if ok {
				root = claimed.root
			}
			_, err = tx.ExecContext(ctx, sqlInsertBinding,
				a.HostSession, root, a.Agent, a.Workspace, string(grants))
		}
		return err
	})
	if err != nil {
		return BindResult{}, err
	}
	return res, nil
}

// checkBindMatrix applies the traceability matrix to every grant and to the
// record about to be put to the user, answering the title that record carries.
func checkBindMatrix(ctx context.Context, tx *sql.Tx, a BindArgs) (string, error) {
	for _, g := range a.Grants {
		if _, err := checkMatrix(ctx, tx, a.Agent, g); err != nil {
			return model.Empty, err
		}
	}
	if a.Record == nil {
		return model.Empty, nil
	}
	return checkMatrix(ctx, tx, a.Agent, *a.Record)
}

type binding struct {
	root, agent, workspace, continuity, grants string
}

func loadBinding(ctx context.Context, tx *sql.Tx, hostSession string) (binding, bool, error) {
	var b binding
	err := tx.QueryRowContext(ctx, sqlSelectBinding, hostSession).Scan(&b.root, &b.agent, &b.workspace, &b.continuity, &b.grants)
	if errors.Is(err, sql.ErrNoRows) {
		return binding{}, false, nil
	}
	return b, err == nil, err
}

func decodeGrants(raw string) ([]RecordArgs, error) {
	var grants []RecordArgs
	err := json.Unmarshal([]byte(raw), &grants)
	return grants, err
}
