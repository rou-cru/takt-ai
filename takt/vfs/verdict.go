// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package vfs

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// InvariantSet is what the verification gate judges a staged delta against, in
// the precedence PR-VFS-CSL-3 fixes: user goal and directives, the work unit's
// contract, then the framework's planning artifacts. An entry is a memory
// reference, which pins itself because entries are immutable, or a
// workspace-relative path pinned by its on-disk content.
type InvariantSet []string

// memoryInvariantPrefix marks an invariant that is a Takt memory entry, so
// the string is read as a memory ID rather than a workspace path.
const memoryInvariantPrefix = "takt_memory:"

// MemoryInvariant spells the invariant that names memory entry id; the one
// spelling is what invariantsVersionLocked and errForeignAuthor parse, so a
// reference cannot be written one way and read another.
func MemoryInvariant(id int64) string {
	return memoryInvariantPrefix + strconv.FormatInt(id, 10)
}

// invariantsVersionLocked is the set's version: it changes whenever a declared
// invariant is added, removed, reordered or, for a path, edited, which is what
// makes evidence stop governing under PR-VFS-CSL-7.
func (f *FS) invariantsVersionLocked(set InvariantSet) (string, error) {
	var pinned []string
	for _, invariant := range set {
		if strings.HasPrefix(invariant, memoryInvariantPrefix) {
			id, perr := strconv.ParseInt(strings.TrimPrefix(invariant, memoryInvariantPrefix), 10, 64)
			if perr != nil || id <= 0 {
				return model.Empty, fmt.Errorf(texts.VFSInvariantRefInvalidFmt, ErrIdentity, invariant)
			}
			pinned = append(pinned, MemoryInvariant(id))
			continue
		}
		base, err := f.physical(invariant)
		if err != nil {
			return model.Empty, fmt.Errorf(texts.VFSInvariantDocumentFmt, ErrIdentity, invariant, err)
		}
		pinned = append(pinned, invariant+keySeparator+hashOf(base.Content, base.Present))
	}
	return hashOf([]byte(strings.Join(pinned, model.Newline)), true), nil
}

// Verify attaches a verification gate to an exact revision and delta hash.
func (f *FS) Verify(verifier, author BindingKey, callID string, expected uint64, deltaHash string, pass bool, finding string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	return f.verifyLocked(verifier, author, callID, expected, deltaHash, pass, finding)
}

// verifyLocked attaches the verdict of gate verifier over author at the stated
// revision and delta hash, bound to the identity of the work it evaluates.
func (f *FS) verifyLocked(verifier, author BindingKey, callID string, expected uint64, deltaHash string, pass bool, finding string) (err error) {
	start := len(f.journal)
	defer func() {
		f.denyUnjournaledLocked(start, err, verifier, OpVerdict)
		// The verdict is about the author's staged work: it carries that revision.
		f.correlateLocked(start, verifier, author, callID)
		f.finishLocked(&err)
	}()
	v, a, err := f.admitVerifierLocked(verifier, author, callID)
	if err != nil {
		return err
	}
	d := f.staged[author]
	if err = validVerdict(d, expected, f.deltaHashLocked(author), deltaHash, pass, finding); err != nil {
		return err
	}
	// The verdict names the invariant set it was judged against and the version
	// of that set as the sources read now, not as they read at bind time
	// (PR-VFS-CSL-7).
	version, err := f.invariantsVersionLocked(a.Invariants)
	if err != nil {
		return err
	}
	// The call is spent only by a verdict that lands: a refused one may be
	// attached again under the same call once its cause is gone.
	if err = f.consumeCallLocked(v.SessionID, callID); err != nil {
		return err
	}
	if d.verdicts == nil {
		d.verdicts = make(map[AgentID]*VerificationVerdict)
	}
	// One verdict per judge: its latest replaces its earlier one, whichever
	// delegation of it attached that.
	d.verdicts[v.AgentID] = &VerificationVerdict{Pass: pass, Finding: finding, VerifierID: v.AgentID, VerifierRole: v.Role, Revision: expected, DeltaHash: deltaHash, Invariants: a.Invariants, InvariantsHash: version, WorkUnitID: a.WorkUnitID, AttemptID: a.AttemptID}
	// Findings may contain sensitive source excerpts: retain in private state,
	// never export them in the content-free journal.
	outcome := outcomeRejected
	if pass {
		outcome = outcomePassed
	}
	f.appendJournalLocked(JournalEntry{Key: verifier, Operation: OpVerdict, Outcome: outcome, AfterHash: deltaHash})
	// A failing ordinary gate retains the delta for correction. A GC gate's
	// coordinator owns the full-cycle discard after this verdict is recorded.
	return nil
}

