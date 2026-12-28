package gc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// preparationFileMode keeps the persisted preparation state private.
const preparationFileMode os.FileMode = 0o600

// preparationFileName is the persisted preparation state's file name inside
// state; one name keeps the writer and every reader on the same private file.
const preparationFileName = "gc-preparation.json"

// ProjectConfig is reviewed project configuration, never supplied by the collector.
// Executables must already be installed by the project's ordinary preparation.
type ProjectConfig struct {
	Locks     []string   `json:"locks"`
	Checks    [][]string `json:"checks"`
	Analyzers []Analyzer `json:"analyzers"`
	// Durations use Go syntax (e.g. "20m"). Empty fields take the defaults:
	// checks 15m, analyzers 10m, versions/AST 30s.
	CheckTimeout    Timeout `json:"check_timeout,omitempty"`
	AnalyzerTimeout Timeout `json:"analyzer_timeout,omitempty"`
}

// Analyzer is one project-declared tool with the exact version and the
// commands that run it and report that version, so preparation can refuse a
// different tool than the project reviewed.
type Analyzer struct {
	Language       string       `json:"language"`
	Mandate        MandateClass `json:"mandate"`
	Tool           string       `json:"tool"`
	Version        string       `json:"version"`
	Command        []string     `json:"command"`
	VersionCommand []string     `json:"version_command"`
}

// Preparation is the frozen environment evidence: source snapshots, reviewed
// config and dependency digests captured before the cycle runs.
type Preparation struct {
	Sources   map[string]SourceSnapshot `json:"sources"`
	Config    ProjectConfig             `json:"config"`
	Digests   map[string]string         `json:"digests"`
	SessionID string                    `json:"session_id"`
	Prepared  time.Time                 `json:"prepared"`
}

// CheckEvidence is the recorded outcome of one acceptance check, kept with
// its command, output and exit so a later acceptance compares like with like
// and can explain a failure.
type CheckEvidence struct {
	// Command is the exact argv that ran.
	Command []string `json:"command"`
	// Output is stdout and stderr interleaved, kept as evidence; Stdout alone is what tools' machine-readable formats are parsed from.
	Output string `json:"output"`
	// Stdout is the machine-readable stream parsed for findings.
	Stdout string `json:"stdout,omitempty"`
	// Exit is the process exit code, -1 when it did not complete.
	Exit int `json:"exit"`
	// Completed reports whether the command ran to a normal exit.
	Completed bool `json:"completed"`
	// TimedOut marks evidence cut short by the configured timeout.
	TimedOut bool `json:"timed_out,omitempty"`
	// At is the UTC moment the command started.
	At time.Time `json:"at"`
}

