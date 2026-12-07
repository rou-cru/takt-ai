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

//go:build linux

package vfs

// ListDescendantPIDs returns live non-zombie descendant PIDs of rootPID from /proc.
func ListDescendantPIDs(rootPID int) []int { return listDescendantPIDs(rootPID) }

// ReapAndKillDescendants terminates leadPID's process group and reaps descendants.
func ReapAndKillDescendants(leadPID int) bool { return reapAndKillDescendants(leadPID) }

// BuildLandlockPlanRules builds a Linux Landlock plan and rule slice, returning rule count.
func BuildLandlockPlanRules(p SandboxPolicy) (int, error) {
	plan, err := buildLandlockPlan(p)
	if err != nil {
		return 0, err
	}
	return len(landlockRules(plan)), nil
}
