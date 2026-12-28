package gc_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/gc"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

const (
	// oversizedSnapshotBytes is one byte over the snapshot size cap (2 MiB).
	oversizedSnapshotBytes = 2<<20 + 1
	goSource               = "package p\n\nfunc Plain() {}\n\ntype T struct{}\n\nfunc (T) Value() {}\n\nfunc (t *T) Pointer() {}\n\nfunc unexported() {\n\t_ = 1\n}\n"
	// protectedSource has Old on lines 3-5 and fresh on lines 7-9.
	protectedSource = "package p\n\nfunc Old() {\n\t_ = 1\n}\n\nfunc fresh() {\n\t_ = 1\n}\n"
)

// snapshotOf prepares root and returns the sources Prepare froze.
func snapshotOf(t *testing.T, root string) (map[string]gc.SourceSnapshot, error) {
	t.Helper()
	p, err := gc.Prepare(context.Background(), root, t.TempDir(), "s")
	return p.Sources, err
}

func snapshotPaths(sources map[string]gc.SourceSnapshot) []string {
	var paths []string
	for p := range sources {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	return paths
}

func TestPrepareSnapshotsSourcesAndAnalysisConfigsByLanguage(t *testing.T) {
	// Each language's symbols come from its own parser, so the symbol name tells which one ran.
	nodeDir := t.TempDir()
	testutil.WriteFakeTool(t, nodeDir, "node", "#!/bin/sh\necho '[{\"name\":\"ts\",\"line\":1,\"end\":1,\"exported\":true}]'\n")
	t.Setenv("PATH", nodeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := writeWorkspace(t, fixtureConfig())
	testutil.WriteFakeTool(t, filepath.Join(root, ".venv/bin"), "python", "#!/bin/sh\necho '[{\"name\":\"py\",\"line\":1,\"end\":1,\"exported\":true}]'\n")
	configs := []string{
		".eslintrc.json", "sub/.golangci.yml", "knip.json", "ruff.toml", ".pylintrc", ".jscpd.json", ".vulture",
		"pyproject.toml", "package.json", "tsconfig.json", "gc.json",
	}
	for _, name := range append([]string{"a.go", "dir/b.ts", "c.tsx", "d.py", "e.md", "noext", "README.md"}, configs...) {
		writeFixture(t, root, name, "package p\n")
	}
	writeFixture(t, root, "a.go", "package p\n\nfunc F() {}\n")

	got, err := snapshotOf(t, root)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"a.go", "dir/b.ts", "c.tsx", "d.py", ".takt/gc.json"}, configs...)
	slices.Sort(want)
	if paths := snapshotPaths(got); !slices.Equal(paths, want) {
		t.Fatalf("snapshot paths = %v, want %v", paths, want)
	}
	for path, symbol := range map[string]string{"a.go": "F", "dir/b.ts": "ts", "c.tsx": "ts", "d.py": "py"} {
		if s := got[path].Symbols; len(s) != 1 || s[0].Name != symbol {
			t.Errorf("%s symbols = %+v, want %q from its language's parser", path, s, symbol)
		}
	}
}

func TestPrepareSnapshotSkipsVendoredTreesAndSymlinks(t *testing.T) {
	root := writeWorkspace(t, fixtureConfig())
	writeFixture(t, root, "main.go", goSource)
	writeFixture(t, root, "main_test.go", "package p\n")
	writeFixture(t, root, "package.json", "{}")
	writeFixture(t, root, "notes.txt", "ignored")
	for _, dir := range []string{".git", "node_modules", ".venv", "venv", "vendor", ".codegraph"} {
		writeFixture(t, root, dir+"/hidden.go", "package p\nfunc Hidden() {}\n")
	}
	if err := os.Symlink(filepath.Join(root, "main.go"), filepath.Join(root, "link.go")); err != nil {
		t.Fatal(err)
	}

	got, err := snapshotOf(t, root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".takt/gc.json", "main.go", "main_test.go", "package.json"}; !slices.Equal(snapshotPaths(got), want) {
		t.Fatalf("snapshot paths = %v, want %v", snapshotPaths(got), want)
	}
	if got["main_test.go"].Symbols != nil {
		t.Errorf("test file symbols = %v, want none parsed", got["main_test.go"].Symbols)
	}
	if got["main.go"].Content != goSource {
		t.Error("snapshot content differs from the file")
	}
}

