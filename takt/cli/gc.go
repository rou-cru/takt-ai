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
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/rou-cru/takt-ai/takt/codegraph"
	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// usageGC lists valid gc commands so callers can recover after a mistake.
const usageGC = texts.GCUsage

// GC subcommand verbs, flag set name prefix, and flag names.
const (
	gcVerbCoordinate = "coordinate"
	gcVerbPlan       = "plan"
	gcVerbFindings   = "findings"
	gcVerbRefute     = "refute"
	gcVerbAcceptance = "acceptance"
	gcFlagSetPrefix  = "gc "
	gcFlagCycle      = "cycle"
	gcFlagMandate    = "mandate"
	gcFlagRoot       = "root"
	gcFlagFinding    = "finding"
	gcFlagClass      = "class"
	gcFlagEvidence   = "evidence"
	gcFlagInstance   = "instance"
	gcFlagResult     = "result"
)

// gcVerbs is the closed set of gc subcommands.
var gcVerbs = []string{gcVerbPlan, gcVerbFindings, gcVerbRefute, gcVerbAcceptance}

// runGC serves the workspace GC cycle declaration and findings.
func runGC(args []string, stdout, stderr io.Writer) (err error) {
	if len(args) > 0 && args[0] == gcVerbCoordinate {
		return runGCCoordinate(args[1:], stdout, stderr)
	}
	opts, err := parseGCOptions(args, stderr)
	if err != nil {
		return err
	}
	return runGCCommand(opts, stdout)
}

type gcOptions struct {
	verb       string
	workspace  string
	state      string
	root       string
	result     string
	request    gc.Request
	refutation gc.Investigation
}

func parseGCOptions(args []string, stderr io.Writer) (gcOptions, error) {
	if len(args) == 0 || !slices.Contains(gcVerbs, args[0]) {
		return gcOptions{}, errors.New(usageGC)
	}
	opts := gcOptions{verb: args[0]}
	flags := flag.NewFlagSet(gcFlagSetPrefix+opts.verb, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&opts.workspace, model.FlagWorkspace, model.Empty, texts.FlagWorkspaceStoreUsage)
	flags.StringVar(&opts.state, model.IPCFlagState, model.Empty, texts.GCStateHelp)
	flags.StringVar(&opts.request.SessionID, model.IPCFlagSession, model.Empty, texts.GCSessionHelp)
	flags.StringVar(&opts.request.CycleID, gcFlagCycle, model.Empty, texts.GCCycleHelp)
	flags.StringVar((*string)(&opts.request.Mandate), gcFlagMandate, model.Empty, texts.GCMandateHelp)
	flags.StringVar(&opts.root, gcFlagRoot, model.Empty, texts.GCRootHelp)
	flags.StringVar(&opts.refutation.FindingID, gcFlagFinding, model.Empty, texts.GCFindingHelp)
	flags.StringVar((*string)(&opts.refutation.Class), gcFlagClass, model.Empty, texts.GCClassHelp)
	flags.StringVar(&opts.refutation.Evidence, gcFlagEvidence, model.Empty, texts.GCEvidenceHelp)
	flags.StringVar(&opts.refutation.Instance, gcFlagInstance, model.Empty, texts.GCInstanceHelp)
	flags.StringVar(&opts.result, gcFlagResult, model.Empty, texts.GCResultHelp)
	if err := flags.Parse(args[1:]); err != nil {
		return gcOptions{}, err
	}
	if flags.NArg() != 0 || opts.workspace == model.Empty || opts.state == model.Empty {
		return gcOptions{}, errors.New(texts.GCRequiredFlags)
	}
	return opts, nil
}

func runGCCommand(opts gcOptions, stdout io.Writer) (err error) {
	// Planning reads evidence only; like offline journal export it must not create a store on a typo.
	if _, err := os.Stat(filepath.Join(opts.state, vfs.StateDBFile)); err != nil {
		return fmt.Errorf(texts.GCStoreRequiredFmt, err)
	}
	fs, err := vfs.Open(opts.workspace, opts.state)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, fs.Close()) }()
	entries := journalEntries(fs, opts.request.SessionID)
	if opts.verb == gcVerbFindings || opts.verb == gcVerbRefute {
		if err := refuseManagedCycle(fs, texts.GCManagedFindings); err != nil {
			return err
		}
	}
	// Closing a cycle needs neither the code graph nor the findings: what the
	// cycle consolidated is already on disk and already retained.
	if opts.verb == gcVerbAcceptance {
		return runGCAcceptanceCommand(fs, opts, stdout, entries)
	}
	plan, err := runGCPlan(opts, entries)
	if err != nil {
		return err
	}
	if opts.verb == gcVerbPlan {
		return json.NewEncoder(stdout).Encode(plan)
	}
	return runGCFindings(opts, stdout, plan)
}

func runGCPlan(opts gcOptions, entries []vfs.JournalEntry) (gc.Plan, error) {
	var reach gc.Reach
	var run gc.Runner
	// codegraph is installed under the install root (home by default), never inside the governed workspace.
	installRoot, err := resolveRoot(opts.root)
	if err != nil {
		return gc.Plan{}, err
	}
	if binary, ok := codegraph.Resolve(installRoot); ok {
		run = gc.ExecRunner(binary, opts.workspace)
		reach = gc.NewCodegraph(run).Dependents
	}
	return gc.Declare(context.Background(), entries, opts.request, reach)
}

