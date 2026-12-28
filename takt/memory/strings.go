package memory

import (
	"maps"
	"net/http"
)

// The memory command surface: the words and flags of `takt-ai memory`, shared by the CLI and the
// launcher of a detached owner.
const (
	CommandName  = "memory"
	CommandServe = "serve"
	CommandMCP   = "mcp"
	CommandStart = "start"
	FlagCrew     = PrincipalCrew
	FlagInit     = "init"
)

// Where the owner is reached and launched: the socket network, the placeholder URL host the transport
// ignores, the client version, and the directory name under the state directory.
const (
	socketNetwork = "unix"
	endpointBase  = "http://memory"
	clientVersion = "1"
	dialOp        = "dial"
	memoryDirName = "memory"
)

// HTTP headers the stateless Streamable HTTP handler requires of a relayed POST.
const (
	headerContentType       = "Content-Type"
	headerAccept            = "Accept"
	mimeJSON                = "application/json"
	acceptJSONOrEventStream = mimeJSON + ", text/event-stream"
)

// JSON-RPC message members the adapter reads and writes, and the MCP tool-call method the go-sdk serves unexported.
const (
	rpcKeyJSONRPC      = "jsonrpc"
	rpcVersion         = "2.0"
	rpcKeyID           = "id"
	rpcKeyError        = "error"
	rpcKeyCode         = "code"
	rpcKeyMessage      = "message"
	rpcKeyParams       = "params"
	rpcKeyMeta         = "_meta"
	rpcMethodToolsCall = "tools/call"
)

// protocolNames is the memory service protocol a plugin speaks to the owner, keyed by JS identifiers.
var protocolNames = map[string]string{
	"endpoint_base":               endpointBase,
	"http_method":                 http.MethodPost,
	"header_content_type":         headerContentType,
	"header_accept":               headerAccept,
	"mime_json":                   mimeJSON,
	"accept_json_or_event_stream": acceptJSONOrEventStream,
	"rpc_key_jsonrpc":             rpcKeyJSONRPC,
	"rpc_version":                 rpcVersion,
	"rpc_method_tools_call":       rpcMethodToolsCall,
	"fence_backtick":              fenceBacktick,
}

// ProtocolNames returns the memory service protocol injected into the memory plugin: the endpoint
// base, the HTTP method and headers of a relayed POST, the JSON-RPC version and tool-call method, and the
// markdown code fence.
func ProtocolNames() map[string]string {
	return maps.Clone(protocolNames)
}

// Store DSN query parameters: the busy wait and WAL journal of the writer, which takes its lock up front.
const (
	dsnPragma          = "_pragma"
	dsnJournalWAL      = "journal_mode(WAL)"
	dsnTxLock          = "_txlock"
	dsnTxLockImmediate = "immediate"
	walSuffix          = "-wal"
	shmSuffix          = "-shm"
)

// Text tokens: the line-end cutset, markdown heading and fence markers, and the separators of session
// keys, matrix titles and dotted argument paths.
const (
	lineEndCutset       = "\r\n"
	headingMarker       = "#"
	fenceBacktick       = "```"
	fenceTilde          = "~~~"
	sessionKeySeparator = ":"
	titleSeparator      = ": "
	argPathSeparator    = "."
)

// Workspace key resolution: the git subcommands it runs and the key of an unnamed directory.
const (
	gitRemote           = "remote"
	gitGetURL           = "get-url"
	gitOrigin           = "origin"
	gitShowToplevel     = "--show-toplevel"
	unknownWorkspaceKey = "unknown"
)

// Tool argument paths that carry an enum in the input schema.
const (
	argNature            = "nature"
	argScope             = "scope"
	argRelatesToRelation = "relates_to.relation"
	argMode              = "mode"
)

