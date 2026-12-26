package gc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// EvidenceClass names a blind spot the analysis could not see; the closed set
// is what a refuting investigation may cite, so a refutation always states a
// recognized reason.
type EvidenceClass string

// Evidence classes are the closed set of blind spots a refutation may cite.
const (
	// EvidenceDynamicDispatch cites a call site the analyzer could not resolve statically.
	EvidenceDynamicDispatch EvidenceClass = "dynamic-dispatch"
	// EvidenceReflection cites a reflective access hiding the actual target.
	EvidenceReflection EvidenceClass = "reflection"
	// EvidenceConfigWiring cites wiring decided by configuration, not code.
	EvidenceConfigWiring EvidenceClass = "config-wiring"
	// EvidenceFrameworkEntry cites a live entry the framework invokes directly.
	EvidenceFrameworkEntry EvidenceClass = "framework-entrypoint"
	// EvidenceSerialization cites a type read or written through serialization.
	EvidenceSerialization EvidenceClass = "serialization"
	// EvidenceReExport cites a re-exported symbol whose use is outside the analyzed set.
	EvidenceReExport EvidenceClass = "re-export"
	// EvidenceValueReference cites a value use the analyzer treated as a reference.
	EvidenceValueReference EvidenceClass = "value-reference"
	// EvidencePublicContract cites a published contract consumers rely on.
	EvidencePublicContract EvidenceClass = "public-contract"
)

var evidenceClasses = []EvidenceClass{
	EvidenceDynamicDispatch, EvidenceReflection, EvidenceConfigWiring, EvidenceFrameworkEntry,
	EvidenceSerialization, EvidenceReExport, EvidenceValueReference, EvidencePublicContract,
}

// InvestigationOutcome is what an investigation concluded about a finding.
type InvestigationOutcome string

// The investigation outcomes; the set is closed and checked where an
// investigation is acquired.
const (
	// InvestigationRefuted means the analysis missed a live use of the candidate.
	InvestigationRefuted InvestigationOutcome = "refuted"
	// InvestigationConfirmed means the finding stands and may authorize mutation.
	InvestigationConfirmed InvestigationOutcome = "confirmed"
	// InvestigationProposal means the finding is only proposed, never mutated.
	InvestigationProposal InvestigationOutcome = "proposal"
)

var investigationOutcomes = []InvestigationOutcome{InvestigationRefuted, InvestigationConfirmed, InvestigationProposal}

// UnmarshalJSON rejects an outcome outside the closed set where it is acquired.
func (o *InvestigationOutcome) UnmarshalJSON(b []byte) error {
	return decodeMember(b, investigationOutcomes, texts.GCMemberInvestigationOutcome, o)
}

// decodeMember decodes a JSON string into into, refusing any value outside set.
func decodeMember[T ~string](b []byte, set []T, what string, into *T) error {
	var raw string
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	v := T(raw)
	if !slices.Contains(set, v) {
		return fmt.Errorf(texts.GCInvalidMemberFmt, what, v)
	}
	*into = v
	return nil
}

// Investigation records both successful and unsuccessful attempts to refute.
// A candidate is not mutation authority until explicit evidence survives review.
type Investigation struct {
	FindingID string               `json:"finding_id"`
	CycleID   string               `json:"cycle_id"`
	SessionID string               `json:"session_id"`
	Instance  string               `json:"instance"`
	Outcome   InvestigationOutcome `json:"outcome"`
	// Class names what the analysis missed; a refutation requires it and no other outcome carries it.
	Class    EvidenceClass `json:"class,omitempty"`
	Evidence string        `json:"evidence"`
	At       time.Time     `json:"at"`
}

// Investigate validates r against the report, stamps it with the cycle
// identity and appends it to prior; conflicting evidence for the same
// finding is refused.
func Investigate(plan Plan, report Report, prior []Investigation, r Investigation) ([]Investigation, error) {
	if err := validateInvestigation(report, r); err != nil {
		return nil, err
	}
	r.CycleID = plan.CycleID
	r.SessionID = plan.SessionID
	if err := checkPrior(prior, r); err != nil {
		if errors.Is(err, errDuplicateInvestigation) {
			return prior, nil
		}
		return nil, err
	}
	return append(append([]Investigation{}, prior...), r), nil
}

