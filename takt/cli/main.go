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

// Package main runs the takt-ai command so users can drive setup from a terminal or scripts.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/rou-cru/takt-ai/takt/doctor"
	"github.com/rou-cru/takt-ai/takt/internal/semver"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui"
)

const cancelledExitStatus = 130

// usage is the public help: the commands a person runs, grouped. Commands
// Takt's OpenCode plugins call (vfs, obs, gc, dispatch, dag, codegraph,
// memory serve, memory mcp --crew, setup image) are internal and documented
// with their callers.
const usage = texts.CLIUsage

// usageError is the help text returned as an error. It is a type, not
// errors.New, because the help starts with the product name, not a sentence.
type usageError string

func (e usageError) Error() string { return string(e) }

// usageExitStatus is the exit status for a command line that names no command.
const usageExitStatus = 2

// goDevelVersion is Go's untagged module version.
const goDevelVersion = "(devel)"

// Setup command line: the command, its subcommands, flags and the stdin path.
const (
	setupCommand        = "setup"
	setupDefaultRequest = "default-request"
	setupImage          = "image"
	restoreCommand      = "restore"
	helpFlag            = "--help"
	helpShortFlag       = "-h"
	setupFlagRoot       = "root"
	setupFlagInput      = "input"
	setupFlagPlanOnly   = "plan-only"
	setupFlagYes        = "yes"
	setupFlagJSON       = "json"
	setupFlagSetPrefix  = setupCommand + " "
	stdinPath           = "-"
)

// version holds the release version so users can report what they run.
var version = setup.DevVersion

// isTerminal reports whether r is a terminal. On one, a missing --input means
// the recorded installation, or the recommended setup when none exists, rather
// than a request to read.
func isTerminal(r io.Reader) bool {
	file, ok := r.(*os.File)
	return ok && term.IsTerminal(file.Fd())
}

// isInteractive checks both streams so the TUI never starts where no one can
// see it.
func isInteractive(in io.Reader, out io.Writer) bool {
	inFile, inOK := in.(*os.File)
	outFile, outOK := out.(*os.File)
	return inOK && outOK && term.IsTerminal(inFile.Fd()) && term.IsTerminal(outFile.Fd())
}

// interruptContext listens for Ctrl+C so a setup change stops safely instead of leaving broken files.
func interruptContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

// errCancelled marks user cancellation so main can exit with status 130.
var errCancelled = errors.New(texts.CLISetupCancelled)

// resolveVersion picks the release version so version output stays correct in dev and release builds.
func resolveVersion(ldflagsVersion string) string {
	if ldflagsVersion != setup.DevVersion {
		return ldflagsVersion
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return setup.DevVersion
	}
	v := info.Main.Version
	if v == model.Empty || v == goDevelVersion {
		return setup.DevVersion
	}
	return strings.TrimPrefix(v, semver.Prefix)
}

// main runs the CLI.
func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, errCancelled) {
			os.Exit(cancelledExitStatus)
		}
		var code exitCode
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		os.Exit(1)
	}
}

// run handles every command.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	err := dispatch(args, stdin, stdout, stderr)
	var code exitCode
	if err != nil && !errors.Is(err, errCancelled) && !errors.As(err, &code) {
		if _, writeErr := fmt.Fprintln(stderr, err); writeErr != nil {
			return errors.Join(err, writeErr)
		}
	}
	return err
}

// dispatch routes args to their command.
func dispatch(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	// The installed record stores the version whose definitions it applied.
	setup.BuildVersion = resolveVersion(version)
	if len(args) == 0 {
		return dispatchInteractive(stdin, stdout)
	}
	if args[0] == setupCommand && len(args) >= 2 && args[1] == setupDefaultRequest {
		return runDefaultRequest(args[2:], stdout)
	}
	return dispatchCommand(args, stdin, stdout, stderr)
}

func dispatchInteractive(stdin io.Reader, stdout io.Writer) error {
	if !isInteractive(stdin, stdout) {
		return usageError(texts.CLINonInteractiveNotice)
	}
	return tui.Run(stdin, stdout)
}

