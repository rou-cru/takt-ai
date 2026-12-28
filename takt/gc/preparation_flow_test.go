package gc_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/gc"
)

const (
	// fixtureToolVersion is the analyzer version the fixture's version script reports.
	fixtureToolVersion = "1.2.3"
	// preparationFile is the persisted preparation's name inside the state directory.
	preparationFile = "gc-preparation.json"
)

// fixtureConfig is a valid project configuration whose analyzer is a
// project-local script, so no global tool or download is involved.
func fixtureConfig() gc.ProjectConfig {
	return gc.ProjectConfig{
		Locks:  []string{"lock.txt"},
		Checks: [][]string{{"./check.sh"}},
		Analyzers: []gc.Analyzer{{
			Language: "python", Mandate: gc.MandateComplexity, Tool: "fixture", Version: fixtureToolVersion,
			Command: []string{"./analyze.sh"}, VersionCommand: []string{"./version.sh"},
		}},
	}
}

func configJSON(t *testing.T, cfg gc.ProjectConfig) string {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// writeWorkspace lays out a workspace that Prepare accepts.
func writeWorkspace(t *testing.T, cfg gc.ProjectConfig) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, root, ".takt/gc.json", configJSON(t, cfg))
	writeFixture(t, root, "lock.txt", "pinned")
	writeFixture(t, root, "version.sh", "#!/bin/sh\necho fixture "+fixtureToolVersion+"\n")
	writeFixture(t, root, "analyze.sh", "#!/bin/sh\nexit 0\n")
	writeFixture(t, root, "check.sh", "#!/bin/sh\necho checked\n")
	return root
}

func TestPrepareRejectsInvalidProjectConfig(t *testing.T) {
	with := func(mutate func(*gc.ProjectConfig)) string {
		cfg := fixtureConfig()
		mutate(&cfg)
		return configJSON(t, cfg)
	}
	cases := map[string]func(*testing.T, string){
		"missing file": func(t *testing.T, root string) { _ = os.Remove(filepath.Join(root, ".takt/gc.json")) },
		"unknown field": func(t *testing.T, root string) {
			writeFixture(t, root, ".takt/gc.json", strings.Replace(configJSON(t, fixtureConfig()), "{", `{"surprise":true,`, 1))
		},
		"not json": func(t *testing.T, root string) { writeFixture(t, root, ".takt/gc.json", `nope`) },
		"no analyzers": func(t *testing.T, root string) {
			writeFixture(t, root, ".takt/gc.json", with(func(c *gc.ProjectConfig) { c.Analyzers = nil }))
		},
		"bad timeout": func(t *testing.T, root string) {
			writeFixture(t, root, ".takt/gc.json", strings.Replace(configJSON(t, fixtureConfig()), "{", `{"check_timeout":"soon",`, 1))
		},
		"non-positive timeout": func(t *testing.T, root string) {
			writeFixture(t, root, ".takt/gc.json", strings.Replace(configJSON(t, fixtureConfig()), "{", `{"analyzer_timeout":"-1s",`, 1))
		},
		"zero timeout": func(t *testing.T, root string) {
			writeFixture(t, root, ".takt/gc.json", strings.Replace(configJSON(t, fixtureConfig()), "{", `{"check_timeout":"0s",`, 1))
		},
	}
	for name, sabotage := range cases {
		t.Run(name, func(t *testing.T) {
			root := writeWorkspace(t, fixtureConfig())
			sabotage(t, root)
			if _, err := gc.Prepare(context.Background(), root, t.TempDir(), "s"); err == nil {
				t.Fatal("Prepare() error = nil, want a rejection")
			}
		})
	}
	p, err := gc.Prepare(context.Background(), writeWorkspace(t, fixtureConfig()), t.TempDir(), "s")
	if err != nil || p.Config.Analyzers[0].Tool != "fixture" {
		t.Fatalf("Prepare(valid) = %+v, %v", p.Config, err)
	}
}