func projectConfig(workspace string) (ProjectConfig, error) {
	var cfg ProjectConfig
	b, e := os.ReadFile(filepath.Join(workspace, ProjectConfigPath))
	if e != nil {
		return cfg, fmt.Errorf(texts.GCConfigRequiredFmt, e)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&cfg); e != nil {
		return cfg, fmt.Errorf(texts.GCConfigParseFmt, e)
	}
	if len(cfg.Locks) == 0 || len(cfg.Checks) == 0 || len(cfg.Analyzers) == 0 {
		return cfg, errors.New(texts.GCConfigIncomplete)
	}
	return cfg, nil
}
func digestFile(workspace, p string) (digest string, err error) {
	if !filepath.IsLocal(p) {
		return model.Empty, errors.New(texts.GCProjectPathRelative)
	}
	root, e := os.OpenRoot(workspace)
	if e != nil {
		return model.Empty, e
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	b, err := root.ReadFile(p)
	if err != nil {
		return model.Empty, err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// lockedBuffer interleaves stdout and stderr, which exec copies from separate goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func runPreparedWithTimeout(ctx context.Context, workspace string, argv []string, timeout time.Duration) CheckEvidence {
	ev := CheckEvidence{Command: append([]string{}, argv...), Exit: -1, At: time.Now().UTC()}
	if len(argv) == 0 {
		ev.Output = texts.GCMissingCommand
		return ev
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// A timeout must stop the tool's children too (go, linters and check runners).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Dir = workspace
	cmd.Env = append(os.Environ(), offlineToolEnv...)
	var stdout bytes.Buffer
	both := &lockedBuffer{}
	cmd.Stdout = io.MultiWriter(&stdout, both)
	cmd.Stderr = both
	e := cmd.Run()
	ev.Output, ev.Stdout = both.String(), stdout.String()
	if ctx.Err() != nil {
		ev.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		ev.Output += model.Newline + ctx.Err().Error()
		return ev
	}
	if e == nil {
		ev.Exit = 0
		ev.Completed = true
		return ev
	}
	var exit *exec.ExitError
	if errors.As(e, &exit) && ctx.Err() == nil {
		ev.Exit = exit.ExitCode()
		ev.Completed = true
	} else {
		ev.Output += model.Newline + e.Error()
	}
	return ev
}

// Prepare validates the project config, digests its locks, verifies every
// analyzer's exact version and snapshots the sources under state, so
// acceptance always compares like with like.
func Prepare(ctx context.Context, workspace, state, session string) (Preparation, error) {
	p := Preparation{SessionID: session, Prepared: time.Now().UTC(), Digests: map[string]string{}}
	cfg, e := projectConfig(workspace)
	if e != nil {
		return p, e
	}
	p.Config = cfg
	p.Digests, e = preparationDigests(workspace, cfg)
	if e != nil {
		return p, e
	}
	for _, a := range cfg.Analyzers {
		if e = validateAnalyzer(a); e != nil {
			return p, e
		}
		if e = verifyAnalyzer(ctx, workspace, a); e != nil {
			return p, e
		}
	}
	p.Sources, e = preparationSources(ctx, workspace, state, session)
	if e != nil {
		return p, e
	}
	b, e := json.Marshal(p)
	if e != nil {
		return p, e
	}
	e = os.WriteFile(filepath.Join(state, preparationFileName), b, preparationFileMode)
	return p, e
}

func preparationDigests(workspace string, cfg ProjectConfig) (map[string]string, error) {
	out := map[string]string{}
	for _, path := range append(append([]string{}, cfg.Locks...), ProjectConfigPath) {
		h, err := digestFile(workspace, path)
		if err != nil {
			return nil, err
		}
		out[path] = h
	}
	return out, nil
}

func preparationSources(ctx context.Context, workspace, state, session string) (map[string]SourceSnapshot, error) {
	// Preserve the original session baseline across idempotent preparation, so
	// preparing again in the same session keeps the baseline the cycle started
	// from.
	var old Preparation
	if bytes, err := os.ReadFile(filepath.Join(state, preparationFileName)); err == nil {
		if err = json.Unmarshal(bytes, &old); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if old.SessionID == session && old.Sources != nil {
		return old.Sources, nil
	}
	return snapshotProject(ctx, workspace)
}

func validateAnalyzer(a Analyzer) error {
	if a.Version == model.Empty || len(a.Command) == 0 || len(a.VersionCommand) == 0 {
		return errors.New(texts.GCAnalyzerVersionRequired)
	}
	if err := validateAnalyzerCommand(a.Command); err != nil {
		return err
	}
	if err := validateAnalyzerCommand(a.VersionCommand); err != nil {
		return err
	}
	if a.Language == langGo && a.Mandate == MandateDeadCode {
		return validateProductionRTA(a)
	}
	return nil
}

func validateProductionRTA(a Analyzer) error {
	args := a.Command[1:]
	if a.Command[0] == goBinary {
		if len(args) < 2 || args[0] != goTool || args[1] != toolDeadcode {
			return errors.New(texts.GCGoDeathRequiresDeadcode)
		}
		args = args[2:]
	}
	// Prevent tests from becoming roots or filters from silently hiding findings.
	if a.Tool != toolDeadcode || len(args) != 2 || args[0] != deadcodeJSONFlag || args[1] != goAllPackages {
		return errors.New(texts.GCProductionDeadcodeCommand)
	}
	return nil
}

func verifyAnalyzer(ctx context.Context, workspace string, a Analyzer) error {
	ev := runPreparedWithTimeout(ctx, workspace, a.VersionCommand, DefaultVersionTimeout)
	if !ev.Completed || ev.Exit != 0 || !strings.Contains(ev.Output, a.Version) {
		return fmt.Errorf(texts.GCAnalyzerIncompatibleFmt, a.Tool, a.Version, ev.Output)
	}
	return nil
}
func validateAnalyzerCommand(argv []string) error {
	if len(argv) == 0 {
		return errors.New(texts.GCMissingAnalyzer)
	}
	// `go tool` runs a module-pinned tool; `go list`/`go version` read the pinned version. None downloads under GOPROXY=off.
	if argv[0] == goBinary && len(argv) > 2 && (argv[1] == goTool || argv[1] == goList || argv[1] == goVersion) {
		return nil
	}
	if strings.HasPrefix(argv[0], localExecPrefix) && filepath.IsLocal(argv[0]) {
		return nil
	}
	return errors.New(texts.GCAnalyzerNotLocal)
}

// LoadPreparation reloads persisted preparation after verifying its digests:
// any dependency or config change since Prepare fails the cycle instead of
// running acceptance against a moved baseline.
func LoadPreparation(workspace, state string) (Preparation, error) {
	var p Preparation
	b, e := os.ReadFile(filepath.Join(state, preparationFileName))
	if e != nil {
		return p, fmt.Errorf(texts.GCNotPreparedFmt, e)
	}
	if e = json.Unmarshal(b, &p); e != nil {
		return p, e
	}
	for path, want := range p.Digests {
		got, e := digestFile(workspace, path)
		if e != nil || got != want {
			return p, fmt.Errorf(texts.GCPreparationChangedFmt, path)
		}
	}
	if len(p.Digests) == 0 {
		return p, errors.New(texts.GCEmptyPreparation)
	}
	return p, nil
}

// RunChecks executes the project's acceptance checks and returns one evidence
// record per check.
func RunChecks(ctx context.Context, workspace string, p Preparation) []CheckEvidence {
	var out []CheckEvidence
	for _, argv := range p.Config.Checks {
		out = append(out, runPreparedWithTimeout(ctx, workspace, argv, p.Config.CheckTimeout.orDefault(DefaultCheckTimeout)))
	}
	return out
}

// ChecksPass reports whether every check ran to completion and exited zero.
// Empty evidence fails closed.
func ChecksPass(checks []CheckEvidence) bool {
	if len(checks) == 0 {
		return false
	}
	for _, c := range checks {
		if !c.Completed || c.Exit != 0 || len(c.Command) == 0 || c.At.IsZero() {
			return false
		}
	}
	return true
}
