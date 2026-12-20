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

// Native shell permission effects projected from role-based Git policy.
const (
	GitEffectAllow = "allow"
	GitEffectAsk   = "ask"
	GitEffectDeny  = "deny"
)

// GitPermissionRule expresses one Git policy decision in a host's native
// permission shape, so adapters project policy instead of re-deriving it.
type GitPermissionRule struct {
	Pattern string
	Effect  string
}

// orchestratorGatedGit are the subcommands whose every use needs the user's
// approval when the orchestrator runs them: they publish or rewrite history
// or discard work (PR-VFS-GIT-5). A local commit needs none; an amended
// commit and a hard reset are gated by option, not here.
var orchestratorGatedGit = []string{"push", "rebase", "clean", "restore"}

// gitSubcommandRules builds the four patterns matching sub both directly and
// behind leading options such as -C or --no-pager.
func gitSubcommandRules(sub, effect string) []GitPermissionRule {
	return []GitPermissionRule{
		{Pattern: "git " + sub, Effect: effect},
		{Pattern: "git " + sub + " *", Effect: effect},
		{Pattern: "git * " + sub, Effect: effect},
		{Pattern: "git * " + sub + " *", Effect: effect},
	}
}

// GitPermissionRules is role's Git policy as native shell permission patterns,
// ordered for a host where the last matching rule wins. Every role allows
// "git *": non-orchestrator roles deny push in all four forms (local .git
// mutations remain blocked by kernel confinement), while the orchestrator asks
// only for orchestratorGatedGit, an amended commit, and a hard reset
// (PR-VFS-GIT-5).
func GitPermissionRules(role RoleClass) []GitPermissionRule {
	rules := []GitPermissionRule{{Pattern: "git *", Effect: GitEffectAllow}}
	if role == RoleOrchestrator {
		for _, sub := range orchestratorGatedGit {
			rules = append(rules, gitSubcommandRules(sub, GitEffectAsk)...)
		}
		return append(rules,
			GitPermissionRule{Pattern: "git commit *--amend*", Effect: GitEffectAsk},
			GitPermissionRule{Pattern: "git * commit *--amend*", Effect: GitEffectAsk},
			GitPermissionRule{Pattern: "git reset *--hard*", Effect: GitEffectAsk},
			GitPermissionRule{Pattern: "git *reset *--hard*", Effect: GitEffectAsk},
		)
	}
	return append(rules, gitSubcommandRules("push", GitEffectDeny)...)
}
