package vfs

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// missingClaimError preserves the rendered refusal message while letting callers
// match both ErrMissingClaim and any wrapped sentinel via errors.Is.
type missingClaimError struct{ err error }

func (e missingClaimError) Error() string   { return e.err.Error() }
func (e missingClaimError) Unwrap() []error { return []error{e.err, ErrMissingClaim} }

// currentCallerLocked resolves identity from the execution linkage. An absent
// link can inspect unbound context, but can never adopt, read or mutate a key.
func (f *FS) currentCallerLocked(c Caller, required bool) (Caller, error) {
	if c.Agent == OrchestratorInstance && c.HostSession == c.SessionID {
		return c, nil
	}
	p, err := history.ReadProjection(f.stateDir)
	if err != nil {
		return c, err
	}
	d, ok := p.ExecutionForChild(c.HostSession, string(c.Agent))
	if !ok || d.Terminated {
		c.AttemptID = model.Empty
		if required {
			return c, errUnadmitted(c.WorkUnitID)
		}
		c.WorkUnitID = model.Empty
		return c, nil
	}
	if !c.matchesExecution(d) {
		return c, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptCallerDelegationMismatch, map[string]string{
			prompts.VarRoot:     d.Root,
			prompts.VarUnit:     d.Unit,
			prompts.VarDispatch: d.Dispatch,
		}))
	}
	if d.Cycle == model.Empty {
		if err := requireLaunchAdmitted(p, d); err != nil {
			return c, err
		}
	}
	c.WorkUnitID, c.AttemptID, c.Dispatch = d.Unit, d.Attempt, d.Dispatch
	return c, nil
}

// matchesExecution reports whether every identity field the caller names agrees
// with the execution linkage.
func (c Caller) matchesExecution(d history.Execution) bool {
	return (c.Dispatch == model.Empty || c.Dispatch == d.Dispatch) && (c.AttemptID == model.Empty || c.AttemptID == d.Attempt) &&
		c.SessionID == d.Root && (c.WorkUnitID == model.Empty || c.WorkUnitID == d.Unit)
}

// requireLaunchAdmitted refuses a cycle-less execution whose launch preparation
// is incomplete or whose unit the history has not admitted as the in-flight
// attempt of this dispatch.
func requireLaunchAdmitted(p history.Projection, d history.Execution) error {
	if !d.Ready {
		return errors.New(prompts.Default().MustRender(promptLaunchPreparationIncomplete, map[string]string{
			prompts.VarDispatch: d.Dispatch,
		}))
	}
	u, _ := p.Unit(d.Root, d.Unit)
	if u.State != history.StateInFlight || u.AttemptID != d.Attempt || u.Dispatch != d.Dispatch || u.Agent != d.Agent {
		return errUnadmitted(d.Unit)
	}
	return nil
}

// PrepareDelegation issues every gate of one delegation as a single core
// mutation, so a failure restores all bindings, superseded gates included,
// and leaves no gate for an attempt that never started. The caller holds the
// same workspace lock as the admission/history writer.
func (f *FS) PrepareDelegation(identity Identity, authors []BindingKey, needsClaim bool, admit func() (string, error)) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	var invariantsHash string
	if needsClaim {
		if _, err = f.pendingClaimLocked(identity, false); err != nil {
			return err
		}
		if invariantsHash, err = f.invariantsVersionLocked(identity.Invariants); err != nil {
			return err
		}
	}
	prepared, err := f.prepareDelegatedAuthorsLocked(identity, authors)
	if err != nil {
		return err
	}
	if admit != nil {
		// The workspace lock stays held. The callback may unwind core GC
		// state on this same handle before history issues the attempt.
		f.mu.Unlock()
		identity.AttemptID, err = admit()
		f.mu.Lock()
		if err != nil {
			return err
		}
		if err = f.revalidateDelegatedAuthorsLocked(prepared); err != nil {
			return err
		}
	}
	if needsClaim {
		// A claim holds no inputs of its own: the attempt pins the ones its
		// launch read from the history, as every binding does.
		key, claimErr := f.pendingClaimLocked(identity, true)
		if claimErr != nil {
			return claimErr
		}
		held := f.bindings[key]
		held.Invariants, held.InvariantsHash = identity.Invariants, invariantsHash
		f.bindings[key] = held
	}
	f.replaceAttemptGatesLocked(identity, authors, prepared)
	f.finishLocked(&err)
	return err
}

// pendingClaimLocked finds the claim reserved for identity's unit and agent
// that its launch adopts. Without one, the claim that agent held for the unit
// in an earlier, settled attempt and still holds is it: a retry or
// continuation keeps its scope and staged work (PR-VFS-STG-8), and repend
// reserves it for adoption.
func (f *FS) pendingClaimLocked(identity Identity, repend bool) (BindingKey, error) {
	var retained []BindingKey
	for key, b := range f.bindings {
		if b.GateAuthorKey != model.Empty || b.SessionID != identity.SessionID || b.WorkUnitID != identity.WorkUnitID || b.AgentID != identity.AgentID {
			continue
		}
		if b.Prelaunch {
			return key, nil
		}
		// A released claim keeps its binding but holds nothing to continue.
		if f.stagedLocked(key) || len(f.scopeLocked(key)) > 0 {
			retained = append(retained, key)
		}
	}
	if len(retained) > 1 {
		// Two settled claims of one unit and agent, after part of its work was
		// handed over within the unit: only the orchestrator knows which the
		// retry continues.
		keys := make([]string, len(retained))
		for i, key := range retained {
			keys[i] = string(key)
		}
		slices.Sort(keys)
		return model.Empty, missingClaimError{err: fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptLaunchAmbiguousRetainedClaim, map[string]string{
			prompts.VarUnit:  identity.WorkUnitID,
			prompts.VarAgent: string(identity.AgentID),
			prompts.VarKeys:  strings.Join(keys, model.ListSeparator),
		}))}
	}
	if len(retained) == 1 {
		retained := retained[0]
		// Retaking the claim makes it live again, so it keeps the read/write
		// mutex a new assignment keeps: its reads against writers in flight,
		// its paths against readers in flight.
		held := f.bindings[retained]
		if err := f.admitReadsLocked(held); err != nil {
			return model.Empty, err
		}
		if err := f.guardReadersLocked(held, f.scopeLocked(retained)); err != nil {
			return model.Empty, err
		}
		if repend {
			held.AttemptID, held.HostSession, held.Prelaunch = model.Empty, model.Empty, true
			f.bindings[retained] = held
		}
		return retained, nil
	}
	return model.Empty, missingClaimError{err: fmt.Errorf(texts.ErrorDetailFmt, ErrScopeDenied, prompts.Default().MustRender(promptLaunchNoPendingClaim, map[string]string{
		prompts.VarRoot:  identity.SessionID,
		prompts.VarUnit:  identity.WorkUnitID,
		prompts.VarAgent: string(identity.AgentID),
	}))}
}

