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

package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"

	"github.com/rou-cru/takt-ai/takt/codegraph"
	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// InjectedServers are the MCP servers install registers in the OpenCode config
// after deploying it, by the names Takt owns there. No planned artifact names
// them.
var InjectedServers = []string{model.MemoryServerKey, codegraph.ServerKey}

// AdoptedServers names the injected servers the OpenCode config under rootDir
// holds with no record that Takt wrote them: those an injection would adopt.
// Plan and apply share it, so keeping the adoption conflict keeps exactly the
// servers it showed.
func AdoptedServers(rootDir string) ([]string, error) {
	manifest, err := loadOrCreateManifest(rootDir)
	if err != nil {
		return nil, err
	}
	fields, _, err := adoptedServerFields(rootDir, manifest.Entries[model.OpenCodeConfigRelativePath])
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		names = append(names, path.Base(field))
	}
	return names, err
}

// addMCPAdoptions makes the plan show the MCP servers install would adopt: an
// entry the user's config already holds under a name Takt registers, with no
// record that Takt wrote it, is overwritten by the injection (PR-INS-4). It
// joins the config's field conflict, or becomes one; a conflict on the whole
// file already covers it.
func addMCPAdoptions(rootDir string, artifacts []Artifact, manifest *OwnershipManifest, accepted map[string]RiskAcceptance, conflicts []ConflictEntry) ([]ConflictEntry, error) {
	config := model.OpenCodeConfigRelativePath
	if !slices.ContainsFunc(artifacts, func(artifact Artifact) bool { return artifact.Path == config }) {
		return conflicts, nil
	}
	fields, digest, err := adoptedServerFields(rootDir, manifest.Entries[config])
	if err != nil || len(fields) == 0 {
		return conflicts, err
	}
	index := slices.IndexFunc(conflicts, func(conflict ConflictEntry) bool { return conflict.Path == config })
	if index < 0 {
		adoption := ConflictEntry{Path: config, Reason: ReasonPreExisting, Impact: ImpactUncertain, Fields: fields, SHA256: hashOf(digest)}
		adoption.Affects = fieldsCapability(fields)
		adoption.Consequence = fmt.Sprintf(texts.ConflictUncertainKeptFmt, adoption.Affects)
		adoption.Accepted = conflictAccepted(adoption, accepted)
		return append(conflicts, adoption), nil
	}
	existing := &conflicts[index]
	if len(existing.Fields) == 0 {
		return conflicts, nil
	}
	for _, field := range fields {
		if !slices.Contains(existing.Fields, field) {
			existing.Fields = append(existing.Fields, field)
		}
	}
	existing.Affects = fieldsCapability(existing.Fields)
	existing.SHA256 = hashOf(append([]byte(existing.SHA256), digest...))
	if existing.Impact == ImpactUnrelated {
		existing.Impact = ImpactUncertain
		existing.Consequence = fmt.Sprintf(texts.ConflictUncertainKeptFmt, existing.Affects)
	}
	existing.Accepted = conflictAccepted(*existing, accepted)
	return conflicts, nil
}

// adoptedServerFields returns the JSON Pointers of the live servers install
// would adopt, and their serialized entries for the conflict's digest.
func adoptedServerFields(rootDir string, entry OwnershipEntry) (fields []string, digest []byte, err error) {
	live, err := readInRootRegularFile(rootDir, model.OpenCodeConfigRelativePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf(texts.SetupManagedFileInspectFmt, model.OpenCodeConfigRelativePath, err)
	}
	object, err := filemerge.ParseJSONObject(live)
	if err != nil {
		// A config that does not parse is reported as its own conflict.
		return nil, nil, nil
	}
	mcp, _ := object[model.MCPKeyOpenCode].(map[string]any)
	servers, _ := mcp[model.MCPServersKeyOpenCode].(map[string]any)
	for _, name := range InjectedServers {
		server, present := servers[name]
		if !present || entry.Applied[name] != nil {
			continue
		}
		encoded, err := json.Marshal(server)
		if err != nil {
			return nil, nil, err
		}
		fields = append(fields, model.Slash+model.MCPKeyOpenCode+model.Slash+model.MCPServersKeyOpenCode+model.Slash+name)
		digest = append(digest, encoded...)
	}
	return fields, digest, nil
}
