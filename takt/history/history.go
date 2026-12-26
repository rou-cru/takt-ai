// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

// Package history keeps the execution history: the append-only, totally
// ordered record from which the execution DAG is derived by replay
// (PR-DAG-REP-1). The harness is its only writer and sequencer; the three
// semantic authors of PR-DAG-REP-5 never write here themselves.
package history

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	// modernc.org/sqlite registers the "sqlite" database/sql driver via init.
	_ "modernc.org/sqlite"
)

// History storage lives in the private state directory and FirstAttempt names
// a unit's first attempt, so history stays outside the workspace and an
// attempt always has one baseline.
const (
	// File lives in the same private state directory as the VFS store:
	// the execution history is not hot telemetry (PR-DAG-REP-2).
	File = "history.sqlite"
	// vfsStateDir locates the shared VFS/history directory under a workspace's private state root.
	vfsStateDir = "vfs"
	// stateDirectoryMode keeps the execution history unreadable to other users.
	stateDirectoryMode os.FileMode = 0o700
	// stateFileMode keeps the store private even if the directory mode is relaxed.
	stateFileMode os.FileMode = 0o600
	// FirstAttempt is the attempt identity of a work unit's first attempt.
	FirstAttempt = "1"
)

const schema = `PRAGMA ` + model.StateStoreBusyPragma + `; PRAGMA journal_mode=DELETE; PRAGMA synchronous=EXTRA;
 CREATE TABLE IF NOT EXISTS history (seq INTEGER PRIMARY KEY, data BLOB NOT NULL);
 CREATE TRIGGER IF NOT EXISTS history_no_update BEFORE UPDATE ON history BEGIN SELECT RAISE(ABORT,'append-only execution history'); END;
 CREATE TRIGGER IF NOT EXISTS history_no_delete BEFORE DELETE ON history BEGIN SELECT RAISE(ABORT,'append-only execution history'); END;`

// The SQL that replays the recorded order and appends one entry to it.
const (
	selectEntries = "SELECT data FROM history ORDER BY seq"
	insertEntry   = "INSERT INTO history(seq,data) VALUES(?,?)"
)

// Author is the semantic author of an entry (PR-DAG-REP-5). It says whose act
// the entry records, never who physically appended it.
type Author string

// Authors are the closed set of semantic authors; every kind names exactly
// one, so an entry states whose act it records rather than who appended it
// (PR-DAG-REP-5).
const (
	// AuthorOrchestrator authors commitment, dispatch, revision and consolidation.
	AuthorOrchestrator Author = "orchestrator"
	// AuthorHarness authors admission and denial dispositions, observed starts,
	// effective terminations, suspension and reconciliation.
	AuthorHarness Author = "harness"
	// AuthorVerification authors gate verdicts and acceptance results.
	AuthorVerification Author = "verification"
)

// Kind is the recorded act. Kinds carry no authority: they describe lifecycle
// facts, never dispatch eligibility.
type Kind string