// commandRunner runs one command; args exclude the command name.
type commandRunner func(args []string, stdin io.Reader, stdout, stderr io.Writer) error

// commands are the commands with a runner of their own; setup is every other
// public command.
var commands = map[string]commandRunner{
	"help": printUsage, "--help": printUsage, "-h": printUsage,
	"version": printVersion, "--version": printVersion, "-v": printVersion,
	"doctor":            func(args []string, _ io.Reader, stdout, _ io.Writer) error { return runDoctor(args, stdout) },
	"restore":           func(args []string, _ io.Reader, stdout, _ io.Writer) error { return runRestore(args, stdout) },
	model.IPCCommandVFS: runVFS,
	model.IPCCommandObs: runObs,
	"gc":                func(args []string, _ io.Reader, stdout, stderr io.Writer) error { return runGC(args, stdout, stderr) },
	model.IPCCommandDispatch: func(args []string, _ io.Reader, stdout, stderr io.Writer) error {
		return runDispatch(args, stdout, stderr)
	},
	model.IPCCommandDag:       func(args []string, _ io.Reader, stdout, stderr io.Writer) error { return runDag(args, stdout, stderr) },
	"memory":                  func(args []string, stdin io.Reader, stdout, _ io.Writer) error { return runMemory(args, stdin, stdout) },
	model.IPCCommandCodegraph: func(args []string, _ io.Reader, _, _ io.Writer) error { return runCodegraph(args) },
}

func printUsage(_ []string, _ io.Reader, stdout, _ io.Writer) error {
	_, err := fmt.Fprintln(stdout, usage)
	return err
}

func printVersion(_ []string, _ io.Reader, stdout, _ io.Writer) error {
	_, err := fmt.Fprintf(stdout, texts.CLIVersionFmt, resolveVersion(version))
	return err
}

// runDoctor reports the installation's health; it takes no arguments.
func runDoctor(args []string, stdout io.Writer) error {
	if len(args) > 0 {
		if args[0] == helpFlag || args[0] == helpShortFlag {
			return usageError(usage)
		}
		return fmt.Errorf(texts.CLIUnexpectedArgFmt, args[0])
	}
	if err := doctor.Run(stdout); errors.Is(err, doctor.ErrUnhealthy) {
		// The report already says what failed; the status lets scripts act.
		return exitCode(1)
	} else if err != nil {
		return err
	}
	return nil
}

func dispatchCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if run, ok := commands[args[0]]; ok {
		return run(args[1:], stdin, stdout, stderr)
	}
	if args[0] != setupCommand {
		if _, err := fmt.Fprintf(stderr, texts.CLIUnknownCommandFmt, args[0]); err != nil {
			return err
		}
		return exitCode(usageExitStatus)
	}
	return runSetup(args, stdin, stdout, stderr)
}

// runSetup validates, previews, and applies a setup request.
func runSetup(args []string, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	invocation, err := parseSetupInvocation(args)
	if err != nil {
		return err
	}
	// Run by hand without --input, stdin is the terminal, not a request: what a
	// person means is the recorded installation when there is one, so its
	// choices are preserved, and the recommended setup otherwise.
	if invocation.inputPath == stdinPath && !invocation.inputSet && isTerminal(stdin) {
		request, err := setup.LoadInstalledConfig(invocation.root)
		if errors.Is(err, os.ErrNotExist) {
			request, err = setup.DefaultPlanRequest()
		}
		if err != nil {
			return err
		}
		return continueSetup(invocation, request, stdout, stderr)
	}
	input, closeInput, err := openRequestInput(invocation.inputPath, stdin)
	if err != nil {
		return fmt.Errorf(texts.CLIOpenInputFmt, err)
	}
	defer func() { err = errors.Join(err, closeInput()) }()
	request, err := decodeStrict[setup.PlanRequest](input)
	if err != nil {
		return fmt.Errorf(texts.CLIInvalidSetupRequestFmt, err)
	}
	return continueSetup(invocation, request, stdout, stderr)
}

