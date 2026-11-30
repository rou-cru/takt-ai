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

// Package filemerge merges Takt-managed content into user-owned JSON, TOML,
// and markdown configuration files so user edits survive deploys.
package filemerge

import (
	"errors"
	"fmt"
	"os"
)

// MergeJSONFile merges overlay into the JSON file at path atomically,
// treating a missing file as an empty base, so a failed write never leaves a
// half-merged config.
func MergeJSONFile(path string, overlay []byte) (WriteResult, error) {
	baseJSON, err := ReadRegularFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			baseJSON = nil
		} else {
			return WriteResult{}, fmt.Errorf("read json file %q: %w", path, err)
		}
	}

	merged, err := MergeJSONObjects(baseJSON, overlay)
	if err != nil {
		return WriteResult{}, err
	}

	return EditFileAtomic(path, merged)
}
