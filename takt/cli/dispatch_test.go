package main_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/catalog"
	protocol "github.com/rou-cru/takt-ai/takt/dispatch"
	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// The package under test is a command, so these tests are black-box in the only
// way a main package allows: they compile it and drive `takt-ai dispatch` (and
// `gc coordinate` where a scenario needs it) as a process, judging exit status,
// the JSON answer and the execution history left in the state directory. The
// history is read with its exported package once the process has exited.

// rootSession is the root session every scenario runs under unless it needs two.
const rootSession = "root"

// causeIncomplete is the cause recorded for a recovery declaration that leaves
// a required part out.
const causeIncomplete = "declaration/recovery-incomplete"

// request is the JSON envelope `dispatch` reads; only the fields these
// scenarios send.
type request struct {
	Attempt    string              `json:"attempt,omitempty"`
	Action     string              `json:"action"`
	Event      string              `json:"event,omitempty"`
	ActivityID string              `json:"activity_id,omitempty"`
	Dispatch   string              `json:"dispatch,omitempty"`
	Session    string              `json:"session"`
	Agent      string              `json:"agent,omitempty"`
	Child      string              `json:"child,omitempty"`
	Outcome    string              `json:"outcome,omitempty"`
	Evidence   string              `json:"evidence,omitempty"`
	Pass       bool                `json:"pass,omitempty"`
	Objective  string              `json:"objective,omitempty"`
	Result     string              `json:"result,omitempty"`
	Scope      []string            `json:"scope,omitempty"`
	Actions    int                 `json:"actions,omitempty"`
	Attempts   int                 `json:"attempts,omitempty"`
	Bound      string              `json:"bound,omitempty"`
	Allowance  int                 `json:"allowance,omitempty"`
	Version    string              `json:"version,omitempty"`
	Plan       []protocol.PlanUnit `json:"plan,omitempty"`
	QARound    *history.QARound    `json:"qa_round,omitempty"`
	ResultIDs  []int64             `json:"result_ids,omitempty"`
	Units      []string            `json:"units,omitempty"`
	Blocker    bool                `json:"blocker,omitempty"`
	// Requirements carries a switch's entry IDs; an empty list is meaningful, so it is never omitted.
	Requirements      []int64          `json:"requirements"`
	Origin            string           `json:"origin,omitempty"`
	AdditionalContext string           `json:"additional_context,omitempty"`
	ExtraArtifacts    []string         `json:"extra_artifacts,omitempty"`
	Caller            string           `json:"caller,omitempty"`
	Owner             string           `json:"owner,omitempty"`
	Model             string           `json:"model,omitempty"`
	Previous          string           `json:"previous_model,omitempty"`
	SeatReason        string           `json:"seat_reason,omitempty"`
	Substitute        bool             `json:"substitute,omitempty"`
	Confirmed         bool             `json:"user_confirmed,omitempty"`
	AuthorKeys        []vfs.BindingKey `json:"author_keys,omitempty"`
	Rationale         string           `json:"rationale,omitempty"`
}

// call is an ordinary-specialist request of the root session about one unit.
func call(action, event string) request {
	return request{Action: action, Event: event, Session: rootSession, Agent: "dev"}
}

// admission is the preparation of a unit's execution under dispatch, the only
// admission: it records the admission with the execution. The unit's inputs
// are declared, none, before its first preparation, as the orchestrator does.
func (s *session) admission(unit, dispatch string) request {
	s.t.Helper()
	if _, declared := s.projection().Inputs[history.UnitKey(rootSession, unit)]; !declared {
		s.must(request{Action: "inputs", Session: rootSession, Event: unit})
	}
	return request{Action: "prepare", Owner: testOwnerInstance, Session: rootSession, Event: unit, Dispatch: dispatch, Caller: rootSession, Agent: "pm"}
}

// admit is the first admission of unit under its own dispatch; asking again is the host repeating that call.
func (s *session) admit(unit string) request { s.t.Helper(); return s.admission(unit, "call-"+unit) }

// retry is a new delegation of a unit, which a distinct dispatch identity tells
// apart from a repeated host call.
func (s *session) retry(unit string) request { s.t.Helper(); return s.admission(unit, "retry-"+unit) }

// tick is the accounting pass every request begins with, asked for on its own.
func tick() request { return request{Action: "tick", Session: rootSession} }

// declaration is a complete recovery declaration: a binary expected result,
// both budgets, the objective and the explicit scope.
func declaration(unit, objective string, scope []string, actions, attempts int) request {
	return request{
		Action: "recovery", Event: unit, Session: rootSession, Objective: objective,
		Result: "the failing gate passes", Scope: scope,
		Actions: actions, Attempts: attempts,
	}
}

// commit is a plan commitment covering the named units.
func commit(version string, units ...string) request {
	plan := make([]protocol.PlanUnit, len(units))
	for i, unit := range units {
		plan[i] = protocol.PlanUnit{Unit: unit, Contract: "deliver " + unit}
	}
	return request{Action: "commit", Session: rootSession, Version: version, Plan: plan}
}

// result is what one invocation of the binary produced.
type result struct {
	stdout, stderr string
	code           int
}

// decode reads the JSON answer into into.
func (r result) decode(t *testing.T, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.stdout), into); err != nil {
		t.Fatalf("answer %q is not the expected JSON: %v", r.stdout, err)
	}
}

// Wire names of the unit states a lifecycle answer reports.
const (
	wireInFlight = "in_flight"
	wireSettled  = "settled"
)

// transition is the part of a lifecycle answer that reports the slots held and
// the states a unit moved between.
type transition struct {
	InFlight int    `json:"in_flight"`
	From     string `json:"from_state"`
	To       string `json:"to_state"`
}

// session is one isolated installation: its own HOME, workspace and private
// state directory, driven through the compiled binary.
type session struct {
	t                 *testing.T
	bin               string
	root, state, home string
	env               []string
	// memoryDir is the memory directory of the session's service, once started.
	memoryDir string
}

// commandPackage is the import path of the command under test.
const commandPackage = "github.com/rou-cru/takt-ai/takt/cli"

// buildTaktAI compiles the command in the package directory into a directory
// that disappears with t. Under `go test -cover` the binary is instrumented the
// same way, and the coverage directory go test exports reaches it through the
// session environment, so the statements it runs still count for this package.
func buildTaktAI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "takt-ai")
	args := []string{"build", "-buildvcs=false", "-o", bin}
	if mode := testing.CoverMode(); mode != "" {
		args = append(args, "-cover", "-covermode="+mode, "-coverpkg="+commandPackage)
	}
	if out, err := exec.Command("go", append(args, ".")...).CombinedOutput(); err != nil {
		t.Fatalf("build takt-ai: %v\n%s", err, out)
	}
	return bin
}

func newSession(t *testing.T, bin string) *session {
	t.Helper()
	s := &session{t: t, bin: bin, root: t.TempDir(), state: filepath.Join(t.TempDir(), "state"), home: t.TempDir()}
	// Admitting an execution and lending the interface both consult the memory service.
	s.startMemory()
	return s
}

// run executes the binary with only the environment the session grants it.
func (s *session) run(args ...string) result { s.t.Helper(); return s.runIn("", args...) }

// runIn is run with stdin as the command's standard input.
func (s *session) runIn(stdin string, args ...string) result {
	s.t.Helper()
	cmd := exec.Command(s.bin, args...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = append([]string{"HOME=" + s.home, "TMPDIR=" + s.home, "PATH=" + os.Getenv("PATH")}, s.env...)
	if dir := os.Getenv("GOCOVERDIR"); dir != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+dir)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		s.t.Fatalf("run takt-ai %v: %v", args, err)
	}
	return result{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

func (s *session) invoke(command, subcommand string, r request) result {
	s.t.Helper()
	body, err := json.Marshal(r)
	if err != nil {
		s.t.Fatalf("marshal request: %v", err)
	}
	args := []string{command}
	if subcommand != "" {
		args = append(args, subcommand)
	}
	return s.run(append(args, "--workspace", s.root, "--state", s.state, "--request", string(body))...)
}

func (s *session) dispatch(r request) result { s.t.Helper(); return s.invoke("dispatch", "", r) }

// must requires the request to be accepted.
func (s *session) must(r request) result {
	s.t.Helper()
	res := s.dispatch(r)
	if res.code != 0 {
		s.t.Fatalf("%s %q was refused (exit %d): %s", r.Action, r.Event, res.code, res.stderr)
	}
	return res
}

// refused requires a non-zero exit and an empty answer.
func (s *session) refused(r request) result {
	s.t.Helper()
	res := s.dispatch(r)
	if res.code == 0 {
		s.t.Fatalf("%s %q was accepted: %s", r.Action, r.Event, res.stdout)
	}
	if res.stdout != "" {
		s.t.Fatalf("%s %q was refused yet answered: %s", r.Action, r.Event, res.stdout)
	}
	return res
}

// rejected requires a refusal that left the history untouched.
func (s *session) rejected(r request) result {
	s.t.Helper()
	before := len(s.entries())
	res := s.refused(r)
	if after := len(s.entries()); after != before {
		s.t.Fatalf("%s %q was refused but recorded %d entries", r.Action, r.Event, after-before)
	}
	return res
}

// deniedAs requires a refusal recorded as the harness's denial of r.Event for
// cause, with no work unit changing state.
func (s *session) deniedAs(r request, cause string) result {
	s.t.Helper()
	before := s.entries()
	res := s.refused(r)
	after := s.entries()
	var denials []history.Entry
	for _, e := range after[len(before):] {
		if e.Kind == history.KindDenied {
			denials = append(denials, e)
		}
	}
	if len(denials) != 1 || denials[0].Author != history.AuthorHarness || denials[0].Cause != cause || denials[0].WorkUnitID != r.Event {
		s.t.Fatalf("%s %q: recorded denials %+v, want one harness denial caused by %s", r.Action, r.Event, denials, cause)
	}
	if !reflect.DeepEqual(history.Project(before).Units, history.Project(after).Units) {
		s.t.Fatalf("%s %q was denied yet changed work state", r.Action, r.Event)
	}
	return res
}

// entries reads the recorded history once no process holds it.
func (s *session) entries() []history.Entry {
	s.t.Helper()
	h, err := history.Open(s.state)
	if err != nil {
		s.t.Fatalf("open history: %v", err)
	}
	defer func() {
		if err := h.Close(); err != nil {
			s.t.Fatalf("close history: %v", err)
		}
	}()
	return h.Entries()
}

// lastAdmitted is the latest admission recorded; the execution it is batched with follows it.
func (s *session) lastAdmitted() history.Entry {
	s.t.Helper()
	entries := s.entries()
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind == history.KindAdmitted {
			return entries[i]
		}
	}
	s.t.Fatal("no admission recorded")
	return history.Entry{}
}

