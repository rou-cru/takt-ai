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

package catalog

import (
	"bytes"
	// Required blank import: the embed directive below depends on this package.
	_ "embed"
	"fmt"
	"strconv"
	"sync"

	"github.com/rou-cru/takt-ai/takt/texts"
	"go.yaml.in/yaml/v4"
)

// admissionPolicyYAML embeds the policy with the binary, so every limit a
// decision reads ships with the build that enforces it.
//
//go:embed admission_policy.yaml
var admissionPolicyYAML []byte

// loadAdmissionPolicy shares one parsed policy because the embedded content never changes at runtime.
var loadAdmissionPolicy = sync.OnceValues(func() (AdmissionPolicy, error) {
	return parseAdmissionPolicy(admissionPolicyYAML)
})

// AdmissionPolicyRef names the admission rule on every record, so a record
// names the rule without copying its values.
const AdmissionPolicyRef = "harness.admission"

// policyPlaceholderPrefix opens every marker catalog prose uses to carry an
// admission value, so prose and policy never hold two copies of one number.
const policyPlaceholderPrefix = "{{policy."

// policyPlaceholderSuffix closes every policy marker.
const policyPlaceholderSuffix = "}}"

// Policy entries as admission_policy.yaml spells them, so a refused limit names the line to correct.
const (
	entryConcurrencySpecialists = "concurrency.specialists"
	entryUnplannedUnits         = "budgets.unplanned_units"
	entryContests               = "budgets.contests"
	entryRecoveryFailures       = "budgets.recovery_failures"
	entryQARounds               = "budgets.qa_rounds"
	entryMaxFileLines           = "modules.max_file_lines"
	entryRecoveryMaxActions     = "recovery.max_actions"
	entryRecoveryMaxAttempts    = "recovery.max_attempts"
)

// Placeholder names catalog prose cites inside {{policy.<name>}} markers.
const (
	placeholderConcurrentSpecialists = "concurrent_specialists"
	placeholderUnplannedUnits        = "unplanned_units"
	placeholderContests              = "contests"
	placeholderRecoveryFailures      = "recovery_failures"
	placeholderQARounds              = "qa_rounds"
	placeholderMaxFileLines          = "max_file_lines"
	placeholderRecoveryMaxActions    = "recovery_max_actions"
	placeholderRecoveryMaxAttempts   = "recovery_max_attempts"
)

// AdmissionPolicy holds the ceiling and the session budgets so every fixed
// value is canonical policy data rather than a literal in an execution path
// (PR-HAR-16, PR-HAR-19..22, PR-HAR-29).
type AdmissionPolicy struct {
	Concurrency struct {
		Specialists int `yaml:"specialists"`
	} `yaml:"concurrency"`
	Budgets struct {
		UnplannedUnits   int `yaml:"unplanned_units"`
		Contests         int `yaml:"contests"`
		RecoveryFailures int `yaml:"recovery_failures"`
		QARounds         int `yaml:"qa_rounds"`
	} `yaml:"budgets"`
	// Modules holds the size limit catalog prose cites for module layout.
	Modules struct {
		MaxFileLines int `yaml:"max_file_lines"`
	} `yaml:"modules"`
	// Recovery holds the admissible ceilings of the two budgets the orchestrator
	// declares per recovery (PR-ORQ-13).
	Recovery struct {
		MaxActions  int `yaml:"max_actions"`
		MaxAttempts int `yaml:"max_attempts"`
	} `yaml:"recovery"`
}

// LoadAdmissionPolicy returns the shared embedded policy; callers must not mutate the result.
func LoadAdmissionPolicy() (AdmissionPolicy, error) { return loadAdmissionPolicy() }

// parseAdmissionPolicy rejects unknown fields and a non-positive limit so a
// broken policy fails early instead of silently admitting without a limit. The
// error names the limit and the policy entry to correct (PR-HAR-29).
func parseAdmissionPolicy(data []byte) (AdmissionPolicy, error) {
	var p AdmissionPolicy
	if err := yaml.Load(data, &p, yaml.WithKnownFields()); err != nil {
		return AdmissionPolicy{}, fmt.Errorf(texts.CatalogPolicyYAMLFmt, err)
	}
	// A missing entry decodes to zero, so it is refused like an explicit zero.
	for _, limit := range []struct {
		entry string
		value int
	}{
		{entryConcurrencySpecialists, p.Concurrency.Specialists},
		{entryUnplannedUnits, p.Budgets.UnplannedUnits},
		{entryContests, p.Budgets.Contests},
		{entryRecoveryFailures, p.Budgets.RecoveryFailures},
		{entryQARounds, p.Budgets.QARounds},
		{entryMaxFileLines, p.Modules.MaxFileLines},
		{entryRecoveryMaxActions, p.Recovery.MaxActions},
		{entryRecoveryMaxAttempts, p.Recovery.MaxAttempts},
	} {
		if limit.value <= 0 {
			return AdmissionPolicy{}, fmt.Errorf(texts.CatalogPolicyLimitFmt, limit.entry, limit.value, limit.entry)
		}
	}
	return p, nil
}

// ResolvePolicyPlaceholders replaces each {{policy.<name>}} marker in catalog
// prose with the admission policy's value. An unresolved marker is an error,
// because prose carrying a missing limit would hand an agent a rule that does
// not exist.
func ResolvePolicyPlaceholders(content []byte) ([]byte, error) {
	if !bytes.Contains(content, []byte(policyPlaceholderPrefix)) {
		return content, nil
	}
	p, err := LoadAdmissionPolicy()
	if err != nil {
		return nil, err
	}
	values := map[string]int{
		placeholderConcurrentSpecialists: p.Concurrency.Specialists,
		placeholderUnplannedUnits:        p.Budgets.UnplannedUnits,
		placeholderContests:              p.Budgets.Contests,
		placeholderRecoveryFailures:      p.Budgets.RecoveryFailures,
		placeholderQARounds:              p.Budgets.QARounds,
		placeholderMaxFileLines:          p.Modules.MaxFileLines,
		placeholderRecoveryMaxActions:    p.Recovery.MaxActions,
		placeholderRecoveryMaxAttempts:   p.Recovery.MaxAttempts,
	}
	for name, value := range values {
		content = bytes.ReplaceAll(content, []byte(policyPlaceholderPrefix+name+policyPlaceholderSuffix), []byte(strconv.Itoa(value)))
	}
	if i := bytes.Index(content, []byte(policyPlaceholderPrefix)); i >= 0 {
		end := min(i+len(policyPlaceholderPrefix)+40, len(content))
		return nil, fmt.Errorf(texts.CatalogPolicyUnresolvedNearFmt, content[i:end])
	}
	return content, nil
}
