package gc_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/gc"
)

var (
	invPlan   = gc.Plan{Request: gc.Request{SessionID: "s", CycleID: "c1", Mandate: gc.MandateDeadCode}}
	invReport = gc.Report{Findings: []gc.Finding{
		{ID: "dead-code:a.go#Used"},
		{ID: "dead-code:a.go#Gone"},
	}}
	invAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
)

func investigation(id string, outcome gc.InvestigationOutcome) gc.Investigation {
	return gc.Investigation{FindingID: id, Outcome: outcome, Evidence: "traced the call site", Instance: "verifier-1", At: invAt}
}

func TestInvestigateRecordsAgainstPlanCycle(t *testing.T) {
	r := investigation("dead-code:a.go#Used", "confirmed")
	r.CycleID, r.SessionID = "other", "other"
	got, err := gc.Investigate(invPlan, invReport, nil, r)
	if err != nil || len(got) != 1 {
		t.Fatalf("Investigate() = %v, %v", got, err)
	}
	if got[0].CycleID != "c1" || got[0].SessionID != "s" {
		t.Errorf("Investigate() stamped record = %+v, want cycle/session from the plan", got[0])
	}
}

func TestInvestigateRejectsWithoutEvidence(t *testing.T) {
	for name, mutate := range map[string]func(*gc.Investigation){
		"no evidence text": func(r *gc.Investigation) { r.Evidence = "   " },
		"no instance":      func(r *gc.Investigation) { r.Instance = "" },
		"no timestamp":     func(r *gc.Investigation) { r.At = time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			r := investigation("dead-code:a.go#Used", "confirmed")
			mutate(&r)
			if _, err := gc.Investigate(invPlan, invReport, nil, r); !errors.Is(err, gc.ErrNoEvidence) {
				t.Errorf("Investigate() error = %v, want ErrNoEvidence", err)
			}
		})
	}
}

func TestInvestigateRejectsInvalidOutcome(t *testing.T) {
	r := investigation("dead-code:a.go#Used", "maybe")
	if _, err := gc.Investigate(invPlan, invReport, nil, r); err == nil {
		t.Fatal("Investigate() with an invalid outcome error = nil, want an error")
	}
}

func TestInvestigateRejectsUnknownFinding(t *testing.T) {
	r := investigation("dead-code:a.go#Typo", "confirmed")
	if _, err := gc.Investigate(invPlan, invReport, nil, r); !errors.Is(err, gc.ErrUnknownFinding) {
		t.Fatalf("Investigate() error = %v, want ErrUnknownFinding", err)
	}
}

func TestInvestigateDuplicateIsIdempotent(t *testing.T) {
	first, err := gc.Investigate(invPlan, invReport, nil, investigation("dead-code:a.go#Used", "confirmed"))
	if err != nil {
		t.Fatalf("Investigate() error = %v", err)
	}
	second, err := gc.Investigate(invPlan, invReport, first, investigation("dead-code:a.go#Used", "confirmed"))
	if err != nil || len(second) != 1 || second[0] != first[0] {
		t.Fatalf("Investigate() duplicate = %+v, %v, want the same single record", second, err)
	}
}

func TestInvestigateConflictingEvidenceErrors(t *testing.T) {
	first, err := gc.Investigate(invPlan, invReport, nil, investigation("dead-code:a.go#Used", "confirmed"))
	if err != nil {
		t.Fatalf("Investigate() error = %v", err)
	}
	conflicting := investigation("dead-code:a.go#Used", "refuted")
	conflicting.Class = gc.EvidenceReflection
	if _, err := gc.Investigate(invPlan, invReport, first, conflicting); err == nil {
		t.Fatal("Investigate() with conflicting evidence for the same finding error = nil, want an error")
	}
}

func TestAuthorizedFinding(t *testing.T) {
	base := gc.Finding{ID: "f1", Tool: "deadcode", ToolVersion: "1.0", Rule: "unreachable", Evidence: "e"}
	confirmed := []gc.Investigation{{FindingID: "f1", Outcome: "confirmed", Evidence: "traced"}}

	if !gc.AuthorizedFinding(base, confirmed, nil) {
		t.Error("AuthorizedFinding() with a confirmed investigation and evidence = false, want true")
	}
	if gc.AuthorizedFinding(base, nil, nil) {
		t.Error("AuthorizedFinding() with no investigations = true, want false")
	}

	proposalOnly := base
	proposalOnly.ProposalOnly = true
	if gc.AuthorizedFinding(proposalOnly, confirmed, nil) {
		t.Error("AuthorizedFinding() on a proposal-only finding = true, want false")
	}

	introduced := base
	introduced.Introduced = true
	if gc.AuthorizedFinding(introduced, confirmed, nil) {
		t.Error("AuthorizedFinding() on an introduced finding = true, want false")
	}

	exported := base
	exported.Exported = true
	if gc.AuthorizedFinding(exported, confirmed, nil) {
		t.Error("AuthorizedFinding() on an exported finding = true, want false")
	}

	integrityMandate := base
	integrityMandate.Mandate = gc.MandateAnalyzerIntegrity
	if gc.AuthorizedFinding(integrityMandate, confirmed, nil) {
		t.Error("AuthorizedFinding() on an analyzer-integrity finding = true, want false")
	}

	pending := base
	pending.Status = gc.StatusPending
	if gc.AuthorizedFinding(pending, confirmed, nil) {
		t.Error("AuthorizedFinding() on a pending finding = true, want false")
	}

	missingMetadata := gc.Finding{ID: "f1"}
	if gc.AuthorizedFinding(missingMetadata, confirmed, nil) {
		t.Error("AuthorizedFinding() on a finding missing tool/rule/evidence metadata = true, want false")
	}
	if gc.AuthorizedFinding(base, confirmed, []gc.MandateClass{base.Mandate}) {
		t.Error("AuthorizedFinding() on a demoted mandate's finding = true, want false (PR-MNT-32)")
	}
}