func (s *session) projection() history.Projection { s.t.Helper(); return history.Project(s.entries()) }

func (s *session) unit(id string) history.Unit {
	s.t.Helper()
	return s.projection().Units[history.UnitKey(rootSession, id)]
}

func (s *session) recovery(objective string) history.Recovery {
	s.t.Helper()
	return s.projection().Budgets(rootSession).Recoveries[objective]
}

// count counts recorded entries of one kind.
func (s *session) count(kind history.Kind) int {
	s.t.Helper()
	n := 0
	for _, e := range s.entries() {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

func (s *session) coordinator() *gc.Coordinator {
	s.t.Helper()
	c, err := loadCoordinator(s.t, s.root, s.state)
	if err != nil {
		s.t.Fatalf("load coordinator: %v", err)
	}
	return c
}

// stage records n tool executions for unit: each one stages through the real VFS
// and is reported on the control bus as the plugin reports it, a tool_activity
// event naming the unit and the call. It returns the binding whose staged delta
// they build; a later call with that key continues the same attempt.
func (s *session) stage(key vfs.BindingKey, unit, label string, n int) vfs.BindingKey {
	s.t.Helper()
	fs, err := vfs.Open(s.root, s.state)
	if err != nil {
		s.t.Fatalf("open vfs: %v", err)
	}
	defer func() {
		if err := fs.Close(); err != nil {
			s.t.Fatalf("close vfs: %v", err)
		}
	}()
	if key == "" {
		if key, err = fs.Bind(vfs.Identity{SessionID: rootSession, WorkUnitID: unit, AgentID: "dev", Specialist: "dev"}, []string{unit + ".txt"}); err != nil {
			s.t.Fatalf("bind %s: %v", unit, err)
		}
	}
	for i := range n {
		op := vfs.Operation{
			Key: key, CallID: fmt.Sprintf("%s-%s-%d", unit, label, i), Action: vfs.OpCreate,
			Path: unit + ".txt", Content: []byte(fmt.Sprintf("%s %d\n", label, i)),
			ExpectedRevision: fs.InspectDelta(key).Revision,
		}
		if _, err := fs.Apply(op); err != nil {
			s.t.Fatalf("action %d of %s: %v", i, unit, err)
		}
		s.toolExecuted(unit, op.CallID)
	}
	return key
}

// toolExecuted reports one tool execution of unit on the control bus, through the
// ingest path the plugin uses.
func (s *session) toolExecuted(unit, call string) {
	s.t.Helper()
	event, err := json.Marshal(map[string]any{
		"session_id": rootSession, "work_unit_id": unit, "agent": "dev", "source": string(obs.PlanePlatform),
		"event_class": string(obs.EventToolActivity),
		"attributes":  map[string]any{"platform": "opencode", "tool": "create", "phase": "after", "call_id": call},
	})
	if err != nil {
		s.t.Fatalf("marshal tool_activity: %v", err)
	}
	if res := s.runIn(string(event), "obs", "ingest", "--workspace", s.root); res.code != 0 {
		s.t.Fatalf("ingest tool_activity of %s: %s", call, res.stderr)
	}
}

// busStore is where the binary keeps the session workspace's control-bus events.
func (s *session) busStore() string {
	return filepath.Join(s.home, filepath.FromSlash(model.DefaultStateHome), model.StateAppDirName, model.WorkspacesDirName, model.WorkspacePathHash(s.root), obs.StoreFileName)
}

// staged counts the files a binding still holds staged.
func (s *session) staged(key vfs.BindingKey) int {
	s.t.Helper()
	fs, err := vfs.Open(s.root, s.state)
	if err != nil {
		s.t.Fatalf("open vfs: %v", err)
	}
	n := len(fs.InspectDelta(key).Files)
	if err := fs.Close(); err != nil {
		s.t.Fatalf("close vfs: %v", err)
	}
	return n
}

// returned decodes what the harness delivers when the interface comes back.
type returned struct {
	Envelope struct {
		Result            string   `json:"result"`
		AdditionalContext string   `json:"additional_context"`
		ExtraArtifacts    []string `json:"extra_artifacts"`
		Memory            []int64  `json:"memory"`
	} `json:"envelope"`
	Child  string `json:"child"`
	Root   string `json:"root"`
	Notice string `json:"notice"`
	raw    json.RawMessage
}

func (r *returned) UnmarshalJSON(data []byte) error {
	type plain returned
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*r = returned(p)
	var outer struct {
		Envelope json.RawMessage `json:"envelope"`
	}
	if err := json.Unmarshal(data, &outer); err != nil {
		return err
	}
	r.raw = outer.Envelope
	return nil
}

// requireFourFields fails unless the envelope holds exactly the IR-22 fields.
func (r returned) requireFourFields(t *testing.T) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(r.raw, &fields); err != nil {
		t.Fatalf("decode envelope %s: %v", r.raw, err)
	}
	for _, key := range []string{"result", "additional_context", "extra_artifacts", "memory"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("envelope %s lacks %q", r.raw, key)
		}
	}
	if len(fields) != 4 {
		t.Fatalf("envelope %s has %d fields, want exactly four", r.raw, len(fields))
	}
}

// policy is the admission policy the binary embeds.
func policy(t *testing.T) catalog.AdmissionPolicy {
	t.Helper()
	p, err := catalog.LoadAdmissionPolicy()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestDispatchCommand compiles the binary once and runs every scenario against
// it, each in its own installation.
func TestDispatchCommand(t *testing.T) {
	bin := buildTaktAI(t)
	for _, tc := range []struct {
		name string
		run  func(*testing.T, string)
	}{
		{"direct activities stay outside work units", directActivities},
		{"maintenance-cycle actions are left to gc coordinate", maintenanceActionsRefused},
		{"admission is recorded once and replays its disposition", admissionReplay},
		{"the ceiling denies admission until a termination releases a slot", admissionCeiling},
		{"an exception on the ceiling raises it by its allowance", ceilingException},
		{"launches collapse and an uncertain one is reconciled before repeating", launchAndReconciliation},
		{"a delegation a later attempt replaced is never marked uncertain or reconciled", staleDispatchIgnored},
		{"unmonitored execution keeps its slot and is reconciled", unmonitoredExecution},
		{"a native child event reconciles an unmonitored launch that never ran", unmonitoredReconciledOnChild},
		{"reconciling a non-start releases the gates prepared for the attempt", reconcileReleasesPreparedGates},
		{"an unmonitored activity stays in flight, unblamed and unfinished", unmonitoredActivity},
		{"cancellation keeps its slot while the controls stay available", cancellationRetainsCapacity},
		{"a delegation that never returns is abandoned and its unit delegated again", abandonUnreturnedDelegation},
		{"delegation without plan coverage is bounded", unplannedBound},
		{"contests need a recorded failure and are bounded", contestAllowance},
		{"consecutive failed recoveries close autonomous recovery", recoveryFailureStreak},
		{"an incomplete recovery declaration is recorded as such", incompleteDeclaration},
		{"exhausting the action budget forces backtracking and restoration reverts the scope", actionBudgetBacktracks},
		{"an exception on the spent bound reopens an abandoned recovery", exceptionReopensRecovery},
		{"the attempt budget bars admission and forces backtracking", attemptBudget},
		{"lost consumption is reconciled by the harness, keeping what was consumed", consumptionUnestablished},
		{"a restart or redeclaration grants no fresh allowance", consumptionSurvivesRestart},
		{"a handoff needs the results the holder recorded", handoffNeedsRecordedResults},
		{"the user ends a holder's turn", userAbortsSwitch},
		{"an unavailable seat is restored, never absorbed", seatRestoration},
		{"a deleted holder session is aborted", deletedSessionAbortsHolder},
		{"a declared document's absence never gates a nonstandard handoff", handoffOptionalCopy},
		{"a delegation delivers only its own current entries", deliveryTable},
		{"top-level delivery needs the calling session's own current entries", topLevelDelivery},
		{"inputs must be current and the pm never consumes its own entry", inputsAreCurrent},
		{"a producer unit's delivery reaches its declared consumers", producerUnitInputs},
		{"a returned session continues only after it delivered a blocker", continuationNeedsBlocker},
		{"a switch that cannot bind its lent session records nothing", failedSwitchBind},
		{"a memory service that never answers is bounded and refused with the retry", hungMemoryService},
		{"a maintenance cycle never touches an admission", admissionIgnoresCycle},
		{"closing a session drops its unbound shell scratch", sessionCloseDropsScratch},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, bin) })
	}
}

func directActivities(t *testing.T, bin string) {
	s := newSession(t, bin)
	const id = "direct-activity-4a91"
	activity := request{Action: "activity_start", Session: rootSession, ActivityID: id, Owner: "instance"}
	s.must(activity)
	if p := s.projection(); len(p.Units) != 0 || len(p.Activities) != 1 || p.Activities[id].State != history.StateInFlight {
		t.Fatalf("direct activity was not projected separately: %+v", p)
	}
	activity.Action, activity.Outcome = "activity_finish", string(history.OutcomeCompleted)
	s.must(activity)
	if a := s.projection().Activities[id]; a.State != history.StateSettled || a.Outcome != history.OutcomeCompleted {
		t.Fatalf("activity not settled: %+v", a)
	}
	for _, entry := range s.entries() {
		if entry.ActivityID == id && (entry.WorkUnitID != "" || entry.AttemptID != "") {
			t.Fatalf("activity used a work identity: %+v", entry)
		}
	}
}

func maintenanceActionsRefused(t *testing.T, bin string) {
	s := newSession(t, bin)
	s.rejected(request{Action: "baseline", Session: rootSession})
}

