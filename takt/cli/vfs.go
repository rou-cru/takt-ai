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

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/session"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// Flag sets and flags of the vfs commands.
const (
	vfsFlagSetPrefix    = model.IPCCommandVFS + model.Space
	vfsExecFlagSet      = vfsFlagSetPrefix + model.IPCVFSExec
	vfsFlagRestore      = "restore"
	vfsUsageAlternation = "|"
)

// Answer of a completed explicit recovery.
const (
	vfsRecoveryKey      = "recovery"
	vfsRecoveryComplete = "complete"
)

// Refusal guidance the vfs command renders from the prompts registry.
const (
	vfsPromptClaimMutationOrchestratorOnly = "refusal.vfs.claim_mutation_orchestrator_only"
	vfsPromptGCCycleOnOrdinaryTransport    = "refusal.vfs.gc_cycle_on_ordinary_transport"
	vfsPromptRepairApprovalObsolete        = "refusal.vfs.repair_approval_obsolete"
	vfsPromptRepairRequiresOrchestrator    = "refusal.vfs.repair_requires_orchestrator"
)

// runVFS exposes offline evidence, confined shell execution, recovery, and mutation IPC.
func runVFS(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usageVFS)
	}
	if args[0] == model.IPCVFSExec {
		return runVFSExec(args[1:], stdin, stdout, stderr)
	}
	if args[0] == model.IPCVFSJournal || args[0] == model.IPCVFSHistory || args[0] == model.IPCVFSRecover {
		return runVFSOffline(args, stdout, stderr)
	}
	return runVFSOperation(args, stdin, stdout, stderr)
}

func runVFSExec(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet(vfsExecFlagSet, flag.ContinueOnError)
	flags.SetOutput(stderr)
	spec := flags.String(model.IPCFlagSpec, model.Empty, texts.VFSSpecFlagUsage)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *spec == model.Empty {
		return errors.New(texts.VFSExecSpecRequired)
	}
	ctx, cancel := interruptContext()
	defer cancel()
	status, err := vfs.ExecShell(ctx, *spec, stdin, stdout, stderr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		if status == 0 {
			status = vfs.ShellNotAdmitted
		}
		return exitCode(status)
	}
	if status != 0 {
		return exitCode(status)
	}
	return nil
}

// vfsCommands lists every request-driven vfs command.
var vfsCommands = []action{model.IPCVFSClaims, model.IPCVFSAssign, model.IPCVFSRelease, model.IPCVFSBind, model.IPCVFSAdoptGates, model.IPCVFSOp, model.IPCVFSVerify, model.IPCVFSConsolidate, model.IPCVFSDiscard,
	model.IPCVFSShellPrepare, model.IPCVFSShellComplete, model.IPCVFSShellContinue, model.IPCVFSShellRelease, model.IPCVFSPathGuard, model.IPCVFSInspectionStart, model.IPCVFSInspectionEnd, model.IPCVFSInspections}

// usageVFS lists valid vfs commands so callers can recover after a mistake.
var usageVFS = texts.VFSUsagePrefix + joinActions(vfsCommands) + texts.VFSUsageSuffix

// joinActions lists actions the way a usage line shows them.
func joinActions(list []action) string {
	names := make([]string, len(list))
	for i, a := range list {
		names[i] = string(a)
	}
	return strings.Join(names, vfsUsageAlternation)
}

const defaultVFSPageSize = 100

// vfsOffline is a validated offline invocation: journal, history or recover.
type vfsOffline struct {
	command, workspace, state, sessionID, unitID string
	after, limit                                 int
	restore                                      bool
}

