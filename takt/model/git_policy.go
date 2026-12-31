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

// Shell permission pattern pieces the Git policy composes its rules from.
const (
	gitPatternPrefix              = "git "
	gitPatternBehindOptionsPrefix = "git * "
	gitPatternArgsSuffix          = " " + GlobAny
	gitPatternAny                 = gitPatternPrefix + GlobAny
	// GitPatternAmend matches a commit amend, which the Git policy gates behind the user.
	GitPatternAmend               = "git commit *--amend*"
	gitPatternAmendBehindOptions  = "git * commit *--amend*"
	gitPatternHardReset           = "git reset *--hard*"
	gitPatternHardResetBehindOpts = "git *reset *--hard*"
	gitPatternBranchShowCurrent   = gitPatternPrefix + "branch --show-current"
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

// readOnlyGitSubcommands never write to the repository, whatever their
// arguments; subcommands that list or mutate by argument (branch, tag, stash,
// reflog, config, remote, worktree) stay out.
var readOnlyGitSubcommands = []string{
	"diff", "log", "show", "blame", "status", "ls-tree", "ls-files", "rev-parse", "cat-file", "grep",
	"shortlog", "describe", "merge-base", "rev-list", "for-each-ref", "check-ignore", "name-rev",
}

// gitWritingOptions are the options that make a read-only subcommand write a
// file or run a program, so they do not inherit its read-only exemption.
var gitWritingOptions = map[string][]string{
	"diff": {"--output"},
	"log":  {"--output"},
	"show": {"--output"},
	"grep": {"-O", "--open-files-in-pager"},
}

// gitSubcommandRules builds the four patterns matching sub both directly and
// behind leading options such as -C or --no-pager.
func gitSubcommandRules(sub, effect string) []GitPermissionRule {
	return []GitPermissionRule{
		{Pattern: gitPatternPrefix + sub, Effect: effect},
		{Pattern: gitPatternPrefix + sub + gitPatternArgsSuffix, Effect: effect},
		{Pattern: gitPatternBehindOptionsPrefix + sub, Effect: effect},
		{Pattern: gitPatternBehindOptionsPrefix + sub + gitPatternArgsSuffix, Effect: effect},
	}
}

// GitPermissionRules is role's Git policy as native shell permission patterns,
// ordered for a host where the last matching rule wins. Mutating Git belongs
// to the orchestrator (PR-HAR-3):
//   - the orchestrator allows Git and asks only for orchestratorGatedGit, an
//     amended commit and a hard reset (PR-VFS-GIT-5);
//   - every other role denies Git and re-allows each read-only subcommand in
//     its direct form, so no leading option (-c, --config-env, -C) can turn an
//     allowed command into another, and an option that makes one write keeps
//     the deny. The policy holds whether or not the role's shell is confined.
func GitPermissionRules(role RoleClass) []GitPermissionRule {
	if role == RoleOrchestrator {
		rules := []GitPermissionRule{{Pattern: gitPatternAny, Effect: GitEffectAllow}}
		for _, sub := range orchestratorGatedGit {
			rules = append(rules, gitSubcommandRules(sub, GitEffectAsk)...)
		}
		return append(rules,
			GitPermissionRule{Pattern: GitPatternAmend, Effect: GitEffectAsk},
			GitPermissionRule{Pattern: gitPatternAmendBehindOptions, Effect: GitEffectAsk},
			GitPermissionRule{Pattern: gitPatternHardReset, Effect: GitEffectAsk},
			GitPermissionRule{Pattern: gitPatternHardResetBehindOpts, Effect: GitEffectAsk},
		)
	}
	rules := []GitPermissionRule{{Pattern: gitPatternAny, Effect: GitEffectDeny}}
	for _, sub := range readOnlyGitSubcommands {
		rules = append(rules, GitPermissionRule{Pattern: gitPatternPrefix + sub, Effect: GitEffectAllow}, GitPermissionRule{Pattern: gitPatternPrefix + sub + gitPatternArgsSuffix, Effect: GitEffectAllow})
		for _, option := range gitWritingOptions[sub] {
			rules = append(rules, GitPermissionRule{Pattern: gitPatternPrefix + sub + gitPatternArgsSuffix + option + GlobAny, Effect: GitEffectDeny})
		}
	}
	return append(rules, GitPermissionRule{Pattern: gitPatternBranchShowCurrent, Effect: GitEffectAllow})
}
