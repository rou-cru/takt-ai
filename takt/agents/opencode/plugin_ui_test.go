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

func TestLoadPluginUI(t *testing.T) {
	reg, err := opencode.LoadPluginUI()
	if err != nil {
		t.Fatalf("LoadPluginUI() error = %v", err)
	}
	if len(reg.Entries) == 0 {
		t.Fatal("LoadPluginUI() returned no entries")
	}

	def := opencode.DefaultPluginUI()
	if len(def.Entries) != len(reg.Entries) {
		t.Fatalf("DefaultPluginUI() len = %d, want %d", len(def.Entries), len(reg.Entries))
	}

	dagBundle := def.BundleForOwner("plugin/takt-dag")
	if dagBundle["dag.title"] != "Takt DAG" {
		t.Errorf("dagBundle[dag.title] = %q, want %q", dagBundle["dag.title"], "Takt DAG")
	}
	if _, leaked := dagBundle["vfs.switch.session_title"]; leaked {
		t.Error("plugin/takt-vfs entry leaked into plugin/takt-dag bundle")
	}

	vfsBundle := def.BundleForOwner("plugin/takt-vfs")
	if vfsBundle["vfs.switch.session_title"] == "" || vfsBundle["vfs.codegraph.home_dir_warning"] == "" {
		t.Errorf("unexpected plugin/takt-vfs bundle: %v", vfsBundle)
	}
	if _, leaked := vfsBundle["dag.title"]; leaked {
		t.Error("plugin/takt-dag entry leaked into plugin/takt-vfs bundle")
	}

	memoryBundle := def.BundleForOwner("plugin/takt-memory")
	if memoryBundle["memory.confirm.user_order_question"] == "" {
		t.Errorf("unexpected plugin/takt-memory bundle: %v", memoryBundle)
	}
	if _, leaked := memoryBundle["dag.title"]; leaked {
		t.Error("plugin/takt-dag entry leaked into plugin/takt-memory bundle")
	}

	if unknown := def.BundleForOwner("plugin/unknown"); len(unknown) != 0 {
		t.Errorf("BundleForOwner(unknown) = %v, want empty", unknown)
	}
}

func TestParsePluginUI(t *testing.T) {
	valid := []byte(`entries:
  - id: dag.sample
    owner: plugin/takt-dag
    vars: [count]
    text: "items: {{count}}"
`)
	reg, err := opencode.ParsePluginUI(valid)
	if err != nil {
		t.Fatalf("ParsePluginUI(valid) error = %v", err)
	}
	if len(reg.Entries) != 1 || reg.Entries[0].ID != "dag.sample" {
		t.Fatalf("ParsePluginUI(valid) = %+v, want 1 entry dag.sample", reg.Entries)
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "invalid yaml",
			raw:  "entries: [\n",
			want: "parse plugin_ui.yaml",
		},
		{
			name: "unknown field",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/takt-dag\n    text: hi\n    extra: nope\n",
			want: "parse plugin_ui.yaml",
		},
		{
			name: "empty entries",
			raw:  "entries: []\n",
			want: "declares no entries",
		},
		{
			name: "invalid id",
			raw:  "entries:\n  - id: bad\n    owner: plugin/takt-dag\n    text: hi\n",
			want: "invalid plugin UI id",
		},
		{
			name: "duplicate id",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/takt-dag\n    text: hi\n  - id: dag.a\n    owner: plugin/takt-dag\n    text: bye\n",
			want: "duplicate plugin UI id",
		},
		{
			name: "invalid owner",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/bogus\n    text: hi\n",
			want: "invalid owner",
		},
		{
			name: "empty text",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/takt-dag\n    text: \"\"\n",
			want: "empty text",
		},
		{
			name: "invalid var name",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/takt-dag\n    vars: [BAD]\n    text: \"hi {{BAD}}\"\n",
			want: "invalid var name",
		},
		{
			name: "duplicate var",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/takt-dag\n    vars: [who, who]\n    text: \"hi {{who}}\"\n",
			want: "duplicate var",
		},
		{
			name: "undeclared placeholder",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/takt-dag\n    text: \"hi {{who}}\"\n",
			want: "undeclared placeholder",
		},
		{
			name: "unused var",
			raw:  "entries:\n  - id: dag.a\n    owner: plugin/takt-dag\n    vars: [who]\n    text: \"hi\"\n",
			want: "is not used",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := opencode.ParsePluginUI([]byte(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParsePluginUI() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestEveryPluginUITextHasAConsumer(t *testing.T) {
	ownerFiles := map[string]string{
		"plugin/takt-dag":    "assets/takt-dag.tsx",
		"plugin/takt-vfs":    "assets/takt-vfs.ts",
		"plugin/takt-memory": "assets/takt-memory.ts",
	}

	sources := make(map[string]string, len(ownerFiles))
	for _, owner := range opencode.ValidPluginUIOwners {
		path, ok := ownerFiles[owner]
		if !ok {
			t.Fatalf("ValidPluginUIOwners contains %q with no asset file mapped in test", owner)
		}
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