// parseVFSOffline reads and validates the flags of an offline command.
func parseVFSOffline(args []string, stderr io.Writer) (vfsOffline, error) {
	o := vfsOffline{command: args[0]}
	flags := flag.NewFlagSet(vfsFlagSetPrefix+o.command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&o.workspace, model.FlagWorkspace, model.Empty, texts.FlagWorkspaceStoreUsage)
	flags.StringVar(&o.state, model.IPCFlagState, model.Empty, stateFlagUsage)
	flags.StringVar(&o.sessionID, model.IPCFlagSession, model.Empty, texts.VFSSessionFlagUsage)
	flags.StringVar(&o.unitID, model.IPCFlagUnit, model.Empty, texts.VFSUnitFlagUsage)
	flags.IntVar(&o.after, model.IPCFlagAfter, -1, texts.VFSAfterFlagUsage)
	flags.IntVar(&o.limit, model.IPCFlagLimit, defaultVFSPageSize, fmt.Sprintf(texts.VFSLimitFlagUsageFmt, vfs.MaxJournalPageSize))
	flags.BoolVar(&o.restore, vfsFlagRestore, false, texts.VFSRestoreFlagUsage)
	if err := flags.Parse(args[1:]); err != nil {
		return o, err
	}
	if err := validateVFSOffline(o, flags.NArg()); err != nil {
		return o, err
	}
	o.unitID = history.NormalizeUnitName(o.unitID)
	state, err := resolveStateDir(o.workspace, o.state)
	o.state = state
	return o, err
}

func validateVFSOffline(o vfsOffline, positional int) error {
	if positional != 0 || o.workspace == model.Empty {
		return errors.New(texts.VFSWorkspaceRequired)
	}
	if o.after < -1 || o.limit < 1 || o.limit > vfs.MaxJournalPageSize {
		return fmt.Errorf(texts.VFSOfflinePagingFmt, vfs.MaxJournalPageSize)
	}
	return validateVFSRecoveryFlags(o.command, o.restore)
}

func validateVFSRecoveryFlags(command string, restore bool) error {
	if command == model.IPCVFSRecover && !restore {
		return errors.New(texts.VFSRecoverNeedsRestore)
	}
	if command != model.IPCVFSRecover && restore {
		return errors.New(texts.VFSRestoreOnlyRecover)
	}
	return nil
}

// runVFSOffline serves read-only journal and history pagination, which never
// open the workspace lock, and explicit recovery.
func runVFSOffline(args []string, stdout, stderr io.Writer) (err error) {
	o, err := parseVFSOffline(args, stderr)
	if err != nil {
		return err
	}
	// Offline inspection must not initialize a new empty store on a typo.
	if _, err := os.Stat(filepath.Join(o.state, vfs.StateDBFile)); err != nil {
		return fmt.Errorf(texts.VFSStoreRequiredFmt, err)
	}
	enc := json.NewEncoder(stdout)
	switch o.command {
	case model.IPCVFSJournal:
		page, err := vfs.ReadJournal(o.state, o.sessionID, o.unitID, o.after, o.limit)
		if err != nil {
			return err
		}
		return enc.Encode(page)
	case model.IPCVFSHistory:
		page, err := history.ReadPage(o.state, o.sessionID, o.unitID, o.after, o.limit)
		if err != nil {
			return err
		}
		return enc.Encode(page)
	}
	fs, err := vfs.Open(o.workspace, o.state)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, fs.Close()) }()
	if err = fs.Recover(); err != nil {
		return err
	}
	return enc.Encode(map[string]string{vfsRecoveryKey: vfsRecoveryComplete})
}

type laneTermination struct {
	Cycle string     `json:"cycle"`
	Lanes []laneStop `json:"lanes"`
}

// refusal answers any command that declines: ok is false and error says why.
// The other fields carry what a given refusal names: its code, the repair
// pending, the lanes a GC abort waits on, the claim collision, and, for a
// failing-verdict refusal, the staged state it refused.
type refusal struct {
	OK        bool                `json:"ok"`
	Error     string              `json:"error"`
	ErrorCode string              `json:"error_code,omitempty"`
	Repair    *vfs.Repair         `json:"repair,omitempty"`
	StopCycle *laneTermination    `json:"stop_cycle,omitempty"`
	Collision *vfs.CollisionError `json:"collision,omitempty"`
	Revision  *uint64             `json:"revision,omitempty"`
	DeltaHash string              `json:"delta_hash,omitempty"`
}

// ackResponse answers release, verify, discard, path-guard, shell-release and
// the native-inspection start and end: success carries nothing else.
type ackResponse struct {
	OK bool `json:"ok"`
}