// Prompt registry IDs of the refusals the service returns.
const (
	promptNotReady                        = "refusal.memory.not_ready"
	promptNoHostSession                   = "refusal.memory.no_host_session"
	promptNoSessionKey                    = "refusal.memory.no_session_key"
	promptNoBinding                       = "refusal.memory.no_binding"
	promptTitleRequired                   = "refusal.memory.title_required"
	promptEvidenceRequired                = "refusal.memory.evidence_required"
	promptContentRequired                 = "refusal.memory.content_required"
	promptRecordWorkspaceRequired         = "refusal.memory.record_workspace_required"
	promptRelatesTargetMissing            = "refusal.memory.relates_target_missing"
	promptRelatesTargetTier               = "refusal.memory.relates_target_tier"
	promptRelatesTargetWorkspace          = "refusal.memory.relates_target_workspace"
	promptRelatesNotHead                  = "refusal.memory.relates_not_head"
	promptGrantRequired                   = "refusal.memory.grant_required"
	promptMatrixSupplementHint            = "refusal.memory.matrix_supplement_hint"
	promptMatrixSupersedeHint             = "refusal.memory.matrix_supersede_hint"
	promptMatrixRootTitle                 = "refusal.memory.matrix_root_title"
	promptMatrixRootDisputes              = "refusal.memory.matrix_root_disputes"
	promptMatrixNonAuthor                 = "refusal.memory.matrix_non_author"
	promptMatrixOnlyQACreatesRoot         = "refusal.memory.matrix_only_qa_creates_root"
	promptMatrixMissingRelation           = "refusal.memory.matrix_missing_relation"
	promptMatrixSupplementsRoot           = "refusal.memory.matrix_supplements_root"
	promptMatrixInvalidRelation           = "refusal.memory.matrix_invalid_relation"
	promptMatrixNotAChain                 = "refusal.memory.matrix_not_a_chain"
	promptMatrixWrongColumnOwner          = "refusal.memory.matrix_wrong_column_owner"
	promptReadNotFound                    = "refusal.memory.read_not_found"
	promptReadSectionNotFound             = "refusal.memory.read_section_not_found"
	promptSearchQueryRequired             = "refusal.memory.search_query_required"
	promptSearchNoTerms                   = "refusal.memory.search_no_terms"
	promptSearchInvalidLimit              = "refusal.memory.search_invalid_limit"
	promptSearchAllWorkspacesScope        = "refusal.memory.search_all_workspaces_scope"
	promptSearchSemanticUnavailable       = "refusal.memory.search_semantic_unavailable"
	promptSearchWorkspaceRequired         = "refusal.memory.search_workspace_required"
	promptCloseFieldsRequired             = "refusal.memory.close_fields_required"
	promptCloseNothingNew                 = "refusal.memory.close_nothing_new"
	promptRootOnly                        = "tool.memory.root_only"
	promptContinueAlreadyFixed            = "refusal.memory.continue_already_fixed"
	promptContinueCrewFromExternal        = "refusal.memory.continue_crew_from_external"
	promptContinueTargetMissing           = "refusal.memory.continue_target_missing"
	promptContinueTargetNotClosed         = "refusal.memory.continue_target_not_closed"
	promptEntryMissing                    = "refusal.memory.entry_missing"
	promptEntrySupersededDuringResolution = "refusal.memory.entry_superseded_during_resolution"
	promptEntryWrongSession               = "refusal.memory.entry_wrong_session"
	promptEntrySuperseded                 = "refusal.memory.entry_superseded"
	promptEntriesRefused                  = "refusal.memory.entries_refused"
)