func (f *FS) prepareDelegatedAuthorsLocked(identity Identity, authors []BindingKey) (map[BindingKey]Identity, error) {
	prepared := make(map[BindingKey]Identity)
	if authors == nil {
		return prepared, nil
	}
	if len(authors) == 0 {
		return nil, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptVerifierAuthorKeysEmpty, nil))
	}
	if err := RequireVFSCapability(identity.Specialist, model.VFSCapabilityVerify); err != nil {
		return nil, err
	}
	seen := map[BindingKey]bool{}
	for _, key := range authors {
		if strings.TrimSpace(string(key)) == model.Empty || seen[key] {
			return nil, fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptVerifierAuthorKeysInvalid, nil))
		}
		seen[key] = true
		judge := identity
		if len(judge.Invariants) == 0 {
			judge.Invariants = f.bindings[key].Invariants
		}
		var err error
		judge, err = f.bindableIdentity(judge, nil)
		if err != nil {
			return nil, err
		}
		if err = f.validateDelegatedAuthorLocked(judge, key); err != nil {
			if errors.Is(err, errVerifierInvariants) {
				return nil, fmt.Errorf(texts.VFSWrapGuidanceFmt, err, prompts.Default().MustRender(promptVerifierInvariantsMismatch, nil))
			}
			return nil, fmt.Errorf(texts.VFSWrapGuidanceFmt, err, prompts.Default().MustRender(promptVerifierAuthorContinue, map[string]string{
				prompts.VarKey:  string(key),
				prompts.VarRoot: identity.SessionID,
			}))
		}
		prepared[key] = judge
	}
	return prepared, nil
}

// revalidateDelegatedAuthorsLocked checks every author again after admission,
// because admission may have unwound a cycle's bindings; a gate is only
// issued for a claim that still stands.
func (f *FS) revalidateDelegatedAuthorsLocked(prepared map[BindingKey]Identity) error {
	for key, judge := range prepared {
		if err := f.validateDelegatedAuthorLocked(judge, key); err != nil {
			return err
		}
	}
	return nil
}

func (f *FS) replaceAttemptGatesLocked(identity Identity, authors []BindingKey, prepared map[BindingKey]Identity) {
	// A replay after an interrupted preparation may declare a different set.
	// The core owns that set: never leave surplus gates from the same attempt.
	for key, b := range f.bindings {
		if b.Prelaunch && b.GateAuthorKey != model.Empty && b.SessionID == identity.SessionID && b.WorkUnitID == identity.WorkUnitID && b.AttemptID == identity.AttemptID && b.AgentID == identity.AgentID {
			if _, wanted := prepared[b.GateAuthorKey]; !wanted {
				delete(f.bindings, key)
				delete(f.staged, key)
			}
		}
	}
	for _, key := range authors {
		judge := prepared[key]
		judge.AttemptID = identity.AttemptID
		judge.GateAuthorKey = key
		judge.Prelaunch, judge.HostSession = true, model.Empty
		f.issueVerifierLocked(judge, key)
	}
}

// CancelPreparedDelegation releases only reservations and shell preparations
// issued for this attempt. Clean implementation claims remain reusable; no
// staged work is discarded.
func (f *FS) CancelPreparedDelegation(root, unit, attempt string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	for key, b := range f.bindings {
		if b.SessionID == root && b.WorkUnitID == unit && b.AttemptID == attempt && b.Prelaunch && b.GateAuthorKey != model.Empty {
			delete(f.bindings, key)
			delete(f.staged, key)
		}
	}
	// ponytail: unit-less orchestrator shells are released by the host when its
	// session ends; a host crash leaves those few until the workspace is reset.
	for index, call := range f.shellCalls {
		if call.Inspection == nil && call.Caller.SessionID == root && call.Caller.WorkUnitID == unit && call.Caller.AttemptID == attempt {
			delete(f.shellCalls, index)
		}
	}
	f.finishLocked(&err)
	return err
}

// validateDelegatedAuthorLocked checks a delegated gate's author: a
// maintenance collector is judged only by its own cycle's verifier.
func (f *FS) validateDelegatedAuthorLocked(judge Identity, key BindingKey) error {
	if f.bindings[key].CycleID != model.Empty {
		return fmt.Errorf(texts.ErrorDetailFmt, ErrIdentity, prompts.Default().MustRender(promptVerifierGCCycleAuthor, map[string]string{
			prompts.VarKey: string(key),
		}))
	}
	return f.validateVerifierAuthorLocked(judge, key)
}

// StateDirectory locates the shared execution history for the locked handle.
func (f *FS) StateDirectory() string { return f.stateDir }