// claimsResponse answers claims; claims is always present.
type claimsResponse struct {
	OK     bool                 `json:"ok"`
	Claims []vfs.OwnershipClaim `json:"claims"`
}

// assignResponse answers an accepted assign with the claim's key.
type assignResponse struct {
	OK  bool   `json:"ok"`
	Key string `json:"key"`
}

// bindResponse answers bind with the key, the attempt the execution history
// admitted and the version of the invariant set that governs it. A bind that
// adopts work already staged under the key continues from its revision; a fresh
// bind has none.
type bindResponse struct {
	OK                bool    `json:"ok"`
	Key               string  `json:"key"`
	AttemptID         string  `json:"attempt_id"`
	InvariantsVersion string  `json:"invariants_version"`
	Revision          *uint64 `json:"revision,omitempty"`
	DeltaHash         string  `json:"delta_hash,omitempty"`
}

// operationResponse answers op with the content read, the revision (zero is a
// real one) and delta hash the staged view reached, and, on a gate read, the
// paths read under an earlier state of the author's staged work.
type operationResponse struct {
	OK            bool     `json:"ok"`
	Content       string   `json:"content"`
	Revision      uint64   `json:"revision"`
	DeltaHash     string   `json:"delta_hash"`
	OutdatedPaths []string `json:"outdated_paths"`
}

// shellPlanResponse answers shell-prepare and shell-continue with the sandbox
// plan for one shell command: its decision and the projection paths the
// coordinator resolved from the binding's own scope.
type shellPlanResponse struct {
	OK    bool          `json:"ok"`
	Shell vfs.ShellPlan `json:"shell"`
}

// shellCompleteResponse answers shell-complete with a bound author's resulting
// revision, even when the command exited unsuccessfully, and the out-of-scope
// changes reverted. An unbound caller has no staged state, so it has no delta
// hash.
type shellCompleteResponse struct {
	OK        bool     `json:"ok"`
	Revision  uint64   `json:"revision"`
	DeltaHash string   `json:"delta_hash,omitempty"`
	Reverted  []string `json:"reverted"`
}

// consolidateResponse answers an accepted consolidate with its journal sequence.
type consolidateResponse struct {
	OK  bool `json:"ok"`
	Seq int  `json:"seq"`
}

// inspectionsResponse answers native-inspections; inspections is always present.
type inspectionsResponse struct {
	OK          bool                       `json:"ok"`
	Inspections []vfs.NativeInspectionCall `json:"inspections"`
}

// gatesResponse answers adopt-gates; gates is always present.
type gatesResponse struct {
	OK    bool              `json:"ok"`
	Gates []vfs.AdoptedGate `json:"gates"`
}

// parseVFSOperation reads the command and the flags of a request-driven vfs
// command and resolves the private state.
func parseVFSOperation(args []string, stderr io.Writer) (command action, workspace, state string, err error) {
	command = action(args[0])
	if !validVFSCommand(command) {
		return model.Empty, model.Empty, model.Empty, fmt.Errorf(texts.VFSUnknownCommandFmt, command, usageVFS)
	}
	flags := flag.NewFlagSet(vfsFlagSetPrefix+string(command), flag.ContinueOnError)
	flags.SetOutput(stderr)
	workspaceFlag := flags.String(model.FlagWorkspace, model.Empty, texts.FlagWorkspaceStoreUsage)
	stateFlag := flags.String(model.IPCFlagState, model.Empty, stateFlagUsage)
	if err = flags.Parse(args[1:]); err != nil {
		return model.Empty, model.Empty, model.Empty, err
	}
	if err = validateVFSFlags(flags.NArg(), *workspaceFlag); err != nil {
		return model.Empty, model.Empty, model.Empty, err
	}
	state, err = resolveStateDir(*workspaceFlag, *stateFlag)
	return command, *workspaceFlag, state, err
}

// runVFSNativeInspections answers the native inspections the store recorded.
func runVFSNativeInspections(workspace, state string, stdout io.Writer) (err error) {
	fs, err := vfs.Open(workspace, state)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, fs.Close()) }()
	return json.NewEncoder(stdout).Encode(inspectionsResponse{OK: true, Inspections: fs.NativeInspections()})
}

