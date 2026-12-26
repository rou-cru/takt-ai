// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

package shared

import (
	"fmt"
	"strings"
	"sync"

	"github.com/rou-cru/takt-ai/takt/texts"
)

// ContractSkillID is the memory contract skill every agent loads before memory calls.
const ContractSkillID = "takt-memory-contract"

// memorySkillPrefix starts the ID of every memory skill.
const memorySkillPrefix = "takt-memory-"

// memorySkills maps every declared instance to the one memory skill its
// agent.yaml lists besides the shared contract. A definition declaring none or
// several is a broken build and fails fast, like the catalog itself.
var memorySkills = sync.OnceValue(func() map[string]string {
	byInstance := map[string]string{}
	for _, def := range Catalog().Agents {
		var declared []string
		for _, skill := range def.Skills {
			if strings.HasPrefix(skill, memorySkillPrefix) && skill != ContractSkillID {
				declared = append(declared, skill)
			}
		}
		if len(declared) != 1 {
			panic(fmt.Sprintf(texts.OpenCodeCatalogMemorySkillsFmt, def.ID, declared, ContractSkillID))
		}
		for _, instance := range def.Instances {
			byInstance[instance] = declared[0]
		}
	}
	return byInstance
})

// MemorySkillID returns the memory skill ID the catalog declares for one
// author. An author the catalog does not declare is a caller error and panics.
func MemorySkillID(authorID string) string {
	skill, ok := memorySkills()[authorID]
	if !ok {
		panic(fmt.Sprintf(texts.OpenCodeCatalogNoMemorySkillFmt, authorID))
	}
	return skill
}
