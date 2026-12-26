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

package opencode_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
)

func TestDefaultPluginUI(t *testing.T) {
	if len(opencode.DefaultPluginUI().Entries) == 0 {
		t.Fatal("DefaultPluginUI() returned no entries")
	}
}

func TestEveryPluginUITextHasAConsumer(t *testing.T) {
	ownerFiles := map[string]string{
		"plugin/takt-dag":    "assets/takt-dag/tui.tsx",
		"plugin/takt-vfs":    "assets/takt-vfs.ts",
		"plugin/takt-memory": "assets/takt-memory.ts",
	}

	sources := make(map[string]string, len(ownerFiles))
	for owner, path := range ownerFiles {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		sources[owner] = string(raw)
	}

	for _, entry := range opencode.DefaultPluginUI().Entries {
		src, ok := sources[entry.Owner]
		if !ok {
			t.Fatalf("entry %q has unmapped owner %q", entry.ID, entry.Owner)
		}
		needle := fmt.Sprintf("%q", entry.ID)
		if !strings.Contains(src, needle) {
			t.Errorf("plugin UI text %q (owner %s) is not referenced as %s in %s", entry.ID, entry.Owner, needle, ownerFiles[entry.Owner])
		}
	}
}