// runVFSOperation serves every mutation command. Every decision is taken after
// the store, and with it the workspace lock, is open.
func runVFSOperation(args []string, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	command, workspace, state, err := parseVFSOperation(args, stderr)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := json.NewDecoder(stdin).Decode(&raw); err != nil {
		return fmt.Errorf(texts.VFSInvalidRequestFmt, err)
	}
	header, err := decodeRequest[vfsHeader](raw)
	if err != nil {
		return fmt.Errorf(texts.VFSInvalidRequestFmt, err)
	}
	if command == model.IPCVFSInspections {
		return runVFSNativeInspections(workspace, state, stdout)
	}
	if err := validateVFSRequest(header); err != nil {
		return err
	}
	if _, claim := claimCommandCapability[command]; claim {
		return runVFSClaimControl(workspace, state, command, header, raw, stdout)
	}
	// A bind for an identity outside the catalog is refused before any store is
	// opened or created; the store would reject it anyway.
	if err := validateBindRequest(command, header, raw); err != nil {
		return err
	}
	// The store lock serializes concurrent plugin invocations; NewDurable either
	// resumes persisted state or initializes a new private store, wired to this
	// session's bus so every mutation the plugin drives lands on the journal in
	// order (see takt/session).
	sess, err := session.NewDurable(workspace, state, header.SessionID)
	if err != nil {
		return err
	}
	// Session.Close releases only the event store; the FS is closed here.
	defer func() { err = errors.Join(err, sess.Close(), sess.FS.Close()) }()
	repair := header.Repair
	if handled, err := admitRepair(stdout, sess.FS, &repair, header.fromOrchestrator()); handled {
		return err
	}
	out, err := runVFSMutate(vfsCall{fs: sess.FS, state: state, header: header, caller: header.caller(), raw: raw}, command)
	if err != nil {
		if handled, encodeErr := refuseForRecovery(stdout, sess.FS); handled {
			return encodeErr
		}
		return err
	}
	return json.NewEncoder(stdout).Encode(out)
}

func validateBindRequest(command action, header vfsHeader, raw []byte) error {
	if command != model.IPCVFSBind {
		return nil
	}
	_, err := vfs.SpecialistRole(header.CallerAgent)
	if err != nil {
		return err
	}
	if err := vfs.RequireVFSCapability(header.CallerAgent, model.VFSCapabilityBind); err != nil {
		return err
	}
	req, err := decodeRequest[bindRequest](raw)
	if err != nil {
		return fmt.Errorf(texts.VFSInvalidRequestFmt, err)
	}
	if len(req.Scope) > 0 {
		return vfs.RequireVFSCapability(header.CallerAgent, model.VFSCapabilityWrite)
	}
	return nil
}

// claimCommandCapability maps each orchestrator claim command to the catalog
// grant that authorizes it.
var claimCommandCapability = map[action]model.VFSCapability{
	model.IPCVFSClaims:  model.VFSCapabilityClaimList,
	model.IPCVFSAssign:  model.VFSCapabilityClaimAssign,
	model.IPCVFSRelease: model.VFSCapabilityClaimRelease,
}

func validVFSCommand(command action) bool { return slices.Contains(vfsCommands, command) }

func runVFSClaimControl(workspace, state string, command action, header vfsHeader, raw []byte, stdout io.Writer) (err error) {
	if command != model.IPCVFSClaims && !header.fromOrchestrator() {
		return errors.New(prompts.Default().MustRender(vfsPromptClaimMutationOrchestratorOnly, nil))
	}
	if err := vfs.RequireVFSCapability(vfs.OrchestratorInstance, claimCommandCapability[command]); err != nil {
		return err
	}
	fs, err := vfs.Open(workspace, state)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, fs.Close()) }()
	repair := header.Repair
	if handled, err := admitRepair(stdout, fs, &repair, header.fromOrchestrator()); handled {
		return err
	}
	out, err := vfsClaimControls[command](vfsCall{fs: fs, state: state, header: header, caller: header.caller(), raw: raw})
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(out)
}

