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
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// FieldConflict is a field Takt owns whose value on disk is no longer the
// one Takt wrote.
type FieldConflict struct {
	// Path is the field's JSON Pointer.
	Path string `json:"path"`
	// Live is the value on disk, nil when the field was removed.
	Live any `json:"live"`
	// Next is the value Takt writes now, nil when Takt stops writing the field.
	Next any `json:"next"`
	// Changed reports that Takt writes a different value than before, so the
	// operation itself changes the field.
	Changed bool `json:"changed"`
}

// TaktWins decides a field conflict: true writes Takt's value (or removes
// the field Takt stopped writing), false keeps the user's.
type TaktWins func(FieldConflict) bool

// ApplyFields writes next, the fields Takt writes now, onto live, the JSON
// object on disk, against last, the fields Takt wrote before (empty when
// Takt adopts the file). Only paths in last or next are read or written, so
// content Takt never wrote is never compared or touched.
//
// A leaf (a scalar, an array, or an empty object) absent from live, or still
// holding Takt's value, takes next; one Takt stopped writing is removed while
// it still holds Takt's value. A leaf the user changed is a conflict, a
// removal included, and so is one Takt starts writing that live already holds
// with another value: Takt's side wins only where taktWins reports so (nil
// keeps every user value). Arrays under arrayUnionKeys are registries the
// user extends, so Takt adds and removes only its own entries there.
//
// Conflicts are sorted by path. Only the members Takt writes change: comments
// and layout elsewhere stay, and when nothing changes live is returned
// byte-for-byte.
func ApplyFields(live, last, next []byte, taktWins TaktWins) ([]byte, []FieldConflict, error) {
	liveObject, err := ParseJSONObject(live)
	if err != nil {
		return nil, nil, err
	}
	lastObject, err := ParseJSONObject(last)
	if err != nil {
		return nil, nil, fmt.Errorf(texts.FileMergeReadLastFieldsFmt, err)
	}
	nextObject, err := ParseJSONObject(next)
	if err != nil {
		return nil, nil, fmt.Errorf(texts.FileMergeReadNextFieldsFmt, err)
	}
	apply := fieldApply{taktWins: taktWins}
	apply.object(liveObject, lastObject, nextObject, nil)
	slices.SortFunc(apply.conflicts, func(a, b FieldConflict) int { return strings.Compare(a.Path, b.Path) })
	if len(apply.edits) == 0 {
		return live, apply.conflicts, nil
	}
	out, err := editJSON(live, liveObject, apply.edits)
	if err != nil {
		return nil, nil, fmt.Errorf(texts.FileMergeWriteFieldsFmt, err)
	}
	return out, apply.conflicts, nil
}

// fieldApply accumulates one ApplyFields walk: the conflicts met and the
// edits that write the result.
type fieldApply struct {
	taktWins  TaktWins
	conflicts []FieldConflict
	edits     []jsonEdit
}

// set records that the member at keys now holds value.
func (a *fieldApply) set(keys []string, value any) {
	a.edits = append(a.edits, jsonEdit{keys: keys, value: value})
}

// remove records that the member at keys is gone.
func (a *fieldApply) remove(keys []string) {
	a.edits = append(a.edits, jsonEdit{keys: keys, remove: true})
}

var pointerEscaper = strings.NewReplacer("~", "~0", model.Slash, "~1")

// fieldPointer returns the JSON Pointer of the field at keys, the form
// FieldConflict.Path and the taktWins argument of ApplyFields use.
func fieldPointer(keys ...string) string {
	var pointer strings.Builder
	for _, key := range keys {
		pointer.WriteString(model.Slash + pointerEscaper.Replace(key))
	}
	return pointer.String()
}

// conflict records a user change and reports whether Takt's side wins.
func (a *fieldApply) conflict(conflict FieldConflict) bool {
	a.conflicts = append(a.conflicts, conflict)
	return a.taktWins != nil && a.taktWins(conflict)
}

func (a *fieldApply) object(live, last, next map[string]any, at []string) {
	names := slices.Sorted(maps.Keys(last))
	for name := range next {
		if _, seen := last[name]; !seen {
			names = append(names, name)
		}
	}
	for _, name := range names {
		keys := append(slices.Clone(at), name)
		lastValue, inLast := last[name]
		nextValue, inNext := next[name]
		liveValue, inLive := live[name]
		switch {
		case arrayUnionKeys[name] && a.registry(live, keys, lastValue, nextValue, liveValue, inLast, inNext, inLive):
		case a.nested(live, keys, lastValue, nextValue, liveValue, inLast, inNext, inLive):
		default:
			a.leaf(live, keys, lastValue, nextValue, liveValue, inLast, inNext, inLive)
		}
	}
}