func admissionReplay(t *testing.T, bin string) {
	s := newSession(t, bin)
	admit := s.admit("dispatch-1")
	s.must(admit)
	if n := s.projection().InFlight(); n != 1 {
		t.Fatalf("first admission holds %d slots", n)
	}
	// The host repeating the call is answered with what was recorded.
	var again struct {
		Launchable bool `json:"launchable"`
	}
	s.must(admit).decode(t, &again)
	if again.Launchable || s.projection().InFlight() != 1 {
		t.Fatalf("replayed admission reported %+v", again)
	}
	if n := s.count(history.KindAdmitted); n != 1 {
		t.Fatalf("a replayed admission was recorded %d times", n)
	}
	if u := s.unit("dispatch-1"); u.State != history.StateInFlight || u.Flight != history.FlightPendingLaunch || u.Launched {
		t.Fatalf("reservation reported as execution: %+v", u)
	}
	s.must(s.admit("cleanup-ordinary"))
	s.must(call("finish", "cleanup-ordinary"))
	var got transition
	s.must(call("finish", "dispatch-1")).decode(t, &got)
	if got.InFlight != 0 || got.From != wireInFlight || got.To != wireSettled {
		t.Fatalf("termination reported %+v", got)
	}
	if u := s.unit("dispatch-1"); u.State != history.StateSettled || u.Outcome != history.OutcomeCompleted {
		t.Fatalf("termination not settled: %+v", u)
	}
	s.must(call("finish", "dispatch-1")).decode(t, &got)
	if s.count(history.KindTerminated) != 2 {
		t.Fatalf("a replayed termination counted again: %+v, %d terminations", got, s.count(history.KindTerminated))
	}
}

func admissionCeiling(t *testing.T, bin string) {
	s := newSession(t, bin)
	p := policy(t)
	for i := 1; i < p.Concurrency.Specialists; i++ {
		s.must(s.admit(fmt.Sprintf("dispatch-%d", i)))
	}
	// Two requests compete for the last slot: one reserves it, the other is denied.
	s.must(s.admit("contender-a"))
	s.deniedAs(s.admit("contender-b"), history.BoundConcurrency)
	before := s.projection()
	if before.InFlight() != p.Concurrency.Specialists {
		t.Fatalf("in flight %d; want %d", before.InFlight(), p.Concurrency.Specialists)
	}
	if _, ok := before.Units[history.UnitKey(rootSession, "contender-b")]; ok {
		t.Fatal("denied request created a work unit")
	}
	last := s.entries()[len(s.entries())-1]
	if last.PolicyRef != catalog.AdmissionPolicyRef {
		t.Fatalf("denial not attributed to the admission policy: %+v", last)
	}
	// Effective termination releases the slot. The four admissions also reached
	// the unplanned bound, so the denied work enters once a commitment covers
	// it: a plan enables the work it covers (PR-HAR-19, PR-DAG-MUT-1).
	s.must(call("finish", "contender-a"))
	s.deniedAs(s.admit("contender-b"), history.BoundUnplanned)
	s.must(commit("v1", "contender-b"))
	s.must(s.admit("contender-b"))
	if u := s.unit("contender-b"); u.Contract == "" || u.State != history.StateInFlight {
		t.Fatalf("commitment coverage lost: %+v", u)
	}
	// The commitment did not erase the accumulated unplanned count.
	if n := s.projection().Budgets(rootSession).Unplanned; n != p.Budgets.UnplannedUnits {
		t.Fatalf("unplanned count %d; want %d", n, p.Budgets.UnplannedUnits)
	}
}

func ceilingException(t *testing.T, bin string) {
	s := newSession(t, bin)
	p := policy(t)
	// Every unit is covered by the plan, so only the ceiling can bar them.
	units := make([]string, p.Concurrency.Specialists+2)
	for i := range units {
		units[i] = fmt.Sprintf("covered-%d", i)
	}
	s.must(commit("v1", units...))
	for _, unit := range units[:p.Concurrency.Specialists] {
		s.must(s.admit(unit))
	}
	s.deniedAs(s.admit(units[p.Concurrency.Specialists]), history.BoundConcurrency)
	s.must(request{Action: "exception", Session: rootSession, Bound: history.BoundConcurrency, Allowance: 1})
	s.must(s.admit(units[p.Concurrency.Specialists]))
	s.deniedAs(s.admit(units[p.Concurrency.Specialists+1]), history.BoundConcurrency)
	if n := s.projection().InFlight(); n != p.Concurrency.Specialists+1 {
		t.Fatalf("in flight %d; want the ceiling raised by exactly the allowance", n)
	}
}

func launchAndReconciliation(t *testing.T, bin string) {
	s := newSession(t, bin)
	reconcile := func(event string, running bool) request {
		r := call("reconcile", event)
		r.Pass = running
		return r
	}
	s.must(s.admit("one"))
	// The same launch delivered twice yields one execution, not two.
	s.must(call("launch", "one"))
	s.must(call("launch", "one"))
	if n := s.count(history.KindLaunched); n != 1 {
		t.Fatalf("launches recorded: %d", n)
	}
	// Communication fails after a possible launch: reconcile before any repeat,
	// and keep the reservation while the outcome is unknown.
	s.must(s.admit("two"))
	s.must(call("uncertain", "two"))
	s.rejected(call("launch", "two"))
	if u := s.unit("two"); u.Flight != history.FlightUncertain || u.Launched {
		t.Fatalf("an uncertain launch was repeated: %+v", u)
	}
	if n := s.projection().InFlight(); n != 2 {
		t.Fatalf("uncertainty released capacity: in flight %d", n)
	}
	// Reconciliation that finds execution running keeps the slot and the unit.
	s.must(reconcile("two", true))
	if u := s.unit("two"); !u.Launched || u.State != history.StateInFlight {
		t.Fatalf("reconciled launch: %+v", u)
	}
	// Reconciliation that establishes non-start is the effective termination.
	s.must(s.admit("three"))
	s.must(call("uncertain", "three"))
	s.must(reconcile("three", false))
	if u := s.unit("three"); u.State != history.StateSettled || u.Outcome != history.OutcomeInterrupted || u.Launched {
		t.Fatalf("non-start: %+v", u)
	}
}

func unmonitoredExecution(t *testing.T, bin string) {
	s := newSession(t, bin)
	live := s.admit("unmon-unit")
	live.Dispatch = "root:unmon-1"
	s.must(live)
	s.must(call("launch", "unmon-unit"))
	// A dispatch that no longer holds the unit cannot mark it.
	stale := call("unmonitored", "unmon-unit")
	stale.Dispatch = "root:unmon-old"
	s.must(stale)
	if s.count(history.KindUnmonitored) != 0 {
		t.Fatal("a stale delegation marked the live attempt unmonitored")
	}
	lost := call("unmonitored", "unmon-unit")
	lost.Dispatch = "root:unmon-1"
	s.must(lost)
	// Capture lost is not termination: the unit stays in flight and keeps its slot.
	if u := s.unit("unmon-unit"); u.State != history.StateInFlight || u.Flight != history.FlightUnmonitored || !u.Launched {
		t.Fatalf("unmonitored unit: %+v", u)
	}
	if n := s.projection().InFlight(); n != 1 {
		t.Fatalf("losing capture released capacity: in flight %d", n)
	}
	// A repeated report, as a retrying instance sends it, records nothing new.
	s.must(lost)
	if n := s.count(history.KindUnmonitored); n != 1 {
		t.Fatalf("a repeated lost-capture report recorded %d entries; want 1", n)
	}
	reconcile := call("reconcile", "unmon-unit")
	reconcile.Pass = true
	s.must(reconcile)
	if u := s.unit("unmon-unit"); u.Flight != history.FlightRunning {
		t.Fatalf("reconciled unit: %+v", u)
	}
}

// unmonitoredReconciledOnChild: a native child event is evidence of execution,
// so a launch whose capture was lost is reconciled instead of refused.
func unmonitoredReconciledOnChild(t *testing.T, bin string) {
	s := newSession(t, bin)
	s.must(request{Action: "inputs", Session: rootSession, Event: "brief"})
	prepare := request{Action: "prepare", Session: rootSession, Event: "brief", Dispatch: "lost-capture", Caller: rootSession, Agent: "pm", Owner: "instance"}
	s.must(prepare)
	lost := call("unmonitored", "brief")
	lost.Dispatch = "lost-capture"
	s.must(lost)
	if u := s.unit("brief"); u.Flight != history.FlightUnmonitored || u.Launched {
		t.Fatalf("unmonitored unit: %+v", u)
	}
	attach := request{Action: "attach_child", Session: rootSession, Event: "brief", Dispatch: "lost-capture", Child: "pm-child", Agent: "pm"}
	s.must(attach)
	if u := s.unit("brief"); u.State != history.StateInFlight || u.Flight != history.FlightRunning || !u.Launched {
		t.Fatalf("the child event did not reconcile the unmonitored launch: %+v", u)
	}
}

// pendingGates counts the verifier gates prepared and not yet adopted.
func (s *session) pendingGates() int {
	s.t.Helper()
	fs, err := vfs.Open(s.root, s.state)
	if err != nil {
		s.t.Fatalf("open vfs: %v", err)
	}
	n := 0
	for _, c := range fs.OwnershipClaims(rootSession) {
		if c.AuthorKey != "" {
			n++
		}
	}
	if err := fs.Close(); err != nil {
		s.t.Fatalf("close vfs: %v", err)
	}
	return n
}

func reconcileReleasesPreparedGates(t *testing.T, bin string) {
	s := newSession(t, bin)
	author := s.stage("", "writer", "work", 1)
	s.must(request{Action: "inputs", Session: rootSession, Event: "review"})
	prepare := func(dispatch string) request {
		return request{Action: "prepare", Session: rootSession, Event: "review", Dispatch: dispatch, Caller: rootSession, Agent: "verify", Owner: "instance", AuthorKeys: []vfs.BindingKey{author}}
	}
	reconcile := func(dispatch string, running bool) request {
		r := call("reconcile", "review")
		r.Dispatch, r.Pass = dispatch, running
		return r
	}
	mark := func(kind, dispatch string) {
		r := call(kind, "review")
		r.Dispatch = dispatch
		s.must(r)
	}
	// Capture was lost but the execution runs: its gates are the child's to adopt.
	s.must(prepare("alive"))
	if s.pendingGates() != 1 {
		t.Fatalf("preparation issued %d gates; want 1", s.pendingGates())
	}
	mark("unmonitored", "alive")
	s.must(reconcile("alive", true))
	if s.pendingGates() != 1 || s.unit("review").Flight != history.FlightRunning {
		t.Fatalf("reconciling a running execution disturbed its gates: %d, %+v", s.pendingGates(), s.unit("review"))
	}
	// A refusal because nothing is uncertain touches nothing either.
	s.refused(reconcile("alive", false))
	if s.pendingGates() != 1 || s.unit("review").State != history.StateInFlight {
		t.Fatalf("a refused reconciliation released gates: %d, %+v", s.pendingGates(), s.unit("review"))
	}
	s.must(call("finish", "review"))
	// A launch that never started ends the attempt and releases what it prepared.
	s.must(prepare("failed-launch"))
	mark("uncertain", "failed-launch")
	s.must(reconcile("failed-launch", false))
	if u := s.unit("review"); u.State != history.StateSettled || u.Outcome != history.OutcomeInterrupted {
		t.Fatalf("non-start: %+v", u)
	}
	if n := s.pendingGates(); n != 0 {
		t.Fatalf("non-start left %d prepared gates", n)
	}
}

