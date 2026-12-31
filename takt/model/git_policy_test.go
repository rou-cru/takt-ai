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
	"regexp"
	"slices"
	"strings"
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
}

// gitMutations hold representative Git invocations that mutate, publish, or
// run a program, including forms a leading option turns into a push.
var gitMutations = []string{
	"git push",
	"git push origin trunk",
	"git -C sub push origin trunk",
	"git --no-pager push --tags",
	"git -c alias.publish=push publish git://receiver/repo HEAD:refs/heads/export",
	"git --config-env=alias.publish=PUSH publish origin",
	"git send-pack git://receiver/repo HEAD",
	"git commit -m wip",
	"git -C sub commit -m x",
	"git -c core.pager=true log",
	"git diff --output=patch.txt",
	"git branch foo",
	"git branch --show-current extra",
	"git branch -D main",
	"git reset --hard HEAD",
	"git frobnicate",
}

// gitReadOnly are read-only inspections every role keeps, including ones
// whose arguments merely name a mutating subcommand.
var gitReadOnly = []string{
	"git status",
	"git branch --show-current",
	"git diff --stat HEAD",
	"git log --all --grep push",
	"git log --all --grep push --oneline",
}

// gitSpecialists are every role class but the orchestrator, plus a caller
// with no role.
var gitSpecialists = []model.RoleClass{
	"", model.RoleDirectInterlocutor, model.RolePlanningAuthor, model.RoleExecution,
	model.RoleVerification, model.RoleQualityAssurance, model.RoleMaintenance,
}

// gitEffect evaluates rules with last-match-wins wildcard matching, as the
// host's native permission does.
func gitEffect(rules []model.GitPermissionRule, command string) string {
	effect := ""
	for _, rule := range rules {
		pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(rule.Pattern), regexp.QuoteMeta("*"), ".*") + "$"
		if regexp.MustCompile(pattern).MatchString(command) {
			effect = rule.Effect
		}
	}
	return effect
}

// Every non-orchestrator role denies Git mutation in every form, whatever
// its shell's confinement, and keeps read-only inspection.
func TestNativeGitRulesProjectTheDecision(t *testing.T) {
	for _, role := range gitSpecialists {
		rules := model.GitPermissionRules(role)
		for _, command := range gitMutations {
			if got := gitEffect(rules, command); got != model.GitEffectDeny {
				t.Errorf("role %q, %q: native effect = %q; want deny", role, command, got)
			}
		}
		for _, command := range gitReadOnly {
			if got := gitEffect(rules, command); got != model.GitEffectAllow {
				t.Errorf("role %q, %q: native effect = %q; want allow", role, command, got)
			}
		}
	}
}

// PR-VFS-GIT-5: the orchestrator's native rules ask only for publishing,
// rewriting or discarding git, an amended commit and a hard reset included;
// every other Git command, a plain local commit included, is conduct.
func TestOrchestratorNativeRulesGateOnlyPublishRewriteDiscard(t *testing.T) {
	rules := model.GitPermissionRules(model.RoleOrchestrator)
	want := map[string]string{
		"git add .": model.GitEffectAllow, "git reset HEAD~1": model.GitEffectAllow, "git status": model.GitEffectAllow,
		"git commit": model.GitEffectAllow, "git commit -m wip": model.GitEffectAllow, "git commit --amend": model.GitEffectAsk,
		"git commit -m x --amend": model.GitEffectAsk, "git -C . commit --amend --no-edit": model.GitEffectAsk,
		"git push --force origin trunk": model.GitEffectAsk,
		"git reset --hard HEAD":         model.GitEffectAsk, "git reset HEAD --hard": model.GitEffectAsk,
		// A leading option must not hide the gated subcommand from the patterns.
		"git -C . push": model.GitEffectAsk, "git --no-pager commit -m x": model.GitEffectAllow, "git -C . rebase -i": model.GitEffectAsk,
		"git -C . reset --hard": model.GitEffectAsk, "git -C . status": model.GitEffectAllow,
	}
	for command, effect := range want {
		if got := gitEffect(rules, command); got != effect {
			t.Errorf("orchestrator, %q: native effect = %q; want %q", command, got, effect)
		}
	}
}