// nested recurses when every present side is an object and Takt writes or
// wrote fields inside it; it reports false when the key is a leaf instead.
func (a *fieldApply) nested(live map[string]any, keys []string, lastValue, nextValue, liveValue any, inLast, inNext, inLive bool) bool {
	lastObject, nextObject, liveObject, ok := presentSidesAs[map[string]any](lastValue, nextValue, liveValue, inLast, inNext, inLive)
	if !ok {
		return false
	}
	if len(lastObject) == 0 && len(nextObject) == 0 {
		// Empty objects are leaves; one all three sides hold is already in place.
		return inLast && inNext && inLive
	}
	key := keys[len(keys)-1]
	edits := len(a.edits)
	if !inLive {
		liveObject = map[string]any{}
	}
	a.object(liveObject, lastObject, nextObject, keys)
	switch {
	case !inLive:
		// The file holds no object here yet: it is written whole.
		a.edits = a.edits[:edits]
		if len(liveObject) > 0 {
			live[key] = liveObject
			a.set(keys, liveObject)
		}
	case !inNext && len(liveObject) == 0:
		// Takt no longer writes here and nothing else is left.
		delete(live, key)
		a.remove(keys)
	}
	return true
}

func (a *fieldApply) leaf(live map[string]any, keys []string, lastValue, nextValue, liveValue any, inLast, inNext, inLive bool) {
	key, path := keys[len(keys)-1], fieldPointer(keys...)
	liveIsLast := inLast && inLive && reflect.DeepEqual(liveValue, lastValue)
	write := false
	switch {
	case !inNext && !inLive:
	case !inNext:
		// Takt stops writing the field: its value goes, a user change only
		// where Takt's side wins.
		if liveIsLast || a.conflict(FieldConflict{Path: path, Live: liveValue, Changed: true}) {
			delete(live, key)
			a.remove(keys)
		}
	case inLive && reflect.DeepEqual(liveValue, nextValue):
	case liveIsLast || !inLast && !inLive:
		write = true
	default:
		// The user changed or removed Takt's value, or already holds another
		// one where Takt starts writing.
		write = a.conflict(FieldConflict{Path: path, Live: liveValue, Next: nextValue, Changed: !inLast || !reflect.DeepEqual(nextValue, lastValue)})
	}
	if write {
		live[key] = nextValue
		a.set(keys, nextValue)
	}
}

// presentSidesAs asserts the last, next and live values of a key to T. It
// reports false when a side present at the key holds another type.
func presentSidesAs[T any](lastValue, nextValue, liveValue any, inLast, inNext, inLive bool) (last, next, live T, ok bool) {
	last, lastIsT := lastValue.(T)
	next, nextIsT := nextValue.(T)
	live, liveIsT := liveValue.(T)
	ok = (!inLast || lastIsT) && (!inNext || nextIsT) && (!inLive || liveIsT)
	return last, next, live, ok
}

// mergeRegistryEntries returns the live entries without those Takt dropped,
// plus the ones Takt newly writes, and separately the entries Takt still
// writes that the user removed.
func mergeRegistryEntries(lastEntries, nextEntries, liveEntries []any) (entries, removed []any) {
	entries = make([]any, 0, len(liveEntries)+len(nextEntries))
	for _, entry := range liveEntries {
		if containsArrayEntry(lastEntries, entry) && !containsArrayEntry(nextEntries, entry) {
			continue
		}
		entries = append(entries, entry)
	}
	for _, entry := range nextEntries {
		if containsArrayEntry(lastEntries, entry) && !containsArrayEntry(liveEntries, entry) {
			removed = append(removed, entry)
		} else if !containsArrayEntry(entries, entry) {
			entries = append(entries, entry)
		}
	}
	return entries, removed
}