func TestPrepareDigestsLocks(t *testing.T) {
	root, state := writeWorkspace(t, fixtureConfig()), t.TempDir()
	p, err := gc.Prepare(context.Background(), root, state, "s")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("pinned"))
	got := p.Digests["lock.txt"]
	if want := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("digest = %q, want the hex SHA-256 %q", got, want)
	}
	again, err := gc.Prepare(context.Background(), root, state, "s")
	if err != nil || again.Digests["lock.txt"] != got {
		t.Errorf("digest not stable: %q vs %q (%v)", got, again.Digests["lock.txt"], err)
	}
	writeFixture(t, root, "lock.txt", "changed")
	changed, err := gc.Prepare(context.Background(), root, state, "s")
	if err != nil || changed.Digests["lock.txt"] == got {
		t.Errorf("digest unchanged after the content changed (%v)", err)
	}
	for _, escape := range []string{"../outside", "/etc/passwd"} {
		cfg := fixtureConfig()
		cfg.Locks = []string{escape}
		if _, err := gc.Prepare(context.Background(), writeWorkspace(t, cfg), t.TempDir(), "s"); err == nil {
			t.Errorf("Prepare() with lock %q error = nil, want a non-local path rejection", escape)
		}
	}
}

func TestRunChecksRecordsEvidenceOfEachOutcome(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "ok.sh", "#!/bin/sh\necho out; echo err >&2\n")
	writeFixture(t, root, "fail.sh", "#!/bin/sh\necho boom; exit 3\n")
	ctx := context.Background()
	run := func(ctx context.Context, argv ...string) gc.CheckEvidence {
		return gc.RunChecks(ctx, root, gc.Preparation{Config: gc.ProjectConfig{Checks: [][]string{argv}}})[0]
	}

	if ev := run(ctx); ev.Completed || ev.Exit != -1 || ev.Output != "missing command" {
		t.Errorf("empty argv evidence = %+v", ev)
	}

	ev := run(ctx, "./ok.sh")
	if !ev.Completed || ev.Exit != 0 || strings.TrimSpace(ev.Stdout) != "out" || !strings.Contains(ev.Output, "err") || ev.At.IsZero() {
		t.Errorf("success evidence = %+v, want stdout kept apart from the interleaved output", ev)
	}

	ev = run(ctx, "./fail.sh")
	if !ev.Completed || ev.Exit != 3 || !strings.Contains(ev.Output, "boom") {
		t.Errorf("failing evidence = %+v, want a completed run with exit 3", ev)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if ev = run(cancelled, "./ok.sh"); ev.Completed || ev.TimedOut {
		t.Errorf("cancelled evidence = %+v, want an incomplete, non-timeout run", ev)
	}

	if ev = run(ctx, "./absent.sh"); ev.Completed || ev.Exit != -1 {
		t.Errorf("unstartable evidence = %+v, want an incomplete run", ev)
	}
}

