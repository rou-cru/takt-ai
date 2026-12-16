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

package filemerge

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/rou-cru/takt-ai/takt/model"
)

// InjectMCPServer registers a local stdio MCP server under name in the OpenCode
// config at path, with command as an array because OpenCode rejects the separate
// "args" shape. last holds the fields Takt recorded for the entry, nil when it
// recorded none. Only Takt's fields of the entry are written: keys the user
// added to it, and the rest of the file, stay untouched. A value the user
// changed stays too, while a field the user removed comes back, since a
// server lacking one is no valid entry; with nothing recorded, Takt adopts
// the entry it always registered under name.
func InjectMCPServer(path, name string, command []string, last []byte) (model.InjectionResult, error) {
	return applyMCPServer(path, name, command, last, func(conflict FieldConflict) bool { return last == nil || conflict.Live == nil })
}

// RestoreMCPServer writes Takt's MCP server fields even where the user
// changed them, restoring command, type, and disabled while preserving any
// extra keys the user added to the entry.
func RestoreMCPServer(path, name string, command []string, last []byte) (model.InjectionResult, error) {
	return applyMCPServer(path, name, command, last, func(FieldConflict) bool { return true })
}

func applyMCPServer(path, name string, command []string, last []byte, taktWins TaktWins) (model.InjectionResult, error) {
	fields, err := json.Marshal(map[string]any{model.MCPKeyOpenCode: map[string]any{model.MCPServersKeyOpenCode: map[string]any{name: map[string]any{
		"command":  command,
		"type":     "local",
		"disabled": false,
	}}}})
	if err != nil {
		return model.InjectionResult{}, err
	}
	live, err := ReadRegularFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return model.InjectionResult{}, fmt.Errorf("read opencode config %q: %w", path, err)
	}
	merged, _, err := ApplyFields(live, last, fields, taktWins)
	if err != nil {
		return model.InjectionResult{}, fmt.Errorf("merge opencode %s mcp config: %w", name, err)
	}
	// An older Takt wrote the arguments apart, which OpenCode V2 rejects. An
	// install carried over from OpenCode V1 still holds the flat mcp.<name>
	// entry; left behind it would register the server twice, since V2
	// normalizes the V1 shape alongside its own.
	for _, obsolete := range [][]string{{model.MCPKeyOpenCode, model.MCPServersKeyOpenCode, name, "args"}, {model.MCPKeyOpenCode, name}} {
		if merged, _, err = withoutMember(merged, obsolete...); err != nil {
			return model.InjectionResult{}, fmt.Errorf("drop the obsolete opencode %s mcp entry: %w", name, err)
		}
	}
	write, err := EditFileAtomic(path, merged)
	if err != nil {
		return model.InjectionResult{}, fmt.Errorf("merge opencode %s mcp config: %w", name, err)
	}
	return model.InjectionResult{Changed: write.Changed, Files: []string{path}, Fields: fields}, nil
}

// RemoveMCPServer strips the name entry so uninstalls leave no orphan keys and
// merged user keys are never touched.
func RemoveMCPServer(path, name string) (model.InjectionResult, error) {
	live, err := ReadRegularFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return model.InjectionResult{}, nil
	}
	if err != nil {
		return model.InjectionResult{}, fmt.Errorf("remove %s from %s: %w", name, path, err)
	}
	released, removed, err := withoutMember(live, model.MCPKeyOpenCode, model.MCPServersKeyOpenCode, name)
	if err != nil || !removed {
		return model.InjectionResult{}, err
	}
	if _, err := EditFileAtomic(path, released); err != nil {
		return model.InjectionResult{}, fmt.Errorf("remove %s from %s: %w", name, path, err)
	}
	return model.InjectionResult{Changed: true, Files: []string{path}}, nil
}