func runGCFindings(opts gcOptions, stdout io.Writer, plan gc.Plan) error {
	prepared, err := gc.LoadPreparation(opts.workspace, opts.state)
	if err != nil {
		return err
	}
	if prepared.SessionID != opts.request.SessionID {
		return errors.New(texts.GCPreparationOtherSession)
	}
	report, err := gc.AnalyzePrepared(context.Background(), opts.workspace, plan, prepared)
	if err != nil {
		return err
	}
	// Investigations attach to the cycle in private state, beside the verdicts: like
	// findings they never enter the content-free journal. The workspace lock held
	// by fs serializes concurrent writers.
	rs, err := gc.LoadInvestigations(opts.state, plan.CycleID)
	if err != nil {
		return err
	}
	if rs == nil {
		rs = []gc.Investigation{}
	}
	if opts.verb == gcVerbRefute {
		rs, err = runGCRefute(opts, plan, report, rs)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(stdout).Encode(gcFindingsOutput{plan, report, rs, gc.Actionable(report.Findings, rs)})
}

// gcFindingsOutput is what gc findings and refute print.
type gcFindingsOutput struct {
	Plan           gc.Plan            `json:"plan"`
	Report         gc.Report          `json:"report"`
	Investigations []gc.Investigation `json:"investigations"`
	Actionable     []gc.Finding       `json:"actionable"`
}

func runGCRefute(opts gcOptions, plan gc.Plan, report gc.Report, rs []gc.Investigation) ([]gc.Investigation, error) {
	refutation := opts.refutation
	refutation.Outcome = gc.InvestigationRefuted
	refutation.At = time.Now().UTC()
	rs, err := gc.Investigate(plan, report, rs, refutation)
	if err != nil {
		return nil, err
	}
	if err = gc.SaveInvestigations(opts.state, plan.CycleID, rs); err != nil {
		return nil, err
	}
	return rs, nil
}

// refuseManagedCycle refuses a manual verb while the coordinator manages a cycle.
func refuseManagedCycle(fs *vfs.FS, refusal string) error {
	coordinated, err := gc.LoadCoordinator(fs)
	if err != nil {
		return err
	}
	if coordinated.Cycle != nil {
		return errors.New(refusal)
	}
	return nil
}

func runGCAcceptanceCommand(fs *vfs.FS, opts gcOptions, stdout io.Writer, entries []vfs.JournalEntry) error {
	if err := refuseManagedCycle(fs, texts.GCManagedAcceptance); err != nil {
		return err
	}
	return runGCAcceptance(fs, opts.workspace, stdout, opts.request.CycleID, opts.result, entries)
}

// journalEntries reads the whole journal for sessionID.
func journalEntries(fs *vfs.FS, sessionID string) []vfs.JournalEntry {
	var entries []vfs.JournalEntry
	for after := -1; ; {
		page := fs.JournalPage(sessionID, model.Empty, after, vfs.MaxJournalPageSize)
		entries = append(entries, page...)
		if len(page) < vfs.MaxJournalPageSize {
			break
		}
		after = page[len(page)-1].Seq
	}
	return entries
}

// runGCAcceptance closes a cycle once the acceptance checks have run.
func runGCAcceptance(fs *vfs.FS, workspace string, stdout io.Writer, cycleID, result string, entries []vfs.JournalEntry) error {
	if cycleID == model.Empty {
		return errors.New(texts.GCAcceptanceCycleRequired)
	}
	outcome, err := gc.ParseAcceptanceResult(result)
	if err != nil {
		return err
	}
	mandate, session := cycleFacts(entries, cycleID)
	closure := gc.Closure{CycleID: cycleID, Mandate: mandate, Result: outcome}
	if closure.Discarded() {
		if closure.Restored, err = fs.DiscardCycle(cycleID); err != nil {
			return err
		}
		closure.Reason = gc.ReasonAcceptanceRegression
	} else if err = fs.CompleteCycle(cycleID); err != nil {
		return err
	}
	record := closure.ControlRecord(obs.HarnessAuthority)
	record.Correlations = obs.CorrelationIDs{SessionID: session}
	if err = recordControlAction(workspace, record); err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(gcAcceptanceOutput{closure, record})
}

// gcAcceptanceOutput is what gc acceptance prints.
type gcAcceptanceOutput struct {
	Closure gc.Closure        `json:"closure"`
	Record  obs.ControlRecord `json:"record"`
}

// recordControlAction lands the decision on the control bus.
func recordControlAction(workspace string, record obs.ControlRecord) error {
	store, err := obs.OpenStore(workspace)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	_, err = store.AppendAction(record)
	return err
}

// cycleFacts reads the mandate class and session from the cycle's own journal entries.
func cycleFacts(entries []vfs.JournalEntry, cycleID string) (gc.MandateClass, string) {
	var mandate gc.MandateClass
	var session string
	for _, e := range entries {
		if e.CycleID != cycleID {
			continue
		}
		if mandate == model.Empty && e.MandateClass != model.Empty {
			mandate = gc.MandateClass(e.MandateClass)
		}
		if session == model.Empty && e.SessionID != model.Empty {
			session = e.SessionID
		}
	}
	return mandate, session
}
