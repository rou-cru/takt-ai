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

import "os"

// Execution mode environment variables and their recognized values.
const (
	// EnvApprovals selects whether approvals require an interactive user or run autonomously.
	EnvApprovals = "TAKT_APPROVALS"
	// ApprovalsGuided keeps interactive approval gates active.
	ApprovalsGuided = "guided"
	// ApprovalsAutonomous runs without an interactive user in the loop.
	ApprovalsAutonomous = "autonomous"

	// EnvBoundary selects whether execution runs on the host or inside a sandbox.
	EnvBoundary = "TAKT_BOUNDARY"
	// BoundaryHost runs directly on the host environment.
	BoundaryHost = "host"
	// BoundarySandbox runs inside an isolated sandbox boundary.
	BoundarySandbox = "sandbox"
)

// IsAutonomousApprovals reports whether TAKT_APPROVALS is set to autonomous.
func IsAutonomousApprovals() bool {
	return os.Getenv(EnvApprovals) == ApprovalsAutonomous
}

// IsSandboxBoundary reports whether TAKT_BOUNDARY is set to sandbox.
func IsSandboxBoundary() bool {
	return os.Getenv(EnvBoundary) == BoundarySandbox
}