// Kinds are the closed set of recorded acts; each describes a lifecycle fact
// and carries no authority, so no kind ever grants dispatch eligibility.
const (
	// KindPlanned declares committed work that has not been admitted.
	KindPlanned Kind = "planned"
	// KindWithdrawn revokes still-planned work; identity and history remain.
	KindWithdrawn Kind = "withdrawn"
	// KindAdmitted reserves capacity for work pending launch.
	KindAdmitted Kind = "admitted"
	// KindDenied records a refused request: visible, with no work-state change.
	KindDenied Kind = "denied"
	// KindLaunched records execution observed running.
	KindLaunched Kind = "launched"
	// KindUncertain records launch or liveness that could not be established.
	KindUncertain Kind = "launch_uncertain"
	// KindUnmonitored records that capture of a running execution was lost. The
	// execution stays in flight and keeps its reserved capacity: a missing
	// stream is never an empty or completed session (PR-OBS-BUS-5, PR-OBS-BUS-7).
	// Carrying an activity_id, it marks that activity instead of a work unit.
	KindUnmonitored Kind = "unmonitored"
	// KindSuspended records execution held, typically on a VFS collision.
	KindSuspended Kind = "suspended"
	// KindCancelRequested records a cancellation that is not yet effective
	// termination: capacity and ownership remain reserved (PR-HAR-18).
	KindCancelRequested Kind = "cancellation_requested"
	// KindTerminated records effective termination and carries the outcome.
	KindTerminated Kind = "terminated"
	// KindContested records a contest of an identified terminal failure; it
	// changes no work state (PR-DAG-TMP-7).
	KindContested Kind = "contest_requested"
	// KindRecoveryDeclared declares bounded recovery of an objective before the
	// uncertain work begins (PR-DAG-MUT-9).
	KindRecoveryDeclared Kind = "recovery_declared"
	// KindRecoveryClosed closes a declared recovery, carrying whether its
	// result was demonstrated.
	KindRecoveryClosed Kind = "recovery_closed"
	// KindActions records observed action consumption of a recovery scope and
	// the bus position through which it is established (PR-OBS-PRG-2).
	KindActions Kind = "actions_observed"
	// KindActionsUncertain records that consumption could not be established
	// after a failure, so budgeted admission waits instead of starting fresh.
	KindActionsUncertain Kind = "actions_uncertain"
	// KindActionsReconciled records the harness re-establishing consumption
	// after KindActionsUncertain: counting resumes from the bus position it
	// carries, and what was already consumed stands (PR-OBS-PRG-2).
	KindActionsReconciled Kind = "actions_reconciled"
	// KindRestored records confirmed restoration of an abandoned recovery
	// scope's virtual state: a fact of its own, later than abandonment and
	// termination (PR-DAG-TMP-5, PR-VFS-STG-6).
	KindRestored Kind = "restoration_confirmed"
	// KindStopped records a declaration that delegation stops; it reopens no
	// allowance (PR-HAR-19).
	KindStopped Kind = "stop_declared"
	// KindEscalated records an escalation request, which is not a user
	// decision (PR-HAR-19, PR-ORQ-20).
	KindEscalated Kind = "escalation_requested"
	// KindException records the scoped user exception that enables further work
	// beyond a reached bound (PR-HAR-22).
	KindException Kind = "user_exception"
	// KindInterlocutorSwitched records a new temporary interlocutor holder for a
	// root session (IR-14..19); HolderSession names the child session, Agent
	// the specialist.
	KindInterlocutorSwitched Kind = "interlocutor_switched"
	// KindInterlocutorHandoff records the temporary holder returning the
	// interface to the base; Result carries the envelope's IR-23 value.
	KindInterlocutorHandoff Kind = "interlocutor_handoff"
	// KindInterlocutorAborted records the harness or user ending the temporary
	// holder's turn without negotiation (IR-24); Result is always "Aborted".
	KindInterlocutorAborted Kind = "interlocutor_aborted"
	// KindSeatRestored records the orchestrator restoring an unavailable seat
	// (PR-CRW-13): the instance, the model it now runs, the reason, and
	// whether a substitute fills it.
	KindSeatRestored Kind = "seat_restored"
	// KindRevised records a valid plan revision against its expected prior
	// version; Classification is the harness-derived tactical/strategic label
	// (PR-DAG-MUT-4, PR-DAG-MUT-6).
	KindRevised Kind = "revised"
	// KindQARound declares forward test strengthening, distinct from recovery.
	KindQARound Kind = "qa_round_declared"
	// KindInvalidRevision records a rejected plan revision and its reason,
	// leaving the last valid plan untouched (PR-DAG-MUT-6).
	KindInvalidRevision Kind = "invalid_revision"
	// KindActivityStarted/Finished record direct orchestrator activity outside
	// the work-unit lifecycle and without a WorkUnitID.
	KindActivityStarted  Kind = "activity_started"
	KindActivityFinished Kind = "activity_finished"
	// KindResult records a typed result (PR-OBS-RES-1) for one evaluated
	// revision of a work unit's attempt. It is assurance, never lifecycle: it
	// changes no temporal state and rewrites no earlier fact (PR-DAG-TMP-9).
	// A verifier authors gate verdicts and acceptance results; the harness
	// authors the results of its own checks and a finish with no evaluation.
	KindResult Kind = "result_recorded"
)

// Classification is a plan revision's derived tactical/strategic label
// (PR-DAG-MUT-4). The harness computes it from the compared plans; it is
// never accepted as a caller-supplied value.
const (
	// ClassificationTactical is a revision that changes no retained unit's
	// prerequisites: additions, withdrawals without reconnection, or
	// contract-only changes to still-planned work.
	ClassificationTactical = "tactical"
	// ClassificationStrategic is a revision that changes the prerequisite set
	// of any preexisting unit retained in the plan.
	ClassificationStrategic = "strategic"
)

