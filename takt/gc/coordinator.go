package gc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// Phase is where a cycle stands; the set is closed and checked when a cycle is decoded.
type Phase string

// The phases of a cycle, in the order it normally passes through them;
// blocked and aborting hold a cycle that has to be stopped.
const (
	PhaseBaseline      Phase = "baseline"
	PhaseInvestigate   Phase = "investigate"
	PhaseCollect       Phase = model.GCPhaseCollect
	PhaseVerify        Phase = "verify"
	PhaseConsolidating Phase = "consolidating"
	PhaseAcceptance    Phase = "acceptance"
	PhaseBlocked       Phase = "blocked"
	PhaseAborting      Phase = "aborting"
	PhaseClosed        Phase = "closed"
)

var phases = []Phase{PhaseBaseline, PhaseInvestigate, PhaseCollect, PhaseVerify, PhaseConsolidating, PhaseAcceptance, PhaseBlocked, PhaseAborting, PhaseClosed}

// UnmarshalJSON rejects a phase outside the closed set where it is acquired.
func (p *Phase) UnmarshalJSON(b []byte) error { return decodeMember(b, phases, texts.GCMemberPhase, p) }

// Cycle persists the declaration independently of mutations, so a cycle that
// changes nothing is still recorded and accountable.
type Cycle struct {
	Plan           Plan              `json:"plan"`
	Phase          Phase             `json:"phase"`
	Scope          []string          `json:"scope"`
	Sessions       map[string]string `json:"sessions"`
	AuthorKey      vfs.BindingKey    `json:"author_key,omitempty"`
	VerifierKey    vfs.BindingKey    `json:"verifier_key,omitempty"`
	Baseline       []CheckEvidence   `json:"baseline,omitempty"`
	Acceptance     []CheckEvidence   `json:"acceptance,omitempty"`
	Report         Report            `json:"report"`
	Investigations []Investigation   `json:"investigations,omitempty"`
	Reason         string            `json:"reason,omitempty"`
	Started        time.Time         `json:"started"`
}

// Coordinator is private workspace state, all access serialized by vfs.Open.
// In-flight ordinary-dispatch state is read from the history projection; Units
// and Mutations are GC's own pace counters for deciding when to trigger the
// next cycle.
type Coordinator struct {
	// Since is the history position after which admissions count toward the
	// next cycle.
	Since           int `json:"dispatch_after"`
	observedJournal int
	observedHistory int
	Units           int  `json:"units"`
	Mutations       int  `json:"mutations"`
	Cursor          int  `json:"cursor"`
	Deferrals       int  `json:"deferrals"`
	NextMandate     int  `json:"next_mandate"`
	Requested       bool `json:"requested"`
	// Session is the root session the pace counters belong to; another root
	// session starts them over (see Bind).
	Session string  `json:"session,omitempty"`
	Cycle   *Cycle  `json:"cycle,omitempty"`
	History []Cycle `json:"history,omitempty"`
	// Demoted lists the mandate classes PR-MNT-32 made proposal-only. It is
	// the sole durable record authorization reads; no session or cycle
	// change clears it.
	Demoted []MandateClass `json:"demoted_mandates,omitempty"`
}

// Demote records that m lost autonomous mutation (PR-MNT-32) idempotently, so
// every later authorization reads one durable record and a repeated decision
// changes nothing.
func (c *Coordinator) Demote(m MandateClass) {
	if !slices.Contains(c.Demoted, m) {
		c.Demoted = append(c.Demoted, m)
	}
}

// Maintenance cycle identifiers and configuration.
const (
	// cycleIDBytes is the random byte length used for cycle identifiers.
	cycleIDBytes = 16
	// ProjectConfigPath is the reviewed project configuration a maintenance cycle
	// is dispatched under and judged against.
	ProjectConfigPath = ".takt/gc.json"
)