// vfsClaimControls are the orchestrator's claim commands, each answering with
// its response. fs holds the workspace lock until the command returns.
var vfsClaimControls = map[action]func(vfsCall) (any, error){
	model.IPCVFSClaims: func(c vfsCall) (any, error) {
		return claimsResponse{OK: true, Claims: c.fs.OwnershipClaims(c.header.SessionID)}, nil
	},
	model.IPCVFSAssign:  handle(assignClaim),
	model.IPCVFSRelease: handle(releaseClaim),
}

// releaseClaim releases the claim; the history read and the release decision
// happen under the workspace lock c.fs holds.
func releaseClaim(c vfsCall, req releaseRequest) (_ any, err error) {
	h, err := history.Open(c.state)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, h.Close()) }()
	inFlight := func(b vfs.Identity) (string, bool) {
		u, _ := h.Project().Unit(b.SessionID, b.WorkUnitID)
		return u.Dispatch, u.State == history.StateInFlight
	}
	if err := c.fs.ReleaseClaim(c.header.SessionID, req.ClaimKey, inFlight); err != nil {
		return nil, err
	}
	return ackResponse{OK: true}, nil
}

// assignClaim reserves a scope for its target, or, given an author key,
// hands that existing work to the target with a new scope. The unit's inputs
// stay with the history; its launch pins them, so assignment needs none yet.
func assignClaim(c vfsCall, req assignRequest) (any, error) {
	// The target's identity is the harness's; it carries no attempt until the
	// execution history issues one when the target binds.
	identity := vfs.Identity{SessionID: c.header.SessionID, WorkUnitID: history.NormalizeUnitName(c.header.WorkUnitID), AgentID: vfs.AgentID(req.AgentID), Specialist: req.Specialist, Reads: req.Reads}
	key := req.AuthorKey
	var assignErr error
	if key != model.Empty {
		key, assignErr = c.fs.ReassignScope(identity, key, req.Scope)
	} else {
		key, assignErr = c.fs.AssignScope(identity, req.Scope)
	}
	if assignErr != nil {
		var collision *vfs.CollisionError
		if errors.As(assignErr, &collision) {
			return refusal{Error: assignErr.Error(), Collision: collision}, nil
		}
		return nil, assignErr
	}
	return assignResponse{OK: true, Key: string(key)}, nil
}

func validateVFSFlags(positional int, workspace string) error {
	if positional != 0 || workspace == model.Empty {
		return errors.New(texts.VFSWorkspaceRequired)
	}
	return nil
}

// stateFlagUsage describes the --state flag of the commands the plugins run.
const stateFlagUsage = texts.VFSStateFlagUsage

// resolveStateDir returns the private state directory a command uses for
// workspace: the --state value when the caller manages its own, else the one
// history.StateDir defines.
func resolveStateDir(workspace, state string) (string, error) {
	if state != model.Empty {
		return state, nil
	}
	return history.StateDir(workspace)
}

func validateVFSRequest(header vfsHeader) error {
	if header.SessionID == model.Empty || header.CallerSession == model.Empty || header.CallerAgent == model.Empty {
		return errors.New(texts.VFSHeaderIncomplete)
	}
	if header.CycleID != model.Empty || header.MandateClass != model.Empty {
		return errors.New(prompts.Default().MustRender(vfsPromptGCCycleOnOrdinaryTransport, nil))
	}
	return nil
}