func unmonitoredActivity(t *testing.T, bin string) {
	s := newSession(t, bin)
	const id = "orchestrator-activity-7c2e"
	activity := request{Action: "activity_start", Session: rootSession, ActivityID: id, Owner: "instance"}
	s.must(activity)
	activity.Action = "activity_unmonitored"
	s.must(activity)
	s.must(activity)
	if n := s.count(history.KindUnmonitored); n != 1 {
		t.Fatalf("a repeat recorded %d unmonitored entries", n)
	}
	p := s.projection()
	if a := p.Activities[id]; a.State != history.StateInFlight || a.Flight != history.FlightUnmonitored || a.Outcome != "" || len(p.Units) != 0 {
		t.Fatalf("unmonitored activity: %+v, units %d", a, len(p.Units))
	}
	activity.Action, activity.Outcome = "activity_finish", string(history.OutcomeCompleted)
	s.must(activity)
	if a := s.projection().Activities[id]; a.State != history.StateSettled || a.Flight != "" {
		t.Fatalf("the activity could not finish after losing capture: %+v", a)
	}
	// A loss reported after the end, or for an unknown activity, changes nothing.
	activity.Action = "activity_unmonitored"
	s.must(activity)
	activity.ActivityID = "never-started"
	s.refused(activity)
	if n := s.count(history.KindUnmonitored); n != 1 {
		t.Fatalf("late or unknown losses were recorded: %d", n)
	}

	// An activity whose capturing instance stopped renewing its lease is
	// reported orphaned, so another instance records the lost capture. One a
	// live instance just started is not: starting it renews that lease.
	h, err := history.Open(s.state)
	if err != nil {
		t.Fatal(err)
	}
	lapsed := time.Now().Add(-2 * history.LeaseTTL).UnixMilli()
	for _, e := range []history.Entry{
		{Author: history.AuthorHarness, Kind: history.KindLease, Owner: "gone", CreatedAt: lapsed, Cause: history.CauseNone},
		{Author: history.AuthorOf(history.KindActivityStarted), Kind: history.KindActivityStarted, SessionID: rootSession, ActivityID: "gone-activity", Owner: "gone", Cause: history.CauseNone},
	} {
		if err := h.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	s.must(request{Action: "activity_start", Session: rootSession, ActivityID: "live-activity", Owner: "live"})
	var listed struct {
		Activities         map[string]history.Activity `json:"activities"`
		OrphanedActivities []string                    `json:"orphaned_activities"`
	}
	s.must(request{Action: "executions"}).decode(t, &listed)
	if len(listed.Activities) != 2 || listed.Activities["live-activity"].Owner != "live" || listed.Activities["gone-activity"].SessionID != rootSession {
		t.Fatalf("in-flight activities listed: %+v", listed.Activities)
	}
	if !slices.Equal(listed.OrphanedActivities, []string{"gone-activity"}) {
		t.Fatalf("orphaned activities = %v; want only the one whose owner's lease lapsed", listed.OrphanedActivities)
	}
}

func cancellationRetainsCapacity(t *testing.T, bin string) {
	s := newSession(t, bin)
	p := policy(t)
	for i := range p.Concurrency.Specialists {
		s.must(s.admit(fmt.Sprintf("unit-%d", i)))
	}
	s.must(call("cancel", "unit-0"))
	s.must(call("suspend", "unit-1"))
	before := s.projection()
	if before.InFlight() != p.Concurrency.Specialists {
		t.Fatalf("cancellation or suspension released capacity: in flight %d", before.InFlight())
	}
	if u := before.Units[history.UnitKey(rootSession, "unit-0")]; u.Flight != history.FlightCancelling {
		t.Fatalf("cancellation pending lost: %+v", u)
	}
	// Termination and resolution controls stay available with the ceiling full
	// and admit no further execution specialist.
	s.deniedAs(s.admit("another"), history.BoundConcurrency)
	exception := call("exception", "unit-0")
	exception.Bound, exception.Allowance = history.BoundUnplanned, 1
	s.must(exception)
	s.must(call("finish", "unit-0"))
	after := s.projection()
	if u := after.Units[history.UnitKey(rootSession, "unit-0")]; u.State != history.StateSettled || u.Outcome != history.OutcomeInterrupted {
		t.Fatalf("cancelled unit settled as: %+v", u)
	}
	if after.InFlight() != p.Concurrency.Specialists-1 {
		t.Fatalf("effective termination did not release: in flight %d", after.InFlight())
	}
}

// seatRestoration covers PR-CRW-13 at delegation: another model or a
// substitute restores a seat only with a reason; autonomously only with a model
// that completed work in the session, otherwise with the user's approval; a
// substitute only after a recorded reassignment failed, composed without
// identity; a retry of a dispatch never changes its seat.
func seatRestoration(t *testing.T, bin string) {
	s := newSession(t, bin)
	s.must(commit("plan-1", "brief", "spec-1", "spec-2", "brief-2", "design-1", "design-2", "self"))
	delegate := func(unit, dispatch, agent, modelID, previous string) request {
		s.must(request{Action: "inputs", Session: rootSession, Event: unit})
		return request{Action: "prepare", Session: rootSession, Event: unit, Dispatch: dispatch, Caller: rootSession, Agent: agent, Owner: "instance", Model: modelID, Previous: previous}
	}
	// A declared no-op restoration spends neither an attempt nor a restoration.
	noop := delegate("brief", "d1", "pm", "p/a", "p/a")
	noop.SeatReason = "pm timed out"
	before := len(s.entries())
	if res := s.refused(noop); !strings.Contains(res.stderr, prompts.Default().MustRender("refusal.dispatch.seat_unchanged_model", map[string]string{"agent": "pm"})) {
		t.Fatalf("no-op restoration was not refused: %s", res.stderr)
	}
	if len(s.entries()) != before {
		t.Fatal("refused no-op restoration changed execution history")
	}
	s.must(delegate("brief", "d1", "pm", "p/a", "p/a"))
	finished := call("finish", "brief")
	finished.Agent, finished.Dispatch = "pm", "d1"
	s.must(finished)

	unproven := delegate("spec-1", "d2", "spec", "p/b", "p/c")
	s.refused(unproven) // no seat_reason
	unproven.SeatReason = "spec timed out twice"
	var denied struct {
		OK        bool   `json:"ok"`
		Error     string `json:"error"`
		ErrorCode string `json:"error_code"`
	}
	s.must(unproven).decode(t, &denied)
	if denied.OK || denied.ErrorCode != model.IPCErrorSeatUnprovenModel || !strings.Contains(denied.Error, protocol.UnprovenModelCause) {
		t.Fatalf("an unproven model was not refused for the user's approval: %+v", denied)
	}
	unproven.Confirmed = true
	s.must(unproven)

	proven := delegate("spec-2", "d3", "spec", "p/a", "p/c")
	proven.SeatReason = "spec timed out again"
	s.must(proven)
	// A retry of the same dispatch never runs another seat under its record.
	reseated := proven
	reseated.Model, reseated.Confirmed = "p/b", true
	if res := s.refused(reseated); !strings.Contains(res.stderr, "is recorded with model") {
		t.Fatalf("a retry under another model was not refused: %s", res.stderr)
	}
	reseated = proven
	reseated.Substitute = true
	s.refused(reseated)

	substitute := delegate("brief-2", "d4", "pm", "p/a", "p/c")
	substitute.SeatReason, substitute.Substitute = "pm cannot run", true
	s.refused(substitute) // no reassignment of the pm seat yet
	reassigned := delegate("design-1", "d5", "architect", "p/a", "p/c")
	reassigned.SeatReason = "architect cannot run on its model"
	s.must(reassigned)
	substitute = delegate("design-2", "d7", "architect", "p/a", "p/c")
	substitute.SeatReason, substitute.Substitute = "no reassignment works", true
	s.refused(substitute) // the reassignment has not failed yet
	launched := call("launch", "design-1")
	launched.Agent, launched.Dispatch = "architect", "d5"
	s.must(launched)
	s.must(call("cancel", "design-1"))
	s.must(call("finish", "design-1"))
	s.must(substitute)
	var linked struct {
		Substitute bool     `json:"substitute"`
		Identity   []string `json:"identity"`
	}
	s.must(request{Action: "attach_child", Session: rootSession, Dispatch: "d7", Child: "sub-child", Agent: "architect"}).decode(t, &linked)
	var identity []string
	for _, name := range []string{"PERSONA.md", "SOUL.md"} {
		text, err := os.ReadFile(filepath.Join("..", "catalog", "assets", "agents", "takt-architect", name))
		if err != nil {
			t.Fatal(err)
		}
		identity = append(identity, strings.TrimSpace(string(text)))
	}
	if !linked.Substitute || !slices.Equal(linked.Identity, identity) {
		t.Fatalf("a substitute's link does not carry the installed identity to leave out: %+v", linked)
	}
	// An instance with no identity files has nothing to leave out.
	var plain struct {
		Identity []string `json:"identity"`
	}
	s.must(request{Action: "attach_child", Session: rootSession, Dispatch: "d3", Child: "spec-child", Agent: "spec"}).decode(t, &plain)
	if len(plain.Identity) != 0 {
		t.Fatalf("a non-substitute link carries identity: %+v", plain)
	}

	orchestrator := delegate("self", "d6", "takt", "p/a", "p/c")
	orchestrator.SeatReason = "takt is slow"
	s.refused(orchestrator)

	var seats []history.Entry
	for _, e := range s.entries() {
		if e.Kind == history.KindSeatRestored {
			seats = append(seats, e)
		}
	}
	if len(seats) != 4 || seats[0].Model != "p/b" || seats[3].Agent != "architect" || !seats[3].Substitute {
		t.Fatalf("restorations recorded: %+v", seats)
	}
}

func (s *session) idleHost() {
	s.t.Helper()
	host, err := os.Hostname()
	if err != nil {
		s.t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
case "$3" in
 /api/info) echo '{"version":"2.6.5","pid":%d,"hostname":"%s"}' ;;
 /api/experimental/job\?*) echo '{"data":[]}' ;;
 *) exit 1 ;;
