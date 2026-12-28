package gc

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// SymbolSnapshot identifies declarations, not files: editing a file never
// protects all its old dead symbols. Bodies and line shifts do not change identity.
type SymbolSnapshot struct {
	Name     string `json:"name"`
	Line     int    `json:"line"`
	End      int    `json:"end"`
	Exported bool   `json:"exported"`
}

// SourceSnapshot is one file's pre-session content and the function symbols
// parsed from it, so a later analysis can tell a declaration that predates
// the session from one the session introduced.
type SourceSnapshot struct {
	Content string           `json:"content"`
	Symbols []SymbolSnapshot `json:"symbols"`
}

func sourceLanguage(p string) string {
	switch filepath.Ext(p) {
	case extGo:
		return langGo
	case extTS, extTSX:
		return langTypeScript
	case extPy:
		return langPython
	}
	return model.Empty
}
func snapshotProject(ctx context.Context, workspace string) (map[string]SourceSnapshot, error) {
	out := map[string]SourceSnapshot{}
	err := filepath.WalkDir(workspace, snapshotFile(ctx, workspace, out))
	return out, err
}

func snapshotFile(ctx context.Context, workspace string, out map[string]SourceSnapshot) fs.WalkDirFunc {
	return func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(workspace, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return snapshotDirectory(d)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		lang := sourceLanguage(rel)
		if lang == model.Empty && !analysisConfig(rel) {
			return nil
		}
		item, err := readSnapshot(ctx, workspace, rel, lang)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = item
		return nil
	}
}

func snapshotDirectory(d fs.DirEntry) error {
	if slices.Contains(snapshotSkippedDirs, d.Name()) {
		return filepath.SkipDir
	}
	return nil
}

func readSnapshot(ctx context.Context, workspace, rel, lang string) (SourceSnapshot, error) {
	b, err := os.ReadFile(filepath.Join(workspace, rel))
	if err != nil {
		return SourceSnapshot{}, err
	}
	if len(b) > 2<<20 {
		return SourceSnapshot{}, fmt.Errorf(texts.GCSnapshotTooLargeFmt, rel)
	}
	item := SourceSnapshot{Content: string(b)}
	if lang != model.Empty && !IsTest(rel) {
		item.Symbols, err = readSymbols(ctx, workspace, rel, lang)
		if err != nil {
			return SourceSnapshot{}, fmt.Errorf(texts.GCASTSnapshotFmt, rel, err)
		}
	}
	return item, nil
}
func analysisConfig(p string) bool {
	b := filepath.Base(p)
	for _, name := range analysisConfigMarkers {
		if strings.Contains(strings.ToLower(b), name) {
			return true
		}
	}
	return slices.Contains(analysisConfigFiles, b)
}
func readSymbols(ctx context.Context, workspace, path, lang string) ([]SymbolSnapshot, error) {
	if lang == langGo {
		return readGoSymbols(workspace, path)
	}
	var argv []string
	if lang == langPython {
		// -I keeps the workspace off the import path, so no project module
		// shadows the standard library the parser uses.
		argv = []string{pythonVenvBinary, pythonIsolatedFlag, pythonCommandFlag, pythonSymbolScript, path}
	} else {
		// "--" keeps a leading-dash filename a positional argument, never a
		// Node option. Export status combines the modifiers of the enclosing
		// statement ("export const") with local "export { x }" lists.
		argv = []string{model.NodeBinary, nodeEvalFlag, typeScriptSymbolScript, endOfOptions, path}
	}
	ev := runPreparedWithTimeout(ctx, workspace, argv, DefaultASTTimeout)
	if !ev.Completed || ev.Exit != 0 {
		return nil, fmt.Errorf(texts.GCASTDependencyFailedFmt, ev.Output)
	}
	var out []SymbolSnapshot
	e := json.Unmarshal([]byte(ev.Stdout), &out)
	return out, e
}

