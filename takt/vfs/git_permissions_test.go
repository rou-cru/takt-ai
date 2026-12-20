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

package vfs_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// gitPushCommands hold representative push invocations denied for every
// non-orchestrator role, both directly and behind leading options.
var gitPushCommands = []string{
	"git push",
	"git push origin trunk",
	"git push --force origin trunk",
	"git -C sub push",
	"git -C sub push origin trunk",
	"git --no-pager push --tags",
}

// gitInfoCommands are representative read-only git inspections allowed for
// every role (including subcommands and leading flags that do not mutate .git).
var gitInfoCommands = []string{
	"git status",
	"git diff --stat HEAD",
	"git branch --show-current",
	"git tag --list",
	"git -c core.pager=true log -n 5",
	"git -C sub rev-parse --abbrev-ref HEAD",
}

// gitSpecialists are every role class but the orchestrator, plus a caller
// with no role.
var gitSpecialists = []model.RoleClass{
	"", model.RoleDirectInterlocutor, model.RolePlanningAuthor, model.RoleExecution,
	model.RoleVerification, model.RoleQualityAssurance, model.RoleMaintenance,
}

// gitEffect evaluates rules with last-match-wins wildcard matching, as the
// host's native permission does.
func gitEffect(rules []vfs.GitPermissionRule, command string) string {
	effect := ""
	for _, rule := range rules {
		pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(rule.Pattern), regexp.QuoteMeta("*"), ".*") + "$"
		if regexp.MustCompile(pattern).MatchString(command) {
			effect = rule.Effect
		}
	}
	return effect
}

// Specialists' native rules allow git inspection commands and deny git push in
// all forms; kernel confinement keeps .git read-only for local mutations.
func TestNativeGitRulesProjectTheDecision(t *testing.T) {
	for _, role := range gitSpecialists {
		rules := vfs.GitPermissionRules(role)
		for _, command := range gitPushCommands {
			if got := gitEffect(rules, command); got != vfs.ShellDeny {
				t.Errorf("role %q, %q: native effect = %q; want deny", role, command, got)
			}
		}
		for _, command := range gitInfoCommands {
			if got := gitEffect(rules, command); got != vfs.ShellAllow {
				t.Errorf("role %q, %q: native effect = %q; want allow", role, command, got)
			}
		}
	}
}

// PR-VFS-GIT-5: the orchestrator's native rules ask only for publishing,
// rewriting or discarding git, an amended commit and a hard reset included;
// every other Git command, a plain local commit included, is conduct.
func TestOrchestratorNativeRulesGateOnlyPublishRewriteDiscard(t *testing.T) {
	rules := vfs.GitPermissionRules(model.RoleOrchestrator)
	want := map[string]string{
		"git add .": vfs.ShellAllow, "git reset HEAD~1": vfs.ShellAllow, "git status": vfs.ShellAllow,
		"git commit": vfs.ShellAllow, "git commit -m wip": vfs.ShellAllow, "git commit --amend": vfs.ShellAsk,
		"git commit -m x --amend": vfs.ShellAsk, "git -C . commit --amend --no-edit": vfs.ShellAsk,
		"git push --force origin trunk": vfs.ShellAsk,
		"git reset --hard HEAD":         vfs.ShellAsk, "git reset HEAD --hard": vfs.ShellAsk,
		// A leading option must not hide the gated subcommand from the patterns.
		"git -C . push": vfs.ShellAsk, "git --no-pager commit -m x": vfs.ShellAllow, "git -C . rebase -i": vfs.ShellAsk,
		"git -C . reset --hard": vfs.ShellAsk, "git -C . status": vfs.ShellAllow,
	}
	for command, effect := range want {
		if got := gitEffect(rules, command); got != effect {
			t.Errorf("orchestrator, %q: native effect = %q; want %q", command, got, effect)
		}
	}
}

// Kernel confinement keeps .git read-only for every non-orchestrator role
// regardless of command flags or wrapper indirection (verified end-to-end in shell_test.go).
