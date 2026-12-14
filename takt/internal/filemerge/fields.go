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
	"maps"
	"reflect"
	"slices"
	"strings"
)

// FieldConflict is a field Takt owns whose value on disk is no longer the
// one Takt wrote.
type FieldConflict struct {
	// Path is the field's JSON Pointer.
	Path string `json:"path"`
	// Live is the value on disk, nil when the field was removed.
	Live any `json:"live"`
	// Next is the value Takt writes now.
	Next any `json:"next"`
	// Changed reports that Takt writes a different value than before, so the
	// operation itself changes the field.
	Changed bool `json:"changed"`
}

// ApplyFields writes next, the fields Takt writes now, onto live, the JSON
// object on disk, against last, the fields Takt wrote before (empty when
// Takt adopts the file). Only paths in last or next are read or written, so
// content Takt never wrote is never compared or touched.
//
// A leaf (a scalar, an array, or an empty object) Takt never wrote, or still
// holding Takt's value, takes next; one Takt stopped writing is removed while
// it still holds Takt's value. A leaf the user changed is a conflict: it takes
// next only where taktWins reports so (nil keeps every user change). Arrays
// under arrayUnionKeys are registries the user extends, so Takt adds and
// removes only its own entries there.
//
// Conflicts are sorted by path. When nothing changes, live is returned
// byte-for-byte, so comments and formatting survive a no-op.
func ApplyFields(live, last, next []byte, taktWins func(path string) bool) ([]byte, []FieldConflict, error) {
	liveObject, err := ParseJSONObject(live)
	if err != nil {
		return nil, nil, err
	}
	lastObject, err := ParseJSONObject(last)
	if err != nil {
		return nil, nil, fmt.Errorf("read previously applied fields: %w", err)
	}
	nextObject, err := ParseJSONObject(next)
	if err != nil {
		return nil, nil, fmt.Errorf("read fields to apply: %w", err)
	}
	apply := fieldApply{taktWins: taktWins}
	apply.object(liveObject, lastObject, nextObject, "")
	slices.SortFunc(apply.conflicts, func(a, b FieldConflict) int { return strings.Compare(a.Path, b.Path) })
	if !apply.changed {
		return live, apply.conflicts, nil
	}
	// User strings stay byte-faithful: no HTML escaping.
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(liveObject); err != nil {
		return nil, nil, fmt.Errorf("marshal applied fields: %w", err)
	}
	return out.Bytes(), apply.conflicts, nil
}

// fieldApply accumulates one ApplyFields walk.
type fieldApply struct {
	taktWins  func(string) bool
	changed   bool
	conflicts []FieldConflict
}

var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

// FieldPointer returns the JSON Pointer of the field at keys, the form
// FieldConflict.Path and the taktWins argument of ApplyFields use.
func FieldPointer(keys ...string) string {
	var pointer strings.Builder
	for _, key := range keys {
		pointer.WriteString("/" + pointerEscaper.Replace(key))
	}
	return pointer.String()
}

// conflict records a user change at path and reports whether Takt's value wins.
func (a *fieldApply) conflict(path string, liveValue, nextValue any, changed bool) bool {
	a.conflicts = append(a.conflicts, FieldConflict{Path: path, Live: liveValue, Next: nextValue, Changed: changed})
	return a.taktWins != nil && a.taktWins(path)
}

func (a *fieldApply) object(live, last, next map[string]any, at string) {
	keys := slices.Sorted(maps.Keys(last))
	for key := range next {
		if _, seen := last[key]; !seen {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		path := at + FieldPointer(key)
		lastValue, inLast := last[key]
		nextValue, inNext := next[key]
		liveValue, inLive := live[key]
		switch {
		case arrayUnionKeys[key] && a.registry(live, key, path, lastValue, nextValue, liveValue, inLast, inNext, inLive):
		case a.nested(live, key, path, lastValue, nextValue, liveValue, inLast, inNext, inLive):
		default:
			a.leaf(live, key, path, lastValue, nextValue, liveValue, inLast, inNext, inLive)
		}
	}
}

// nested recurses when every present side is an object and Takt writes or
// wrote fields inside it; it reports false when the key is a leaf instead.
func (a *fieldApply) nested(live map[string]any, key, path string, lastValue, nextValue, liveValue any, inLast, inNext, inLive bool) bool {
	lastObject, lastIsObject := lastValue.(map[string]any)
	nextObject, nextIsObject := nextValue.(map[string]any)
	liveObject, liveIsObject := liveValue.(map[string]any)
	if (inLast && !lastIsObject) || (inNext && !nextIsObject) || (inLive && !liveIsObject) {
		return false
	}
	if len(lastObject) == 0 && len(nextObject) == 0 {
		return false
	}
	if !inLive {
		liveObject = map[string]any{}
	}
	a.object(liveObject, lastObject, nextObject, path)
	switch {
	case !inLive && len(liveObject) > 0:
		live[key] = liveObject
	case inLive && !inNext && len(liveObject) == 0:
		// Takt no longer writes here and nothing else is left.
		delete(live, key)
		a.changed = true
	}
	return true
}

func (a *fieldApply) leaf(live map[string]any, key, path string, lastValue, nextValue, liveValue any, inLast, inNext, inLive bool) {
	liveIsLast := inLast && inLive && reflect.DeepEqual(liveValue, lastValue)
	write := false
	switch {
	case !inNext:
		if liveIsLast {
			delete(live, key)
			a.changed = true
		}
	case inLive && reflect.DeepEqual(liveValue, nextValue):
	case !inLast || liveIsLast:
		write = true
	default:
		write = a.conflict(path, liveValue, nextValue, !reflect.DeepEqual(nextValue, lastValue))
	}
	if write {
		live[key] = nextValue
		a.changed = true
	}
}

// registry applies Takt's own entries of a user-extensible array: entries
// Takt dropped are removed and new ones appended. An entry the user removed
// while Takt still writes it is a conflict on the array. It reports false
// when a present side is not an array, so the key is applied as a leaf.
func (a *fieldApply) registry(live map[string]any, key, path string, lastValue, nextValue, liveValue any, inLast, inNext, inLive bool) bool {
	lastEntries, lastIsArray := lastValue.([]any)
	nextEntries, nextIsArray := nextValue.([]any)
	liveEntries, liveIsArray := liveValue.([]any)
	if (inLast && !lastIsArray) || (inNext && !nextIsArray) || (inLive && !liveIsArray) {
		return false
	}
	entries := make([]any, 0, safeCap(len(liveEntries), len(nextEntries)))
	for _, entry := range liveEntries {
		if containsArrayEntry(lastEntries, entry) && !containsArrayEntry(nextEntries, entry) {
			continue
		}
		entries = append(entries, entry)
	}
	var removed []any
	for _, entry := range nextEntries {
		if containsArrayEntry(lastEntries, entry) && !containsArrayEntry(liveEntries, entry) {
			removed = append(removed, entry)
		} else if !containsArrayEntry(entries, entry) {
			entries = append(entries, entry)
		}
	}
	if len(removed) > 0 && a.conflict(path, liveValue, nextValue, false) {
		entries = append(entries, removed...)
	}
	switch {
	case inLive && len(entries) == 0 && !inNext:
		delete(live, key)
		a.changed = true
	case !inLive && len(entries) == 0:
	case !inLive || !reflect.DeepEqual(entries, liveEntries):
		live[key] = entries
		a.changed = true
	}
	return true
}
