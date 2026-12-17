package ui

import (
	"fmt"

	"github.com/rou-cru/takt-ai/takt/texts"
)

// AgentsAssigned states how many agents got a new model, in proper number.
func AgentsAssigned(count int) string {
	if count == 1 {
		return texts.ModelsAssignedOne
	}
	return fmt.Sprintf(texts.ModelsAssignedFmt, count)
}