// TestAuthorizedFindingRefusesDemotedMandateAfterReload checks that a demotion
// the coordinator persisted still refuses a confirmed finding in a later
// process, and only for that mandate class.
func TestAuthorizedFindingRefusesDemotedMandateAfterReload(t *testing.T) {
	var c gc.Coordinator
	c.Demote(gc.MandateDuplication)
	data, err := json.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded gc.Coordinator
	if err := json.Unmarshal(data, &reloaded); err != nil {
		t.Fatal(err)
	}
	finding := func(id string, mandate gc.MandateClass) gc.Finding {
		return gc.Finding{ID: id, Mandate: mandate, Tool: "vet", ToolVersion: "1", Rule: "r1", Evidence: "e1"}
	}
	proof := []gc.Investigation{investigation("dup", "confirmed"), investigation("cx", "confirmed")}
	if gc.AuthorizedFinding(finding("dup", gc.MandateDuplication), proof, reloaded.Demoted) {
		t.Error("a demoted mandate class stayed authorized after a reload")
	}
	if !gc.AuthorizedFinding(finding("cx", gc.MandateComplexity), proof, reloaded.Demoted) {
		t.Error("demotion leaked to another mandate class")
	}
}

func refutation(id string) gc.Investigation {
	r := investigation(id, "refuted")
	r.Class = gc.EvidenceValueReference
	return r
}

func TestInvestigateRefusesTheSameRefutationUnderAnotherClass(t *testing.T) {
	first, err := gc.Investigate(invPlan, invReport, nil, refutation("dead-code:a.go#Used"))
	if err != nil {
		t.Fatalf("Investigate() error = %v", err)
	}
	reclassified := refutation("dead-code:a.go#Used")
	reclassified.Class = gc.EvidenceReflection
	if _, err := gc.Investigate(invPlan, invReport, first, reclassified); err == nil {
		t.Fatal("Investigate() with the same evidence under another class error = nil, want a conflicting investigation")
	}
}

func TestInvestigateRefutationNeedsOneRecognizedClass(t *testing.T) {
	for name, mutate := range map[string]func(*gc.Investigation){
		"refutation without class":  func(r *gc.Investigation) { r.Class = "" },
		"refutation unknown class":  func(r *gc.Investigation) { r.Class = "hunch" },
		"confirmation with a class": func(r *gc.Investigation) { r.Outcome = "confirmed" },
	} {
		t.Run(name, func(t *testing.T) {
			r := refutation("dead-code:a.go#Used")
			mutate(&r)
			if _, err := gc.Investigate(invPlan, invReport, nil, r); !errors.Is(err, gc.ErrEvidenceClass) {
				t.Errorf("Investigate() error = %v, want ErrEvidenceClass", err)
			}
		})
	}
}

func TestActionableDropsOnlyRefutedFindings(t *testing.T) {
	findings := []gc.Finding{
		{ID: "dead-code:a.go#Used", Status: gc.StatusDead},
		{ID: "dead-code:a.go#Gone", Status: gc.StatusDead},
		{ID: "dead-code:b.go#New", Status: gc.StatusPending},
	}
	rs := []gc.Investigation{refutation("dead-code:a.go#Used"), investigation("dead-code:a.go#Gone", "confirmed")}
	got := gc.Actionable(findings, rs)
	if len(got) != 1 || got[0].ID != "dead-code:a.go#Gone" {
		t.Fatalf("Actionable() = %+v, want only the dead finding without a refutation", got)
	}
}

func TestInvestigationsPersistPerCycleInPrivateState(t *testing.T) {
	state := t.TempDir()
	if rs, err := gc.LoadInvestigations(state, "c1"); err != nil || len(rs) != 0 {
		t.Fatalf("LoadInvestigations(fresh) = %v, %v; want none", rs, err)
	}
	rs, err := gc.Investigate(invPlan, invReport, nil, refutation("dead-code:a.go#Used"))
	if err != nil {
		t.Fatal(err)
	}
	if err = gc.SaveInvestigations(state, "c1", rs); err != nil {
		t.Fatal(err)
	}
	if err = gc.SaveInvestigations(state, "c2", nil); err != nil {
		t.Fatal(err)
	}
	got, err := gc.LoadInvestigations(state, "c1")
	if err != nil || len(got) != 1 || got[0] != rs[0] {
		t.Fatalf("LoadInvestigations(c1) = %+v, %v; want the saved record", got, err)
	}
	if other, _ := gc.LoadInvestigations(state, "c2"); len(other) != 0 {
		t.Fatalf("cycle c2 sees %v", other)
	}
	info, err := os.Stat(filepath.Join(state, "gc-investigations.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("store file: %v, %v; want mode 0600", info, err)
	}
}

func TestInvestigationStoreFailuresAreNotEmptySuccess(t *testing.T) {
	corrupt := t.TempDir()
	if err := os.WriteFile(filepath.Join(corrupt, "gc-investigations.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := gc.LoadInvestigations(corrupt, "c1"); err == nil {
		t.Error("LoadInvestigations(corrupt) error = nil")
	}
	if err := gc.SaveInvestigations(corrupt, "c1", nil); err == nil {
		t.Error("SaveInvestigations over a corrupt store error = nil, want it refused rather than overwritten")
	}
	notDir := filepath.Join(t.TempDir(), "state-is-a-file")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := gc.SaveInvestigations(notDir, "c1", nil); err == nil {
		t.Error("SaveInvestigations where the state path is a file error = nil")
	}
}
