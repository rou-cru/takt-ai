package vfs

import (
	"fmt"
	"slices"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// PendingOrdinaryDeltas counts unresolved ordinary deltas across the
// workspace, not just the session or scope asking, so a maintenance barrier
// sees every write it must wait for.
func (f *FS) PendingOrdinaryDeltas() int {
	return len(f.PendingOrdinaryDeltaIdentities())
}

// PendingOrdinaryDeltaIdentities names the identity behind each unresolved
// ordinary delta PendingOrdinaryDeltas counts, so a stalled barrier can be
// explained instead of just measured.
func (f *FS) PendingOrdinaryDeltaIdentities() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []string
	for key, delta := range f.staged {
		id := f.bindings[key]
		if id.CycleID == model.Empty && len(delta.files) > 0 {
			out = append(out, fmt.Sprintf(texts.VFSPendingIdentityFmt, id.SessionID, id.WorkUnitID, key))
		}
	}
	slices.Sort(out)
	return out
}

// StagedView is the exact candidate given to an independent verifier.
type StagedView struct {
	Revision uint64             `json:"revision"`
	Hash     string             `json:"delta_hash"`
	Files    map[string]*string `json:"files"`
}

// InspectDelta returns a detached view of key's staged work, with nil
// contents marking deletions, so a verifier judges the exact candidate
// without a handle on the live delta.
func (f *FS) InspectDelta(key BindingKey) StagedView {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.viewLocked(key)
}

func (f *FS) viewLocked(key BindingKey) StagedView {
	out := StagedView{Revision: f.revisionOf(key), Hash: f.deltaHashLocked(key), Files: map[string]*string{}}
	if d := f.staged[key]; d != nil {
		for p, b := range d.files {
			if b == nil {
				out.Files[p] = nil
			} else {
				s := string(b)
				out.Files[p] = &s
			}
		}
	}
	return out
}

// CycleKeys returns the collector's author key and the verifier's current
// gate over it for cycle; the core bindings are their only record.
func (f *FS) CycleKeys(cycle string) (author, verifier BindingKey) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for key, b := range f.bindings {
		if b.CycleID == cycle && b.GateAuthorKey == model.Empty {
			author = key
		}
	}
	for key, b := range f.bindings {
		if author != model.Empty && b.CycleID == cycle && b.GateAuthorKey == author && !b.Superseded {
			verifier = key
		}
	}
	return author, verifier
}

// DropCycleStaging discards only bindings owned by the specified cycle.
// Consolidated content must separately pass DiscardCycle's divergence checks.
func (f *FS) DropCycleStaging(cycle string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	defer f.finishLocked(&err)
	var keys []BindingKey
	for k, id := range f.bindings {
		if id.CycleID == cycle {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		f.rollbackLocked(k)
		delete(f.bindings, k)
		delete(f.staged, k)
	}
	return nil
}

// JudgeDelta delivers and records the exact candidate under the same core
// mutex. GC verdicts cannot authorize a newer delta merely by inspecting it.
func (f *FS) JudgeDelta(gate, author BindingKey) (view StagedView, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bindings[gate]
	if !ok || b.GateAuthorKey != author || b.Superseded {
		return view, errNoBinding(gate)
	}
	view = f.viewLocked(author)
	f.recordJudgedLocked(gate, view.Revision, view.Hash, model.Empty)
	f.finishLocked(&err)
	return view, err
}
func (f *FS) VerifyJudgedDelta(gate, author BindingKey, callID string, pass bool, evidence string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bindings[gate]
	if !ok || b.GateAuthorKey != author {
		return errNoBinding(gate)
	}
	return f.verifyJudgedLocked(gate, author, callID, pass, evidence)
}