// authorOf names the single semantic author of each kind (PR-DAG-REP-5) and
// enumerates every valid kind for validation.
var authorOf = map[Kind]Author{
	KindInputs:    AuthorOrchestrator,
	KindExecution: AuthorHarness, KindPrepared: AuthorHarness, KindChild: AuthorHarness,
	KindDelivery: AuthorHarness, KindLane: AuthorHarness, KindPrompt: AuthorHarness, KindExecutionEnded: AuthorHarness,
	KindLease:                AuthorHarness,
	KindSeatRestored:         AuthorOrchestrator,
	KindPlanned:              AuthorOrchestrator,
	KindWithdrawn:            AuthorOrchestrator,
	KindCancelRequested:      AuthorOrchestrator,
	KindContested:            AuthorOrchestrator,
	KindRecoveryDeclared:     AuthorOrchestrator,
	KindStopped:              AuthorOrchestrator,
	KindEscalated:            AuthorOrchestrator,
	KindInterlocutorSwitched: AuthorOrchestrator,
	KindInterlocutorHandoff:  AuthorOrchestrator,
	KindRevised:              AuthorOrchestrator,
	KindQARound:              AuthorOrchestrator,
	KindInvalidRevision:      AuthorOrchestrator,
	KindActivityStarted:      AuthorOrchestrator,
	KindActivityFinished:     AuthorOrchestrator,
	KindAdmitted:             AuthorHarness,
	KindDenied:               AuthorHarness,
	KindLaunched:             AuthorHarness,
	KindUncertain:            AuthorHarness,
	KindUnmonitored:          AuthorHarness,
	KindResult:               AuthorVerification,
	KindSuspended:            AuthorHarness,
	KindTerminated:           AuthorHarness,
	KindRecoveryClosed:       AuthorHarness,
	KindException:            AuthorHarness,
	KindActions:              AuthorHarness,
	KindActionsUncertain:     AuthorHarness,
	KindActionsReconciled:    AuthorHarness,
	KindRestored:             AuthorHarness,
	KindInterlocutorAborted:  AuthorHarness,
}

// AuthorOf returns the semantic author a kind must carry.
func AuthorOf(k Kind) Author { return authorOf[k] }

// Authority is the order behind a recorded act when it is not the actor's own
// judgment (PR-DAG-REP-3).
type Authority string

// AuthorityUser marks an act the user ordered; the entry's Author stays the
// semantic actor that carried it out (PR-DAG-MUT-5).
const AuthorityUser Authority = "user"

// MaxRationale bounds a rationale's length in runes: a rationale is short by
// requirement (PR-DAG-MUT-5), so a longer text is not one.
const MaxRationale = 280

// Causal status of PR-DAG-REP-3 when no cause is referenced. A missing
// reference is recorded as uncaptured, never silently read as CauseNone.
const (
	// CauseReferenced names an earlier entry as the cause, through CauseRef.
	CauseReferenced = "referenced"
	// CauseNone is an explicit declaration that no cause exists beyond the plan.
	CauseNone = "none"
	// CauseUncaptured records that the cause was not captured.
	CauseUncaptured = "uncaptured"
	// CauseInterlocutorRole records a switch denied because the specialist's
	// role is ineligible to hold the interface.
	CauseInterlocutorRole = causeInterlocutorPrefix + "role-ineligible"
	// CauseInterlocutorHeld records a switch denied because the interface is
	// already held by another temporary holder.
	CauseInterlocutorHeld = causeInterlocutorPrefix + "already-held"
	// CauseInterlocutorOrigin records a switch denied because the root session
	// named is not a valid origin for a switch.
	CauseInterlocutorOrigin = causeInterlocutorPrefix + "origin-invalid"
	// CauseInterlocutorHolder records a handoff denied because the caller is
	// not the current holder of the interface.
	CauseInterlocutorHolder = causeInterlocutorPrefix + "not-current-holder"
)

// causeInterlocutorPrefix marks the causes of a denied interlocutor request,
// which names a session and no work unit (PR-DAG-REP-2).
const causeInterlocutorPrefix = "interlocutor/"

