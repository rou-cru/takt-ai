package shared

import (
	"fmt"
	"sync"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Catalog returns the embedded catalog, parsed once. The binary's own tests
// validate it, so a catalog that fails to load is a broken build and fails fast.
var Catalog = sync.OnceValue(func() catalog.Catalog {
	pack, err := catalog.LoadPackages()
	if err != nil {
		panic(texts.OpenCodeCatalogLoadPrefix + err.Error())
	}
	return pack
})

// mustLoadOrchestrator finds the catalog's orchestrator agent, failing fast on broken builds.
func mustLoadOrchestrator() catalog.AgentDefinition {
	for _, agent := range Catalog().Agents {
		if agent.Role == model.RoleOrchestrator {
			return agent
		}
	}
	panic(fmt.Errorf(texts.OpenCodeCatalogNoRoleFmt, model.RoleOrchestrator))
}

// orchestratorDefinition is the catalog's orchestrator identity.
var orchestratorDefinition = mustLoadOrchestrator()

// OrchestratorID names the selectable top-level agent.
var OrchestratorID = orchestratorDefinition.ID
