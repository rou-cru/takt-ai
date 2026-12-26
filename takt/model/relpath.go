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

package model

import (
	"fmt"
	"github.com/rou-cru/takt-ai/takt/texts"
	"path"
	"slices"
	"strings"
)

// Backslash is the Windows separator a slash-separated relative path must not carry.
const Backslash = `\`

// NormalizeRelPath validates and cleans a slash-separated relative path.
// It rejects empty paths, backslashes, parent-directory components, and absolute paths.
func NormalizeRelPath(candidate string) (string, error) {
	if strings.TrimSpace(candidate) == Empty {
		return Empty, fmt.Errorf(texts.ModelRelPathEmpty)
	}
	if strings.Contains(candidate, Backslash) {
		return Empty, fmt.Errorf(texts.ModelRelPathBackslash)
	}
	if slices.Contains(strings.Split(candidate, Slash), ParentDir) {
		return Empty, fmt.Errorf(texts.ModelRelPathParentDir)
	}
	clean := path.Clean(candidate)
	if clean == CurrentDir || path.IsAbs(clean) {
		return Empty, fmt.Errorf(texts.ModelRelPathNotRelative)
	}
	return clean, nil
}
