package gc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

const (
	// pylintConventionExitMask contains pylint's convention and warning bits accepted as success.
	pylintConventionExitMask = 4 | 8 | 16
)

// AnalyzePrepared never installs tools: incomplete coverage, timeout and
// failed tools return errors, never a successful empty report.
func AnalyzePrepared(ctx context.Context, workspace string, plan Plan, p Preparation) (Report, error) {
	if plan.Mandate == MandateAnalyzerIntegrity {
		return IntegrityFindings(ctx, workspace, plan, p)
	}
	out, langs := analysisScope(plan)
	for _, lang := range []string{langGo, langTypeScript, langPython} {
		if !langs[lang] {
			continue
		}
		analyzers, err := analyzersFor(p.Config, lang, plan.Mandate)
		if err != nil {
			recordCoverageGap(&out, plan, lang, err.Error())
			return out, err
		}
		for _, a := range analyzers {
			findings, err := executeAnalyzer(ctx, workspace, a, p.Config)
			if err != nil {
				recordCoverageGap(&out, plan, lang, err.Error())
				return out, err
			}
			if err = collectFindings(workspace, plan, a, findings, &out); err != nil {
				recordCoverageGap(&out, plan, lang, err.Error())
				return out, err
			}
			out.Coverage = append(out.Coverage, analyzerCoverage(a))
		}
	}
	if err := protectSessionSymbols(ctx, workspace, p, &out); err != nil {
		return out, err
	}
	finalizeFindings(&out)
	return out, nil
}

func analysisScope(plan Plan) (Report, map[string]bool) {
	out := Report{Findings: []Finding{}}
	langs := map[string]bool{}
	for _, path := range plan.Closure {
		if excludedPath(plan, path) {
			continue
		}
		lang := sourceLanguage(path)
		if lang == model.Empty {
			out.Gaps = append(out.Gaps, Gap{Path: path, Language: langUnknown, Reason: prompts.Default().MustRender(promptGapNoAnalyzer, nil)})
		} else {
			langs[lang] = true
		}
	}
	return out, langs
}

func excludedPath(plan Plan, path string) bool {
	return IsTest(path) || slices.ContainsFunc(plan.Delta, func(c Change) bool { return c.Path == path && c.Deleted })
}

// recordCoverageGap keeps a failed or unavailable analyzer visible to callers
// that persist the partial report. The error is still returned: a gap must not
// be mistaken for a clean analysis.
func recordCoverageGap(out *Report, plan Plan, lang, reason string) {
	for _, p := range plan.Closure {
		if excludedPath(plan, p) || sourceLanguage(p) != lang {
			continue
		}
		out.Gaps = append(out.Gaps, Gap{Path: p, Language: lang, Reason: reason})
	}
}

