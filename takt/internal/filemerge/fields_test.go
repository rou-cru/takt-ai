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

func all(filemerge.FieldConflict) bool { return true }

func TestApplyFields(t *testing.T) {
	cases := []struct {
		name          string
		live, last    string
		next          string
		wins          filemerge.TaktWins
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
			name:          "adoption writes Takt's fields and keeps the rest",
			live:          `{"theme":"dark","model":"mine"}`,
			next:          `{"model":"takt","snapshots":true}`,
			wins:          all,
			want:          `{"theme":"dark","model":"takt","snapshots":true}`,
			wantConflicts: []string{"/model"},
			wantChanged:   []bool{true},
		},
		{
			name:          "a value the user holds where Takt starts writing is a conflict the user keeps",
			live:          `{"model":"takt","mcp":{"servers":{"context7":{"url":"mine"}}}}`,
			last:          `{"model":"takt"}`,
			next:          `{"model":"takt","mcp":{"servers":{"context7":{"url":"takt"}}}}`,
			want:          `{"model":"takt","mcp":{"servers":{"context7":{"url":"mine"}}}}`,
			wantConflicts: []string{"/mcp/servers/context7/url"},
			wantChanged:   []bool{true},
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
			wins:          func(conflict filemerge.FieldConflict) bool { return conflict.Path == "/agents/qa/model" },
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
			name:          "a dropped field the user changed is a conflict the user keeps",
			live:          `{"agents":{"gone":{"mode":"mine"}}}`,
			last:          `{"agents":{"gone":{"mode":"a"}}}`,
			next:          `{}`,
			want:          `{"agents":{"gone":{"mode":"mine"}}}`,
			wantConflicts: []string{"/agents/gone/mode"},
			wantChanged:   []bool{true},
		},
		{
			name:          "a dropped field the user changed goes where Takt's side wins",
			live:          `{"agents":{"gone":{"mode":"mine"}}}`,
			last:          `{"agents":{"gone":{"mode":"a"}}}`,
			next:          `{}`,
			wins:          all,
			want:          `{}`,
			wantConflicts: []string{"/agents/gone/mode"},
			wantChanged:   []bool{true},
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

func TestApplyFieldsKeepsCommentsAndLayout(t *testing.T) {
	live := []byte("{\n  // the user's note\n  \"model\": \"old\", // why\n  \"agents\": {}\n}\n")
	out, _, err := filemerge.ApplyFields(live, []byte(`{"model":"old"}`), []byte(`{"model":"new","agents":{"qa":{"mode":"subagent"}}}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	want := "{\n  // the user's note\n  \"model\": \"new\", // why\n  \"agents\": {\n    \"qa\": {\n      \"mode\": \"subagent\"\n    }\n  }\n}\n"
	if string(out) != want {
		t.Fatalf("out =\n%s\nwant comments kept and the new member indented:\n%s", out, want)
	}
}

func TestReleaseEntryKeepsComments(t *testing.T) {
	live := []byte("{\n  // keep me\n  \"theme\": \"x\",\n  \"mcp\": {\"servers\": {\"takt\": {\"type\": \"local\"}}}\n}\n")
	out, err := filemerge.ReleaseEntry(live, []byte(`{"mcp":{"servers":{"takt":{"type":"local"}}}}`), nil, "mcp", "servers", "takt")
	if err != nil {
		t.Fatalf("ReleaseEntry() error = %v", err)
	}
	if want := "{\n  // keep me\n  \"theme\": \"x\"\n}\n"; string(out) != want {
		t.Fatalf("out = %q, want %q", out, want)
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

func TestApplyFieldsKeepsForeignNumbersExact(t *testing.T) {
	out, _, err := filemerge.ApplyFields([]byte(`{"user":{"id":9007199254740993,"ratio":1.50}}`), nil, []byte(`{"model":"takt"}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	if !strings.Contains(string(out), "9007199254740993") || !strings.Contains(string(out), "1.50") {
		t.Fatalf("foreign numbers rewritten: %s", out)
	}
}

func TestParseJSONObjectRejectsDataAfterTheObject(t *testing.T) {
	_, err := filemerge.ParseJSONObject([]byte("{\"a\":1}\n{\"b\":2}"))
	var invalid *filemerge.InvalidJSONError
	if !errors.As(err, &invalid) || invalid.Line != 2 {
		t.Fatalf("error = %v, want *InvalidJSONError on line 2", err)
	}
}

func TestProjectFields(t *testing.T) {
	source := `{"model":"old","theme":"dark","agents":{"qa":{"mode":"a","color":"red"}},"instructions":["mine","takt"],"mcp":{"servers":{}}}`
	out, err := filemerge.ProjectFields([]byte(source), []byte(`{"model":"x","agents":{"qa":{"mode":"b"}}}`), []byte(`{"instructions":["takt"],"absent":1}`))
	if err != nil {
		t.Fatalf("ProjectFields() error = %v", err)
	}
	assertSameJSON(t, out, `{"model":"old","agents":{"qa":{"mode":"a"}},"instructions":["takt"]}`)
}

func TestReleaseEntry(t *testing.T) {
	last := `{"mcp":{"servers":{"memory":{"command":["takt"],"type":"local"}}}}`
	cases := []struct {
		name, live, prior, want string
	}{
		{
			name: "an intact entry goes whole, the user's keys in it included, and emptied parents with it",
			live: `{"theme":"x","mcp":{"servers":{"memory":{"command":["takt"],"type":"local","timeout":5}}}}`,
			want: `{"theme":"x"}`,
		},
		{
			name:  "the entry from before the takeover comes back",
			live:  `{"mcp":{"servers":{"memory":{"command":["takt"],"type":"local"}}}}`,
			prior: `{"mcp":{"servers":{"memory":{"command":["mine"],"type":"local"}}}}`,
			want:  `{"mcp":{"servers":{"memory":{"command":["mine"],"type":"local"}}}}`,
		},
		{
			name:  "parents the prior file held stay",
			live:  `{"mcp":{"servers":{"memory":{"command":["takt"],"type":"local"}}}}`,
			prior: `{"mcp":{"servers":{}}}`,
			want:  `{"mcp":{"servers":{}}}`,
		},
		{
			name: "an entry whose Takt field the user changed stays",
			live: `{"mcp":{"servers":{"memory":{"command":["mine"],"type":"local"}}}}`,
			want: `{"mcp":{"servers":{"memory":{"command":["mine"],"type":"local"}}}}`,
		},
		{
			name: "an entry already gone leaves the file",
			live: `{"theme":"x"}`,
			want: `{"theme":"x"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := filemerge.ReleaseEntry([]byte(tc.live), []byte(last), []byte(tc.prior), "mcp", "servers", "memory")
			if err != nil {
				t.Fatalf("ReleaseEntry() error = %v", err)
			}
			assertSameJSON(t, out, tc.want)
		})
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

func TestApplyFieldsKeepsMultilineBlockCommentIndentation(t *testing.T) {
	live := []byte("{\n  /* note\n     tail */ \"theme\":\"x\"\n}\n")
	out, _, err := filemerge.ApplyFields(live, nil, []byte(`{"model":"takt"}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	want := "{\n  /* note\n     tail */ \"theme\":\"x\",\n  \"model\": \"takt\"\n}\n"
	if string(out) != want {
		t.Fatalf("out =\n%q\nwant:\n%q", out, want)
	}
	if _, err := filemerge.ParseJSONObject(out); err != nil {
		t.Fatalf("output is not valid JSONC: %v\n%s", err, out)
	}
}

func TestApplyFieldsKeepsBlockCommentWithoutOuterNewlineInline(t *testing.T) {
	live := []byte("{\"theme\":\"x\", /* note\n     tail */ \"keep\":1}\n")
	out, _, err := filemerge.ApplyFields(live, nil, []byte(`{"model":"takt"}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	if _, err := filemerge.ParseJSONObject(out); err != nil {
		t.Fatalf("output is not valid JSONC: %v\n%s", err, out)
	}
	if !filemerge.SameJSONComments(live, out) {
		t.Fatalf("comments changed:\ngot: %s\nwant comments from: %s", out, live)
	}
}

func TestApplyFieldsKeepsCommentInEmptyObject(t *testing.T) {
	live := []byte("{\n  // keep my note\n}\n")
	out, _, err := filemerge.ApplyFields(live, nil, []byte(`{"model":"takt"}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	if !filemerge.SameJSONComments(live, out) {
		t.Fatalf("comments lost in empty object:\ngot: %s", out)
	}
	obj, err := filemerge.ParseJSONObject(out)
	if err != nil {
		t.Fatalf("output is not valid JSONC: %v\n%s", err, out)
	}
	if obj["model"] != "takt" {
		t.Fatalf("model = %v, want takt", obj["model"])
	}

	nestedLive := []byte("{\n  \"agents\": {/* inline note */  }\n}\n")
	nestedOut, _, err := filemerge.ApplyFields(nestedLive, nil, []byte(`{"agents":{"qa":{"mode":"subagent"}}}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() nested error = %v", err)
	}
	if !filemerge.SameJSONComments(nestedLive, nestedOut) {
		t.Fatalf("comments lost in nested empty object:\ngot: %s", nestedOut)
	}
	if _, err := filemerge.ParseJSONObject(nestedOut); err != nil {
		t.Fatalf("nested output is not valid JSONC: %v\n%s", err, nestedOut)
	}
}

func TestReleaseEntryKeepsTrailingCommentOnPrecedingMember(t *testing.T) {
	live := []byte("{\n  \"theme\": \"dark\", // user's theme note\n  \"mcp\": {\"servers\": {\"takt\": {\"type\": \"local\"}}}\n}\n")
	out, err := filemerge.ReleaseEntry(live, []byte(`{"mcp":{"servers":{"takt":{"type":"local"}}}}`), nil, "mcp", "servers", "takt")
	if err != nil {
		t.Fatalf("ReleaseEntry() error = %v", err)
	}
	if !filemerge.SameJSONComments(live, out) {
		t.Fatalf("trailing comment lost:\ngot: %s", out)
	}
	obj, err := filemerge.ParseJSONObject(out)
	if err != nil {
		t.Fatalf("output is not valid JSONC: %v\n%s", err, out)
	}
	if obj["theme"] != "dark" || obj["mcp"] != nil {
		t.Fatalf("unexpected object after release: %#v", obj)
	}
}

func TestDeleteMemberPreservesLineCommentBeforeInlineSibling(t *testing.T) {
	live := []byte("{\n  // note\n  \"gone\": 1, \"keep\": 2\n}\n")
	out, _, err := filemerge.ApplyFields(live, []byte(`{"gone":1}`), []byte(`{}`), nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	if !filemerge.SameJSONComments(live, out) {
		t.Fatalf("comment lost:\ngot: %s", out)
	}
	obj, err := filemerge.ParseJSONObject(out)
	if err != nil {
		t.Fatalf("output is not valid JSONC: %v\n%s", err, out)
	}
	if obj["keep"] != json.Number("2") || obj["gone"] != nil {
		t.Fatalf("unexpected object: %#v", obj)
	}
}

func TestParseJSONObjectRejectsDuplicateKeys(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		line, column int
	}{
		{name: "top-level duplicate", raw: "{\n  \"a\": 1,\n  \"a\": 2\n}", line: 3, column: 3},
		{name: "nested duplicate", raw: "{\"outer\": {\"k\": 1, \"k\": 2}}", line: 1, column: 20},
		{name: "escaped duplicate", raw: "{\"a\": 1, \"\\u0061\": 2}", line: 1, column: 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := filemerge.ParseJSONObject([]byte(tc.raw))
			var invalid *filemerge.InvalidJSONError
			if !errors.As(err, &invalid) {
				t.Fatalf("error = %v, want *InvalidJSONError", err)
			}
			if invalid.Line != tc.line || invalid.Column != tc.column {
				t.Errorf("position = line %d column %d, want line %d column %d (err: %v)", invalid.Line, invalid.Column, tc.line, tc.column, err)
			}
		})
	}
}

func TestProjectFieldsAndApplyFieldsPreservePreexistingEmptyContainers(t *testing.T) {
	backup := []byte(`{"instructions":[],"agents":{},"theme":"dark"}`)
	last := []byte(`{"instructions":["takt-rule"],"agents":{"qa":{"mode":"subagent"}}}`)
	live := []byte(`{"instructions":["takt-rule"],"agents":{"qa":{"mode":"subagent"}},"theme":"dark"}`)

	projected, err := filemerge.ProjectFields(backup, last)
	if err != nil {
		t.Fatalf("ProjectFields() error = %v", err)
	}
	assertSameJSON(t, projected, `{"instructions":[],"agents":{}}`)

	released, conflicts, err := filemerge.ApplyFields(live, last, projected, nil)
	if err != nil {
		t.Fatalf("ApplyFields() error = %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("conflicts = %+v, want none", conflicts)
	}
	assertSameJSON(t, released, `{"instructions":[],"agents":{},"theme":"dark"}`)

	// A pre-existing empty container stays a no-op even when the user adds keys inside it later.
	userExtended := []byte(`{"instructions":[],"agents":{"custom":{"mode":"primary"}},"theme":"dark"}`)
	reapplied, conflicts, err := filemerge.ApplyFields(userExtended, projected, projected, nil)
	if err != nil {
		t.Fatalf("ApplyFields() reapplied error = %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("reapplied conflicts = %+v, want none", conflicts)
	}
	if string(reapplied) != string(userExtended) {
		t.Fatalf("reapplied = %s, want unchanged %s", reapplied, userExtended)
	}

	// Containers Takt created when backup lacked them are still pruned.
	noContainersBackup := []byte(`{"theme":"dark"}`)
	projectedEmpty, err := filemerge.ProjectFields(noContainersBackup, last)
	if err != nil {
		t.Fatalf("ProjectFields(noContainersBackup) error = %v", err)
	}
	assertSameJSON(t, projectedEmpty, `{}`)
	pruned, _, err := filemerge.ApplyFields(live, last, projectedEmpty, nil)
	if err != nil {
		t.Fatalf("ApplyFields(pruned) error = %v", err)
	}
	assertSameJSON(t, pruned, `{"theme":"dark"}`)
}

func TestSameJSONComments(t *testing.T) {
	cases := []struct {
		name string
		a, b []byte
		want bool
	}{
		{name: "nil and empty", a: nil, b: []byte("{}"), want: true},
		{name: "ignores comment markers inside strings", a: []byte(`{"u":"http://a /*b*/"}`), b: []byte(`{}`), want: true},
		{name: "escaped quote before comment", a: []byte("{\"s\":\"a\\\"\"// c\n}"), b: []byte("{} // c"), want: true},
		{name: "crlf and lf line comments match", a: []byte("// one\r\n// two\n{}"), b: []byte("// one\n// two"), want: true},
		{name: "line vs block differs", a: []byte("// one\n{}"), b: []byte("/* one */{}"), want: false},
		{name: "order differs", a: []byte("// a\n/* b */{}"), b: []byte("/* b */\n// a\n{}"), want: false},
		{name: "extra comment differs", a: []byte("// a\n{}"), b: []byte("// a\n// b\n{}"), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := filemerge.SameJSONComments(tc.a, tc.b); got != tc.want {
				t.Errorf("SameJSONComments(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}
