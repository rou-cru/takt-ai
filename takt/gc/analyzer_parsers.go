package gc

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

func normalizeAnalyzer(a Analyzer, raw string) ([]Finding, error) {
	parsers := map[string]func(string) ([]Finding, error){
		toolRuff: parseRuff, toolESLint: parseESLint, toolPylint: parsePylint,
		toolGolangCI: parseGolangCI, toolDeadcode: parseDeadcode,
		toolKnip: parseKnip, toolJSCPD: parseJSCPD, toolVulture: parseVulture,
	}
	parse, ok := parsers[a.Tool]
	if !ok {
		return nil, fmt.Errorf(texts.GCUnsupportedAnalyzerFmt, a.Tool)
	}
	return parse(raw)
}

func parseRuff(raw string) ([]Finding, error) {
	var rows []struct {
		Filename, Code, Message string
		Location                struct{ Row int }
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, r := range rows {
		out = append(out, Finding{Path: r.Filename, Line: r.Location.Row, Rule: r.Code, Evidence: r.Message})
	}
	return out, nil
}

func parseESLint(raw string) ([]Finding, error) {
	var rows []struct {
		FilePath string
		Messages []struct {
			RuleID  string
			Line    int
			Message string
			Fatal   bool
		}
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, r := range rows {
		for _, m := range r.Messages {
			if m.Fatal {
				return nil, fmt.Errorf(texts.GCESLintParseFailureFmt, m.Message)
			}
			if m.RuleID == model.Empty {
				continue
			} // directive notice, not a finding
			out = append(out, Finding{Path: r.FilePath, Line: m.Line, Rule: m.RuleID, Evidence: m.Message})
		}
	}
	return out, nil
}

// pylintRow is one pylint JSON diagnostic.
type pylintRow struct {
	Path            string
	Line            int
	Message, Symbol string
	MessageID       string `json:"message-id"`
}

func parsePylint(raw string) ([]Finding, error) {
	var rows []pylintRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, r := range rows {
		if strings.HasPrefix(r.MessageID, pylintFatalPrefix) || strings.HasPrefix(r.MessageID, pylintErrorPrefix) {
			return nil, fmt.Errorf(texts.GCPylintAnalysisFailureFmt, r.Message)
		}
		out = append(out, Finding{Path: r.Path, Line: r.Line, Rule: r.MessageID, Symbol: r.Symbol, Evidence: r.Message})
	}
	return out, nil
}

func parseGolangCI(raw string) ([]Finding, error) {
	var result struct {
		Issues []struct {
			FromLinter, Text string
			Pos              struct {
				Filename string
				Line     int
			}
		}
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, r := range result.Issues {
		out = append(out, Finding{Path: r.Pos.Filename, Line: r.Pos.Line, Rule: r.FromLinter, Evidence: r.Text})
	}
	return out, nil
}

func parseDeadcode(raw string) ([]Finding, error) {
	// deadcode prints JSON null, not [], when no function is unreachable;
	// decoding into a nil slice keeps both forms valid.
	var packages []struct {
		Funcs []struct {
			Name     string
			Position struct {
				File string
				Line int
			}
		}
	}
	if err := json.Unmarshal([]byte(raw), &packages); err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, p := range packages {
		for _, f := range p.Funcs {
			if f.Name == model.Empty || f.Position.File == model.Empty || f.Position.Line < 1 {
				return nil, fmt.Errorf(texts.GCDeadcodeMissingIdentity)
			}
			out = append(out, Finding{Path: f.Position.File, Line: f.Position.Line, Symbol: f.Name, Rule: ruleUnreachable, Evidence: prompts.Default().MustRender(promptEvidenceDeadcode, nil)})
		}
	}
	return out, nil
}

func parseKnip(raw string) ([]Finding, error) {
	type located struct {
		Name string
		Line int
	}
	var result struct {
		Files  []string
		Issues []struct {
			File    string
			Files   []struct{ Name string }
			Exports []located
		}
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, err
	}
	out := []Finding{}
	unusedFile := func(path string) {
		out = append(out, Finding{Path: path, Line: 1, Rule: ruleUnusedFile, Evidence: prompts.Default().MustRender(promptEvidenceKnipUnusedFile, nil), ProposalOnly: true})
	}
	for _, p := range result.Files {
		unusedFile(p)
	}
	for _, r := range result.Issues {
		for _, f := range r.Files {
			unusedFile(f.Name)
		}
		for _, f := range r.Exports {
			out = append(out, Finding{Path: r.File, Line: f.Line, Symbol: f.Name, Rule: ruleUnusedExport, Evidence: prompts.Default().MustRender(promptEvidenceKnipUnusedExport, nil), Exported: true})
		}
	}
	return out, nil
}

func parseJSCPD(raw string) ([]Finding, error) {
	type location struct {
		Name  string
		Start int
	}
	var result struct {
		Duplicates []struct {
			FirstFile, SecondFile location
			Fragment              string
		}
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, r := range result.Duplicates {
		out = append(out, Finding{Path: r.FirstFile.Name, Line: r.FirstFile.Start, Rule: ruleDuplicate, Evidence: prompts.Default().MustRender(promptEvidenceJSCPDDuplicate, map[string]string{
			prompts.VarPath:     r.SecondFile.Name,
			prompts.VarLine:     strconv.Itoa(r.SecondFile.Start),
			prompts.VarFragment: r.Fragment,
		})})
	}
	return out, nil
}

// vulturePattern matches vulture's "path:line: message" diagnostics, so the
// tool's text output becomes findings only through this one form.
var vulturePattern = regexp.MustCompile(`^(.+):(\d+): (.+)$`)

func parseVulture(raw string) ([]Finding, error) {
	out := []Finding{}
	for line := range strings.SplitSeq(strings.TrimSpace(raw), model.Newline) {
		if line == model.Empty {
			continue
		}
		m := vulturePattern.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf(texts.GCUnrecognizedVultureDiagnosticFmt, line)
		}
		n, _ := strconv.Atoi(m[2])
		out = append(out, Finding{Path: m[1], Line: n, Rule: ruleUnused, Evidence: m[3]})
	}
	return out, nil
}