func analyzersFor(cfg ProjectConfig, lang string, mandate MandateClass) ([]Analyzer, error) {
	var out []Analyzer
	for _, a := range cfg.Analyzers {
		if a.Language == lang && a.Mandate == mandate {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf(texts.GCNoPreparedAnalyzerFmt, lang, mandate)
	}
	if lang == langGo && mandate == MandateDeadCode && (len(out) != 1 || out[0].Tool != toolDeadcode) {
		return nil, fmt.Errorf(texts.GCGoDeadCodeAnalyzerCount)
	}
	return out, nil
}

func executeAnalyzer(ctx context.Context, workspace string, a Analyzer, cfg ProjectConfig) ([]Finding, error) {
	if err := validateAnalyzer(a); err != nil {
		return nil, err
	}
	if err := verifyAnalyzer(ctx, workspace, a); err != nil {
		return nil, err
	}
	ev := runPreparedWithTimeout(ctx, workspace, a.Command, cfg.AnalyzerTimeout.orDefault(DefaultAnalyzerTimeout))
	if !ev.Completed || !analyzerExitOK(a.Tool, ev.Exit) {
		return nil, fmt.Errorf(texts.GCAnalysisFailedFmt, a.Tool, ev.Exit, ev.Output)
	}
	findings, err := normalizeAnalyzer(a, ev.Stdout)
	if err != nil {
		return nil, fmt.Errorf(texts.GCInvalidAnalyzerOutputFmt, a.Tool, err)
	}
	if ev.Exit != 0 && len(findings) == 0 {
		return nil, fmt.Errorf(texts.GCFailedWithoutFindingsFmt, a.Tool, ev.Output)
	}
	return findings, nil
}

func analyzerExitOK(tool string, exit int) bool {
	switch tool {
	case toolDeadcode:
		return exit == 0
	case toolVulture:
		return exit == 0 || exit == 3
	case toolPylint:
		return exit >= 0 && exit&^pylintConventionExitMask == 0
	default:
		return exit == 0 || exit == 1
	}
}

func analyzerCoverage(a Analyzer) Coverage {
	if a.Tool == toolDeadcode {
		return DeclaredCoverage
	}
	return Coverage{Language: a.Language, Analyzer: a.Tool}
}

func collectFindings(workspace string, plan Plan, a Analyzer, findings []Finding, out *Report) error {
	for _, f := range findings {
		if f.Path == model.Empty || f.Line < 1 {
			return fmt.Errorf(texts.GCInvalidFindingLocationFmt, a.Tool)
		}
		path, err := findingPath(workspace, f.Path, a.Tool)
		if err != nil {
			return err
		}
		f.Path = path
		if !slices.Contains(plan.Closure, f.Path) || excludedPath(plan, f.Path) {
			continue
		}
		f.Language, f.Mandate, f.Tool, f.ToolVersion = a.Language, plan.Mandate, a.Tool, a.Version
		f.Investigation, f.Status = investigationNone, statusCandidate
		out.Findings = append(out.Findings, f)
	}
	return nil
}

// findingPath applies the same workspace boundary to relative and absolute
// analyzer paths. Relative paths are untrusted too: filepath.Clean alone would
// otherwise leave ../outside.go available for downstream consumers to resolve.
// An absolute path is compared with symlinks resolved on both sides, since an
// analyzer may report the real path of a workspace reached through a symlink.
func findingPath(workspace, raw, tool string) (string, error) {
	path := raw
	if filepath.IsAbs(raw) {
		rel, err := filepath.Rel(resolvedPath(workspace), resolvedPath(raw))
		if err != nil {
			return model.Empty, err
		}
		path = rel
	}
	path = filepath.Clean(path)
	if path == model.ParentDir || strings.HasPrefix(path, model.ParentDir+string(filepath.Separator)) {
		return model.Empty, fmt.Errorf(texts.GCOutputEscapesWorkspaceFmt, tool, raw)
	}
	return filepath.ToSlash(path), nil
}

// resolvedPath is p with its symlinks resolved, or p cleaned when it cannot be resolved.
func resolvedPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return filepath.Clean(p)
}

func finalizeFindings(out *Report) {
	for i := range out.Findings {
		f := &out.Findings[i]
		if f.Mandate == MandateDeadCode && f.Language == langGo {
			f.Kind, f.Status = kindFunction, StatusDead
			if strings.Contains(f.Symbol, qualifiedNameSeparator) {
				f.Kind = kindMethod
			}
			if f.Introduced {
				f.Status = StatusPending
			}
			f.ID = string(f.Mandate) + idSeparator + f.Path + symbolSeparator + f.Symbol
		} else {
			sum := sha256.Sum256([]byte(fmt.Sprintf(findingDigestFmt, f.Mandate, f.Path, f.Symbol, f.Rule, f.Line)))
			f.ID = hex.EncodeToString(sum[:])
		}
	}
	slices.SortFunc(out.Findings, func(a, b Finding) int { return strings.Compare(a.ID, b.ID) })
	out.Findings = slices.CompactFunc(out.Findings, func(a, b Finding) bool { return a.ID == b.ID })
}