// Entry is one recorded act. Its Seq is assigned by Append: the harness is the
// sole sequencer. Entries carry references, never copies of referenced content.
type Entry struct {
	// Seq is the entry's position in the total order, starting at 0.
	Seq int `json:"seq"`
	// Author is the semantic author of the recorded act.
	Author Author `json:"author"`
	// Kind is the recorded act.
	Kind Kind `json:"kind"`
	// SessionID scopes the entry. WorkUnitID and AttemptID are present only for
	// work-unit lifecycle entries: a session record (a plan record or a user
	// exception) names its session alone and an activity record names its
	// ActivityID (PR-DAG-REP-2).
	SessionID  string `json:"session_id"`
	WorkUnitID string `json:"work_unit_id,omitempty"`
	AttemptID  string `json:"attempt_id,omitempty"`
	// HolderSession is the session that holds, or was asked to hold, the
	// interface on an interlocutor record; it is that record's own scope and
	// never a work unit.
	HolderSession string `json:"holder_session,omitempty"`
	// ActivityID is the real stable identity of a direct activity;
	// it is never copied into WorkUnitID.
	ActivityID string `json:"activity_id,omitempty"`
	// Dispatch identifies the host delegation an admission came from, so a
	// transport repetition of that delegation is told apart from a deliberate
	// new attempt of the same unit (PR-HAR-17).
	Dispatch string `json:"dispatch,omitempty"`
	// Agent is the acting specialist identity, distinct from the authority
	// behind the act.
	Agent string `json:"agent,omitempty"`
	// Cause is the causal status: CauseReferenced with CauseRef naming the
	// causing entry, CauseNone, CauseUncaptured or a named bound; never prose
	// (PR-DAG-REP-3).
	Cause string `json:"cause"`
	// CauseRef is the Seq of the earlier entry that caused this one; present
	// exactly when Cause is CauseReferenced.
	CauseRef *int `json:"cause_ref,omitempty"`
	// Authority names the order behind the act when it is not the actor's own
	// judgment; empty means the actor's own, so a user order stays distinct
	// from the orchestrator that recorded it (PR-DAG-REP-3, PR-DAG-MUT-5).
	Authority Authority `json:"authority,omitempty"`
	// Rationale is the orchestrator's short reason for a dispatch or a
	// revision; it never changes a revision's structural classification
	// (PR-DAG-MUT-5).
	Rationale string `json:"rationale,omitempty"`
	// JournalRef is the Action Journal position the entry was recorded against
	// (`journal/<seq>`, from vfs.JournalEntry.Ref), a reference and never a copy.
	JournalRef string `json:"journal_ref,omitempty"`
	// BusPosition is the control-bus event position through which a recovery's
	// action consumption is established (PR-OBS-PRG-2); bus positions start
	// at 1, so zero reads as before every recorded action.
	BusPosition int64 `json:"bus_position,omitempty"`
	// Outcome is the prevailing outcome; terminal entries only.
	Outcome Outcome `json:"outcome,omitempty"`
	// PolicyRef names the policy that governed the act, so a recorded prefix
	// stays interpretable without applying newer rules.
	PolicyRef string `json:"policy_ref,omitempty"`
	// Objective identifies a declared recovery's objective, so its failure
	// history survives renaming the work (PR-HAR-21, PR-HAR-22). On an
	// exception it narrows the scope the allowance applies to.
	Objective string `json:"objective,omitempty"`
	// Bound and Allowance are the limit a user exception scopes and the finite
	// additional allowance it grants (PR-HAR-22). A recovery closure that
	// abandons its scope names in Bound the budget it spent.
	Bound     string `json:"bound,omitempty"`
	Allowance int    `json:"allowance,omitempty"`
	// Result and Scope are a recovery declaration's binary expected result and
	// the explicit work scope both budgets are measured over; its recoverable
	// point is the declaration's own JournalRef. An absent declaration stays
	// empty here: it is recorded as missing, never defaulted (PR-DAG-MUT-9).
	Result string   `json:"result,omitempty"`
	Scope  []string `json:"scope,omitempty"`
	// Actions and Attempts are the two declared allowances of PR-ORQ-13. On an
	// action observation Actions is the observed increment instead.
	Actions  int `json:"actions,omitempty"`
	Attempts int `json:"attempts,omitempty"`
	// Evidence links what demonstrated a closed recovery's result, or the state
	// reference a restoration confirmation produced. It is never prose standing
	// in for absent evidence.
	Evidence string `json:"evidence,omitempty"`
	// Status and Revision are a result's typed status and the staged revision it
	// evaluated; Revision is absent when no revision was evaluated (PR-OBS-RES-1).
	Status   ResultStatus `json:"status,omitempty"`
	Revision *uint64      `json:"revision,omitempty"`
	// PlanVersion, Contract and Prerequisites are the identified baseline
	// version, the unit's contract, and its explicit prerequisite identities,
	// recorded by a plan commitment (PR-DAG-MUT-1).
	PlanVersion string `json:"plan_version,omitempty"`
	// QARound declares authoring membership, identified by this plan version.
	QARound       *QARound `json:"qa_round,omitempty"`
	Contract      string   `json:"contract,omitempty"`
	Prerequisites []string `json:"prerequisites,omitempty"`
	// BaseVersion is the plan version a revision expects still to be current;
	// PlanVersion carries the revision's own resulting version, and the
	// per-unit entries it produces (PR-DAG-MUT-6).
	BaseVersion string `json:"base_version,omitempty"`
	// Classification is a revision's derived tactical/strategic label
	// (PR-DAG-MUT-4).
	Classification string `json:"classification,omitempty"`
	// Reason records why an invalid plan revision was rejected, so the
	// declaration stays legible without needing the last valid plan changed
	// to explain it (PR-DAG-MUT-6).
	Reason string `json:"reason,omitempty"`
	// Execution facts are internal harness observations and declarations.
	Caller    string  `json:"caller,omitempty"`
	Child     string  `json:"child,omitempty"`
	CreatedAt int64   `json:"created_at,omitempty"`
	ResultIDs []int64 `json:"result_ids,omitempty"`
	None      bool    `json:"none,omitempty"`
	// Undelivered names the producer units an inputs declaration named that had
	// delivered nothing; what the others delivered is in ResultIDs, at its
	// current version.
	Undelivered []string `json:"undelivered,omitempty"`
	CycleID     string   `json:"cycle_id,omitempty"`
	Role        string   `json:"role,omitempty"`
	Phase       string   `json:"phase,omitempty"`
	// Owner is the harness instance an execution or lease belongs to.
	Owner string `json:"owner,omitempty"`
	// Model is the provider/model an execution runs, or a restored seat's.
	Model string `json:"model,omitempty"`
	// Substitute marks a restored seat filled by a non-orchestrating Takt
	// substitute rather than by its own specialist.
	Substitute bool `json:"substitute,omitempty"`
	// Blocker marks a delivery whose entries record a blocker instead of the
	// assigned deliverable (PR-HAR-38).
	Blocker bool `json:"blocker,omitempty"`
}