func readGoSymbols(workspace, path string) ([]SymbolSnapshot, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(workspace, path), nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	out := []SymbolSnapshot{}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		out = append(out, goSymbol(fset, fn))
	}
	return out, nil
}

func goSymbol(fset *token.FileSet, fn *ast.FuncDecl) SymbolSnapshot {
	name := fn.Name.Name
	if fn.Recv != nil {
		if receiver := receiverName(fn); receiver != model.Empty {
			name = receiver + qualifiedNameSeparator + name
		}
	}
	return SymbolSnapshot{Name: name, Line: fset.Position(fn.Pos()).Line, End: fset.Position(fn.End()).Line, Exported: fn.Name.IsExported()}
}

func receiverName(fn *ast.FuncDecl) string {
	recv := fn.Recv.List[0].Type
	if star, ok := recv.(*ast.StarExpr); ok {
		recv = star.X
	}
	if id, ok := recv.(*ast.Ident); ok {
		return id.Name
	}
	return model.Empty
}

func protectSessionSymbols(ctx context.Context, workspace string, p Preparation, report *Report) error {
	current := map[string][]SymbolSnapshot{}
	for i := range report.Findings {
		f := &report.Findings[i]
		lang := sourceLanguage(f.Path)
		if lang == model.Empty {
			continue
		}
		symbols, ok := current[f.Path]
		if !ok {
			var e error
			symbols, e = readSymbols(ctx, workspace, f.Path, lang)
			if e != nil {
				return e
			}
			current[f.Path] = symbols
		}
		protectFinding(f, symbols, p.Sources[f.Path].Symbols)
	}
	return nil
}

func protectFinding(f *Finding, current, prior []SymbolSnapshot) {
	for _, symbol := range current {
		if f.Line < symbol.Line || f.Line > symbol.End {
			continue
		}
		f.Symbol = symbol.Name
		f.Exported = f.Exported || symbol.Exported
		old := slices.ContainsFunc(prior, func(previous SymbolSnapshot) bool { return previous.Name == symbol.Name })
		f.Introduced = !old
		if f.Mandate == MandateDocumentation {
			f.Introduced = false
			f.ProposalOnly = f.ProposalOnly || old
		}
		return
	}
	f.ProposalOnly = true
}

var suppression = regexp.MustCompile(`(?i)(nolint|noqa|eslint-disable|type:\s*ignore|pylint:\s*disable|istanbul ignore|pragma:\s*no cover|ruff:\s*noqa|knip-ignore)`)

// IntegrityFindings compares retained pre-session text, never proposes removing
// old suppressions, and never authorizes removing a new one autonomously.
func IntegrityFindings(ctx context.Context, workspace string, plan Plan, p Preparation) (Report, error) {
	now, e := snapshotProject(ctx, workspace)
	if e != nil {
		return Report{}, e
	}
	out := Report{Findings: []Finding{}}
	for _, path := range plan.Closure {
		after, ok := now[path]
		if !ok {
			continue
		}
		before := p.Sources[path]
		old := map[string]int{}
		for line := range strings.SplitSeq(before.Content, model.Newline) {
			old[line]++
		}
		n := 0
		for line := range strings.SplitSeq(after.Content, model.Newline) {
			n++
			if old[line] > 0 {
				old[line]--
				continue
			}
			if suppression.MatchString(line) || analysisConfig(path) && before.Content != after.Content {
				out.Findings = append(out.Findings, Finding{ID: fmt.Sprintf(integrityIDFmt, path, n), Path: path, Line: n, Language: sourceLanguage(path), Mandate: MandateAnalyzerIntegrity, Tool: toolSessionSnapshot, ToolVersion: sessionSnapshotVersion, Rule: ruleNewAnalysisOverride, Evidence: line, ProposalOnly: true, Status: statusCandidate, Investigation: investigationNone})
			}
		}
	}
	return out, nil
}