// registry applies Takt's own entries of a user-extensible array: entries
// Takt dropped are removed and new ones appended. An entry the user removed
// while Takt still writes it is a conflict on the array. It reports false
// when a present side is not an array, so the key is applied as a leaf.
//
// ponytail: a changed registry is written whole, so a comment inside that one
// array goes; edit its entries in place if users comment their registries.
func (a *fieldApply) registry(live map[string]any, keys []string, lastValue, nextValue, liveValue any, inLast, inNext, inLive bool) bool {
	lastEntries, nextEntries, liveEntries, ok := presentSidesAs[[]any](lastValue, nextValue, liveValue, inLast, inNext, inLive)
	if !ok {
		return false
	}
	entries, removed := mergeRegistryEntries(lastEntries, nextEntries, liveEntries)
	if len(removed) > 0 && a.conflict(FieldConflict{Path: fieldPointer(keys...), Live: liveValue, Next: nextValue}) {
		entries = append(entries, removed...)
	}
	key := keys[len(keys)-1]
	switch {
	case inLive && len(entries) == 0 && !inNext:
		delete(live, key)
		a.remove(keys)
	case !inLive && len(entries) == 0:
	case !inLive || !reflect.DeepEqual(entries, liveEntries):
		live[key] = entries
		a.set(keys, entries)
	}
	return true
}

// ProjectFields returns the fields of source at the paths any of shapes
// holds, with the leaves ApplyFields compares: under a registry key, only the
// entries the shape lists too. It recovers the values a set of fields had in
// another version of the file.
func ProjectFields(source []byte, shapes ...[]byte) ([]byte, error) {
	sourceObject, err := ParseJSONObject(source)
	if err != nil {
		return nil, err
	}
	projected := map[string]any{}
	for _, shape := range shapes {
		shapeObject, err := ParseJSONObject(shape)
		if err != nil {
			return nil, fmt.Errorf(texts.FileMergeReadProjectedFmt, err)
		}
		projected = mergeObjects(projected, project(sourceObject, shapeObject))
	}
	return encodeObject(projected)
}

func project(source, shape map[string]any) map[string]any {
	out := map[string]any{}
	for key, shapeValue := range shape {
		sourceValue, inSource := source[key]
		if !inSource {
			continue
		}
		sourceObject, sourceIsObject := sourceValue.(map[string]any)
		shapeObject, shapeIsObject := shapeValue.(map[string]any)
		sourceEntries, sourceIsArray := sourceValue.([]any)
		shapeEntries, shapeIsArray := shapeValue.([]any)
		switch {
		case sourceIsObject && shapeIsObject && len(shapeObject) > 0:
			if nested := project(sourceObject, shapeObject); len(nested) > 0 || len(sourceObject) == 0 {
				out[key] = nested
			}
		case arrayUnionKeys[key] && sourceIsArray && shapeIsArray:
			entries := slices.DeleteFunc(slices.Clone(sourceEntries), func(entry any) bool { return !containsArrayEntry(shapeEntries, entry) })
			out[key] = entries
		default:
			out[key] = sourceValue
		}
	}
	return out
}

// ReleaseEntry removes the object at keys that Takt registered in live and the
// user may extend, as one unit: a fragment of it is no valid entry (an MCP
// server needs its type). While every field last holds there still has
// Takt's value, the object goes, or becomes prior's object at keys when prior
// holds one; parents left empty go too unless prior holds them. A field the
// user changed keeps the object as it is. Nothing to release returns live
// byte-for-byte.
func ReleaseEntry(live, last, prior []byte, keys ...string) ([]byte, error) {
	liveObject, err := ParseJSONObject(live)
	if err != nil {
		return nil, err
	}
	lastObject, err := ParseJSONObject(last)
	if err != nil {
		return nil, fmt.Errorf(texts.FileMergeReadReleasedFmt, err)
	}
	priorObject, err := ParseJSONObject(prior)
	if err != nil {
		return nil, fmt.Errorf(texts.FileMergeReadPriorFmt, err)
	}
	parents, name := keys[:len(keys)-1], keys[len(keys)-1]
	chain, found := findJSONPath(liveObject, parents)
	if !found {
		return live, nil
	}
	entry, isObject := chain[len(chain)-1][name].(map[string]any)
	lastChain, recorded := findJSONPath(lastObject, keys)
	if !isObject || !recorded {
		return live, nil
	}
	for field, value := range lastChain[len(lastChain)-1] {
		if !reflect.DeepEqual(entry[field], value) {
			return live, nil
		}
	}
	if priorChain, held := findJSONPath(priorObject, keys); held {
		return editJSON(live, liveObject, []jsonEdit{{keys: keys, value: priorChain[len(priorChain)-1]}})
	}
	return editJSON(live, liveObject, removeMember(liveObject, keys, func(parents []string) bool {
		_, kept := findJSONPath(priorObject, parents)
		return kept
	}))
}
