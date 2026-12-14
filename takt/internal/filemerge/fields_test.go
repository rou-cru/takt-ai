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

package filemerge_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
)

func all(string) bool { return true }

func TestApplyFields(t *testing.T) {
	cases := []struct {
		name          string
		live, last    string
		next          string
		wins          func(string) bool
		want          string
		wantConflicts []string
		wantChanged   []bool
	}{
		{
			name: "foreign keys are never touched while Takt upgrades its own",
			live: `{"mcp":{"servers":{"mine":{"type":"local"},"context7":{"url":"a"}}},"rules":[1]}`,
			last: `{"mcp":{"servers":{"context7":{"url":"a"}}},"rules":[1]}`,
			next: `{"mcp":{"servers":{"context7":{"url":"a"}}},"rules":[1,2]}`,
			want: `{"mcp":{"servers":{"mine":{"type":"local"},"context7":{"url":"a"}}},"rules":[1,2]}`,
		},
		{
			name: "adoption writes Takt's fields and keeps the rest",
			live: `{"theme":"dark","model":"mine"}`,
			next: `{"model":"takt","snapshots":true}`,
			want: `{"theme":"dark","model":"takt","snapshots":true}`,
		},
		{
			name:          "a user edit Takt does not change is a conflict the user keeps",
			live:          `{"model":"mine"}`,
			last:          `{"model":"takt"}`,
			next:          `{"model":"takt"}`,
			want:          `{"model":"mine"}`,
			wantConflicts: []string{"/model"},
			wantChanged:   []bool{false},
		},
		{
			name:          "a user deletion is a conflict a restore undoes",
			live:          `{}`,
			last:          `{"model":"takt"}`,
			next:          `{"model":"takt"}`,
			wins:          all,
			want:          `{"model":"takt"}`,
			wantConflicts: []string{"/model"},
			wantChanged:   []bool{false},
		},
		{
			name:          "Takt wins only the conflicts taktWins names",
			live:          `{"agents":{"qa":{"model":"mine","mode":"mine"}}}`,
			last:          `{"agents":{"qa":{"model":"old","mode":"a"}}}`,
			next:          `{"agents":{"qa":{"model":"new","mode":"b"}}}`,
			wins:          func(path string) bool { return path == "/agents/qa/model" },
			want:          `{"agents":{"qa":{"model":"new","mode":"mine"}}}`,
			wantConflicts: []string{"/agents/qa/mode", "/agents/qa/model"},
			wantChanged:   []bool{true, true},
		},
		{
			name: "a field Takt dropped is removed and its emptied parent pruned",
			live: `{"agents":{"gone":{"mode":"a"}},"keep":1}`,
			last: `{"agents":{"gone":{"mode":"a"}}}`,
			next: `{}`,
			want: `{"keep":1}`,
		},
		{
			name: "a dropped field the user changed stays",
			live: `{"agents":{"gone":{"mode":"mine"}}}`,
			last: `{"agents":{"gone":{"mode":"a"}}}`,
			next: `{}`,
			want: `{"agents":{"gone":{"mode":"mine"}}}`,
		},
		{
			name: "registries keep user entries and track Takt's own",
			live: `{"instructions":["mine","takt-old","takt-kept"]}`,
			last: `{"instructions":["takt-old","takt-kept"]}`,
			next: `{"instructions":["takt-kept","takt-new"]}`,
			want: `{"instructions":["mine","takt-kept","takt-new"]}`,
		},
		{
			name:          "a registry entry the user removed is a conflict",
			live:          `{"instructions":["mine"]}`,
			last:          `{"instructions":["takt"]}`,
			next:          `{"instructions":["takt"]}`,
			want:          `{"instructions":["mine"]}`,
			wantConflicts: []string{"/instructions"},
			wantChanged:   []bool{false},
		},
		{
			name: "releasing every field leaves only the user's content",
			live: `{"mcp":{"servers":{"mine":{},"takt":{"type":"local"}}},"default_agent":"takt"}`,
			last: `{"mcp":{"servers":{"takt":{"type":"local"}}},"default_agent":"takt"}`,
			next: `{}`,
			want: `{"mcp":{"servers":{"mine":{}}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, conflicts, err := filemerge.ApplyFields([]byte(tc.live), []byte(tc.last), []byte(tc.next), tc.wins)
			if err != nil {
				t.Fatalf("ApplyFields() error = %v", err)
			}
			assertSameJSON(t, out, tc.want)
			var paths []string
			var changed []bool
			for _, conflict := range conflicts {
				paths, changed = append(paths, conflict.Path), append(changed, conflict.Changed)
			}
			if !slices.Equal(paths, tc.wantConflicts) || !slices.Equal(changed, tc.wantChanged) {
				t.Fatalf("conflicts = %v %v, want %v %v", paths, changed, tc.wantConflicts, tc.wantChanged)
			}
			again, _, err := filemerge.ApplyFields(out, []byte(tc.next), []byte(tc.next), tc.wins)
			if err != nil || string(again) != string(out) {
				t.Fatalf("reapplying next changed the result: %s, %v", again, err)
			}
		})
	}
}

func TestApplyFieldsKeepsUserStringsByteFaithful(t *testing.T) {
	out, _, err := filemerge.ApplyFields([]byte(`{"url":"a?x=1&y=<2>"}`), nil, []byte(`{"model":"takt"}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	if !strings.Contains(string(out), "a?x=1&y=<2>") {
		t.Fatalf("user string escaped: %s", out)
	}
}

func TestApplyFieldsReturnsLiveBytesWhenNothingChanges(t *testing.T) {
	live := []byte("{\n  // mine\n  \"model\": \"takt\",\n}\n")
	out, _, err := filemerge.ApplyFields(live, []byte(`{"model":"takt"}`), []byte(`{"model":"takt"}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	if string(out) != string(live) {
		t.Fatalf("out = %q, want the live bytes", out)
	}
}

func TestApplyFieldsRejectsInvalidLiveJSON(t *testing.T) {
	_, _, err := filemerge.ApplyFields([]byte(`{"broken":`), nil, []byte(`{}`), nil)
	var invalid *filemerge.InvalidJSONError
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %v, want *InvalidJSONError", err)
	}
}

func assertSameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("result is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("got %s, want %s", got, want)
	}
}
