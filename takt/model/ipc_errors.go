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

// Canonical structured IPC error codes emitted by `takt-ai vfs` and
// `takt-ai dispatch` so OpenCode plugins branch on typed codes rather than
// matching refusal prose substrings (STR-1).
const (
	IPCErrorFailingVerdict      = "failing_verdict"
	IPCErrorBaseChanged         = "base_changed"
	IPCErrorRecoveryRequired    = "recovery_required"
	IPCErrorSeatUnprovenModel   = "seat_unproven_model"
	IPCErrorMissingClaim        = "missing_claim"
	IPCErrorSensitivePath       = "sensitive_path"
	IPCErrorAbandonChildChanged = "abandon_child_changed"
)

// VFSErrorCodes returns the canonical error-code map injected into the VFS
// plugin at deploy time.
func VFSErrorCodes() map[string]string {
	return map[string]string{
		"failing_verdict":       IPCErrorFailingVerdict,
		"base_changed":          IPCErrorBaseChanged,
		"recovery_required":     IPCErrorRecoveryRequired,
		"seat_unproven_model":   IPCErrorSeatUnprovenModel,
		"missing_claim":         IPCErrorMissingClaim,
		"sensitive_path":        IPCErrorSensitivePath,
		"abandon_child_changed": IPCErrorAbandonChildChanged,
	}
}