// History is the append-only store. All access is serialized by the workspace
// lock the caller already holds through vfs.Open.
type History struct {
	db      *sql.DB
	entries []Entry
}

// Open opens the execution history under the private state directory, creating
// it if absent. A corrupt or incomplete record is an error, never a reset.
func Open(stateDir string) (*History, error) {
	if err := os.MkdirAll(stateDir, stateDirectoryMode); err != nil {
		return nil, err
	}
	// The VFS owns resolution and privacy checks of this shared state
	// directory; opening 0600 is enough here.
	path := filepath.Join(stateDir, File)
	file, err := os.OpenFile(path, os.O_CREATE, stateFileMode)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open(model.SQLiteDriver, (&url.URL{Scheme: model.SQLiteDSNScheme, Path: path}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	h := &History{db: db}
	if _, err = db.Exec(schema); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err = h.replay(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return h, nil
}

// StateDir is the private state directory of a workspace, shared by the VFS
// store and the execution history and located outside the workspace tree, so
// one private directory holds both and none of it lands in the repository.
func StateDir(workspace string) (string, error) {
	root, err := model.WorkspaceStateRoot(workspace)
	if err != nil {
		return model.Empty, err
	}
	return filepath.Join(root, vfsStateDir), nil
}

// ReadProjection reads the existing history without creating a store or schema.
// An absent history is the empty projection; malformed existing history fails.
func ReadProjection(stateDir string) (Projection, error) {
	entries, err := ReadEntries(stateDir)
	if err != nil {
		return Projection{}, err
	}
	return Project(entries), nil
}

// ReadEntries reads the recorded order read-only, without creating a store or
// schema, so a reader outside the workspace lock never writes. An absent
// history has no entries.
func ReadEntries(stateDir string) (_ []Entry, err error) {
	path, err := filepath.Abs(filepath.Join(stateDir, File))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	db, err := sql.Open(model.SQLiteDriver, model.ReadOnlyStoreDSN(path))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	h := &History{db: db}
	if err := h.replay(); err != nil {
		return nil, err
	}
	return h.entries, nil
}

// MaxPageSize bounds the entries one page of the recorded order holds, and
// the VFS journal pages by the same bound, so both readers cap a page alike.
const MaxPageSize = 500

// ReadPage pages the recorded order read-only, oldest first: entries after the
// exclusive cursor, optionally of one session and unit, at most limit of them
// (clamped to 1..MaxPageSize).
func ReadPage(stateDir, sessionID, unitID string, after, limit int) ([]Entry, error) {
	entries, err := ReadEntries(stateDir)
	if err != nil {
		return nil, err
	}
	limit = max(1, min(limit, MaxPageSize))
	page := []Entry{}
	for _, e := range entries {
		if e.Seq > after && (sessionID == model.Empty || e.SessionID == sessionID) && (unitID == model.Empty || e.WorkUnitID == unitID) {
			if page = append(page, e); len(page) == limit {
				break
			}
		}
	}
	return page, nil
}

// Close releases the store handle, so the owner that opened the private store
// is the one that closes it.
func (h *History) Close() error { return h.db.Close() }

// replay reads the whole recorded order and rejects a gap or an undecodable
// entry, so a damaged record is reported rather than silently truncated into
// a shorter history.
func (h *History) replay() (err error) {
	rows, err := h.db.Query(selectEntries)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var e Entry
		if err = json.Unmarshal(raw, &e); err != nil {
			return err
		}
		if e.Seq != len(h.entries) {
			return fmt.Errorf(texts.HistorySequenceCorrupt)
		}
		if err = e.validate(); err != nil {
			return fmt.Errorf(texts.HistoryEntryFmt, e.Seq, err)
		}
		h.entries = append(h.entries, e)
	}
	return rows.Err()
}

// Entries returns the recorded prefix in its total order; every projection is
// derived from that prefix, so callers read the same sequence the store
// recorded.
func (h *History) Entries() []Entry { return h.entries }

// Project derives the current projection from the whole recorded prefix; it
// reads no clock or external state, so the same prefix always yields the same
// projection.
func (h *History) Project() Projection { return Project(h.entries) }

// Append assigns the next position and durably records the entry. A rejected
// entry is not recorded: an invalid state never becomes representable here.
func (h *History) Append(e Entry) error {
	return h.AppendBatch([]Entry{e})
}

// AppendBatch makes a declaration and all of its plan effects indivisible, so
// either every entry lands or none does; validation or persistence failure
// leaves both the store and replay unchanged.
func (h *History) AppendBatch(entries []Entry) (err error) {
	entries = slices.Clone(entries)
	if err := h.refuseRepeatedLanes(entries); err != nil {
		return err
	}
	raws := make([][]byte, len(entries))
	for i := range entries {
		entries[i].Seq = len(h.entries) + i
		if err := entries[i].validate(); err != nil {
			return err
		}
		if raws[i], err = json.Marshal(entries[i]); err != nil {
			return err
		}
	}
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, e := range entries {
		if _, err = tx.Exec(insertEntry, e.Seq, raws[i]); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		h.entries = append(h.entries, entries...)
	}
	return err
}

// refuseRepeatedLanes rejects a maintenance lane whose dispatch is already
// recorded, or repeated within the batch: the fold keeps the first execution of
// a dispatch, so a second lane would be recorded and then silently ignored.
func (h *History) refuseRepeatedLanes(entries []Entry) error {
	var recorded map[string]Execution
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Kind != KindLane {
			continue
		}
		if recorded == nil {
			recorded = h.Project().Executions
		}
		if _, held := recorded[e.Dispatch]; held || seen[e.Dispatch] {
			return fmt.Errorf(texts.HistoryLaneRecordedFmt, e.Dispatch)
		}
		seen[e.Dispatch] = true
	}
	return nil
}

func (e Entry) validate() error {
	if err := e.validateProvenance(); err != nil {
		return err
	}
	if executionKind(e.Kind) {
		return e.validateExecution()
	}
	if err := e.validateIdentity(); err != nil {
		return err
	}
	if err := e.validateOutcomeShape(); err != nil {
		return err
	}
	if err := e.validateKindFields(); err != nil {
		return err
	}
	switch e.Outcome {
	case model.Empty, OutcomeCompleted, OutcomeFailed, OutcomeBacktracked, OutcomeInterrupted:
		return nil
	}
	return fmt.Errorf(texts.HistoryUnknownOutcomeFmt, e.Outcome)
}

// validateIdentity checks authorship, session, activity-or-work identity and
// causal status.
func (e Entry) validateIdentity() error {
	author, ok := authorOf[e.Kind]
	if !ok {
		return fmt.Errorf(texts.HistoryUnknownKindFmt, e.Kind)
	}
	// A result is authored by the verifier, or by the harness for its own checks
	// (PR-DAG-REP-5).
	if e.Author != author && (e.Kind != KindResult || e.Author != AuthorHarness) {
		return fmt.Errorf(texts.HistoryWrongAuthorFmt, e.Kind, author, e.Author)
	}
	if e.SessionID == model.Empty {
		return errors.New(texts.HistorySessionRequired)
	}
	if err := e.validateScope(); err != nil {
		return err
	}
	if e.Cause == model.Empty {
		return errors.New(texts.HistoryCauseRequired)
	}
	return nil
}

// validateScope checks that an entry names its actual scope and no other: an
// activity, a session's plan, or a work unit with its attempt (PR-DAG-REP-2).
func (e Entry) validateScope() error {
	switch {
	case isActivityRecord(e):
		if e.ActivityID == model.Empty || e.WorkUnitID != model.Empty || e.AttemptID != model.Empty {
			return errors.New(texts.HistoryActivityScope)
		}
	case isSessionRecord(e):
		if e.WorkUnitID != model.Empty || e.AttemptID != model.Empty || e.ActivityID != model.Empty {
			return errors.New(texts.HistorySessionScope)
		}
	case e.WorkUnitID == model.Empty || e.AttemptID == model.Empty || e.ActivityID != model.Empty:
		return errors.New(texts.HistoryWorkScope)
	}
	return nil
}

// validateProvenance checks the fields that say why and under whose order an
// entry was recorded, for every kind alike: the attempt, the cause reference,
// the authority and the rationale (PR-DAG-REP-3, PR-DAG-MUT-5).
func (e Entry) validateProvenance() error {
	if e.AttemptID != model.Empty {
		if _, err := parseAttempt(e.AttemptID); err != nil {
			return err
		}
	}
	if (e.Cause == CauseReferenced) != (e.CauseRef != nil) {
		return errors.New(texts.HistoryCauseRefMismatch)
	}
	if e.CauseRef != nil && (*e.CauseRef < 0 || *e.CauseRef >= e.Seq) {
		return fmt.Errorf(texts.HistoryCauseRefNotEarlierFmt, *e.CauseRef)
	}
	if e.Authority != model.Empty && e.Authority != AuthorityUser {
		return fmt.Errorf(texts.HistoryUnknownAuthorityFmt, e.Authority)
	}
	if e.Rationale != model.Empty && e.Kind != KindRevised && e.Kind != KindAdmitted && e.Kind != KindExecution {
		return errors.New(texts.HistoryRationaleMisplaced)
	}
	if utf8.RuneCountInString(e.Rationale) > MaxRationale {
		return fmt.Errorf(texts.HistoryRationaleTooLongFmt, MaxRationale)
	}
	return nil
}

func (e Entry) validateOutcomeShape() error {
	terminal := e.Kind == KindTerminated || e.Kind == KindRecoveryClosed || isActivityFinished(e.Kind)
	if terminal != (e.Outcome != model.Empty) {
		return errors.New(texts.HistoryOutcomeMisplaced)
	}
	if isActivityFinished(e.Kind) && e.Outcome != OutcomeCompleted && e.Outcome != OutcomeFailed && e.Outcome != OutcomeInterrupted {
		return fmt.Errorf(texts.HistoryActivityOutcomeInvalidFmt, e.Outcome)
	}
	return nil
}

// kindValidators maps each kind with fields of its own to the check of them; every other kind has
// none beyond the common ones.
var kindValidators = map[Kind]func(Entry) error{
	KindResult:            Entry.validateResult,
	KindQARound:           Entry.validateQARound,
	KindRecoveryDeclared:  Entry.validateRecovery,
	KindRecoveryClosed:    Entry.validateRecovery,
	KindActions:           Entry.validateRecovery,
	KindActionsUncertain:  Entry.validateRecovery,
	KindActionsReconciled: Entry.validateRecovery,
	KindRestored:          Entry.validateRecovery,
	KindException:         Entry.validateException,
	KindRevised:           Entry.validateRevised,
	KindInvalidRevision:   Entry.validateInvalidRevision,
	KindSeatRestored:      Entry.validateSeatRestored,

	KindInterlocutorSwitched: Entry.validateHolder,
	KindInterlocutorHandoff:  Entry.validateHolder,
	KindInterlocutorAborted:  Entry.validateHolder,
}

// validateKindFields checks the fields specific to each entry kind.
func (e Entry) validateKindFields() error {
	if err := e.validateFieldExclusivity(); err != nil {
		return err
	}
	if validate, ok := kindValidators[e.Kind]; ok {
		return validate(e)
	}
	return nil
}

// validateHolder checks that an interlocutor record names the session holding
// the interface.
func (e Entry) validateHolder() error {
	if e.HolderSession == model.Empty {
		return errors.New(texts.HistoryHolderRequired)
	}
	return nil
}

func (e Entry) validateInvalidRevision() error {
	if e.Reason == model.Empty {
		return errors.New(texts.HistoryInvalidRevisionReason)
	}
	return nil
}

// validateRecovery checks what a record of a recovery names: its objective, and for
// a closure that abandons the scope the budget it spent.
func (e Entry) validateRecovery() error {
	if e.Objective == model.Empty {
		return errors.New(texts.HistoryRecoveryObjective)
	}
	if e.Kind == KindRecoveryClosed && e.Outcome == OutcomeBacktracked && e.Bound != BoundRecoveryActions && e.Bound != BoundRecoveryAttempts {
		return errors.New(texts.HistoryAbandonBoundRequired)
	}
	return nil
}

// validateException checks that an exception enables further work: an unknown
// bound or an open-ended allowance would enable more than the user granted.
func (e Entry) validateException() error {
	if !bounds[e.Bound] || e.Allowance <= 0 {
		return fmt.Errorf(texts.HistoryExceptionInvalidFmt, strings.Join(slices.Sorted(maps.Keys(bounds)), model.ListSeparator))
	}
	return nil
}

func (e Entry) validateFieldExclusivity() error {
	if e.HolderSession != model.Empty && !isInterlocutorRecord(e) {
		return errors.New(texts.HistoryHolderMisplaced)
	}
	if e.QARound != nil && e.Kind != KindQARound {
		return errors.New(texts.HistoryQARoundMisplaced)
	}
	if (e.Status != model.Empty || e.Revision != nil) && e.Kind != KindResult {
		return errors.New(texts.HistoryResultFieldsMisplaced)
	}
	return nil
}

func (e Entry) validateResult() error {
	if !resultStatuses[e.Status] {
		return errors.New(texts.HistoryResultStatusUnknown)
	}
	evaluated := e.Status == ResultVerified || e.Status == ResultFailed
	if evaluated && (e.Revision == nil || strings.TrimSpace(e.Evidence) == model.Empty) {
		return errors.New(texts.HistoryResultEvidenceRequired)
	}
	return nil
}

func (e Entry) validateQARound() error {
	if e.PlanVersion == model.Empty || e.QARound == nil || strings.TrimSpace(e.QARound.Objective) == model.Empty || len(e.QARound.Units) == 0 {
		return errors.New(texts.HistoryQARoundIncomplete)
	}
	seen := map[string]bool{}
	for _, unit := range e.QARound.Units {
		if strings.TrimSpace(unit) == model.Empty || seen[unit] {
			return errors.New(texts.HistoryQARoundUnitsInvalid)
		}
		seen[unit] = true
	}
	return nil
}

func (e Entry) validateRevised() error {
	if e.BaseVersion == model.Empty || e.PlanVersion == model.Empty {
		return errors.New(texts.HistoryRevisionVersions)
	}
	if e.Classification != ClassificationTactical && e.Classification != ClassificationStrategic {
		return fmt.Errorf(texts.HistoryUnknownClassificationFmt, e.Classification)
	}
	return nil
}

func (e Entry) validateSeatRestored() error {
	if e.Agent == model.Empty || e.Model == model.Empty || e.Reason == model.Empty {
		return errors.New(texts.HistorySeatRestorationIncomplete)
	}
	return nil
}

// isActivityRecord reports whether an entry is an orchestrator activity's.
// A lost-capture record is one only when it names an activity: the same kind
// marks a work unit otherwise.
func isActivityRecord(e Entry) bool {
	return isActivityStarted(e.Kind) || isActivityFinished(e.Kind) || (e.Kind == KindUnmonitored && e.ActivityID != model.Empty)
}

// isSessionRecord reports whether an entry belongs to a session as a whole, so
// it names no work unit or attempt (PR-DAG-REP-2): a plan declaration or
// revision, the user exception that raises one of the session's bounds, or an
// interlocutor record.
func isSessionRecord(e Entry) bool {
	return e.Kind == KindRevised || e.Kind == KindInvalidRevision || e.Kind == KindQARound || e.Kind == KindException || isInterlocutorRecord(e)
}

// isInterlocutorRecord reports whether an entry records the interface's holder
// changing hands or a request to change it refused.
func isInterlocutorRecord(e Entry) bool {
	return e.Kind == KindInterlocutorSwitched || e.Kind == KindInterlocutorHandoff || e.Kind == KindInterlocutorAborted ||
		(e.Kind == KindDenied && strings.HasPrefix(e.Cause, causeInterlocutorPrefix))
}

func isActivityStarted(k Kind) bool {
	return k == KindActivityStarted
}

func isActivityFinished(k Kind) bool {
	return k == KindActivityFinished
}