func TestPrepareRecordsFrozenEvidenceAndKeepsBaselinePerSession(t *testing.T) {
	root := writeWorkspace(t, fixtureConfig())
	writeFixture(t, root, "notes.json", "{}") // not a source or analysis config: never snapshotted
	writeFixture(t, root, "package.json", "before")
	state := t.TempDir()

	p, err := gc.Prepare(context.Background(), root, state, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Digests["lock.txt"]; !ok {
		t.Errorf("Digests = %v, want the lock digested", p.Digests)
	}
	if _, ok := p.Digests[".takt/gc.json"]; !ok {
		t.Errorf("Digests = %v, want the reviewed config digested", p.Digests)
	}
	if got := p.Sources["package.json"].Content; got != "before" {
		t.Errorf("Sources[package.json] = %q, want the snapshotted content", got)
	}
	if _, ok := p.Sources["notes.json"]; ok {
		t.Error("an unrelated file was snapshotted")
	}

	// The baseline of a session survives idempotent re-preparation.
	writeFixture(t, root, "package.json", "after")
	again, err := gc.Prepare(context.Background(), root, state, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Sources["package.json"].Content; got != "before" {
		t.Errorf("re-prepare rebaselined to %q, want the original session baseline", got)
	}
	// A new session takes a fresh snapshot.
	fresh, err := gc.Prepare(context.Background(), root, state, "s2")
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.Sources["package.json"].Content; got != "after" {
		t.Errorf("new session baseline = %q, want the current content", got)
	}

	loaded, err := gc.LoadPreparation(root, state)
	if err != nil || loaded.SessionID != "s2" {
		t.Fatalf("LoadPreparation() = session %q, %v; want s2", loaded.SessionID, err)
	}
}

func TestPrepareRejections(t *testing.T) {
	cases := map[string]func(*testing.T, string, string){
		"no reviewed config": func(t *testing.T, root, _ string) { _ = os.Remove(filepath.Join(root, ".takt/gc.json")) },
		"lock file missing":  func(t *testing.T, root, _ string) { _ = os.Remove(filepath.Join(root, "lock.txt")) },
		"version mismatch": func(t *testing.T, root, _ string) {
			writeFixture(t, root, "version.sh", "#!/bin/sh\necho fixture 9.9.9\n")
		},
		"version script fails": func(t *testing.T, root, _ string) {
			writeFixture(t, root, "version.sh", "#!/bin/sh\nexit 1\n")
		},
		"corrupt earlier preparation": func(t *testing.T, _, state string) {
			writeFixture(t, state, preparationFile, "{ nope")
		},
		"unreadable earlier preparation": func(t *testing.T, _, state string) {
			if err := os.MkdirAll(filepath.Join(state, preparationFile), 0o755); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, sabotage := range cases {
		t.Run(name, func(t *testing.T) {
			root, state := writeWorkspace(t, fixtureConfig()), t.TempDir()
			sabotage(t, root, state)
			if _, err := gc.Prepare(context.Background(), root, state, "s"); err == nil {
				t.Fatal("Prepare() error = nil, want a rejection")
			}
		})
	}
	t.Run("state directory missing", func(t *testing.T) {
		root := writeWorkspace(t, fixtureConfig())
		if _, err := gc.Prepare(context.Background(), root, filepath.Join(t.TempDir(), "absent"), "s"); err == nil {
			t.Fatal("Prepare() into a missing state directory error = nil")
		}
	})
}

func TestPrepareValidatesAnalyzers(t *testing.T) {
	valid := func(mutate func(*gc.Analyzer)) gc.Analyzer {
		a := gc.Analyzer{Language: "python", Mandate: gc.MandateComplexity, Tool: "x", Version: fixtureToolVersion, Command: []string{"./run"}, VersionCommand: []string{"./version.sh"}}
		mutate(&a)
		return a
	}
	rta := func(command ...string) func(*gc.Analyzer) {
		return func(a *gc.Analyzer) {
			a.Language, a.Mandate, a.Tool, a.Command = "go", gc.MandateDeadCode, "deadcode", command
		}
	}
	cases := []struct {
		name   string
		mutate func(*gc.Analyzer)
		ok     bool
	}{
		{"local scripts", func(*gc.Analyzer) {}, true},
		{"missing version", func(a *gc.Analyzer) { a.Version = "" }, false},
		{"missing command", func(a *gc.Analyzer) { a.Command = nil }, false},
		{"missing version command", func(a *gc.Analyzer) { a.VersionCommand = nil }, false},
		{"global command", func(a *gc.Analyzer) { a.Command = []string{"eslint", "."} }, false},
		// A global probe that would pass the version check, so only the command rule rejects it.
		{"global version command", func(a *gc.Analyzer) { a.VersionCommand = []string{"sh", "-c", "echo " + fixtureToolVersion} }, false},
		{"escaping local path", func(a *gc.Analyzer) { a.Command = []string{"./../evil"} }, false},
		{"go tool", func(a *gc.Analyzer) { a.Command = []string{"go", "tool", "staticcheck"} }, true},
		{"production RTA via go tool", rta("go", "tool", "deadcode", "-json", "./..."), true},
		{"production RTA via local binary", rta("./deadcode", "-json", "./..."), true},
		{"RTA with tests as roots", rta("./deadcode", "-test", "-json", "./..."), false},
		{"RTA with a filter", rta("./deadcode", "-json", "./cmd/..."), false},
		{"RTA through go without tool", rta("go", "run", "deadcode"), false},
		{"RTA go tool of another tool", rta("go", "tool", "vet", "-json", "./..."), false},
		{"RTA under another tool name", func(a *gc.Analyzer) {
			rta("./deadcode", "-json", "./...")(a)
			a.Tool = "other"
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fixtureConfig()
			cfg.Analyzers = []gc.Analyzer{valid(tc.mutate)}
			_, err := gc.Prepare(context.Background(), writeWorkspace(t, cfg), t.TempDir(), "s")
			if (err == nil) != tc.ok {
				t.Fatalf("Prepare() error = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestLoadPreparationFailsClosed(t *testing.T) {
	root := writeWorkspace(t, fixtureConfig())
	state := t.TempDir()
	if _, err := gc.LoadPreparation(root, state); err == nil || !strings.Contains(err.Error(), "not prepared") {
		t.Fatalf("LoadPreparation(unprepared) error = %v", err)
	}
	prepared, err := gc.Prepare(context.Background(), root, state, "s")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("intact", func(t *testing.T) {
		if _, err := gc.LoadPreparation(root, state); err != nil {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("corrupt state", func(t *testing.T) {
		broken := t.TempDir()
		writeFixture(t, broken, preparationFile, "{ nope")
		if _, err := gc.LoadPreparation(root, broken); err == nil {
			t.Fatal("error = nil")
		}
	})
	t.Run("no digests", func(t *testing.T) {
		empty := t.TempDir()
		writeFixture(t, empty, preparationFile, `{"digests":{}}`)
		if _, err := gc.LoadPreparation(root, empty); err == nil || !strings.Contains(err.Error(), "empty preparation evidence") {
			t.Fatalf("error = %v, want the empty-evidence rejection", err)
		}
	})
	t.Run("invalid timeout in state", func(t *testing.T) {
		// Intact digests, so the timeout is the only thing wrong.
		bad := t.TempDir()
		raw, err := json.Marshal(prepared)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, bad, preparationFile, strings.Replace(string(raw), `"config":{`, `"config":{"check_timeout":"never",`, 1))
		if _, err := gc.LoadPreparation(root, bad); err == nil {
			t.Fatal("error = nil")
		}
	})
	t.Run("dependency changed", func(t *testing.T) {
		writeFixture(t, root, "lock.txt", "drifted")
		if _, err := gc.LoadPreparation(root, state); err == nil || !strings.Contains(err.Error(), "changed: lock.txt") {
			t.Fatalf("error = %v, want the drifted dependency named", err)
		}
	})
}

func TestRunChecksAndChecksPass(t *testing.T) {
	root := writeWorkspace(t, fixtureConfig())
	writeFixture(t, root, "red.sh", "#!/bin/sh\nexit 1\n")
	ctx := context.Background()

	green := gc.Preparation{Config: fixtureConfig()}
	if ev := gc.RunChecks(ctx, root, green); len(ev) != 1 || !gc.ChecksPass(ev) {
		t.Errorf("green checks = %+v, want one passing record", ev)
	}

	red := gc.Preparation{Config: fixtureConfig()}
	red.Config.Checks = [][]string{{"./check.sh"}, {"./red.sh"}}
	ev := gc.RunChecks(ctx, root, red)
	if len(ev) != 2 || gc.ChecksPass(ev) || ev[1].Exit != 1 {
		t.Errorf("mixed checks = %+v, want two records and a failing verdict", ev)
	}
}

func TestChecksPassFailsClosed(t *testing.T) {
	now := time.Now()
	pass := gc.CheckEvidence{Command: []string{"c"}, Completed: true, At: now}
	cases := map[string][]gc.CheckEvidence{
		"no evidence":       nil,
		"incomplete":        {{Command: []string{"c"}, At: now}},
		"non-zero exit":     {{Command: []string{"c"}, Completed: true, Exit: 2, At: now}},
		"no command":        {{Completed: true, At: now}},
		"no timestamp":      {{Command: []string{"c"}, Completed: true}},
		"one bad among ok":  {pass, {Command: []string{"d"}, Completed: true, Exit: 1, At: now}},
		"failing after ok":  {pass, pass, {Command: []string{"d"}, At: now}},
		"failing at first":  {{Command: []string{"d"}, At: now}, pass},
		"zero value record": {{}},
	}
	for name, evidence := range cases {
		if gc.ChecksPass(evidence) {
			t.Errorf("ChecksPass(%s) = true, want false", name)
		}
	}
	if !gc.ChecksPass([]gc.CheckEvidence{pass, pass}) {
		t.Error("ChecksPass(all green) = false, want true")
	}
}