// vfsMutations are the mutations a caller drives, each decoding its own request
// type and answering with its response.
var vfsMutations = map[action]func(vfsCall) (any, error){
	model.IPCVFSBind: handle(mutateBind),
	model.IPCVFSAdoptGates: func(c vfsCall) (any, error) {
		gates, err := c.fs.AdoptGates(c.caller)
		return gatesResponse{OK: err == nil, Gates: gates}, err
	},
	model.IPCVFSOp:          handle(mutateOperation),
	model.IPCVFSConsolidate: handle(mutateConsolidate),
	model.IPCVFSVerify: handle(func(c vfsCall, r verifyRequest) (any, error) {
		return ackResponse{OK: true}, c.fs.VerifyAs(c.caller, r.CallID, r.AuthorKey, r.Pass, r.Finding)
	}),
	model.IPCVFSDiscard: handle(func(c vfsCall, r discardRequest) (any, error) {
		return ackResponse{OK: true}, c.fs.DiscardAs(c.caller, r.AuthorKey)
	}),
	model.IPCVFSPathGuard: handle(mutatePathGuard),
	model.IPCVFSInspectionStart: handle(func(c vfsCall, r inspectionStartRequest) (any, error) {
		return ackResponse{OK: true}, c.fs.StartNativeInspection(c.caller, r.CallID, r.Tool, r.Path)
	}),
	model.IPCVFSInspectionEnd: handle(func(c vfsCall, r callRequest) (any, error) {
		return ackResponse{OK: true}, c.fs.EndNativeInspection(c.caller, r.CallID)
	}),
	model.IPCVFSShellContinue: handle(func(c vfsCall, r shellContinueRequest) (any, error) {
		plan, err := c.fs.ContinueShell(c.caller, r.CallID, r.Phase)
		return shellPlanResponse{OK: true, Shell: plan}, err
	}),
	model.IPCVFSShellRelease: handle(func(c vfsCall, r callRequest) (any, error) {
		return ackResponse{OK: true}, c.fs.ReleaseShell(c.caller, r.CallID)
	}),
	model.IPCVFSShellPrepare: handle(func(c vfsCall, r shellPrepareRequest) (any, error) {
		plan, err := c.fs.PrepareShellIn(c.caller, r.CallID, r.Command, r.Workdir, r.ToolCallID)
		return shellPlanResponse{OK: true, Shell: plan}, err
	}),
	model.IPCVFSShellComplete: handle(func(c vfsCall, r callRequest) (any, error) {
		result, err := c.fs.CompleteShell(c.caller, r.CallID)
		return shellCompleteResponse{OK: true, Revision: result.Revision, DeltaHash: result.DeltaHash, Reverted: append([]string{}, result.Reverted...)}, err
	}),
}

// runVFSMutate dispatches one mutation.
func runVFSMutate(c vfsCall, command action) (any, error) {
	mutate, ok := vfsMutations[command]
	if !ok {
		return nil, fmt.Errorf(texts.VFSUnsupportedCommandFmt, command)
	}
	return mutate(c)
}

// mutatePathGuard checks that caller may touch the resources; the
// orchestrator's refused read or edit of a sensitive path is answered, not
// failed, so the plugin asks the user (PR-HAR-39).
func mutatePathGuard(c vfsCall, req pathGuardRequest) (any, error) {
	err := c.fs.GuardPath(c.caller, req.Action, req.Resources)
	if c.header.fromOrchestrator() && errors.Is(err, vfs.ErrScopeDenied) {
		return refusal{Error: err.Error(), ErrorCode: model.IPCErrorSensitivePath}, nil
	}
	return ackResponse{OK: true}, err
}

func mutateBind(c vfsCall, req bindRequest) (any, error) {
	bound, err := c.fs.BindNamedAs(c.caller, req.AuthorKey, req.Scope, req.Invariants)
	if err != nil {
		return nil, err
	}
	// The caller learns its attempt and the pinned invariant set from the result,
	// which is the only place either is issued.
	out := bindResponse{OK: true, Key: string(bound.Key), AttemptID: bound.AttemptID, InvariantsVersion: bound.InvariantsVersion}
	if bound.Staged {
		out.Revision, out.DeltaHash = &bound.Revision, bound.DeltaHash
	}
	return out, nil
}

// mutateOperation reads or changes staged work through the binding the caller
// holds. Success returns any read content, the resulting revision (including
// zero), the delta hash and, for a gate read, the outdated paths.
func mutateOperation(c vfsCall, req operationRequest) (any, error) {
	action, err := parseAction(req.Action)
	if err != nil {
		return nil, err
	}
	result, err := c.fs.Operate(c.caller, vfs.CallerOperation{CallID: req.CallID, Action: action, Path: req.Path,
		Content: []byte(req.Content), AuthorKey: req.AuthorKey})
	if err != nil {
		return nil, err
	}
	return operationResponse{OK: true, Content: string(result.Content), Revision: result.Revision, DeltaHash: result.DeltaHash, OutdatedPaths: append([]string{}, result.OutdatedPaths...)}, nil
}