// Investigation errors reject invalid investigation records.
var (
	// ErrUnknownFinding rejects an investigation of an ID the analyzer never produced
	// for the cycle: a record that matches nothing would hide a typo.
	ErrUnknownFinding = errors.New(texts.GCUnknownFinding)
	// ErrNoEvidence rejects an investigation that does not say what it found.
	ErrNoEvidence = errors.New(texts.GCNoEvidence)
	// ErrEvidenceClass rejects a refutation without one recognized class, or a class on another outcome.
	ErrEvidenceClass = fmt.Errorf(texts.GCEvidenceClassFmt, joinClasses())
)

func joinClasses() string {
	names := make([]string, len(evidenceClasses))
	for i, c := range evidenceClasses {
		names[i] = string(c)
	}
	return strings.Join(names, model.ListSeparator)
}

var errDuplicateInvestigation = errors.New(texts.GCDuplicateInvestigation)

func validateInvestigation(report Report, r Investigation) error {
	if strings.TrimSpace(r.Evidence) == model.Empty || r.Instance == model.Empty || r.At.IsZero() {
		return ErrNoEvidence
	}
	if !slices.Contains(investigationOutcomes, r.Outcome) {
		return errors.New(texts.GCInvalidInvestigationOutcome)
	}
	if (r.Outcome == InvestigationRefuted) != (r.Class != model.Empty) || (r.Class != model.Empty && !slices.Contains(evidenceClasses, r.Class)) {
		return ErrEvidenceClass
	}
	for _, f := range report.Findings {
		if f.ID == r.FindingID {
			return nil
		}
	}
	return ErrUnknownFinding
}

func checkPrior(prior []Investigation, r Investigation) error {
	for _, p := range prior {
		if p.FindingID != r.FindingID {
			continue
		}
		if p.Outcome == r.Outcome && p.Evidence == r.Evidence && p.Class == r.Class {
			return errDuplicateInvestigation
		}
		return errors.New(prompts.Default().MustRender(promptConflictingInvestigation, nil))
	}
	return nil
}

// AuthorizedFinding reports whether a confirmed investigation with evidence
// stands behind f and the finding itself is eligible for mutation; a finding
// of a demoted mandate class never is (PR-MNT-32). This is the gate between
// analysis and source edits.
func AuthorizedFinding(f Finding, rs []Investigation, demoted []MandateClass) bool {
	if !eligibleFinding(f, demoted) {
		return false
	}
	for _, r := range rs {
		if r.FindingID == f.ID && r.Outcome == InvestigationConfirmed && strings.TrimSpace(r.Evidence) != model.Empty {
			return true
		}
	}
	return false
}

func eligibleFinding(f Finding, demoted []MandateClass) bool {
	if f.ProposalOnly || f.Introduced || f.Exported || f.Mandate == MandateAnalyzerIntegrity || f.Status == StatusPending || slices.Contains(demoted, f.Mandate) {
		return false
	}
	return f.Tool != model.Empty && f.ToolVersion != model.Empty && f.Rule != model.Empty && f.Evidence != model.Empty
}

// ─── PR-MNT-32: demotion by reversion rate ──────────────────────────────────
//
// A mandate class that keeps having its consolidated work reverted (PR-MNT-31
// attributes those reversions back to the cycle and mandate class that made
// them) loses its authority to mutate on its own and drops to proposal-only.
// EvaluateMandateReversionRate decides it; the coordinator records it
// durably (Coordinator.Demote), so every later authorization reads it.

// MandateRateDecision is the reversion-rate evaluation for one mandate class
// over one range of registered work, kept alongside its raw inputs so the
// rate is never logged or acted on without the counts behind it (PR-MNT-32).
type MandateRateDecision struct {
	Mandate        MandateClass `json:"mandate_class"`
	Reversions     int64        `json:"reversions"`
	RegisteredWork int64        `json:"registered_work"`
	Rate           float64      `json:"rate"`
	Demoted        bool         `json:"demoted"`
}

// MandateReversionRateInput identifies what EvaluateMandateReversionRate
// measures: the class and session, plus the acting agent and work unit
// recorded on any containment effect, so the measurement reads exactly those
// facts.
type MandateReversionRateInput struct {
	Agent      string
	SessionID  string
	Mandate    MandateClass
	WorkUnitID string
}