esac
`, os.Getpid(), host)
	testutil.WriteFakeTool(s.t, s.home, "opencode", script)
	s.env = append(s.env, "PATH="+s.home+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func abandonUnreturnedDelegation(t *testing.T, bin string) {
	s := newSession(t, bin)
	s.must(request{Action: "inputs", Session: rootSession, Event: "brief"})
	prepare := func(dispatch string) request {
		return request{Action: "prepare", Session: rootSession, Event: "brief", Dispatch: dispatch, Caller: rootSession, Agent: "pm", Owner: "instance"}
	}
	s.must(prepare("lost-call"))
	s.refused(prepare("retry-call"))
	lost := request{Action: "abandon", Session: rootSession, Dispatch: "lost-call", Event: "brief", Attempt: history.FirstAttempt}
	s.refused(lost)
	cancel := lost
	cancel.Action = "cancel"
	wrong := cancel
	wrong.Session = "foreign"
	s.refused(wrong)
	wrong = cancel
	wrong.Attempt = "2"
	s.refused(wrong)
	s.must(cancel)
	s.must(cancel)
	if u := s.unit("brief"); !u.CancelRequested || u.State != history.StateInFlight || s.projection().InFlight() != 1 {
		t.Fatalf("pending cancellation released capacity: %+v", u)
	}
	s.refused(lost)
	lost.Outcome = "nonstart"
	s.must(lost)
	p := s.projection()
	if u := s.unit("brief"); u.State != history.StateSettled || u.Outcome != history.OutcomeInterrupted {
		t.Fatalf("abandoned unit settled as %+v", u)
	}
	if !p.Executions["lost-call"].Settled || p.InFlight() != 0 {
		t.Fatalf("abandon left the delegation holding its slot: %+v", p.Executions["lost-call"])
	}
	s.must(lost)
	s.must(prepare("retry-call"))
	s.must(cancel)
	s.must(lost)
	stale := lost
	stale.Action = "interrupt"
	s.must(stale)
	if u := s.unit("brief"); u.CancelRequested || u.State != history.StateInFlight || u.Dispatch != "retry-call" {
		t.Fatalf("unit was not delegated again: %+v", u)
	}
	s.refused(request{Action: "abandon", Session: rootSession, Dispatch: "unknown"})

	// Named by unit, as the orchestrator spells it, the execution query names
	// the root's unsettled execution, else its latest, so the host stops that
	// child before it abandons that exact dispatch; another root's unit of the
	// same name is not this root's to end.
	var d history.Execution
	s.must(request{Action: "execution", Session: rootSession, Event: " Brief "}).decode(t, &d)
	if d.Dispatch != "retry-call" || d.Settled {
		t.Fatalf("execution by unit = %+v, want unsettled retry-call", d)
	}
	s.must(request{Action: "cancel", Session: rootSession, Dispatch: d.Dispatch, Event: d.Unit, Attempt: d.Attempt})
	s.must(request{Action: "abandon", Outcome: "nonstart", Session: rootSession, Dispatch: d.Dispatch, Event: d.Unit, Attempt: d.Attempt})
	s.must(request{Action: "execution", Session: rootSession, Event: "brief"}).decode(t, &d)
	if d.Dispatch != "retry-call" || !d.Settled {
		t.Fatalf("execution by unit after abandon = %+v, want settled retry-call", d)
	}
	s.refused(request{Action: "execution", Session: "other-root", Event: "brief"})

	// A child attached after the host resolved an unattached execution refuses
	// abandonment, naming the attached child, without freeing the slot.
	s.must(prepare("race-call"))
	s.must(request{Action: "cancel", Session: rootSession, Dispatch: "race-call", Event: "brief", Attempt: "3"})
	var attachedStatus struct {
		Cancelling    bool `json:"cancelling"`
		PendingLaunch bool `json:"pending_launch"`
	}
	s.must(request{Action: "attach_child", Dispatch: "race-call", Child: "late-child", Agent: "pm"}).decode(t, &attachedStatus)
	if !attachedStatus.Cancelling || attachedStatus.PendingLaunch {
		t.Fatalf("attach_child omitted projected status: %+v", attachedStatus)
	}
	var resolvedStatus struct {
		Cancelling bool `json:"cancelling"`
	}
	s.must(request{Action: "resolve", Child: "late-child", Agent: "pm"}).decode(t, &resolvedStatus)
	if !resolvedStatus.Cancelling {
		t.Fatalf("resolve omitted cancelling status: %+v", resolvedStatus)
	}
	raceRes := s.refused(request{Action: "abandon", Attempt: "3", Session: rootSession, Dispatch: "race-call", Event: "brief"})
	if !strings.Contains(raceRes.stderr, "late-child") {
		t.Fatalf("expected a refusal naming the attached child, got %+v", raceRes)
	}
	if p = s.projection(); p.Executions["race-call"].Settled || p.InFlight() != 1 {
		t.Fatalf("mismatched child abandon released slot prematurely: %+v", p.Executions["race-call"])
	}
	s.idleHost()
	s.must(request{Action: "abandon", Outcome: "idle", Attempt: "3", Session: rootSession, Dispatch: "race-call", Event: "brief", Child: "late-child"})
	if p = s.projection(); !p.Executions["race-call"].Settled || p.InFlight() != 0 {
		t.Fatalf("matched child abandon left slot held: %+v", p.Executions["race-call"])
	}
}

func unplannedBound(t *testing.T, bin string) {
	s := newSession(t, bin)
	p := policy(t)
	// Each unit is retired before the next so the ceiling never masks the bound.
	for i := range p.Budgets.UnplannedUnits {
		unit := fmt.Sprintf("loose-%d", i)
		s.must(s.admit(unit))
		// A unit cancelled and never launched still counts against the bound.
		if i == 0 {
			s.must(call("cancel", unit))
		}
		s.must(call("finish", unit))
		// A retry of the same unit adds no unit.
		s.must(s.retry(unit))
		s.must(call("finish", unit))
	}
	if n := s.projection().Budgets(rootSession).Unplanned; n != p.Budgets.UnplannedUnits {
		t.Fatalf("unplanned count %d; want %d", n, p.Budgets.UnplannedUnits)
	}
	s.deniedAs(s.admit("loose-5"), history.BoundUnplanned)
	// Stopping delegation and sending an escalation are recorded distinctly and
	// reopen nothing.
	for _, action := range []string{"stop", "escalate"} {
		s.must(call(action, "loose-5"))
		s.deniedAs(s.admit("loose-5"), history.BoundUnplanned)
	}
	if budgets := s.projection().Budgets(rootSession); budgets.Stopped != 1 || budgets.Escalated != 1 {
		t.Fatalf("stop and escalation not distinguishable: %+v", budgets)
	}
	// A scoped exception with a finite allowance enables exactly that much.
	exception := call("exception", "loose-5")
	exception.Bound, exception.Allowance = history.BoundUnplanned, 1
	s.must(exception)
	s.must(s.admit("loose-5"))
	s.deniedAs(s.admit("loose-6"), history.BoundUnplanned)
	// Consumption survives the restart every invocation already is.
	if n := s.projection().Budgets(rootSession).Unplanned; n != p.Budgets.UnplannedUnits+1 {
		t.Fatalf("consumption reset: %d", n)
	}
}

func contestAllowance(t *testing.T, bin string) {
	s := newSession(t, bin)
	p := policy(t)
	// Contested units end without a result: delegated, cancelled, then finished
	// as interrupted. All are planned, so the unplanned bound never masks the
	// contest allowance.
	failures := make([]string, 0, p.Budgets.Contests+2)
	for i := range p.Budgets.Contests {
		failures = append(failures, fmt.Sprintf("failure-%d", i))
	}
	failures = append(failures, "failure-late", "failure-later")
	s.must(commit("v1", failures...))
	for _, unit := range failures {
		s.must(s.admit(unit))
		s.must(call("cancel", unit))
		s.must(call("finish", unit))
	}
	// Work that completed, or never ran, has no failure to contest: the request
	// is refused and recorded, and it spends none of the allowance.
	s.must(s.admit("delivered"))
	s.must(call("finish", "delivered"))
	s.deniedAs(call("contest", "delivered"), protocol.CauseNoFailure)
	s.deniedAs(call("contest", "never-ran"), protocol.CauseNoFailure)
	if n := len(s.projection().Budgets(rootSession).Contests); n != 0 {
		t.Fatalf("refused contests consumed %d of the allowance", n)
	}
	for _, unit := range failures[:p.Budgets.Contests] {
		s.must(call("contest", unit))
	}
	// A transport duplicate returns the recorded disposition and consumes nothing.
	s.must(call("contest", "failure-0"))
	if n := s.count(history.KindContested); n != p.Budgets.Contests {
		t.Fatalf("contests recorded: %d; want %d", n, p.Budgets.Contests)
	}
	s.deniedAs(call("contest", "failure-late"), history.BoundContests)
	if n := len(s.projection().Budgets(rootSession).Contests); n != p.Budgets.Contests {
		t.Fatalf("denied contest consumed: %d", n)
	}
	exception := call("exception", "failure-late")
	exception.Bound, exception.Allowance = history.BoundContests, 1
	s.must(exception)
	s.must(call("contest", "failure-late"))
	s.deniedAs(call("contest", "failure-later"), history.BoundContests)
}

func recoveryFailureStreak(t *testing.T, bin string) {
	s := newSession(t, bin)
	p := policy(t)
	declare := func(unit, objective string) request { return declaration(unit, objective, []string{unit}, 4, 1) }
	closeRecovery := func(unit, objective string, demonstrated bool) {
		t.Helper()
		s.must(request{Action: "recovered", Event: unit, Session: rootSession, Objective: objective, Pass: demonstrated, Evidence: "gate evidence"})
	}
	for i := range p.Budgets.RecoveryFailures {
		unit := fmt.Sprintf("attempt-%d", i)
		s.must(declare(unit, "goal"))
		closeRecovery(unit, "goal", false)
	}
	// Renaming the work does not reset the streak; the objective identity carries it.
	s.deniedAs(declare("renamed-work", "goal"), history.BoundRecovery)
	// Unrelated progress does not break it, and another objective is unaffected.
	s.must(s.admit("elsewhere"))
	s.must(call("finish", "elsewhere"))
	s.deniedAs(declare("after-progress", "goal"), history.BoundRecovery)
	s.must(declare("other-attempt", "other-goal"))
	// An enabling decision names the objective it applies to, or it is not recorded.
	exception := request{Action: "exception", Session: rootSession, Bound: history.BoundRecovery, Allowance: 1}
	s.rejected(exception)
	// Scoped to the objective, it reopens exactly one recovery.
	exception.Objective = "goal"
	s.must(exception)
	s.must(declare("attempt-3", "goal"))
	// Only a demonstrated recovery breaks the streak.
	closeRecovery("attempt-3", "goal", true)
	if r := s.recovery("goal"); r.Failures != 0 || r.Open {
		t.Fatalf("demonstrated recovery did not break the streak: %+v", r)
	}
	s.must(declare("attempt-4", "goal"))
}

func incompleteDeclaration(t *testing.T, bin string) {
	s := newSession(t, bin)
	partial := declaration("unit", "goal", []string{"unit"}, 0, 2)
	s.deniedAs(partial, causeIncomplete)
	if r := s.recovery("goal"); r.Open || r.Actions != 0 {
		t.Fatalf("incomplete declaration opened bounded recovery: %+v", r)
	}
	// The record shows exactly what was declared and what was absent.
	recorded := 0
	for _, e := range s.entries() {
		if e.Kind != history.KindDenied {
			continue
		}
		recorded++
		if e.Objective != "goal" || e.Result == "" || e.Attempts != 2 || e.Actions != 0 {
			t.Fatalf("declaration not recorded as it arrived: %+v", e)
		}
	}
	if recorded != 1 {
		t.Fatalf("incomplete declaration recorded %d times", recorded)
	}
	// A declaration beyond the admissible ceiling is denied rather than trimmed.
	s.deniedAs(declaration("unit", "goal", []string{"unit"}, policy(t).Recovery.MaxActions+1, 1), history.BoundRecoveryActions)
	s.must(declaration("unit", "goal", []string{"unit"}, 4, 1))
	if r := s.recovery("goal"); !r.Open || r.Actions != 4 || r.Attempts != 1 || len(r.Scope) != 1 || r.Result == "" {
		t.Fatalf("complete declaration not recorded: %+v", r)
	}
}

// actionBudgetBacktracks covers PR-HAR-6 and PR-OBS-PRG-2: every recorded
// action in the scope consumes allowance whichever attempt performs it, and
// exhaustion forces backtracking through the tick the plugin already sends.
// Abandonment, termination and restoration stay separate facts, and restoring
// reverts the staged work of every unit in the scope, nothing else.
func actionBudgetBacktracks(t *testing.T, bin string) {
	s := newSession(t, bin)
	const budget = 3
	s.must(declaration("declaring-unit", "goal", []string{"scope-unit", "next-attempt"}, budget, 2))
	s.must(s.admit("scope-unit"))
	// The admission declares its scope membership rather than being inferred.
	if admitted := s.lastAdmitted(); admitted.Objective != "goal" {
		t.Fatalf("attempt did not identify its scope: %+v", admitted)
	}
	// Work outside the scope consumes nothing, whatever its timing.
	unrelated := s.stage("", "elsewhere", "noise", 2)
	s.must(tick())
	if r := s.recovery("goal"); r.Used != 0 || !r.Open {
		t.Fatalf("unrelated work consumed allowance: %+v", r)
	}
	// A first attempt spends part of the allowance.
	first := s.stage("", "scope-unit", "first", budget-1)
	s.must(tick())
	if r := s.recovery("goal"); r.Used != budget-1 || !r.Open {
		t.Fatalf("consumption after the first attempt: %+v", r)
	}
	// A second attempt of the same scope, under a binding of its own, keeps
	// spending the same allowance.
	s.must(s.admit("next-attempt"))
	second := s.stage("", "next-attempt", "second", 1)
	s.must(tick())
	if r := s.recovery("goal"); r.Used != budget || r.Open || !r.Backtracked || r.Restored {
		t.Fatalf("exhausted action budget did not force backtracking: %+v", r)
	}
	// Restoration waits until every affected execution can no longer act.
	restore := request{Action: "restore", Session: rootSession, Objective: "goal"}
	s.rejected(restore)
	s.must(call("finish", "scope-unit"))
	s.rejected(restore)
	s.must(call("finish", "next-attempt"))
	for _, unit := range []string{"scope-unit", "next-attempt"} {
		if u := s.unit(unit); u.Outcome != history.OutcomeBacktracked {
			t.Fatalf("terminated scope work %s not backtracked: %+v", unit, u)
		}
	}
	if s.staged(first) == 0 || s.staged(second) == 0 {
		t.Fatal("abandonment alone reverted staged work")
	}
	// No further attempt enters the abandoned scope, and the refusal names the
	// two calls the agent goes on with.
	refusal := s.deniedAs(s.retry("scope-unit"), history.BoundRecoveryAttempts)
	for _, next := range []string{"dispatch_exception", "dispatch_restore"} {
		if !strings.Contains(refusal.stderr, next) {
			t.Fatalf("the refusal of an exhausted recovery does not name %s: %q", next, refusal.stderr)
		}
	}
	// A backtracked attempt is a terminal failure, so it can be contested.
	s.must(call("contest", "scope-unit"))
	if n := s.count(history.KindContested); n != 1 {
		t.Fatalf("contests recorded: %d", n)
	}
	// Restoring takes the objective alone and reverts the staged work of the
	// whole scope, never unrelated progress.
	s.must(restore)
	if r := s.recovery("goal"); !r.Restored {
		t.Fatalf("restoration not confirmed: %+v", r)
	}
	if s.staged(first) != 0 || s.staged(second) != 0 {
		t.Fatal("scope deltas survived restoration")
	}
	if s.staged(unrelated) == 0 {
		t.Fatal("restoration reverted work outside the scope")
	}
	// Abandonment, termination and restoration are ordered facts, and the
	// restoration came after both executions returned.
	var order []history.Kind
	for _, entry := range s.entries() {
		if slices.Contains([]history.Kind{history.KindRecoveryClosed, history.KindTerminated, history.KindRestored}, entry.Kind) {
			order = append(order, entry.Kind)
		}
	}
	want := []history.Kind{history.KindRecoveryClosed, history.KindTerminated, history.KindTerminated, history.KindRestored}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("abandonment, termination and restoration are not ordered facts: %v", order)
	}
	// A restoration is not repeatable, and missing evidence was not success.
	s.rejected(restore)
	for _, entry := range s.entries() {
		if entry.Kind == history.KindRecoveryClosed && (entry.Outcome != history.OutcomeBacktracked || entry.Evidence != "") {
			t.Fatalf("forced closure claimed a result: %+v", entry)
		}
	}
	// The scope no longer governs its units once restored.
	s.must(s.retry("scope-unit"))
	if admitted := s.lastAdmitted(); admitted.Objective != "" {
		t.Fatalf("a restored scope still claims its units: %+v", admitted)
	}
}

func exceptionReopensRecovery(t *testing.T, bin string) {
	s := newSession(t, bin)
	const budget, allowance = 2, 2
	s.must(declaration("declaring", "goal", []string{"scope-unit"}, budget, 2))
	s.must(s.admit("scope-unit"))
	key := s.stage("", "scope-unit", "first", budget)
	s.must(tick())
	s.must(call("finish", "scope-unit"))
	if r := s.recovery("goal"); r.Open || !r.Backtracked || r.Restored {
		t.Fatalf("exhausted action budget did not abandon the recovery: %+v", r)
	}
	// Only the exception on the bound that was spent lifts the abandonment, and
	// it names the recovery it applies to.
	spentOther := request{Action: "exception", Session: rootSession, Bound: history.BoundRecoveryAttempts, Objective: "goal", Allowance: 1}
	// The check before the exception, which the user's confirmation waits on, answers
	// as the exception does and records nothing.
	for _, bound := range []string{history.BoundRecoveryAttempts, history.BoundRecoveryActions} {
		check := request{Action: "validate_exception", Session: rootSession, Bound: bound}
		s.rejected(check)
		check.Objective = "goal"
		if bound == history.BoundRecoveryAttempts {
			s.rejected(check)
			continue
		}
		before := len(s.entries())
		s.must(check)
		if after := len(s.entries()); after != before {
			t.Fatalf("validate_exception recorded %d entries", after-before)
		}
	}
	s.rejected(spentOther)
	s.rejected(request{Action: "exception", Session: rootSession, Bound: history.BoundRecoveryActions, Allowance: allowance})
	s.must(request{Action: "exception", Session: rootSession, Bound: history.BoundRecoveryActions, Objective: "goal", Allowance: allowance})
	// The scope reopens with the allowance beside what it already consumed, and
	// its staged work was never touched.
	if r := s.recovery("goal"); !r.Open || r.Backtracked || r.Used != budget {
		t.Fatalf("the exception did not reopen the recovery beside its consumption: %+v", r)
	}
	if s.staged(key) == 0 {
		t.Fatal("reopening reverted staged work")
	}
	s.must(s.retry("scope-unit"))
	for i := range allowance {
		if r := s.recovery("goal"); !r.Open {
			t.Fatalf("the recovery closed with %d of the new allowance spent: %+v", i, r)
		}
		s.stage(key, "scope-unit", fmt.Sprintf("more-%d", i), 1)
		s.must(tick())
	}
	// One recovery extended by the user is one failure, not one per closure.
	if r := s.recovery("goal"); r.Open || !r.Backtracked || r.Used != budget+allowance || r.Failures != 1 {
		t.Fatalf("the allowance did not exhaust at the recorded total: %+v", r)
	}
}

func attemptBudget(t *testing.T, bin string) {
	s := newSession(t, bin)
	s.must(declaration("declaring", "goal", []string{"last-attempt", "never"}, 40, 1))
	s.must(s.admit("last-attempt"))
	s.deniedAs(s.admit("never"), history.BoundRecoveryAttempts)
	// The admitted attempt finishes and the recovery stays open for its evidence.
	s.must(call("finish", "last-attempt"))
	s.must(tick())
	if r := s.recovery("goal"); !r.Open || r.Backtracked {
		t.Fatalf("last attempt cut short: %+v", r)
	}
	closing := request{Action: "recovered", Event: "declaring", Session: rootSession, Objective: "goal", Pass: true}
	s.rejected(closing)
	closing.Evidence = "journal/7"
	s.must(closing)
	if r := s.recovery("goal"); r.Open || r.Backtracked || r.Failures != 0 {
		t.Fatalf("demonstrated recovery: %+v", r)
	}
	// A second recovery whose only attempt finishes and closes without the declared
	// result is backtracked by the harness.
	s.must(declaration("declaring", "other", []string{"only-attempt"}, 40, 1))
	s.must(s.admit("only-attempt"))
	s.must(call("finish", "only-attempt"))
	s.must(request{Action: "recovered", Event: "declaring", Session: rootSession, Objective: "other"})
	if r := s.recovery("other"); r.Open || !r.Backtracked || r.Failures != 1 {
		t.Fatalf("exhausted attempts did not force backtracking: %+v", r)
	}
	// The user's exception on the attempt bound reopens it for one more attempt.
	s.deniedAs(s.retry("only-attempt"), history.BoundRecoveryAttempts)
	s.must(request{Action: "exception", Session: rootSession, Bound: history.BoundRecoveryAttempts, Objective: "other", Allowance: 1})
	if r := s.recovery("other"); !r.Open || r.Backtracked || r.Failures != 0 {
		t.Fatalf("the exception did not reopen the recovery: %+v", r)
	}
	s.must(s.retry("only-attempt"))
}

func consumptionUnestablished(t *testing.T, bin string) {
	s := newSession(t, bin)
	s.must(declaration("declaring", "goal", []string{"scope-unit", "later"}, 8, 3))
	s.stage("", "scope-unit", "before", 2)
	s.must(tick())
	// The control bus's event store is lost while the recorded history stands.
	lost, err := filepath.Glob(s.busStore() + "*")
	if err != nil || len(lost) == 0 {
		t.Fatalf("the session has no event store at %s (%v)", s.busStore(), err)
	}
	for _, file := range lost {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	s.must(tick())
	// The harness records the uncertainty and reconciles it itself, in that
	// order, keeping what was consumed; no user decision is involved.
	var observed []history.Kind
	for _, entry := range s.entries() {
		if slices.Contains([]history.Kind{history.KindActionsUncertain, history.KindActionsReconciled}, entry.Kind) {
			observed = append(observed, entry.Kind)
		}
	}
	if want := []history.Kind{history.KindActionsUncertain, history.KindActionsReconciled}; !slices.Equal(observed, want) {
		t.Fatalf("lost consumption recorded %v, want %v", observed, want)
	}
	if r := s.recovery("goal"); r.Unreconciled || r.Used != 2 || r.Cursor != 0 {
		t.Fatalf("reconciliation erased consumption or left it unestablished: %+v", r)
	}
	if n := s.count(history.KindException); n != 0 {
		t.Fatalf("reconciliation recorded %d user exceptions", n)
	}
	s.must(s.admit("later"))
}

// consumptionSurvivesRestart is the anti-fraud property of PR-OBS-PRG-2 and
// PR-HAR-22: a restart mid-recovery grants no fresh allowance, and redeclaring
// the same objective does not reset what was consumed.
func consumptionSurvivesRestart(t *testing.T, bin string) {
	s := newSession(t, bin)
	const budget = 4
	declare := declaration("declaring", "goal", []string{"scope-unit"}, budget, 2)
	s.must(declare)
	key := s.stage("", "scope-unit", "before", budget/2)
	s.must(tick())
	if r := s.recovery("goal"); r.Used != budget/2 {
		t.Fatalf("consumption before the restart: %+v", r)
	}
	// Each request opens a fresh native process; restart does not remove core or history state.
	s.must(tick())
	// Redeclaring the same objective mid-recovery yields the recorded
	// disposition; it is not a fresh budget.
	s.must(declare)
	if r := s.recovery("goal"); r.Used != budget/2 || !r.Open || r.Actions != budget {
		t.Fatalf("restart or redeclaration granted fresh allowance: %+v", r)
	}
	// The remaining allowance is what was left, so exhaustion arrives at the same
	// recorded total.
	s.stage(key, "scope-unit", "after", budget/2)
	s.must(tick())
	if r := s.recovery("goal"); r.Used != budget || !r.Backtracked {
		t.Fatalf("budget did not exhaust at the recorded total: %+v", r)
	}
}

// userAbortsSwitch covers IR-24: the user may end a temporary holder's turn
// without negotiation, after a prior switch.
func userAbortsSwitch(t *testing.T, bin string) {
	s := newSession(t, bin)
	s.must(request{Action: "switch", Session: rootSession, Child: "child-2", Agent: "pm", Requirements: []int64{}})
	var holder map[string]any
	s.must(request{Action: "interlocutor", Session: rootSession}).decode(t, &holder)
	if holder["holder"] != "child-2" {
		t.Fatalf("interlocutor read does not return the holder: %+v", holder)
	}
	s.refused(request{Action: "abort_switch", Session: rootSession, Child: "other", Evidence: "x", Origin: "user"})
	var resp returned
	s.must(request{Action: "abort_switch", Session: rootSession, Child: "child-2", Evidence: "user cancelled the switch", Origin: "user"}).decode(t, &resp)
	resp.requireFourFields(t)
	if resp.Envelope.Result != "Aborted" {
		t.Fatalf("abort_switch result: %+v", resp)
	}
	// A synthesized abort delivers nothing: its memory is empty, not absent.
	if resp.Envelope.Memory == nil || len(resp.Envelope.Memory) != 0 {
		t.Fatalf("abort_switch memory is not empty: %+v", resp.Envelope.Memory)
	}
	if holder := s.projection().Budgets(rootSession).InterlocutorHolder; holder != "" {
		t.Fatalf("the abort left the holder in place: %q", holder)
	}
	if resp.Child != "child-2" {
		t.Fatalf("abort_switch does not name the aborted child: %+v", resp)
	}
	s.refused(request{Action: "abort_switch", Session: rootSession, Child: "child-2", Evidence: "x", Origin: "user"})
	// An empty child aborts whoever holds the root, decided in the same call.
	s.must(request{Action: "switch", Session: rootSession, Child: "child-3", Agent: "pm", Requirements: []int64{}})
	s.must(request{Action: "abort_switch", Session: rootSession, Evidence: "user cancelled the switch", Origin: "user"}).decode(t, &resp)
	if resp.Child != "child-3" || s.projection().Budgets(rootSession).InterlocutorHolder != "" {
		t.Fatalf("abort_switch with no child did not abort the holder: %+v", resp)
	}
	s.refused(request{Action: "abort_switch", Session: rootSession, Evidence: "x", Origin: "user"})
	// /takt-abort names only the session the user is in: the lent session
	// resolves its root, the convening session its holder.
	for _, from := range []string{"child-4", rootSession} {
		s.must(request{Action: "switch", Session: rootSession, Child: "child-4", Agent: "pm", Requirements: []int64{}})
		var user returned
		s.must(request{Action: "abort_switch", Child: from, Evidence: "the user ran /takt-abort", Origin: "user"}).decode(t, &user)
		if user.Root != rootSession || user.Child != "child-4" || !strings.HasPrefix(user.Notice, "The interface is back from pm, whose lent session was aborted.") {
			t.Fatalf("abort from %s: %+v", from, user)
		}
	}
	s.refused(request{Action: "abort_switch", Child: "stranger", Evidence: "x", Origin: "user"})
}

// deletedSessionAbortsHolder covers session_deleted: only the session that
// holds a root is aborted, and any other deletion writes nothing.
func deletedSessionAbortsHolder(t *testing.T, bin string) {
	s := newSession(t, bin)
	const otherRoot = "root-2"
	s.must(request{Action: "switch", Session: rootSession, Child: "child-a", Agent: "pm", Requirements: []int64{}})
	s.must(request{Action: "switch", Session: otherRoot, Child: "child-b", Agent: "pm", Requirements: []int64{}})
	before := len(s.entries())
	var resp map[string]any
	s.must(request{Action: "session_deleted", Child: "stranger"}).decode(t, &resp)
	if resp["aborted"] != false || len(s.entries()) != before {
		t.Fatalf("a non-holder deletion must be a no-op: %+v", resp)
	}
	var ended returned
	s.must(request{Action: "session_deleted", Child: "child-b"}).decode(t, &ended)
	if ended.Root != otherRoot || ended.Child != "child-b" || ended.Envelope.Result != "Aborted" {
		t.Fatalf("session_deleted reply: %+v", ended)
	}
	p := s.projection()
	if p.Budgets(otherRoot).InterlocutorHolder != "" || p.Budgets(rootSession).InterlocutorHolder != "child-a" {
		t.Fatalf("only the matching root's holder may be aborted: %+v", p.Sessions)
	}
	if s.count(history.KindInterlocutorAborted) != 1 {
		t.Fatal("the abort was not recorded exactly once")
	}
	s.must(request{Action: "session_deleted", Child: "child-b"}).decode(t, &resp)
	if resp["aborted"] != false {
		t.Fatalf("a repeated deletion must be a no-op: %+v", resp)
	}
}

func handoffOptionalCopy(t *testing.T, bin string) {
	for _, result := range []string{"EarlyHandoff", "TechFault", "Outraged"} {
		t.Run(result, func(t *testing.T) {
			s := newSession(t, bin)
			s.must(request{Action: "switch", Session: rootSession, Child: "child", Agent: "pm", Requirements: []int64{}})
			handoff := request{Action: "handoff", Session: rootSession, Child: "child", Agent: "pm", Result: result, ResultIDs: []int64{123}}
			s.rejected(handoff) // an unknown result ID is refused whatever the result
			handoff.ResultIDs = nil
			var resp returned
			s.must(handoff).decode(t, &resp)
			if resp.Envelope.Result != result {
				t.Fatalf("unexpected handoff result: %+v", resp)
			}
		})
	}
}

// admissionIgnoresCycle: dispatch never reads, ends or reports a maintenance
// cycle, even one recorded in flight for the same root session.
func admissionIgnoresCycle(t *testing.T, bin string) {
	s := newSession(t, bin)
	c := s.coordinator()
	c.Cycle = &gc.Cycle{Plan: gc.Plan{Request: gc.Request{CycleID: "cycle-1", SessionID: rootSession, Mandate: gc.MandateDeadCode}}, Phase: "collect"}
	if err := saveCoordinator(s.t, s.root, s.state, c); err != nil {
		t.Fatal(err)
	}
	res := s.must(s.admit("work"))
	var answer map[string]any
	res.decode(t, &answer)
	for _, field := range []string{"version", "cycle", "history", "closing"} {
		if _, found := answer[field]; found {
			t.Fatalf("admission answer carries maintenance field %q: %s", field, res.stdout)
		}
	}
	if c := s.coordinator(); c.Cycle == nil || c.Cycle.Phase != "collect" || len(c.History) != 0 {
		t.Fatalf("an admission touched the cycle: %+v", c)
	}
	if _, found := s.projection().Activities["cycle-1"]; found {
		t.Fatal("the cycle was recorded in the session's history")
	}
}

// staleDispatchIgnored: a host delegation recorded before a restart names its
// dispatch; once a retry admitted the unit under another dispatch, marking it
// uncertain or reconciling it must leave the live attempt alone.
func staleDispatchIgnored(t *testing.T, bin string) {
	s := newSession(t, bin)
	first := s.admit("unit")
	first.Dispatch = "root:call-1"
	s.must(first)
	finish := call("finish", "unit")
	finish.Dispatch = "root:call-1"
	s.must(finish)
	second := s.admit("unit")
	second.Dispatch = "root:call-2"
	s.must(second)
	stale := call("uncertain", "unit")
	stale.Dispatch = "root:call-1"
	s.must(stale)
	reconcile := call("reconcile", "unit")
	reconcile.Dispatch = "root:call-1"
	s.must(reconcile)
	if u := s.unit("unit"); u.State != history.StateInFlight || u.Flight == history.FlightUncertain || u.Dispatch != "root:call-2" || u.AttemptID != "2" {
		t.Fatalf("a stale delegation reached the live attempt: %+v", u)
	}
	// The live delegation itself is still reconciled.
	live := call("uncertain", "unit")
	live.Dispatch = "root:call-2"
	s.must(live)
	if u := s.unit("unit"); u.Flight != history.FlightUncertain {
		t.Fatalf("the live delegation's uncertainty was not recorded: %+v", u)
	}
}

func sessionCloseDropsScratch(t *testing.T, bin string) {
	s := newSession(t, bin)
	createScratch := func(session, hostSession, agent, callID string) string {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"session_id": session, "caller_session": hostSession, "caller_agent": agent,
			"call_id": callID, "command": "ls",
		})
		if err != nil {
			t.Fatal(err)
		}
		res := s.runIn(string(body), "vfs", "shell-prepare", "--workspace", s.root, "--state", s.state)
		if res.code != 0 {
			t.Fatalf("vfs shell-prepare failed (%d): %s", res.code, res.stderr)
		}
		var reply struct {
			Shell *vfs.ShellPlan `json:"shell"`
		}
		res.decode(t, &reply)
		if reply.Shell == nil || reply.Shell.Scratch == "" {
			t.Fatalf("vfs shell-prepare returned no scratch: %s", res.stdout)
		}
		rel := s.runIn(string(body), "vfs", "shell-release", "--workspace", s.root, "--state", s.state)
		if rel.code != 0 {
			t.Fatalf("vfs shell-release failed (%d): %s", rel.code, rel.stderr)
		}
		if _, err := os.Stat(reply.Shell.Scratch); err != nil {
			t.Fatalf("expected session scratch %s to exist: %v", reply.Shell.Scratch, err)
		}
		return reply.Shell.Scratch
	}

	// 1. finish drops the execution child's session scratch.
	s.must(request{Action: "inputs", Session: rootSession, Event: "unit-finish"})
	s.must(request{Action: "prepare", Session: rootSession, Event: "unit-finish", Dispatch: "d-finish", Caller: rootSession, Agent: "pm", Child: "child-finish", Owner: "instance"})
	finishScratch := createScratch(rootSession, "child-finish", "pm", "call-finish")
	s.must(request{Action: "finish", Session: rootSession, Event: "unit-finish", Dispatch: "d-finish"})
	if _, err := os.Stat(finishScratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("finish left child session scratch %s: %v", finishScratch, err)
	}

	// 2. abandon drops the execution child's session scratch only once the attached child matches.
	s.must(request{Action: "inputs", Session: rootSession, Event: "unit-abandon"})
	s.must(request{Action: "prepare", Session: rootSession, Event: "unit-abandon", Dispatch: "d-abandon", Caller: rootSession, Agent: "pm", Child: "child-abandon", Owner: "instance"})
	abandonScratch := createScratch(rootSession, "child-abandon", "pm", "call-abandon")
	s.must(request{Action: "cancel", Event: "unit-abandon", Attempt: "1", Session: rootSession, Dispatch: "d-abandon"})
	s.must(request{Action: "session_deleted", Child: "child-abandon"})
	staleAbandon := s.dispatch(request{Action: "abandon", Event: "unit-abandon", Attempt: "1", Session: rootSession, Dispatch: "d-abandon"})
	if _, err := os.Stat(abandonScratch); err != nil || s.projection().Executions["d-abandon"].Settled {
		t.Fatalf("unmatched child abandon dropped scratch or settled dispatch: statErr=%v res=%+v", err, staleAbandon)
	}
	s.idleHost()
	s.must(request{Action: "abandon", Outcome: "absent", Event: "unit-abandon", Attempt: "1", Session: rootSession, Dispatch: "d-abandon", Child: "child-abandon"})
	if _, err := os.Stat(abandonScratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandon left child session scratch %s: %v", abandonScratch, err)
	}

	// 3. session_deleted drops the deleted session's scratch.
	deletedScratch := createScratch(rootSession, "child-deleted", "analyst", "call-deleted")
	s.must(request{Action: "session_deleted", Child: "child-deleted"})
	if _, err := os.Stat(deletedScratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("session_deleted left session scratch %s: %v", deletedScratch, err)
	}

	// A post-commit cleanup error is reported on stderr without failing the committed transition.
	s.must(request{Action: "inputs", Session: rootSession, Event: "cleanup"})
	s.must(request{Action: "prepare", Session: rootSession, Event: "cleanup", Dispatch: "d-cleanup", Caller: rootSession, Agent: "pm", Child: "child-cleanup", Owner: "instance"})
	scratch := createScratch(rootSession, "child-cleanup", "pm", "call-cleanup")
	parent := filepath.Dir(scratch)
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	s.must(request{Action: "cancel", Event: "cleanup", Attempt: "1", Session: rootSession, Dispatch: "d-cleanup"})
	res := s.dispatch(request{Action: "abandon", Outcome: "idle", Event: "cleanup", Attempt: "1", Session: rootSession, Dispatch: "d-cleanup", Child: "child-cleanup"})
	if res.code != 0 || !strings.Contains(res.stderr, "scratch cleanup failed") || !s.projection().Executions["d-cleanup"].Settled {
		t.Fatalf("expected settled dispatch with non-fatal stderr cleanup warning, got %+v", res)
	}

	// A deleted interlocutor holder whose scratch cleanup fails still succeeds and emits its return envelope on stdout.
	s.must(request{Action: "switch", Session: rootSession, Child: "child-holder", Agent: "pm", Requirements: []int64{}})
	holderScratch := createScratch(rootSession, "child-holder", "pm", "call-holder")
	holderParent := filepath.Dir(holderScratch)
	if err := os.Chmod(holderParent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(holderParent, 0o700) })
	holderRes := s.dispatch(request{Action: "session_deleted", Child: "child-holder"})
	if holderRes.code != 0 || !strings.Contains(holderRes.stderr, "scratch cleanup failed") {
		t.Fatalf("expected non-fatal scratch cleanup warning on session_deleted, got %+v", holderRes)
	}
	var ret struct {
		Root   string `json:"root"`
		Child  string `json:"child"`
		Notice string `json:"notice"`
	}
	if err := json.Unmarshal([]byte(holderRes.stdout), &ret); err != nil || ret.Root != rootSession || ret.Child != "child-holder" || ret.Notice == "" {
		t.Fatalf("expected committed interlocutor return on stdout despite cleanup failure, got stdout=%q err=%v", holderRes.stdout, err)
	}
}

func loadCoordinator(t *testing.T, root, state string) (*gc.Coordinator, error) {
	t.Helper()
	fs, err := vfs.Open(root, state)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := fs.Close(); err != nil {
			t.Error(err)
		}
	}()
	return gc.LoadCoordinator(fs)
}
func saveCoordinator(t *testing.T, root, state string, c *gc.Coordinator) error {
	t.Helper()
	fs, err := vfs.Open(root, state)
	if err != nil {
		return err
	}
	defer func() {
		if err := fs.Close(); err != nil {
			t.Error(err)
		}
	}()
	return gc.SaveCoordinator(fs, c)
}

func TestDispatchPlanStatusAndEnrichedCommit(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	policy, err := catalog.LoadAdmissionPolicy()
	if err != nil {
		t.Fatal(err)
	}

	var empty protocol.PlanStatus
	s.must(request{Action: model.IPCActionPlanStatus, Session: rootSession}).decode(t, &empty)
	if empty.Remaining != 0 || empty.Ready == nil || len(empty.Ready) != 0 || empty.Slots.Ceiling != policy.Concurrency.Specialists {
		t.Fatalf("unexpected empty plan_status: %+v", empty)
	}

	var committed struct {
		OK bool `json:"ok"`
		protocol.PlanStatus
	}
	plan := []protocol.PlanUnit{
		{Unit: "root a", Contract: "start chain"},
		{Unit: "mid b", Contract: "middle", Prerequisites: []string{"root a"}},
		{Unit: "leaf c", Contract: "end", Prerequisites: []string{"mid b"}},
		{Unit: "solo d", Contract: "standalone"},
	}
	s.must(request{Action: model.IPCActionCommit, Session: rootSession, Version: "v1", Plan: plan}).decode(t, &committed)
	if !committed.OK || committed.PlanVersion != "v1" || committed.Remaining != 4 || committed.Counts.Planned != 4 {
		t.Fatalf("unexpected enriched commit response: %+v", committed)
	}
	if len(committed.Ready) != 2 || committed.Ready[0].Unit != "root a" || committed.Ready[0].DownstreamDepth != 2 || committed.Ready[1].Unit != "solo d" || committed.Ready[1].DownstreamDepth != 0 {
		t.Fatalf("ready not sorted by downstream_depth: %+v", committed.Ready)
	}
	if len(committed.Blocked) != 2 {
		t.Fatalf("expected 2 blocked units, got %+v", committed.Blocked)
	}

	// Admit and launch "root a", confirm plan_status reflects in_flight and decremented available slots.
	s.must(s.admit("root a"))
	var live protocol.PlanStatus
	s.must(request{Action: model.IPCActionPlanStatus, Session: rootSession}).decode(t, &live)
	if live.Slots.InFlight != 1 || live.Slots.Available != policy.Concurrency.Specialists-1 || len(live.InFlight) != 1 || live.InFlight[0].Unit != "root a" {
		t.Fatalf("unexpected in-flight plan_status: %+v", live)
	}

	// Cycle rejection names the exact offending cycle.
	cyc := s.dispatch(request{
		Action:  model.IPCActionCommit,
		Session: "cycle-root",
		Version: "v-cyc",
		Plan: []protocol.PlanUnit{
			{Unit: "alpha", Contract: "a", Prerequisites: []string{"beta"}},
			{Unit: "beta", Contract: "b", Prerequisites: []string{"alpha"}},
		},
	})
	if cyc.code == 0 || !strings.Contains(cyc.stderr, "committed prerequisites form a cycle: alpha -> beta -> alpha") {
		t.Fatalf("expected exact cycle diagnostic, got code=%d stderr=%q", cyc.code, cyc.stderr)
	}
}