func continueSetup(invocation setupInvocation, request setup.PlanRequest, stdout, stderr io.Writer) error {
	// A previous abrupt stop is reported but never blocks: every command
	// re-checks the actual files before acting.
	if err := emitIncompleteNotice(invocation, stdout, stderr); err != nil {
		return err
	}
	if invocation.planOnly {
		return planSetup(invocation, request, stdout)
	}
	if !invocation.yes {
		return fmt.Errorf(texts.CLIRefuseWithoutYesFmt, invocation.command)
	}
	preserve, err := requireNoOpenDecisions(invocation, request)
	if err != nil {
		return err
	}
	if len(preserve) > 0 {
		if _, err := fmt.Fprintf(invocation.notices(stdout, stderr), texts.CLILeftAsIsNoticeFmt, strings.Join(preserve, model.ListSeparator)); err != nil {
			return fmt.Errorf(texts.CLIWriteNoticeFmt, err)
		}
	}
	return applySetup(invocation, request, preserve, stdout, stderr)
}

func emitIncompleteNotice(invocation setupInvocation, stdout, stderr io.Writer) error {
	record, found := setup.IncompleteOperation(invocation.root)
	if !found {
		return nil
	}
	for _, line := range record.Notice(invocation.root) {
		if _, err := fmt.Fprintln(invocation.notices(stdout, stderr), texts.CLIWarningPrefix+line); err != nil {
			return fmt.Errorf(texts.CLIWriteWarningFmt, err)
		}
	}
	return nil
}

func planSetup(invocation setupInvocation, request setup.PlanRequest, stdout io.Writer) error {
	plan, err := previewSetup(invocation, request)
	if err != nil {
		return err
	}
	return emit(invocation, stdout, plan, func() error {
		if preview, ok := plan.(lifecycle.InstallPreview); ok {
			summary, err := lifecycle.Summarize(request, preview)
			if err != nil {
				return err
			}
			return renderInstallPlanText(stdout, invocation.command, preview, summary)
		}
		return renderPlanText(stdout, invocation.command, plan)
	})
}

// previewSetup plans the operation without touching the environment.
func previewSetup(invocation setupInvocation, request setup.PlanRequest) (any, error) {
	plan, err := lifecycle.PreviewLifecycle(invocation.command, invocation.root, request)
	if err != nil {
		return nil, fmt.Errorf(texts.CLIPlanFailedFmt, invocation.command, err)
	}
	return plan, nil
}

// requireNoOpenDecisions returns the paths to leave as is, or an error when a decision is required.
func requireNoOpenDecisions(invocation setupInvocation, request setup.PlanRequest) ([]string, error) {
	if invocation.command != lifecycle.ActionInstall && invocation.command != lifecycle.ActionUninstall {
		return nil, nil
	}
	if invocation.command == lifecycle.ActionUninstall {
		if err := blockOnMemoryStore(); err != nil {
			return nil, err
		}
	}
	preview, err := previewSetup(invocation, request)
	if err != nil {
		return nil, err
	}
	var preserve []string
	if installPreview, ok := preview.(lifecycle.InstallPreview); ok && len(installPreview.Conflicts) > 0 {
		if preserve, err = blockOnConflicts(invocation.command, installPreview.Conflicts); err != nil {
			return nil, err
		}
	}
	if uninstallPreview, ok := preview.(setup.UninstallResult); ok {
		if err := blockOnModifiedFiles(uninstallPreview); err != nil {
			return nil, err
		}
	}
	return preserve, nil
}

