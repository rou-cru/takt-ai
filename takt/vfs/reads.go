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

package vfs

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Read selectors an assignment may state. all and free are the two that cover
// more than their name, and anything else is an exact path, so a grant cannot
// widen by accident.
const (
	// ReadAll covers every path; it is refused while another unit in flight holds one.
	ReadAll = "all"
	// ReadFree covers every path except those another unit in flight holds.
	ReadFree = "free"
)

// ValidateReads rejects a selector that names nothing it can match.
func ValidateReads(selectors []string) error {
	for _, selector := range selectors {
		switch {
		case selector == ReadAll || selector == ReadFree:
		case strings.HasPrefix(selector, extSelectorStart):
			if strings.ContainsAny(selector[1:], selectorMetaChars) || len(selector) == 2 {
				return fmt.Errorf(texts.VFSReadSelectorNotExtensionFmt, ErrInvalidPath, selector)
			}
		default:
			dir := strings.TrimSuffix(strings.TrimSuffix(selector, model.Slash), model.GlobDescendants)
			if !fs.ValidPath(dir) || dir == model.CurrentDir || !lexicallyCanonical(dir) {
				return fmt.Errorf(texts.VFSReadSelectorFmt, ErrInvalidPath, selector)
			}
		}
	}
	return nil
}

// readCovers reports whether selector names rel; the selector forms here are
// the read grant's whole meaning, so every caller that admits a read decides
// by this function.
func readCovers(selector, rel string) bool {
	switch {
	case selector == ReadAll || selector == ReadFree:
		return true
	case strings.HasPrefix(selector, extSelectorStart):
		return strings.HasSuffix(path.Base(rel), selector[1:])
	case strings.HasSuffix(selector, model.GlobDescendants):
		return strings.HasPrefix(rel, strings.TrimSuffix(selector, recursiveGlob))
	case strings.HasSuffix(selector, model.Slash):
		return path.Dir(rel) == strings.TrimSuffix(selector, model.Slash)
	}
	return rel == selector
}

// readsCover reports whether any selector names rel, so a grant is the union
// of its selectors and no caller re-implements the match.
func readsCover(selectors []string, rel string) bool {
	return slices.ContainsFunc(selectors, func(selector string) bool { return readCovers(selector, rel) })
}

// readsExplicitlyCover reports whether a selector other than free names rel:
// only those refuse a launch over work in flight.
func readsExplicitlyCover(selectors []string, rel string) bool {
	return slices.ContainsFunc(selectors, func(selector string) bool { return selector != ReadFree && readCovers(selector, rel) })
}

// liveLocked reports whether key's binding holds its paths as a mutex: it is
// awaiting launch, or its own attempt is the one its unit runs. A binding
// released before adoption, or left by an earlier attempt, runs nothing, even
// while its unit runs under another binding.
func (f *FS) liveLocked(p history.Projection, key BindingKey) bool {
	b, ok := f.bindings[key]
	if !ok {
		return false
	}
	if b.Prelaunch {
		return true
	}
	u, known := p.Unit(b.SessionID, b.WorkUnitID)
	return known && b.AttemptID != model.Empty && u.State == history.StateInFlight && u.AttemptID == b.AttemptID
}

func sameUnit(a, b Identity) bool { return a.SessionID == b.SessionID && a.WorkUnitID == b.WorkUnitID }

// admitReadsLocked is the reader's side of the mutex: an explicit selector over
// a path another unit in flight holds is refused to the orchestrator.
func (f *FS) admitReadsLocked(identity Identity) error {
	if len(identity.Reads) == 0 {
		return nil
	}
	if err := ValidateReads(identity.Reads); err != nil {
		return err
	}
	p, err := history.ReadProjection(f.stateDir)
	if err != nil {
		return err
	}
	var held []string
	for rel, owner := range f.owners {
		if sameUnit(f.bindings[owner], identity) || !readsExplicitlyCover(identity.Reads, rel) || !f.liveLocked(p, owner) {
			continue
		}
		held = append(held, fmt.Sprintf(texts.VFSReadHeldItemFmt, rel, f.bindings[owner].WorkUnitID))
	}
	if len(held) == 0 {
		return nil
	}
	slices.Sort(held)
	return fmt.Errorf(texts.ErrorDetailFmt, ErrCollision, prompts.Default().MustRender(promptReadsCollide, map[string]string{
		prompts.VarPaths:    strings.Join(held, model.ListSeparator),
		prompts.VarSelector: strconv.Quote(ReadFree),
	}))
}

// guardReadersLocked is the writer's side of the mutex: an exclusive claim over
// a path a reader in flight covers is refused to the orchestrator.
func (f *FS) guardReadersLocked(identity Identity, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	p, err := history.ReadProjection(f.stateDir)
	if err != nil {
		return err
	}
	for key, reader := range f.bindings {
		if len(reader.Reads) == 0 || sameUnit(reader, identity) || !f.liveLocked(p, key) {
			continue
		}
		for _, rel := range paths {
			if readsCover(reader.Reads, rel) {
				return fmt.Errorf(texts.ErrorDetailFmt, ErrCollision, prompts.Default().MustRender(promptPathReadInFlight, map[string]string{
					prompts.VarPath: strconv.Quote(rel),
					prompts.VarUnit: reader.WorkUnitID,
				}))
			}
		}
	}
	return nil
}

// readViewLocked resolves whose view serves agent's read of rel and whether
// its reads grant the path. A granted path another unit left staged is served
// from that work; the claim and its staged delta stay as they were.
func (f *FS) readViewLocked(agent BindingKey, rel string) (BindingKey, bool) {
	identity, ok := f.bindings[agent]
	if !ok || len(identity.Reads) == 0 || !readsCover(identity.Reads, rel) {
		return agent, false
	}
	owner, owned := f.owners[rel]
	if !owned || owner == agent {
		return agent, true
	}
	p, err := history.ReadProjection(f.stateDir)
	if err != nil || f.liveLocked(p, owner) {
		return agent, false
	}
	return owner, true
}
