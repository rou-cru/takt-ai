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
	"path"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
)

// matchesSensitive reports whether rel matches a sensitive glob at any depth,
// with the same **/<glob> semantics as the native rules, so VFS reads,
// staging and claims deny the secrets native tools deny.
func matchesSensitive(rel string, dir bool) bool {
	parts := strings.Split(rel, "/")
	for _, glob := range model.SensitivePathGlobs {
		dirPattern := strings.HasSuffix(glob, "/**")
		if dirPattern != dir {
			continue
		}
		pattern := strings.TrimSuffix(glob, "/**")
		n := strings.Count(pattern, "/") + 1
		if len(parts) < n {
			continue
		}
		if ok, _ := path.Match(pattern, strings.Join(parts[len(parts)-n:], "/")); ok {
			return true
		}
	}
	return false
}

// sensitiveInspection reports whether a single inspected path is secret: rel
// itself by its real kind, or any ancestor as a denied directory.
func sensitiveInspection(rel string, dir bool) bool {
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		if matchesSensitive(strings.Join(parts[:i], "/"), true) {
			return true
		}
	}
	return matchesSensitive(rel, dir)
}
