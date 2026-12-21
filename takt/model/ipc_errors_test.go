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

package model_test

import (
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
)

func TestVFSErrorCodes(t *testing.T) {
	codes := model.VFSErrorCodes()
	want := map[string]string{
		"failing_verdict":       model.IPCErrorFailingVerdict,
		"base_changed":          model.IPCErrorBaseChanged,
		"recovery_required":     model.IPCErrorRecoveryRequired,
		"seat_unproven_model":   model.IPCErrorSeatUnprovenModel,
		"missing_claim":         model.IPCErrorMissingClaim,
		"sensitive_path":        model.IPCErrorSensitivePath,
		"abandon_child_changed": model.IPCErrorAbandonChildChanged,
	}
	if len(codes) != len(want) {
		t.Fatalf("VFSErrorCodes() len = %d, want %d", len(codes), len(want))
	}
	for k, v := range want {
		if codes[k] != v {
			t.Errorf("VFSErrorCodes()[%q] = %q, want %q", k, codes[k], v)
		}
	}
}