// LoadCoordinator reads the core state under its workspace lock. Pace counts,
// lane sessions, the cycle's keys and its authorized scope are projections of
// history and the core bindings, never persisted mirrors.
func LoadCoordinator(fs *vfs.FS) (*Coordinator, error) {
	c := &Coordinator{Cursor: -1, Since: -1, observedJournal: -1, observedHistory: -1}
	if raw := fs.Maintenance(); len(raw) > 0 {
		if err := json.Unmarshal(raw, c); err != nil {
			return nil, err
		}
	}
	c.NextMandate = len(c.History) % len(mandateRotation)
	if c.Cycle != nil {
		c.Cycle.Sessions = map[string]string{}
		c.Cycle.AuthorKey, c.Cycle.VerifierKey = fs.CycleKeys(c.Cycle.Plan.CycleID)
		c.Cycle.Scope = []string{}
		for _, claim := range fs.OwnershipClaims(c.Cycle.Plan.SessionID) {
			if c.Cycle.AuthorKey != model.Empty && claim.Key == c.Cycle.AuthorKey {
				c.Cycle.Scope = claim.Scope
			}
		}
	}
	return c, nil
}

// SaveCoordinator persists only the facts the coordinator owns; every
// projection LoadCoordinator rebuilds is blanked.
func SaveCoordinator(fs *vfs.FS, c *Coordinator) error {
	stored := *c
	stored.Units, stored.Mutations, stored.NextMandate = 0, 0, 0
	if c.Cycle != nil {
		cycle := withoutProjections(*c.Cycle)
		stored.Cycle = &cycle
	}
	stored.History = make([]Cycle, len(c.History))
	for i, closed := range c.History {
		stored.History[i] = withoutProjections(closed)
	}
	raw, err := json.Marshal(&stored)
	if err != nil {
		return err
	}
	return fs.SetMaintenance(raw)
}

// withoutProjections blanks what a cycle record only mirrors from history and
// the core bindings: its lane sessions, keys and scope.
func withoutProjections(cycle Cycle) Cycle {
	cycle.Sessions, cycle.Scope, cycle.AuthorKey, cycle.VerifierKey = map[string]string{}, []string{}, model.Empty, model.Empty
	return cycle
}

// ObserveExecutions recounts units from history and maps the active cycle's
// lanes from the same projection, so no session or lane state is persisted as
// a second authority.
func (c *Coordinator) ObserveExecutions(h *history.History) {
	c.Units = 0
	c.observedHistory = len(h.Entries()) - 1
	for _, e := range h.Entries() {
		if e.Seq > c.Since && e.Kind == history.KindAdmitted && e.SessionID == c.Session {
			c.Units++
		}
	}
	if c.Cycle == nil {
		return
	}
	c.Cycle.Sessions = map[string]string{}
	for _, d := range h.Project().Executions {
		if !d.Settled && d.Cycle == c.Cycle.Plan.CycleID {
			c.Cycle.Sessions[d.Role] = d.Child
		}
	}
}

// Bind makes session the one the pace counters measure. A cycle is declared
// over its own session's delta (PR-MNT-4), so work a previous root session left
// behind in this workspace never counts toward the next session's cadence.
func (c *Coordinator) Bind(session string) {
	if session == model.Empty || session == c.Session {
		return
	}
	c.reset()
	c.Cursor, c.Since = -1, -1
	c.Session = session
}

// Observe consumes each effective ordinary journal mutation exactly once. Only
// the bound session's mutations count; other sessions' entries are consumed
// without counting.
func (c *Coordinator) Observe(entries []vfs.JournalEntry) {
	c.Mutations = 0
	c.observedJournal = c.Cursor
	for _, e := range entries {
		c.observedJournal = max(c.observedJournal, e.Seq)
		if e.Seq <= c.Cursor || e.CycleID != model.Empty || e.Outcome != model.Empty || e.BeforeHash == e.AfterHash || e.SessionID != model.Empty && e.SessionID != c.Session {
			continue
		}
		if e.Operation == vfs.OpCreate || e.Operation == vfs.OpPatch || e.Operation == vfs.OpDelete {
			c.Mutations++
		}
	}
}

// Held reports whether a maintenance cycle is in flight, so a caller never
// starts a second cycle over one still running.
func (c *Coordinator) Held() bool { return c.Cycle != nil }

var mandateRotation = []MandateClass{MandateDeadCode, MandateComplexity, MandateDuplication, MandateDocumentation, MandateAnalyzerIntegrity}

