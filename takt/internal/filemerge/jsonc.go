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

	"github.com/tailscale/hujson"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Layout tokens of a JSONC edit: the blanks an indent is made of and a
// Windows line break.
const (
	horizontalWhitespace = " \t"
	crlf                 = "\r\n"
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
	holder, indent := root, model.Empty
	parents, name := edit.keys[:len(edit.keys)-1], edit.keys[len(edit.keys)-1]
	for _, key := range parents {
		object, isObject := holder.Value.(*hujson.Object)
		if !isObject {
			return fmt.Errorf(texts.FileMergeEditNoHolderFmt, fieldPointer(edit.keys...), key)
		}
		at := memberIndex(object, key)
		if at < 0 {
			return fmt.Errorf(texts.FileMergeEditNoHolderFmt, fieldPointer(edit.keys...), key)
		}
		indent = memberIndent(object.Members[at], indent)
		holder = &object.Members[at].Value
	}
	object, isObject := holder.Value.(*hujson.Object)
	if !isObject {
		return fmt.Errorf(texts.FileMergeEditParentNotObjFmt, fieldPointer(edit.keys...))
	}
	at := memberIndex(object, name)
	switch {
	case edit.remove:
		if at < 0 {
			return nil
		}
		removed := object.Members[at]
		object.Members = slices.Delete(object.Members, at, at+1)
		retained, endsWithLine := mergeRemovedComments(removed.Name.BeforeExtra, removed.Value.AfterExtra, indent)
		if len(retained) == 0 {
			return nil
		}
		if at < len(object.Members) {
			object.Members[at].Name.BeforeExtra = prependCommentExtra(object.Members[at].Name.BeforeExtra, retained, endsWithLine, indent)
		} else {
			object.AfterExtra = prependCommentExtra(object.AfterExtra, retained, endsWithLine, indent)
		}
		return nil
	case at >= 0:
		value, err := encodeAt(edit.value, memberIndent(object.Members[at], indent))
		object.Members[at].Value.Value = value
		return err
	}
	// A new member follows the layout of the last one, or opens an empty
	// object one level deeper than its parent.
	before, childIndent := model.Newline+indent+model.JSONIndent, indent+model.JSONIndent
	if len(object.Members) > 0 {
		before = model.Space
		if lastIndent, ok := extraIndent(object.Members[len(object.Members)-1].Name.BeforeExtra); ok {
			before, childIndent = model.Newline+lastIndent, lastIndent
		}
	} else if len(scanJSONComments(object.AfterExtra)) > 0 {
		trimmed := bytes.TrimRight(object.AfterExtra, horizontalWhitespace)
		if bytes.HasSuffix(trimmed, []byte{'\n'}) {
			object.AfterExtra = hujson.Extra(string(trimmed) + indent)
		} else {
			object.AfterExtra = hujson.Extra(string(trimmed) + model.Newline + indent)
		}
	} else {
		object.AfterExtra = hujson.Extra(model.Newline + indent)
	}
	value, err := encodeAt(edit.value, childIndent)
	if err != nil {
		return err
	}
	object.Members = append(object.Members, hujson.ObjectMember{
		Name:  hujson.Value{BeforeExtra: hujson.Extra(before), Value: hujson.String(name)},
		Value: hujson.Value{BeforeExtra: hujson.Extra(model.Space), Value: value},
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
	if indent, ok := extraIndent(member.Name.BeforeExtra); ok {
		return indent
	}
	return parent + model.JSONIndent
}

// extraIndent returns the leading horizontal whitespace on the last line of
// extra outside comments, and whether extra contains a newline outside
// comments.
func extraIndent(extra hujson.Extra) (string, bool) {
	lastNewline := lastNewlineOutsideComments(extra)
	if lastNewline < 0 {
		return model.Empty, false
	}
	rest := extra[lastNewline+1:]
	end := 0
	for end < len(rest) && (rest[end] == ' ' || rest[end] == '\t') {
		end++
	}
	return string(rest[:end]), true
}

// lastNewlineOutsideComments returns the index of the last newline of extra
// that is not inside a comment (a line comment's own terminating newline
// counts), or -1 when there is none.
func lastNewlineOutsideComments(extra hujson.Extra) int {
	lastNewline := -1
	line, block := false, false
	for i := 0; i < len(extra); i++ {
		ch := extra[i]
		var next byte
		if i+1 < len(extra) {
			next = extra[i+1]
		}
		switch {
		case line:
			if ch == '\n' {
				line = false
				lastNewline = i
			}
		case block:
			if ch == '*' && next == '/' {
				block = false
				i++
			}
		case ch == '/' && next == '/':
			line = true
			i++
		case ch == '/' && next == '*':
			block = true
			i++
		case ch == '\n':
			lastNewline = i
		}
	}
	return lastNewline
}

func mergeRemovedComments(before, after hujson.Extra, indent string) ([]byte, bool) {
	beforeComments, beforeLine := extractLeadingComments(before)
	afterComments, afterLine := extractLeadingComments(after)
	switch {
	case len(beforeComments) == 0:
		return afterComments, afterLine
	case len(afterComments) == 0:
		return beforeComments, beforeLine
	default:
		return prependCommentExtra(afterComments, beforeComments, beforeLine, indent), afterLine
	}
}

func extractLeadingComments(extra hujson.Extra) ([]byte, bool) {
	comments := scanJSONComments(extra)
	if len(comments) == 0 {
		return nil, false
	}
	last := comments[len(comments)-1]
	return extra[:last.end], last.line
}

func prependCommentExtra(dest, comment []byte, endsWithLine bool, indent string) hujson.Extra {
	out := make([]byte, 0, len(comment)+1+len(indent)+len(dest))
	out = append(out, comment...)
	if endsWithLine && !bytes.HasPrefix(dest, []byte{'\n'}) && !bytes.HasPrefix(dest, []byte(crlf)) {
		out = append(out, '\n')
		out = append(out, indent...)
	}
	out = append(out, dest...)
	return hujson.Extra(out)
}

// encodeAt encodes value as indented JSON whose continuation lines start at
// indent. User strings stay byte-faithful: no HTML escaping.
func encodeAt(value any, indent string) (hujson.ValueTrimmed, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent(indent, model.JSONIndent)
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
	encoder.SetIndent(model.Empty, model.JSONIndent)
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
