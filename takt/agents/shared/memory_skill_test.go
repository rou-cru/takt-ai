package shared_test

import (
	"slices"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/shared"
)

// TestMemorySkillIDSharesSpecialtyAndNamesOrchestrator verifies every instance of a specialty resolves
// to that specialty's one memory skill.
func TestMemorySkillIDSharesSpecialtyAndNamesOrchestrator(t *testing.T) {
	cases := map[string]string{
		"architect":           "takt-memory-architect",
		"judge-a":             "takt-memory-judge",
		"judge-b":             "takt-memory-judge",
		"simplify":            "takt-memory-simplify",
		shared.OrchestratorID: "takt-memory-orchestrator",
	}
	for author, want := range cases {
		if got := shared.MemorySkillID(author); got != want {
			t.Errorf("MemorySkillID(%q) = %q, want %q", author, got, want)
		}
	}
}

// TestMemorySkillIDIsTheOneEveryInstanceDeclares verifies the memory skill is
// read from each agent's declared skills, not derived from its name.
func TestMemorySkillIDIsTheOneEveryInstanceDeclares(t *testing.T) {
	for _, def := range shared.Catalog().Agents {
		for _, instance := range def.Instances {
			if got := shared.MemorySkillID(instance); !slices.Contains(def.Skills, got) || got == shared.ContractSkillID {
				t.Errorf("MemorySkillID(%q) = %q, not a memory skill declared by %s (%v)", instance, got, def.ID, def.Skills)
			}
		}
	}
}