// Advance starts at most one cycle per trigger; the whole causal closure remains context.
func (c *Coordinator) Advance(ctx context.Context, fs *vfs.FS, h *history.History, entries []vfs.JournalEntry, session string, reach Reach) (Decision, BarrierVerdict, error) {
	c.Observe(entries)
	c.ObserveExecutions(h)
	p, e := LoadTriggerPolicy()
	if e != nil {
		return Decision{}, BarrierVerdict{}, e
	}
	d := Decide(TriggerInput{UnitsDispatched: c.Units, Mutations: c.Mutations, UserRequested: c.Requested, CycleInFlight: c.Cycle != nil, Deferrals: c.Deferrals}, p)
	if c.Cycle != nil {
		return d, BarrierVerdict{}, nil
	}
	if d.Outcome == OutcomeSkip || d.Outcome == OutcomeAbort {
		c.Cursor, c.Since = c.observedJournal, c.observedHistory
		c.reset()
		return d, BarrierVerdict{}, nil
	}
	if d.Outcome != OutcomeRun {
		return d, BarrierVerdict{}, nil
	}
	proj := h.Project()
	unfinished := unfinishedUnitIDs(proj)
	b := Barrier(BarrierInput{
		Decision: d, Deferrals: c.Deferrals,
		ActiveUnitIDs: unfinished, PendingDeltaIdentities: fs.PendingOrdinaryDeltaIdentities(),
	})
	c.Deferrals = b.Deferrals
	if !b.Proceed {
		// Due but the workspace is not idle: legitimate, bounded by Deferrals
		// toward MaxDeferrals above. Nothing is held in the meantime.
		return d, b, nil
	}
	id := make([]byte, cycleIDBytes)
	_, _ = rand.Read(id)
	plan, e := Declare(ctx, entries, Request{SessionID: session, CycleID: hex.EncodeToString(id), Mandate: mandateRotation[c.NextMandate]}, reach)
	if e != nil {
		c.Deferrals++
		return d, b, e
	}
	c.Deferrals = 0
	c.Cycle = &Cycle{Plan: plan, Phase: PhaseBaseline, Scope: []string{}, Sessions: map[string]string{}, Started: time.Now().UTC()}
	return d, b, nil
}

// unfinishedUnitIDs names the units the barrier waits on: in flight, or planned
// and still awaiting their turn, since the orchestrator is not idle while its
// plan has work left. It lets a stalled barrier say which units block it.
func unfinishedUnitIDs(p history.Projection) []string {
	var out []string
	for _, u := range p.Units {
		if u.State == history.StateInFlight || u.State == history.StatePlanned {
			out = append(out, u.WorkUnitID)
		}
	}
	// Two roots may name a unit alike; the barrier names each once.
	slices.Sort(out)
	return slices.Compact(out)
}
func (c *Coordinator) reset() {
	c.Units = 0
	c.Mutations = 0
	c.Deferrals = 0
	c.Requested = false
}

// Close retains closure evidence; rotation advances only for an actual cycle.
func (c *Coordinator) Close(reason string) {
	if c.Cycle == nil {
		return
	}
	c.Cycle.Phase = PhaseClosed
	c.Cycle.Reason = reason
	c.History = append(c.History, *c.Cycle)
	c.Cycle = nil
	c.NextMandate = len(c.History) % len(mandateRotation)
	c.Cursor, c.Since = c.observedJournal, c.observedHistory
	c.reset()
}

// Require errors unless session is the persisted participant for role in the
// active cycle, so only attached children can drive cycle phases.
func (c *Coordinator) Require(session, role string) error {
	if c.Cycle == nil || c.Cycle.Sessions[role] == model.Empty || c.Cycle.Sessions[role] != session {
		return errors.New(texts.GCNotCycleParticipant)
	}
	return nil
}

// AuthorizedScope bounds mutation paths, never truncates causal context.
func AuthorizedScope(plan Plan, findings []Finding, investigations []Investigation, demoted []MandateClass) ([]string, error) {
	p, e := LoadTriggerPolicy()
	if e != nil {
		return nil, e
	}
	out := []string{}
	seen := make(map[string]struct{}, p.Limits.Files)
	n := 0
	for _, f := range findings {
		if !AuthorizedFinding(f, investigations, demoted) {
			continue
		}
		if !slices.Contains(plan.Closure, f.Path) {
			return nil, fmt.Errorf(texts.GCFindingOutsideClosureFmt, f.Path)
		}
		if n >= p.Limits.Findings {
			break
		}
		if _, ok := seen[f.Path]; !ok {
			if len(seen) >= p.Limits.Files {
				break
			}
			seen[f.Path] = struct{}{}
			out = append(out, f.Path)
		}
		n++
	}
	slices.Sort(out)
	return out, nil
}