func TestPrepareRejectsOversizedAndBrokenSources(t *testing.T) {
	for _, tc := range []struct {
		name, file, content, want string
	}{
		{"oversized", "package.json", strings.Repeat("x", oversizedSnapshotBytes), "exceeds 2 MiB"},
		{"unparsable Go", "bad.go", "this is not go", "AST snapshot bad.go"},
		{"python without project interpreter", "mod.py", "def f(): pass\n", "AST dependency absent"},
		// The compiler is project-local, so a workspace without it fails closed.
		{"typescript without project compiler", "mod.ts", "export function f() {}\n", "AST snapshot mod.ts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeWorkspace(t, fixtureConfig())
			writeFixture(t, root, tc.file, tc.content)
			if _, err := snapshotOf(t, root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPrepareSnapshotsGoSymbolsWithReceiversAndVisibility(t *testing.T) {
	root := writeWorkspace(t, fixtureConfig())
	writeFixture(t, root, "p.go", goSource)
	// A generic receiver is not a plain identifier, so it stays off the name.
	writeFixture(t, root, "g.go", "package p\n\ntype G[T any] struct{}\n\nfunc (G[T]) Method() {}\n")
	sources, err := snapshotOf(t, root)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]gc.SymbolSnapshot{}
	for _, s := range sources["p.go"].Symbols {
		byName[s.Name] = s
	}
	for name, exported := range map[string]bool{"Plain": true, "T.Value": true, "T.Pointer": true, "unexported": false} {
		s, ok := byName[name]
		if !ok || s.Exported != exported {
			t.Errorf("symbol %q = %+v (present %v), want exported=%v", name, s, ok, exported)
		}
	}
	if u := byName["unexported"]; u.Line != 11 || u.End != 13 {
		t.Errorf("unexported spans lines %d-%d, want 11-13", u.Line, u.End)
	}
	if g := sources["g.go"].Symbols; len(g) != 1 || g[0].Name != "Method" {
		t.Fatalf("g.go symbols = %+v, want the generic receiver left off the name", g)
	}
}

// location is where a fixture analyzer reports an issue.
type location struct {
	path string
	line int
}

// golangciIssues is a golangci-lint run reporting one issue per location.
func golangciIssues(locs ...location) string {
	issues := make([]string, 0, len(locs))
	for _, l := range locs {
		issues = append(issues, fmt.Sprintf(`{"FromLinter":"l","Text":"t","Pos":{"Filename":%q,"Line":%d}}`, l.path, l.line))
	}
	return `echo '{"Issues":[` + strings.Join(issues, ",") + `]}'; exit 0`
}

// analyzeProtected analyzes p.go (and notes.md, which has no language) with
// Old as the only symbol that predates the session.
func analyzeProtected(t *testing.T, mandate gc.MandateClass, source string, locs ...location) (gc.Report, error) {
	t.Helper()
	root, plan, p := analyzerPreparation(t, mandate, "go", "golangci-lint", "p.go", golangciIssues(locs...))
	writeFixture(t, root, "p.go", source)
	plan.Closure = append(plan.Closure, "notes.md")
	p.Sources = map[string]gc.SourceSnapshot{"p.go": {Symbols: []gc.SymbolSnapshot{{Name: "Old"}}}}
	return gc.AnalyzePrepared(context.Background(), root, plan, p)
}

func findingAt(report gc.Report, at location) gc.Finding {
	for _, f := range report.Findings {
		if f.Path == at.path && f.Line == at.line {
			return f
		}
	}
	return gc.Finding{}
}

func TestAnalyzePreparedClassifiesFindingsAgainstPriorSymbols(t *testing.T) {
	type want struct {
		symbol                         string
		introduced, proposal, exported bool
	}
	for _, tc := range []struct {
		name    string
		mandate gc.MandateClass
		cases   map[location]want
	}{
		{"complexity", gc.MandateComplexity, map[location]want{
			{"p.go", 4}:     {"Old", false, false, true},   // pre-existing symbol
			{"p.go", 8}:     {"fresh", true, false, false}, // introduced this session
			{"p.go", 6}:     {"", false, true, false},      // outside every symbol
			{"notes.md", 1}: {"", false, false, false},     // no language: left untouched
		}},
		{"documentation", gc.MandateDocumentation, map[location]want{
			{"p.go", 4}: {"Old", false, true, true},     // old symbol is proposal-only
			{"p.go", 8}: {"fresh", false, false, false}, // new symbol is never "introduced"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var locs []location
			for loc := range tc.cases {
				locs = append(locs, loc)
			}
			report, err := analyzeProtected(t, tc.mandate, protectedSource, locs...)
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Findings) != len(tc.cases) {
				t.Fatalf("findings = %+v, want %d", report.Findings, len(tc.cases))
			}
			for loc, w := range tc.cases {
				f := findingAt(report, loc)
				if got := (want{f.Symbol, f.Introduced, f.ProposalOnly, f.Exported}); got != w {
					t.Errorf("finding %s:%d = %+v, want %+v", loc.path, loc.line, got, w)
				}
			}
		})
	}
	t.Run("unparsable source fails", func(t *testing.T) {
		if _, err := analyzeProtected(t, gc.MandateComplexity, "broken", location{"p.go", 1}); err == nil {
			t.Fatal("error = nil")
		}
	})
}

func TestIntegrityFindingsFlagsNewSuppressionsAndConfigEdits(t *testing.T) {
	root := t.TempDir()
	before := "package p\n\nfunc a() {} //nolint:unused\n\nfunc b() {}\n"
	writeFixture(t, root, "p.go", before)
	writeFixture(t, root, "package.json", `{"a":1}`)
	writeFixture(t, root, "untouched.go", "package p\n")
	prepared := gc.Preparation{Sources: map[string]gc.SourceSnapshot{
		"p.go":          {Content: before},
		"package.json":  {Content: `{"a":1}`},
		"untouched.go":  {Content: "package p\n"},
		"deleted.go":    {Content: "package p\n"},
		"unlisted.go":   {Content: "package p\n"},
		"config-new.md": {},
	}}
	plan := gc.Plan{Closure: []string{"p.go", "package.json", "untouched.go", "deleted.go", "missing-in-closure.go"}}

	// Nothing changed: an old suppression is never proposed for removal.
	report, err := gc.IntegrityFindings(context.Background(), root, plan, prepared)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("findings = %+v, want none for an unchanged tree", report.Findings)
	}

	// A new suppression and an edited analysis config are flagged.
	writeFixture(t, root, "p.go", before+"func c() {} // noqa\nfunc d() {} // Nolint\n")
	writeFixture(t, root, "package.json", `{"a":2}`)
	report, err = gc.IntegrityFindings(context.Background(), root, plan, prepared)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range report.Findings {
		ids = append(ids, f.ID)
		if !f.ProposalOnly || f.Mandate != gc.MandateAnalyzerIntegrity || f.Rule != "new-analysis-override" || f.Status != "candidate" {
			t.Errorf("finding %+v is not a proposal-only integrity candidate", f)
		}
	}
	slices.Sort(ids)
	want := []string{"integrity:p.go:6", "integrity:p.go:7", "integrity:package.json:1"}
	if !slices.Equal(ids, want) {
		t.Fatalf("finding ids = %v, want %v", ids, want)
	}

	t.Run("unsnapshotable workspace", func(t *testing.T) {
		if _, err := gc.IntegrityFindings(context.Background(), filepath.Join(t.TempDir(), "absent"), plan, prepared); err == nil {
			t.Fatal("error = nil")
		}
	})
}