// Prompt registry IDs of the tool output the service renders.
const (
	promptRecorded                = "directive.memory.recorded"
	promptRecordedRetitled        = "directive.memory.recorded_retitled"
	promptContinueWithdrawn       = "directive.memory.continue_withdrawn"
	promptContinuePending         = "directive.memory.continue_pending"
	promptSessionClosed           = "directive.memory.session_closed"
	promptReadHeader              = "directive.memory.read_header"
	promptReadEvidence            = "directive.memory.read_evidence"
	promptReadUserOrder           = "directive.memory.read_user_order"
	promptReadSuperseded          = "directive.memory.read_superseded"
	promptReadRelationOutgoing    = "directive.memory.read_relation_outgoing"
	promptReadRelationIncoming    = "directive.memory.read_relation_incoming"
	promptReadOutlineItem         = "directive.memory.read_outline_item"
	promptReadOutline             = "directive.memory.read_outline"
	promptReadSupplementHeader    = "directive.memory.read_supplement_header"
	promptReadUntitledSection     = "directive.memory.read_untitled_section"
	promptSearchEmpty             = "directive.memory.search_empty"
	promptSearchHit               = "directive.memory.search_hit"
	promptSearchMarkerSuperseded  = "directive.memory.search_marker_superseded"
	promptSearchMarkerDisputed    = "directive.memory.search_marker_disputed"
	promptSearchMarkerException   = "directive.memory.search_marker_exception"
	promptSearchSemanticUncovered = "directive.memory.search_semantic_uncovered"
	promptSessionsEmpty           = "directive.memory.sessions_empty"
	promptSessionWorkspace        = "directive.memory.session_workspace"
	promptSessionHeader           = "directive.memory.session_header"
	promptSessionCloseLine        = "directive.memory.session_close_line"
	promptSessionOmitted          = "directive.memory.session_omitted"
	promptSessionEntryLine        = "directive.memory.session_entry_line"
)

// Full-text query syntax: FTS5 phrase quoting and the boolean operators, the same keywords in SQL.
const (
	ftsQuote        = `"`
	ftsQuoteEscaped = `""`
	orOperator      = " OR "
	andOperator     = " AND "
	likeWildcard    = "%"
	sqlQuote        = "'"
)

// Store integrity and maintenance statements.
const (
	sqlEntriesTable = `SELECT name FROM sqlite_master WHERE type='table' AND name='entries'`
	sqlBackup       = "VACUUM INTO ?"
)

// Full-text tables, one pair per partition, named by kind and partition ID.
const (
	ftsTableFmt            = "fts_%s_%d"
	sqlCreateFTS           = `CREATE VIRTUAL TABLE ` + ftsTableFmt + ` USING fts5(title, body, %s)`
	ftsCurrentTableFmt     = "fts_" + kindCurrent + "_%d"
	ftsSupersededTableFmt  = "fts_" + kindSuperseded + "_%d"
	sqlInsertCurrentFTS    = `INSERT INTO ` + ftsCurrentTableFmt + ` (rowid, title, body) VALUES (?, ?, ?)`
	sqlSelectCurrentFTS    = `SELECT title, body FROM ` + ftsCurrentTableFmt + ` WHERE rowid = ?`
	sqlDeleteCurrentFTS    = `DELETE FROM ` + ftsCurrentTableFmt + ` WHERE rowid = ?`
	sqlInsertSupersededFTS = `INSERT INTO ` + ftsSupersededTableFmt + ` (rowid, title, body) VALUES (?, ?, ?)`
	sqlLexicalCandidates   = `SELECT rowid, -bm25(%[1]s) AS score FROM %[1]s WHERE %[1]s MATCH ? ORDER BY score DESC, rowid DESC LIMIT ?`
	sqlCurrentSource       = `SELECT entry_id AS id FROM current WHERE partition_id = %d`
	sqlSupersededSource    = `SELECT rowid AS id FROM ` + ftsSupersededTableFmt
)

