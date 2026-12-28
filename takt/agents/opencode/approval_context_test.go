package opencode_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
)

// Check the memory guidance as each consumer receives it: the rendered native
// reference to the shared baseline, the memory contract and the role's own
// memory skill, all of which the consumer is permitted to retrieve. The skills'
// wording belongs to the catalog and is not pinned here.
func TestMemoryGuidanceReachesEveryConsumer(t *testing.T) {
	r := renderCatalog(t)
	for _, def := range r.pack.Agents {
		for _, id := range def.Instances {
			t.Run(id, func(t *testing.T) {
				prompt := r.config.Agents[id].System
				if !strings.Contains(prompt, opencode.FileRef(catalog.BaselinePath)) {
					t.Fatal("rendered consumer lost the shared baseline")
				}
				for _, skill := range []string{shared.ContractSkillID, shared.MemorySkillID(id)} {
					if !strings.Contains(prompt, skill) {
						t.Errorf("rendered consumer does not name its memory skill %s", skill)
					}
					if !slices.Contains(def.Skills, skill) || effectOf(r.config.Agents[id].Permissions, "skill", skill) == "deny" {
						t.Errorf("consumer cannot retrieve %s", skill)
					}
				}
			})
		}
	}
}
