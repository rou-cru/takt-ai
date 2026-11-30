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

package dispatch

import "github.com/rou-cru/takt-ai/takt/catalog"

// AdmissionPolicyRef names the admission rule on every record, so an
// admission can always be traced to the policy that decided it.
const AdmissionPolicyRef = catalog.AdmissionPolicyRef

// AdmissionPolicy aliases catalog.AdmissionPolicy, which owns the policy data
// and its rationale.
type AdmissionPolicy = catalog.AdmissionPolicy

// LoadAdmissionPolicy returns the shared embedded policy; callers must not mutate the result.
func LoadAdmissionPolicy() (AdmissionPolicy, error) { return catalog.LoadAdmissionPolicy() }