// blockOnMemoryStore stops uninstall while a memory store exists, live or set aside: retaining or
// discarding the user's memory is a decision only the TUI can take (PR-INS-42, PR-INS-43).
func blockOnMemoryStore() error {
	dir, err := memory.ResolveDir()
	if err != nil {
		return err
	}
	// A memory an earlier uninstall set aside needs the same decision as the live store.
	stores, err := lifecycle.SetAsideMemoryDirs(dir)
	if err != nil {
		return fmt.Errorf(texts.CLIUninstallInspectMemoryDirsFmt, dir, err)
	}
	store := filepath.Join(dir, memory.StoreFile)
	if _, err := os.Stat(store); err == nil {
		stores = append([]string{store}, stores...)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf(texts.CLIUninstallInspectMemoryStoreFmt, store, err)
	}
	if len(stores) == 0 {
		return nil
	}
	return fmt.Errorf(texts.CLIUninstallMemoryDecisionFmt, strings.Join(stores, model.ListSeparator))
}

// applySetup executes the authorized operation and emits its outcome.
func applySetup(invocation setupInvocation, request setup.PlanRequest, preserve []string, stdout, stderr io.Writer) error {
	ctx, stop := interruptContext()
	defer stop()
	result, outcome, err := executeSetup(ctx, invocation.command, invocation.root, request, preserve...)
	if err != nil {
		if hasAppliedResult(outcome) {
			if emitErr := emit(invocation, stdout, result, func() error {
				return renderPartialResultText(stdout, invocation.command, result, err)
			}); emitErr != nil {
				return emitErr
			}
		}
		return fmt.Errorf(texts.CLISetupFailedFmt, invocation.command, err)
	}
	if outcome.Outcome != lifecycle.OutcomeCompleted {
		if err := emit(invocation, stdout, result, func() error { return nil }); err != nil {
			return err
		}
		if err := renderCancelledText(invocation.notices(stdout, stderr), invocation.command, outcome); err != nil {
			return err
		}
		return errCancelled
	}
	if err := emit(invocation, stdout, result, func() error { return renderResultText(stdout, invocation.command, result) }); err != nil {
		return err
	}
	// Committed work with unfinished parts is reported, then exits nonzero;
	// retained drift alone stays a success.
	if outcome.HasIncomplete() {
		return exitCode(1)
	}
	return nil
}

// emit writes value as one JSON value, or through text when JSON was not asked for.
func emit(invocation setupInvocation, stdout io.Writer, value any, text func() error) error {
	if !invocation.json {
		return text()
	}
	if err := json.NewEncoder(stdout).Encode(value); err != nil {
		return fmt.Errorf(texts.CLIWriteOutputFmt, err)
	}
	return nil
}

// notices is where human-readable diagnostics go: stderr under --json, so
// stdout stays a single JSON value.
func (i setupInvocation) notices(stdout, stderr io.Writer) io.Writer {
	if i.json {
		return stderr
	}
	return stdout
}

// runRestore restores pre-existing content so a deploy can be undone safely.
func runRestore(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet(restoreCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String(setupFlagRoot, model.Empty, model.Empty)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return usageError(usage)
		}
		return fmt.Errorf(texts.CLIInvalidUsageFmt, err)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf(texts.CLIUnexpectedArgFmt, flags.Arg(0))
	}
	resolvedRoot, err := resolveRoot(*root)
	if err != nil {
		return err
	}
	end, err := setup.BeginOperation(resolvedRoot, restoreCommand)
	if err != nil {
		return err
	}
	defer end()
	manifest, err := setup.LoadOwnershipManifest(resolvedRoot)
	if err != nil {
		return fmt.Errorf(texts.SetupOwnershipManifestLoadFmt, err)
	}
	// A partial restore still reports what it restored, kept and left untouched.
	result, err := setup.Restore(resolvedRoot, manifest)
	if encodeErr := json.NewEncoder(stdout).Encode(result); encodeErr != nil {
		return errors.Join(err, encodeErr)
	}
	if err != nil {
		return fmt.Errorf(texts.CLIRestoreFailedFmt, err)
	}
	return nil
}

// setupCommands lists valid setup actions so invalid commands fail with usage.
var setupCommands = map[string]bool{lifecycle.ActionInstall: true, lifecycle.ActionSync: true, lifecycle.ActionUninstall: true, setupImage: true}

