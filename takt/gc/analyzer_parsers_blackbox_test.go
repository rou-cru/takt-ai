package gc_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

func writeAnalyzerFixture(t *testing.T, root, name, content string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
}

// analyzerPreparation wires a single project-declared analyzer whose command
// is a fake "./analyzer" shell script standing in for the real ruff/eslint/
// pylint/golangci-lint/knip/jscpd/vulture binary — the same fake-external-
// tool convention deadcode_test.go's fakePreparation already established for
// deadcode. Each parser it exercises (analyzer_parsers.go) is otherwise only
// reachable through a real subprocess, so this is the black-box seam for it.
func analyzerPreparation(t *testing.T, mandate gc.MandateClass, lang, tool, sourceFile, script string) (string, gc.Plan, gc.Preparation) {
	t.Helper()
	root, state := t.TempDir(), t.TempDir()
	writeAnalyzerFixture(t, root, "lock.txt", "v1\n")
	testutil.WriteFakeTool(t, root, "analyzer", "#!/bin/sh\nif [ \"$1\" = version ]; then echo fixture-v1; exit 0; fi\n"+script+"\n")

	// AnalyzePrepared's own protectSessionSymbols step AST-snapshots every
	// finding's file, independent of the analyzer under test: for go via
	// go/parser directly (needs the real file on disk), for python/typescript
	// via a real project-local ./.venv/bin/python or "node" on PATH. Fake
	// those the same way as the analyzer binary itself — external tools
	// standing behind a seam, not business logic.
	switch lang {
	case "go":
		writeAnalyzerFixture(t, root, sourceFile, "package fixture\n\nfunc F() {}\n")
	case "python":
		testutil.WriteFakeTool(t, filepath.Join(root, ".venv/bin"), "python", "#!/bin/sh\necho '[]'\n")
	case "typescript":
		nodeDir := t.TempDir()
		testutil.WriteFakeTool(t, nodeDir, "node", "#!/bin/sh\necho '[]'\n")
		t.Setenv("PATH", nodeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	cfg := gc.ProjectConfig{
		Locks:  []string{"lock.txt"},
		Checks: [][]string{{"/bin/sh", "-c", "exit 0"}},
		Analyzers: []gc.Analyzer{{
			Language: lang, Mandate: mandate, Tool: tool, Version: "fixture-v1",
			Command: []string{"./analyzer", "-json"}, VersionCommand: []string{"./analyzer", "version"},
		}},
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeAnalyzerFixture(t, root, ".takt/gc.json", string(b))
	p, err := gc.Prepare(context.Background(), root, state, "s")
	if err != nil {
		t.Fatal(err)
	}
	plan := gc.Plan{Request: gc.Request{SessionID: "s", CycleID: "c", Mandate: mandate}, Closure: []string{sourceFile}}
	return root, plan, p
}

func runAnalyzer(t *testing.T, mandate gc.MandateClass, lang, tool, sourceFile, script string) (gc.Report, error) {
	t.Helper()
	root, plan, p := analyzerPreparation(t, mandate, lang, tool, sourceFile, script)
	return gc.AnalyzePrepared(context.Background(), root, plan, p)
}

func TestAnalyzerParsersProduceFindingsFromToolOutput(t *testing.T) {
	for _, tc := range []struct {
		name, lang, tool, file, script string
		mandate                        gc.MandateClass
		check                          func(t *testing.T, f gc.Finding)
	}{
		{
			name: "ruff", lang: "python", tool: "ruff", file: "a.py", mandate: gc.MandateComplexity,
			script: `echo '[{"Filename":"a.py","Code":"E1","Message":"bad","Location":{"Row":3}}]'; exit 0`,
			check: func(t *testing.T, f gc.Finding) {
				if f.Line != 3 || f.Rule != "E1" || f.Evidence != "bad" {
					t.Fatalf("ruff finding = %+v", f)
				}
			},
		},
		{
			name: "eslint", lang: "typescript", tool: "eslint", file: "a.ts", mandate: gc.MandateComplexity,
			script: `echo '[{"FilePath":"a.ts","Messages":[{"RuleID":"no-unused","Line":2,"Message":"m"}]}]'; exit 0`,
			check: func(t *testing.T, f gc.Finding) {
				if f.Line != 2 || f.Rule != "no-unused" || f.Evidence != "m" {
					t.Fatalf("eslint finding = %+v", f)
				}
			},
		},
		{
			name: "pylint", lang: "python", tool: "pylint", file: "a.py", mandate: gc.MandateComplexity,
			script: `echo '[{"Path":"a.py","Line":4,"Message":"msg","Symbol":"sym","message-id":"C0111"}]'; exit 0`,
			check: func(t *testing.T, f gc.Finding) {
				if f.Line != 4 || f.Rule != "C0111" || f.Symbol != "sym" || f.Evidence != "msg" {
					t.Fatalf("pylint finding = %+v", f)
				}
			},
		},
		{
			name: "golangci-lint", lang: "go", tool: "golangci-lint", file: "a.go", mandate: gc.MandateComplexity,
			script: `echo '{"Issues":[{"FromLinter":"govet","Text":"t","Pos":{"Filename":"a.go","Line":5}}]}'; exit 0`,
			check: func(t *testing.T, f gc.Finding) {
				if f.Line != 5 || f.Rule != "govet" || f.Evidence != "t" {
					t.Fatalf("golangci-lint finding = %+v", f)
				}
			},
		},
		{
			name: "knip", lang: "typescript", tool: "knip", file: "a.ts", mandate: gc.MandateComplexity,
			script: `echo '{"Issues":[{"File":"a.ts","Exports":[{"Name":"Foo","Line":6}]}]}'; exit 0`,
			check: func(t *testing.T, f gc.Finding) {
				if f.Line != 6 || f.Rule != "unused-export" || f.Symbol != "Foo" || !f.Exported {
					t.Fatalf("knip finding = %+v", f)
				}
			},
		},
		{
			name: "jscpd", lang: "typescript", tool: "jscpd", file: "a.ts", mandate: gc.MandateDuplication,
			script: `echo '{"Duplicates":[{"FirstFile":{"Name":"a.ts","Start":1},"SecondFile":{"Name":"b.ts","Start":9},"Fragment":"dup"}]}'; exit 0`,
			check: func(t *testing.T, f gc.Finding) {
				if f.Line != 1 || f.Rule != "duplicate" {
					t.Fatalf("jscpd finding = %+v", f)
				}
			},
		},
		{
			name: "vulture", lang: "python", tool: "vulture", file: "a.py", mandate: gc.MandateComplexity,
			script: `echo 'a.py:7: unused variable (v)'; exit 0`,
			check: func(t *testing.T, f gc.Finding) {
				if f.Line != 7 || f.Rule != "unused" {
					t.Fatalf("vulture finding = %+v", f)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := runAnalyzer(t, tc.mandate, tc.lang, tc.tool, tc.file, tc.script)
			if err != nil {
				t.Fatalf("AnalyzePrepared() error = %v", err)
			}
			if len(report.Findings) != 1 {
				t.Fatalf("Findings = %+v, want exactly one", report.Findings)
			}
			tc.check(t, report.Findings[0])
		})
	}
}

func TestAnalyzerParsersRejectInvalidOutput(t *testing.T) {
	for _, tc := range []struct {
		name, lang, tool, file string
		mandate                gc.MandateClass
		script                 string
	}{
		{"ruff malformed", "python", "ruff", "a.py", gc.MandateComplexity, `echo 'not json'; exit 0`},
		{"eslint fatal", "typescript", "eslint", "a.ts", gc.MandateComplexity, `echo '[{"FilePath":"a.ts","Messages":[{"Fatal":true,"Message":"parse error"}]}]'; exit 0`},
		{"pylint fatal", "python", "pylint", "a.py", gc.MandateComplexity, `echo '[{"Path":"a.py","Line":1,"Message":"crash","message-id":"E0001"}]'; exit 0`},
		{"golangci-lint malformed", "go", "golangci-lint", "a.go", gc.MandateComplexity, `echo 'not json'; exit 0`},
		{"knip malformed", "typescript", "knip", "a.ts", gc.MandateComplexity, `echo 'not json'; exit 0`},
		{"jscpd malformed", "typescript", "jscpd", "a.ts", gc.MandateDuplication, `echo 'not json'; exit 0`},
		{"eslint malformed", "typescript", "eslint", "a.ts", gc.MandateComplexity, `echo 'not json'; exit 0`},
		{"pylint malformed", "python", "pylint", "a.py", gc.MandateComplexity, `echo 'not json'; exit 0`},
		{"vulture unrecognized", "python", "vulture", "a.py", gc.MandateComplexity, `echo 'not a vulture line'; exit 0`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := runAnalyzer(t, tc.mandate, tc.lang, tc.tool, tc.file, tc.script); err == nil {
				t.Fatal("AnalyzePrepared() error = nil, want an error for invalid tool output")
			}
		})
	}
}

func TestAnalyzerRejectsUnknownTool(t *testing.T) {
	_, err := runAnalyzer(t, gc.MandateComplexity, "python", "mystery", "a.py", `echo '[]'; exit 0`)
	if err == nil || !strings.Contains(err.Error(), `unsupported analyzer "mystery"`) {
		t.Errorf("AnalyzePrepared() error = %v, want the unsupported tool named", err)
	}
}

func TestESLintSurfacesFatalMessagesAndSkipsDirectiveNotices(t *testing.T) {
	_, err := runAnalyzer(t, gc.MandateComplexity, "typescript", "eslint", "a.ts",
		`echo '[{"filePath":"a.ts","messages":[{"fatal":true,"message":"Unexpected token"}]}]'; exit 0`)
	if err == nil || !strings.Contains(err.Error(), "Unexpected token") {
		t.Errorf("fatal message error = %v, want the parse failure surfaced", err)
	}
	report, err := runAnalyzer(t, gc.MandateComplexity, "typescript", "eslint", "a.ts",
		`echo '[{"filePath":"a.ts","messages":[{"message":"Unused directive"},{"ruleId":"no-unused-vars","line":4,"message":"unused"}]}]'; exit 0`)
	if err != nil {
		t.Fatal(err)
	}
	if f := report.Findings; len(f) != 1 || f[0].Rule != "no-unused-vars" || f[0].Line != 4 || f[0].Path != "a.ts" {
		t.Errorf("findings = %+v, want only the rule-backed message", f)
	}
}

func TestPylintFailsOnFatalAndErrorMessages(t *testing.T) {
	for _, id := range []string{"F0001", "E0602"} {
		script := `echo '[{"path":"a.py","line":1,"message":"cannot import","symbol":"x","message-id":"` + id + `"}]'; exit 0`
		if _, err := runAnalyzer(t, gc.MandateComplexity, "python", "pylint", "a.py", script); err == nil || !strings.Contains(err.Error(), "pylint analysis failure") {
			t.Errorf("pylint %s error = %v, want an analysis failure", id, err)
		}
	}
}

func TestKnipReportsUnusedFilesAndExports(t *testing.T) {
	script := `echo '{"files":["dead.ts"],"issues":[{"file":"lib.ts","files":[{"name":"orphan.ts"}],"exports":[{"name":"helper","line":7}]}]}'; exit 0`
	root, plan, p := analyzerPreparation(t, gc.MandateComplexity, "typescript", "knip", "lib.ts", script)
	// Every file holds one unexported symbol covering its lines, so the
	// proposal-only and exported flags can only come from knip's own output.
	nodeDir := t.TempDir()
	testutil.WriteFakeTool(t, nodeDir, "node", "#!/bin/sh\necho '[{\"name\":\"helper\",\"line\":1,\"end\":10,\"exported\":false}]'\n")
	t.Setenv("PATH", nodeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	plan.Closure = []string{"dead.ts", "lib.ts", "orphan.ts"}
	report, err := gc.AnalyzePrepared(context.Background(), root, plan, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 3 {
		t.Fatalf("findings = %+v, want three", report.Findings)
	}
	var unusedFiles []string
	for _, f := range report.Findings {
		switch f.Rule {
		case "unused-file":
			unusedFiles = append(unusedFiles, f.Path)
			if !f.ProposalOnly || f.Line != 1 {
				t.Errorf("unused-file finding = %+v, want a proposal-only file finding", f)
			}
		case "unused-export":
			if f.Symbol != "helper" || f.Path != "lib.ts" || f.Line != 7 || !f.Exported {
				t.Errorf("unused-export finding = %+v", f)
			}
		default:
			t.Errorf("unexpected finding %+v", f)
		}
	}
	slices.Sort(unusedFiles)
	if !slices.Equal(unusedFiles, []string{"dead.ts", "orphan.ts"}) {
		t.Errorf("unused files = %v, want dead.ts and orphan.ts", unusedFiles)
	}
}

func TestVultureSkipsBlankLinesAndRejectsGarbage(t *testing.T) {
	root, plan, p := analyzerPreparation(t, gc.MandateComplexity, "python", "vulture", "a.py",
		`printf 'a.py:3: unused function (f)\n\nb.py:9: unused import (os)\n'; exit 0`)
	plan.Closure = []string{"a.py", "b.py"}
	report, err := gc.AnalyzePrepared(context.Background(), root, plan, p)
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]int{}
	for _, f := range report.Findings {
		if f.Rule != "unused" {
			t.Errorf("finding = %+v, want rule unused", f)
		}
		lines[f.Path] = f.Line
	}
	if len(report.Findings) != 2 || lines["a.py"] != 3 || lines["b.py"] != 9 {
		t.Errorf("findings = %+v, want a.py:3 and b.py:9", report.Findings)
	}
	if _, err := runAnalyzer(t, gc.MandateComplexity, "python", "vulture", "a.py", `echo 'this is not a diagnostic'; exit 0`); err == nil || !strings.Contains(err.Error(), "unrecognized vulture diagnostic") {
		t.Errorf("garbage line error = %v", err)
	}
	if report, err := runAnalyzer(t, gc.MandateComplexity, "python", "vulture", "a.py", `echo '  '; exit 0`); err != nil || len(report.Findings) != 0 {
		t.Errorf("blank output = %+v, %v; want no findings", report.Findings, err)
	}
}

// ruffAt is a ruff run reporting one issue at path (a shell expression).
func ruffAt(path string) string {
	return `echo "[{\"Filename\":\"` + path + `\",\"Code\":\"E1\",\"Message\":\"m\",\"Location\":{\"Row\":1}}]"; exit 0`
}

func TestAnalyzerRejectsFindingPathsOutsideWorkspace(t *testing.T) {
	for _, path := range []string{"../outside.py", "nested/../../outside.py", "./../outside.py"} {
		_, err := runAnalyzer(t, gc.MandateComplexity, "python", "ruff", "a.py", ruffAt(path))
		if err == nil || !strings.Contains(err.Error(), "escapes workspace") {
			t.Errorf("finding at %q: error = %v, want a workspace escape rejection", path, err)
		}
	}
}

func TestAnalyzerNormalizesFindingPathsInsideWorkspace(t *testing.T) {
	// The analyzer runs in the workspace, so $PWD is the workspace root.
	report, err := runAnalyzer(t, gc.MandateComplexity, "python", "ruff", "a.py", ruffAt("$PWD/nested/../a.py"))
	if err != nil || len(report.Findings) != 1 || report.Findings[0].Path != "a.py" {
		t.Fatalf("findings = %+v, %v; want one finding at a.py", report.Findings, err)
	}
}
