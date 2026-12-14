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
	"testing"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
)

func TestParseJSONObjectReadsJSONC(t *testing.T) {
	object, err := filemerge.ParseJSONObject([]byte(`{
	  // VS Code-style comments and trailing commas
	  "editor.fontSize": 14,
	  "files.exclude": {
	    "**/.git": true,
	  },
	}`))
	if err != nil {
		t.Fatalf("ParseJSONObject() error = %v", err)
	}
	if object["editor.fontSize"] != json.Number("14") {
		t.Fatalf("editor.fontSize = %#v, want 14 as written", object["editor.fontSize"])
	}
}

// TestParseJSONObjectRejectsInvalidInput checks that input which is not a
// JSON object is rejected with its position in the original bytes, never
// read as an empty object a caller could mistake for content safe to replace.
func TestParseJSONObjectRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name         string
		raw          string
		line, column int
	}{
		{name: "syntax error", raw: "{\n  \"a\": 1,\n  x\n}", line: 3, column: 3},
		{name: "syntax error after comment", raw: "{\n// note\n  \"a\": 1,\n  x\n}", line: 4, column: 3},
		{name: "array root", raw: "[1, 2]", line: 1, column: 1},
		{name: "null root after whitespace", raw: "  null", line: 1, column: 3},
		{name: "scalar root", raw: `"text"`, line: 1, column: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			object, err := filemerge.ParseJSONObject([]byte(tt.raw))
			var invalid *filemerge.InvalidJSONError
			if object != nil || !errors.As(err, &invalid) {
				t.Fatalf("ParseJSONObject() = %v, %v; want no object and an *InvalidJSONError", object, err)
			}
			if invalid.Line != tt.line || invalid.Column != tt.column {
				t.Errorf("position = line %d column %d; want line %d column %d", invalid.Line, invalid.Column, tt.line, tt.column)
			}
		})
	}
}

func TestParseJSONObjectReadsACommentOnlyFileAsEmpty(t *testing.T) {
	for _, raw := range []string{"", "  \n", "// todo\n", "/* todo */"} {
		object, err := filemerge.ParseJSONObject([]byte(raw))
		if err != nil || len(object) != 0 {
			t.Errorf("ParseJSONObject(%q) = %v, %v; want an empty object", raw, object, err)
		}
	}
}
