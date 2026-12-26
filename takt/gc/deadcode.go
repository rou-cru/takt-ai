package gc

import (
	"path"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// Dead-code statuses as reported by analyzers; only dead is actionable, so a
// pending finding never authorizes mutation (PR-MNT-26).
const (
	// StatusDead marks a finding the analysis judged dead.
	StatusDead = "dead"
	// StatusPending marks a finding awaiting investigation before it counts as dead.
	StatusPending = "pending"
	// statusCandidate marks a finding the analysis produced and nothing has settled yet.
	statusCandidate = "candidate"
)

// Finding is a tool-computed candidate, not permission to mutate source.
type Finding struct {
	// Mandate is the mandate class the finding's analyzer serves.
	Mandate MandateClass `json:"mandate,omitempty"`
	// Language is the source language the analyzer covered.
	Language string `json:"language,omitempty"`
	// Tool is the analyzer binary that produced the finding.
	Tool string `json:"tool,omitempty"`
	// ToolVersion is the exact analyzer version that produced it.
	ToolVersion string `json:"tool_version,omitempty"`
	// Rule is the analyzer's rule or check identifier.
	Rule string `json:"rule,omitempty"`
	// Evidence is the analyzer's own justification for the finding.
	Evidence string `json:"evidence,omitempty"`
	// Investigation records the investigation that settled the finding, if any.
	Investigation string `json:"investigation,omitempty"`
	// ProposalOnly marks findings a demoted mandate may state but not act on.
	ProposalOnly bool `json:"proposal_only,omitempty"`
	// Introduced marks findings created inside the current cycle's window.
	Introduced bool `json:"introduced,omitempty"`
	// Go dead-code IDs retain mandate:path#qualified-name, independent of lines
	// and pending status, so existing refutations continue to match.
	ID       string `json:"id"`
	Status   string `json:"status"`
	Path     string `json:"path"`
	Symbol   string `json:"symbol"`
	Kind     string `json:"kind"`
	Line     int    `json:"line"`
	Exported bool   `json:"exported,omitempty"`
}

// Coverage declares one analyzer's reach so reports state what was seen.
type Coverage struct {
	Language string   `json:"language"`
	Analyzer string   `json:"analyzer"`
	Kinds    []string `json:"kinds"`
	// Blind names what the analysis could not see, so gaps stay explicit.
	Blind string `json:"blind"`
}

// DeclaredCoverage describes the production RTA analysis, not CodeGraph's
// index; its Blind field states what the analysis cannot see, so a report
// never implies coverage it does not have.
var DeclaredCoverage = Coverage{
	Language: langGo, Analyzer: toolDeadcode, Kinds: []string{kindFunction, kindMethod},
	Blind: prompts.Default().MustRender(promptCoverageDeadcodeBlind, nil),
}

// Gap is one coverage hole: a path, its language and why it was skipped;
// recording it keeps a skipped path visible instead of letting it read as
// clean.
type Gap struct {
	Path     string `json:"path"`
	Language string `json:"language"`
	Reason   string `json:"reason"`
}

// Report is one analysis pass: findings plus the coverage and gaps they rest
// on, so a short report is never mistaken for a clean one.
type Report struct {
	Findings []Finding  `json:"findings"`
	Coverage []Coverage `json:"coverage"`
	Gaps     []Gap      `json:"gaps,omitempty"`
}

// IsTest reports whether p looks like test code, so liveness analysis can
// exclude it: test filename stems and test directories count, extensions
// decide nothing.
func IsTest(p string) bool {
	base := path.Base(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	if strings.HasSuffix(stem, testStemSuffix) || strings.HasPrefix(stem, testStemPrefix) || base == pytestConftest || strings.HasSuffix(stem, testDotStemSuffix) || strings.HasSuffix(stem, specDotStemSuffix) {
		return true
	}
	for _, dir := range strings.Split(path.Dir(p), model.Slash) {
		if slices.Contains(testDirs, dir) {
			return true
		}
	}
	return false
}
