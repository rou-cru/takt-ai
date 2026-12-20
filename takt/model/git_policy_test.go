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
	"slices"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
)

func TestGitPermissionRules(t *testing.T) {
	orch := model.GitPermissionRules(model.RoleOrchestrator)
	if len(orch) == 0 || orch[0] != (model.GitPermissionRule{Pattern: "git *", Effect: model.GitEffectAllow}) {
		t.Fatalf("orchestrator first rule = %+v, want git * allow", orch)
	}
	for _, want := range []model.GitPermissionRule{
		{Pattern: "git push", Effect: model.GitEffectAsk},
		{Pattern: "git push *", Effect: model.GitEffectAsk},
		{Pattern: "git * push", Effect: model.GitEffectAsk},
		{Pattern: "git * push *", Effect: model.GitEffectAsk},
		{Pattern: "git commit *--amend*", Effect: model.GitEffectAsk},
		{Pattern: "git reset *--hard*", Effect: model.GitEffectAsk},
	} {
		if !slices.Contains(orch, want) {
			t.Fatalf("orchestrator rules missing %+v: %+v", want, orch)
		}
	}

	wantNonOrch := []model.GitPermissionRule{
		{Pattern: "git *", Effect: model.GitEffectAllow},
		{Pattern: "git push", Effect: model.GitEffectDeny},
		{Pattern: "git push *", Effect: model.GitEffectDeny},
		{Pattern: "git * push", Effect: model.GitEffectDeny},
		{Pattern: "git * push *", Effect: model.GitEffectDeny},
	}
	for _, role := range []model.RoleClass{
		"",
		model.RoleDirectInterlocutor,
		model.RolePlanningAuthor,
		model.RoleExecution,
		model.RoleVerification,
		model.RoleQualityAssurance,
		model.RoleMaintenance,
	} {
		got := model.GitPermissionRules(role)
		if !slices.Equal(got, wantNonOrch) {
			t.Fatalf("GitPermissionRules(%q) = %+v, want %+v", role, got, wantNonOrch)
		}
	}
}