// validVerdict refuses a verdict that does not describe the author's staged
// work as it is now, naming the call that attaches a valid one.
func validVerdict(d *agentDelta, expected uint64, actualHash, deltaHash string, pass bool, finding string) error {
	switch {
	case d == nil:
		return fmt.Errorf(texts.VFSVerdictNothingStagedFmt, ErrInvalidVerdict)
	case d.revision != expected:
		return fmt.Errorf(texts.VFSVerdictRevisionFmt, ErrInvalidVerdict, expected, d.revision, d.revision)
	case actualHash != deltaHash:
		return fmt.Errorf(texts.VFSVerdictHashFmt, ErrInvalidVerdict)
	case !pass && strings.TrimSpace(finding) == model.Empty:
		return fmt.Errorf(texts.VFSVerdictNoFindingFmt, ErrInvalidVerdict)
	}
	return nil
}

// admitVerifierLocked resolves both bindings: the verifier must be the current
// gate entitled to judge the author, and never the author itself. The caller
// spends callID once the verdict is valid.
func (f *FS) admitVerifierLocked(verifier, author BindingKey, callID string) (v, a Identity, err error) {
	v, vok := f.bindings[verifier]
	a, aok := f.bindings[author]
	if !vok || !aok || callID == model.Empty {
		return v, a, fmt.Errorf(texts.VFSVerdictIncompleteFmt, ErrIdentity)
	}
	// The grant decides first: a caller without verify is told so, whatever
	// binding it names.
	if err = RequireVFSCapability(v.Specialist, model.VFSCapabilityVerify); err != nil {
		return v, a, err
	}
	if !v.verifies(author, a) {
		return v, a, fmt.Errorf(texts.VFSVerifierNotAssignedFmt, ErrIdentity, verifier, author)
	}
	if v.Superseded {
		return v, a, fmt.Errorf(texts.VFSGateReplacedFmt, ErrIdentity, v.AgentID, verifier, author)
	}
	if v.AgentID == a.AgentID {
		return v, a, ErrSelfVerification
	}
	return v, a, nil
}

// verdictDescribesLocked reports whether v was attached to the work key's
// binding holds now: the same work unit, attempt and revision. A verdict on
// another attempt stays retained and inspectable but neither passes nor
// refuses.
func (f *FS) verdictDescribesLocked(key BindingKey, v *VerificationVerdict) bool {
	binding, ok := f.bindings[key]
	d := f.staged[key]
	return ok && d != nil && v.WorkUnitID == binding.WorkUnitID && v.AttemptID == binding.AttemptID && v.Revision == d.revision
}

// currentVerdictsLocked returns key's verdicts that still describe its staged
// work: the same delta, invariant set, unit, attempt and revision as when
// judged. A verdict whose invariants can no longer be read cannot be shown
// current.
func (f *FS) currentVerdictsLocked(key BindingKey) []VerdictSummary {
	d := f.staged[key]
	if d == nil {
		return nil
	}
	hash := f.deltaHashLocked(key)
	var current []VerdictSummary
	for _, verifier := range slices.Sorted(maps.Keys(d.verdicts)) {
		v := d.verdicts[verifier]
		if v.DeltaHash != hash {
			continue
		}
		if version, err := f.invariantsVersionLocked(v.Invariants); err != nil || version != v.InvariantsHash {
			continue
		}
		if !f.verdictDescribesLocked(key, v) {
			continue
		}
		current = append(current, VerdictSummary{VerifierKey: verifier, Pass: v.Pass, Finding: v.Finding})
	}
	return current
}

// consolidationAcceptedLocked lets ordinary work through unless a current
// verdict failed and the user has not accepted consolidating it anyway.
func (f *FS) consolidationAcceptedLocked(key BindingKey, acceptFailing bool) error {
	if acceptFailing {
		return nil
	}
	return f.failingVerdictsLocked(key)
}

// failingVerdictsLocked refuses with every current failing finding, so the
// orchestrator and the user see each judge's report.
func (f *FS) failingVerdictsLocked(key BindingKey) error {
	var findings []string
	for _, v := range f.currentVerdictsLocked(key) {
		if !v.Pass {
			findings = append(findings, fmt.Sprintf(texts.LabelDetailFmt, v.VerifierKey, v.Finding))
		}
	}
	if len(findings) == 0 {
		return nil
	}
	return fmt.Errorf(texts.ErrorDetailFmt, ErrFailingVerdict, strings.Join(findings, texts.ProblemListSep))
}