// mutateConsolidate consolidates for the orchestrator. A failing-verdict
// refusal answers with the staged state it refused, which a retry's
// acceptance must name.
func mutateConsolidate(c vfsCall, req consolidateRequest) (any, error) {
	fs := c.fs
	var accepted *vfs.StagedState
	// A repair approval is consent to the repair alone, never to a failing verdict.
	if req.AcceptFailing && c.header.Repair == nil {
		accepted = &vfs.StagedState{Revision: req.AcceptedRevision, DeltaHash: req.AcceptedHash}
	}
	seq, err := fs.ConsolidateAs(c.caller, req.AuthorKey, req.Checkpoint, accepted)
	var failing *vfs.FailingVerdictError
	if errors.As(err, &failing) {
		return refusal{Error: err.Error(), ErrorCode: model.IPCErrorFailingVerdict, Revision: &failing.Revision, DeltaHash: failing.DeltaHash}, nil
	}
	if errors.Is(err, vfs.ErrBaseChanged) {
		if pending, diagErr := fs.RecoveryRepair(); diagErr == nil && pending != nil {
			return nil, err
		}
		return refusal{Error: err.Error(), ErrorCode: model.IPCErrorBaseChanged}, nil
	}
	if errors.Is(err, vfs.ErrRecoveryRequired) {
		if pending, diagErr := fs.RecoveryRepair(); diagErr == nil && pending != nil {
			return nil, err
		}
		return refusal{Error: err.Error(), ErrorCode: model.IPCErrorRecoveryRequired}, nil
	}
	if err != nil {
		return nil, err
	}
	return consolidateResponse{OK: true, Seq: seq}, nil
}

// parseAction converts the wire action name to its VFS operation type.
func parseAction(action string) (vfs.OperationType, error) {
	switch action {
	case string(vfs.OpRead):
		return vfs.OpRead, nil
	case string(vfs.OpCreate):
		return vfs.OpCreate, nil
	case string(vfs.OpPatch):
		return vfs.OpPatch, nil
	case string(vfs.OpDelete):
		return vfs.OpDelete, nil
	}
	return model.Empty, fmt.Errorf(texts.VFSUnsupportedActionFmt, action)
}

// admitRepair runs before a normal operation: it applies the manifest repair
// *approval names, clearing that consumed approval, or answers the repair still
// pending as the operation's refusal. handled reports that the command ends here.
// Specialist callers receive the same diagnostic, but cannot consume consent.
func admitRepair(stdout io.Writer, fs *vfs.FS, approval **vfs.RepairApproval, orchestrator bool) (handled bool, err error) {
	pending, err := fs.RecoveryRepair()
	if err != nil {
		return true, err
	}
	a := *approval
	if a == nil || a.Kind != vfs.RepairKindManifest {
		return refuseForRepair(stdout, pending)
	}
	if pending == nil {
		return true, errors.New(prompts.Default().MustRender(vfsPromptRepairApprovalObsolete, nil))
	}
	if !orchestrator {
		return true, errors.New(prompts.Default().MustRender(vfsPromptRepairRequiresOrchestrator, nil))
	}
	if err := fs.RepairRecovery(*a); err != nil {
		return true, err
	}
	*approval = nil
	return false, nil
}

// refuseForRecovery answers a failed operation with the repair it left
// pending, if any; handled reports that it did.
func refuseForRecovery(stdout io.Writer, fs *vfs.FS) (handled bool, err error) {
	pending, diagnose := fs.RecoveryRepair()
	if diagnose != nil {
		return false, nil
	}
	return refuseForRepair(stdout, pending)
}

// refuseForRepair answers pending, when there is one, as the refusal.
func refuseForRepair(stdout io.Writer, pending *vfs.Repair) (handled bool, err error) {
	if pending == nil {
		return false, nil
	}
	return true, json.NewEncoder(stdout).Encode(refusal{Error: pending.Reason, Repair: pending})
}
