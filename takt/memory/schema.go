package memory

import (
	"context"
	"database/sql"
	"fmt"
)

// ftsTokenizer is shared by every full-text index, so one query tokenizes the
// same way against every partition.
const ftsTokenizer = "tokenize = 'unicode61 remove_diacritics 2'"

// schemaStatements lists the tables of the store in creation order, because
// indexes and the current set refer to tables created before them; timestamps
// are Unix milliseconds. The closed sets (nature, tier, relation kind) are
// CHECK constraints built from the Go lists, so the store refuses a value the
// decoders could not produce.
var schemaStatements = []string{
	`CREATE TABLE entries (
		id INTEGER PRIMARY KEY,
		session TEXT NOT NULL,
		writer_host_session TEXT NOT NULL,
		author TEXT NOT NULL,
		workspace TEXT NOT NULL,
		tier TEXT NOT NULL CHECK (tier IN (` + sqlList(scopes) + `)),
		nature TEXT NOT NULL CHECK (nature IN (` + sqlList(Natures) + `)),
		title TEXT NOT NULL,
		body TEXT NOT NULL,
		evidence TEXT NOT NULL,
		user_order INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE TABLE relations (
		source INTEGER NOT NULL,
		target INTEGER NOT NULL,
		kind TEXT NOT NULL CHECK (kind IN (` + sqlList(Relations) + `))
	)`,
	`CREATE INDEX relations_target ON relations (target)`,
	`CREATE INDEX relations_source ON relations (source)`,
	`CREATE TABLE partitions (
		id INTEGER PRIMARY KEY,
		tier TEXT NOT NULL CHECK (tier IN (` + sqlList(scopes) + `)),
		workspace_key TEXT NOT NULL,
		UNIQUE (tier, workspace_key)
	)`,
	`CREATE TABLE current (
		entry_id INTEGER PRIMARY KEY,
		partition_id INTEGER NOT NULL
	)`,
	`CREATE INDEX current_partition ON current (partition_id)`,
	`CREATE INDEX entries_session ON entries (session, id)`,
	`CREATE TABLE sessions (
		id TEXT PRIMARY KEY,
		workspace TEXT NOT NULL,
		continuity_target TEXT NOT NULL
	)`,
	`CREATE INDEX sessions_workspace ON sessions (workspace)`,
	`CREATE TABLE bindings (
		host_session TEXT PRIMARY KEY,
		root TEXT NOT NULL,
		agent TEXT NOT NULL,
		workspace TEXT NOT NULL,
		pending_continuity TEXT NOT NULL,
		pending_grants TEXT NOT NULL
	)`,
	`CREATE INDEX bindings_root ON bindings (root)`,
	`CREATE TABLE closes (
		session TEXT NOT NULL,
		first_sequence INTEGER NOT NULL,
		last_sequence INTEGER NOT NULL,
		objective TEXT NOT NULL,
		state TEXT NOT NULL
	)`,
	`CREATE INDEX closes_session ON closes (session)`,
	`CREATE VIRTUAL TABLE closes_fts USING fts5(objective, state, ` + ftsTokenizer + `)`,
	`CREATE TABLE chunks (
		entry_id INTEGER NOT NULL,
		ordinal INTEGER NOT NULL,
		model_identity TEXT NOT NULL,
		vector BLOB NOT NULL,
		PRIMARY KEY (entry_id, model_identity, ordinal)
	)`,
}

// applySchema creates every table.
func applySchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range schemaStatements {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// createPartition gives a tier and workspace key their own partition and
// full-text tables over title and body, named by partition ID, so one
// workspace never matches another's query. It runs in the caller's write
// transaction.
func createPartition(ctx context.Context, tx *sql.Tx, tier Scope, workspaceKey string) (int64, error) {
	res, err := tx.ExecContext(ctx, sqlInsertPartition, tier, workspaceKey)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, kind := range []string{kindCurrent, kindSuperseded} {
		ddl := fmt.Sprintf(sqlCreateFTS, kind, id, ftsTokenizer)
		if _, err := tx.ExecContext(ctx, ddl); err != nil {
			return 0, err
		}
	}
	return id, nil
}
