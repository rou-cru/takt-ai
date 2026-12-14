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
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tailscale/hujson"
)

// jsonEdit sets the member at keys of a JSON object to value, or removes it.
type jsonEdit struct {
	keys   []string
	value  any
	remove bool
}

// editJSON applies edits, in order, to raw, a JSONC object, touching only the
// members they name: comments and layout elsewhere stay as the user wrote
// them, and a value written takes the indentation of its member. Content that
// holds no JSON value yet is written whole from object, the edits' result.
func editJSON(raw []byte, object map[string]any, edits []jsonEdit) ([]byte, error) {
	if len(bytes.TrimSpace(NormalizeJSON(raw))) == 0 {
		return encodeObject(object)
	}
	root, err := hujson.Parse(raw)
	if err != nil {
		return nil, err
	}
	for _, edit := range edits {
		if err := applyEdit(&root, edit); err != nil {
			return nil, err
		}
	}
	return root.Pack(), nil
}

func applyEdit(root *hujson.Value, edit jsonEdit) error {
	holder, indent := root, ""
	parents, name := edit.keys[:len(edit.keys)-1], edit.keys[len(edit.keys)-1]
	for _, key := range parents {
		object, _ := holder.Value.(*hujson.Object)
		at := memberIndex(object, key)
		if at < 0 {
			return fmt.Errorf("edit %s: no object holds %q", FieldPointer(edit.keys...), key)
		}
		indent = memberIndent(object.Members[at], indent)
		holder = &object.Members[at].Value
	}
	object, isObject := holder.Value.(*hujson.Object)
	if !isObject {
		return fmt.Errorf("edit %s: its parent is not an object", FieldPointer(edit.keys...))
	}
	at := memberIndex(object, name)
	switch {
	case edit.remove:
		if at >= 0 {
			object.Members = slices.Delete(object.Members, at, at+1)
		}
		return nil
	case at >= 0:
		value, err := encodeAt(edit.value, memberIndent(object.Members[at], indent))
		object.Members[at].Value.Value = value
		return err
	}
	// A new member follows the layout of the last one, or opens an empty
	// object one level deeper than its parent.
	before, childIndent := "\n"+indent+"  ", indent+"  "
	if len(object.Members) > 0 {
		last := string(object.Members[len(object.Members)-1].Name.BeforeExtra)
		before = " "
		if newline := strings.LastIndexByte(last, '\n'); newline >= 0 {
			before, childIndent = "\n"+last[newline+1:], last[newline+1:]
		}
	} else {
		object.AfterExtra = hujson.Extra("\n" + indent)
	}
	value, err := encodeAt(edit.value, childIndent)
	if err != nil {
		return err
	}
	object.Members = append(object.Members, hujson.ObjectMember{
		Name:  hujson.Value{BeforeExtra: hujson.Extra(before), Value: hujson.String(name)},
		Value: hujson.Value{BeforeExtra: hujson.Extra(" "), Value: value},
	})
	return nil
}

func memberIndex(object *hujson.Object, name string) int {
	if object == nil {
		return -1
	}
	return slices.IndexFunc(object.Members, func(member hujson.ObjectMember) bool {
		literal, isLiteral := member.Name.Value.(hujson.Literal)
		return isLiteral && literal.String() == name
	})
}

// memberIndent is the indentation a member's name line has, or one level
// deeper than parent when the member shares its line.
func memberIndent(member hujson.ObjectMember, parent string) string {
	before := string(member.Name.BeforeExtra)
	if newline := strings.LastIndexByte(before, '\n'); newline >= 0 {
		return before[newline+1:]
	}
	return parent + "  "
}

// encodeAt encodes value as indented JSON whose continuation lines start at
// indent. User strings stay byte-faithful: no HTML escaping.
func encodeAt(value any, indent string) (hujson.ValueTrimmed, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent(indent, "  ")
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	parsed, err := hujson.Parse(bytes.TrimSpace(out.Bytes()))
	return parsed.Value, err
}

// encodeObject writes a config object as indented JSON. User strings stay
// byte-faithful: no HTML escaping.
func encodeObject(object map[string]any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(object); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// removeMember removes the member at keys from object and returns the edits
// that remove it from the file, its parents left empty included unless kept
// reports them. It returns no edits when object holds nothing at keys.
func removeMember(object map[string]any, keys []string, kept func(parents []string) bool) []jsonEdit {
	parents, name := keys[:len(keys)-1], keys[len(keys)-1]
	chain, found := findJSONPath(object, parents)
	if !found {
		return nil
	}
	if _, present := chain[len(chain)-1][name]; !present {
		return nil
	}
	delete(chain[len(chain)-1], name)
	edits := []jsonEdit{{keys: keys, remove: true}}
	for depth := len(chain) - 1; depth > 0 && len(chain[depth]) == 0; depth-- {
		if kept != nil && kept(parents[:depth]) {
			break
		}
		delete(chain[depth-1], parents[depth-1])
		edits = append(edits, jsonEdit{keys: parents[:depth], remove: true})
	}
	return edits
}

// withoutMember returns raw with the member at keys removed, and parents it
// leaves empty; raw comes back as it is, and false, when it holds no such
// member or is no JSON object.
func withoutMember(raw []byte, keys ...string) ([]byte, bool, error) {
	object, err := ParseJSONObject(raw)
	if err != nil {
		return raw, false, nil
	}
	edits := removeMember(object, keys, nil)
	if len(edits) == 0 {
		return raw, false, nil
	}
	out, err := editJSON(raw, object, edits)
	return out, err == nil, err
}

func findJSONPath(root map[string]any, parents []string) ([]map[string]any, bool) {
	chain := []map[string]any{root}
	for _, parent := range parents {
		nested, ok := chain[len(chain)-1][parent].(map[string]any)
		if !ok {
			return nil, false
		}
		chain = append(chain, nested)
	}
	return chain, true
}