// EvaluateMandateReversionRate counts distinct consolidated cycle/path pairs
// and their attributed re-edits from the journal. Reads, repeated edits and
// unrelated work cannot change the denominator. No registered work publishes no
// rate, preserving the last measured value on the bus.
func EvaluateMandateReversionRate(entries []vfs.JournalEntry, bus *obs.Bus, in MandateReversionRateInput) (MandateRateDecision, error) {
	reversions, registered := countMandateWork(entries, in)
	d := MandateRateDecision{Mandate: in.Mandate, Reversions: reversions, RegisteredWork: registered}
	if registered == 0 {
		return d, nil
	}
	p, err := LoadTriggerPolicy()
	if err != nil {
		return MandateRateDecision{}, err
	}
	threshold, minWork := p.Demotion.ReversionRate, p.Demotion.MinRegisteredWork
	d.Rate = float64(reversions) / float64(registered)
	signal := reeditSignalPrefix + string(in.Mandate)
	if err := obs.PublishProblemRateEvent(bus, in.Agent, signal, reversions, registered, d.Rate, in.WorkUnitID); err != nil {
		return d, err
	}
	if registered >= minWork && d.Rate > threshold {
		d.Demoted = true
		// The record carries every input the decision read, so replaying the
		// same events under the same policy reproduces it.
		cond := fmt.Sprintf(texts.GCMandateReversionRecordFmt,
			in.Mandate, d.Rate, reversions, registered, threshold, TriggerPolicyRef, minWork)
		if err := obs.PublishControlEffectEvent(bus, obs.ActionContain, in.Agent, mandateReversionPolicyRef, cond, in.WorkUnitID); err != nil {
			return d, err
		}
	}
	return d, nil
}

// countMandateWork returns how many distinct cycle/path pairs the mandate
// registered through a flush and how many of those were later re-edited.
func countMandateWork(entries []vfs.JournalEntry, in MandateReversionRateInput) (reversions, registered int64) {
	type subject struct{ cycle, path string }
	registeredWork, revertedWork := map[subject]bool{}, map[subject]bool{}
	for _, e := range entries {
		if e.SessionID != in.SessionID || e.Outcome != model.Empty || e.Path == model.Empty {
			continue
		}
		if e.Operation == vfs.OpFlush && e.CycleID != model.Empty && e.MandateClass == string(in.Mandate) {
			registeredWork[subject{e.CycleID, e.Path}] = true
		}
		if slices.Contains([]vfs.OperationType{vfs.OpCreate, vfs.OpPatch, vfs.OpDelete}, e.Operation) && e.ReeditOfCycleID != model.Empty && e.ReeditOfMandateClass == string(in.Mandate) {
			revertedWork[subject{e.ReeditOfCycleID, e.Path}] = true
		}
	}
	for key := range revertedWork {
		if registeredWork[key] {
			reversions++
		}
	}
	return reversions, int64(len(registeredWork))
}

// Actionable returns findings judged dead and not refuted: what the manual
// cycle still considers removable. It never authorizes an edit; that is
// AuthorizedFinding.
func Actionable(findings []Finding, rs []Investigation) []Finding {
	out := []Finding{}
	for _, f := range findings {
		if f.Status == StatusDead && !slices.ContainsFunc(rs, func(r Investigation) bool { return r.FindingID == f.ID && r.Outcome == InvestigationRefuted }) {
			out = append(out, f)
		}
	}
	return out
}

const (
	// investigationsFile lives in the private state directory beside the VFS store: like
	// verdicts and findings it never enters the content-free journal.
	investigationsFile = "gc-investigations.json"
	// investigationFileMode keeps persisted investigation evidence private.
	investigationFileMode os.FileMode = 0o600
)

// LoadInvestigations returns the investigations a manual cycle recorded. A
// missing file is an empty record, not an error.
func LoadInvestigations(state, cycleID string) ([]Investigation, error) {
	all, err := readInvestigations(state)
	return all[cycleID], err
}

// SaveInvestigations replaces the cycle's investigations. Callers serialize
// writers (the CLI holds the workspace lock); the rename keeps a crash from
// leaving a torn file.
func SaveInvestigations(state, cycleID string, rs []Investigation) error {
	all, err := readInvestigations(state)
	if err != nil {
		return err
	}
	all[cycleID] = rs
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	_, err = filemerge.WriteFileAtomic(filepath.Join(state, investigationsFile), data, investigationFileMode)
	return err
}

func readInvestigations(state string) (map[string][]Investigation, error) {
	all := map[string][]Investigation{}
	data, err := os.ReadFile(filepath.Join(state, investigationsFile))
	if errors.Is(err, os.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return all, err
	}
	return all, json.Unmarshal(data, &all)
}