// setupInvocation carries one validated setup request so execution never rechecks flags.
type setupInvocation struct {
	command   string
	root      string
	inputPath string
	// inputSet records an explicit --input, so `--input -` still reads stdin.
	inputSet bool
	planOnly bool
	yes      bool
	json     bool
}

// parseSetupInvocation validates setup flags so bad input fails before touching files.
func parseSetupInvocation(args []string) (setupInvocation, error) {
	if len(args) < 2 || args[0] != setupCommand || !setupCommands[args[1]] {
		return setupInvocation{}, usageError(usage)
	}
	flags := flag.NewFlagSet(setupFlagSetPrefix+args[1], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String(setupFlagRoot, model.Empty, model.Empty)
	inputPath := flags.String(setupFlagInput, stdinPath, model.Empty)
	planOnly := flags.Bool(setupFlagPlanOnly, false, model.Empty)
	yes := flags.Bool(setupFlagYes, false, model.Empty)
	jsonOutput := flags.Bool(setupFlagJSON, false, model.Empty)
	if err := flags.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return setupInvocation{}, usageError(usage)
		}
		return setupInvocation{}, fmt.Errorf(texts.CLIInvalidUsageFmt, err)
	}
	if flags.NArg() != 0 {
		return setupInvocation{}, fmt.Errorf(texts.CLIUnexpectedArgFmt, flags.Arg(0))
	}
	resolvedRoot, err := resolveRoot(*root)
	if err != nil {
		return setupInvocation{}, err
	}
	inputSet := false
	flags.Visit(func(f *flag.Flag) { inputSet = inputSet || f.Name == setupFlagInput })
	return setupInvocation{
		command:   args[1],
		root:      resolvedRoot,
		inputPath: *inputPath,
		inputSet:  inputSet,
		planOnly:  *planOnly,
		yes:       *yes,
		json:      *jsonOutput,
	}, nil
}

// resolveRoot defaults to home so users can skip --root for personal installs.
func resolveRoot(root string) (string, error) {
	if root != model.Empty {
		return root, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return model.Empty, fmt.Errorf(texts.ResolveHomeDirFmt, err)
	}
	return home, nil
}

// openRequestInput opens stdin or a file so requests work in pipes and scripts.
func openRequestInput(inputPath string, stdin io.Reader) (io.Reader, func() error, error) {
	if inputPath == stdinPath {
		return stdin, func() error { return nil }, nil
	}
	file, err := os.Open(inputPath)
	if err != nil {
		return nil, nil, err
	}
	return file, file.Close, nil
}

// executeSetup applies one setup change so completion and readiness stay separate.
func executeSetup(ctx context.Context, command, root string, request setup.PlanRequest, preserve ...string) (any, lifecycle.LifecycleResult, error) {
	if command == setupImage {
		// Image assembly applies the normal managed artifacts, without probing or
		// reloading an OpenCode process that is not running during a build.
		result, err := (lifecycle.Runtime{}).Run(ctx, lifecycle.ActionInstall, root, request, preserve...)
		return result.DeploymentResult, result, err
	}
	result, err := lifecycle.NewRuntime().Run(ctx, command, root, request, preserve...)
	if command == lifecycle.ActionUninstall {
		return result.Uninstall, result, err
	}
	if err != nil {
		return result.DeploymentResult, result, err
	}
	if result.Outcome != lifecycle.OutcomeCompleted {
		return result.DeploymentResult, result, nil
	}
	report := lifecycle.VerifyDeployment(ctx, root, result)
	return deploymentResult{DeploymentResult: result.DeploymentResult, Verify: &report}, result, nil
}

func hasAppliedResult(result lifecycle.LifecycleResult) bool {
	return len(result.Changed)+len(result.Uninstall.Released)+len(result.Uninstall.Removed)+len(result.Uninstall.Restored)+len(result.Actions) > 0
}

// decodeStrict reads exactly one JSON value into T, rejecting unknown fields.
func decodeStrict[T any](input io.Reader) (T, error) {
	var request, zero T
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return zero, err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return zero, errors.New(texts.CLIMultipleJSONValues)
		}
		return zero, err
	}
	return request, nil
}