// Bindings.
const (
	sqlUpdateBindingAgent = `UPDATE bindings SET agent = ?, pending_grants = ? WHERE host_session = ?`
	sqlInsertBinding      = `INSERT INTO bindings
				(host_session, root, agent, workspace, pending_continuity, pending_grants) VALUES (?, ?, ?, ?, '', ?)`
	sqlSelectBinding = `SELECT root, agent, workspace, pending_continuity, pending_grants
		FROM bindings WHERE host_session = ?`
	sqlUpdatePendingGrants    = `UPDATE bindings SET pending_grants = ? WHERE host_session = ?`
	sqlClearPendingContinuity = `UPDATE bindings SET pending_continuity = '' WHERE host_session = ?`
	sqlClearRootGrants        = `UPDATE bindings SET pending_grants = ? WHERE root = ?`
	sqlUpsertContinuity       = `INSERT INTO bindings (host_session, root, agent, workspace, pending_continuity, pending_grants)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_session) DO UPDATE SET pending_continuity = excluded.pending_continuity`
)

// Entries, partitions and relations.
const (
	sqlDescribeEntry     = `SELECT writer_host_session, title FROM entries WHERE id = ?`
	sqlOutgoingRelations = `SELECT target, kind FROM relations WHERE source = ? ORDER BY target, kind`
	sqlChainNext         = `SELECT source FROM relations WHERE target = ? AND kind IN (?, ?) ORDER BY source LIMIT 1`
	sqlChainPrior        = `SELECT target FROM relations WHERE source = ? AND kind IN (?, ?) LIMIT 1`
	sqlReadEntry         = `SELECT e.nature, e.tier, e.title, e.author, e.session, e.evidence, e.user_order, e.created_at, e.body
		FROM entries e WHERE e.id = ?`
	sqlEntryTitle        = `SELECT title FROM entries WHERE id = ?`
	sqlRelationsOutgoing = `SELECT r.kind, r.target, e.title FROM relations r JOIN entries e ON e.id = r.target WHERE r.source = ? ORDER BY r.target, r.kind`
	sqlRelationsIncoming = `SELECT r.kind, r.source, e.title FROM relations r JOIN entries e ON e.id = r.source WHERE r.target = ? ORDER BY r.source, r.kind`
	sqlSupplementSources = `SELECT source FROM relations WHERE target = ? AND kind = ? ORDER BY source`
	sqlSupplementEntry   = `SELECT e.title, e.body FROM entries e WHERE e.id = ?`
	sqlLoadTarget        = `SELECT e.tier, e.workspace, e.title, c.partition_id
		FROM entries e LEFT JOIN current c ON c.entry_id = e.id WHERE e.id = ?`
	sqlInsertEntry = `INSERT INTO entries (session, writer_host_session, author, workspace, tier, nature,
		title, body, evidence, user_order, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	sqlInsertCurrent    = `INSERT INTO current (entry_id, partition_id) VALUES (?, ?)`
	sqlInsertRelation   = `INSERT INTO relations (source, target, kind) VALUES (?, ?, ?)`
	sqlDeleteCurrent    = `DELETE FROM current WHERE entry_id = ?`
	sqlSelectPartition  = `SELECT id FROM partitions WHERE tier = ? AND workspace_key = ?`
	sqlInsertPartition  = `INSERT INTO partitions (tier, workspace_key) VALUES (?, ?)`
	sqlPartitionsOfTier = `SELECT id FROM partitions WHERE tier = ?`
	sqlAndWorkspaceKey  = ` AND workspace_key = ?`
	sqlOrderByID        = ` ORDER BY id`
	sqlLoadHit          = `SELECT e.nature, e.tier, e.title, e.author, e.created_at,
		EXISTS (SELECT 1 FROM current WHERE entry_id = e.id),
		EXISTS (SELECT 1 FROM relations r WHERE r.kind = ? AND (r.source = e.id OR r.target = e.id)),
		EXISTS (SELECT 1 FROM relations r WHERE r.kind = ? AND (r.source = e.id OR r.target = e.id))
		FROM entries e WHERE e.id = ?`
)

// Semantic vectors.
const (
	sqlInsertChunk   = `INSERT OR IGNORE INTO chunks (entry_id, ordinal, model_identity, vector) VALUES (?, ?, ?, ?)`
	sqlPendingBodies = `SELECT e.id, e.body FROM entries e
		WHERE NOT EXISTS (SELECT 1 FROM chunks c WHERE c.entry_id = e.id AND c.model_identity = ?)
		LIMIT ?`
	sqlCountEntries = `SELECT COUNT(*) FROM entries`
	sqlCountCovered = `SELECT COUNT(*) FROM entries e WHERE EXISTS (
		SELECT 1 FROM chunks c WHERE c.entry_id = e.id AND c.model_identity = ?)`
	sqlSemanticCandidates = `SELECT id, -d AS score FROM (
		SELECT e.id AS id, MIN(vec_distance_cosine(c.vector, ?)) AS d
		FROM (%s) s JOIN entries e ON e.id = s.id
		JOIN chunks c ON c.entry_id = e.id AND c.model_identity = ?
		GROUP BY e.id) WHERE d IS NOT NULL ORDER BY d ASC, id DESC LIMIT ?`
	sqlCountUncovered = `SELECT COUNT(*) FROM (%s) s JOIN entries e ON e.id = s.id
		WHERE NOT EXISTS (SELECT 1 FROM chunks c WHERE c.entry_id = e.id AND c.model_identity = ?)`
)

// Sessions, closes and the session listing, whose query is assembled from these parts.
const (
	sqlSessionExists = `SELECT 1 FROM sessions WHERE id = ?`
	sqlInsertSession = `INSERT INTO sessions (id, workspace, continuity_target) VALUES (?, ?, ?)`
	sqlCloseRange    = `SELECT MIN(id), MAX(id) FROM entries WHERE session = ?
			AND id > (SELECT COALESCE(MAX(last_sequence), 0) FROM closes WHERE session = ?)`
	sqlInsertClose = `INSERT INTO closes (session, first_sequence, last_sequence, objective, state)
			VALUES (?, ?, ?, ?, ?)`
	sqlInsertCloseFTS     = `INSERT INTO closes_fts (rowid, objective, state) VALUES (?, ?, ?)`
	sqlContinuityTarget   = `SELECT continuity_target FROM sessions WHERE id = ?`
	sqlCloseAndEntryHeads = `SELECT COALESCE((SELECT MAX(last_sequence) FROM closes WHERE session = ?), 0),
		COALESCE((SELECT MAX(id) FROM entries WHERE session = ?), 0)`
	sqlSessionCloses     = `SELECT objective, state, last_sequence FROM closes WHERE session = ? ORDER BY rowid`
	sqlSessionChronology = `SELECT e.id, e.title, e.nature, e.author, c.entry_id IS NOT NULL
		FROM entries e LEFT JOIN current c ON c.entry_id = e.id WHERE e.session = ? ORDER BY e.id DESC LIMIT ?`
	sqlSessionEntryCount = `SELECT COUNT(*) FROM entries WHERE session = ?`
	sqlNoHit             = "0"
	sqlTitleLike         = `t.title LIKE ? ESCAPE '\'`
	sqlCloseHit          = `CASE WHEN s.id IN (SELECT c.session FROM closes c WHERE c.rowid IN
			(SELECT rowid FROM closes_fts WHERE closes_fts MATCH ?)) THEN 1 ELSE 0 END`
	sqlSessionMatchOpen  = ` AND (hit = 1 OR s.id = ? OR EXISTS (SELECT 1 FROM entries t WHERE t.session = s.id AND `
	sqlSessionMatchClose = `))`
	sqlSessionsSelect    = `SELECT s.id, s.workspace, `
	sqlSessionsFrom      = ` AS hit, MAX(e.id) AS last FROM sessions s JOIN entries e ON e.session = s.id
		WHERE (? OR s.workspace = ?)`
	sqlSessionsTail = ` GROUP BY s.id ORDER BY hit DESC, last DESC LIMIT ?`
)
