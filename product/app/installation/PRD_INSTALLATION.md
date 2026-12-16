# PRD: Installation Experience

## 1. Functional Requirements

### 1.1 Scope and Applicability

| ID | Requirement |
| --- | --- |
| PR-INS-1 | Every install, reinstall, update, restore, and removal action applies strictly to the explicitly selected platform and target. Discovery or detection never expands scope. |
| PR-INS-2 | Applicability of managed assets to the selected scope is resolved during planning before presentation, never inferred during execution. |
| PR-INS-3 | Reinstallation or update preserves user-managed configuration and affects only managed assets in the declared scope. In a JSON configuration shared with the user, the managed asset is each field Takt wrote, not the file: content Takt never wrote is neither compared nor changed, and only a field both the user and Takt changed requires a decision. An MCP server entry Takt registers is one managed asset, released whole while its fields keep Takt's values, because a fragment of it is no valid server. |

### 1.2 Plan and Authorization

| ID | Requirement |
| --- | --- |
| PR-INS-4 | Before mutation, the installer presents an inspectable plan showing selected scope, planned changes, exclusions, and preservation or restoration effects. |
| PR-INS-5 | Mutation requires explicit authorization. First install and scoped adjustments authorize the visible plan once; an explicit canonical upgrade request requires no second confirmation unless new external-change decisions arise. Non-interactive invocations resolve and expose the plan before mutating, never mutate in plan-only mode, and cannot supply TUI-reserved risk decisions (`PR-INS-43`). |
| PR-INS-6 | If the plan cannot be resolved or validated, the installer fails visibly before changing the environment. |
| PR-INS-47 | Plan validation checks the environment observed during planning without requiring continuous monitoring or renewed approval for concurrent external edits while awaiting authorization. When application begins, the installer re-reads each destination: unmanaged or externally modified content is backed up in full (`PR-INS-18`) and reported before replacement, while unmodified Takt-managed files are replaced directly. If a destination changes during batch application after that read, the installer rolls back the batch, names the changed path, and requires renewed review; detection covers each destination up to the check immediately before replacement (a write landing between that check and the rename is not detected). |

### 1.3 Preservation and Recovery

| ID | Requirement |
| --- | --- |
| PR-INS-7 | Before applying its first mutation, the installer preserves sufficient prior state to restore each restorable managed change. |
| PR-INS-8 | The result identifies backup material and states whether restoration is complete, partial, unavailable, or unnecessary. |
| PR-INS-9 | Restoration stays within the declared scope and never silently overwrites user-managed configuration. |

### 1.4 Result Integrity and Reinstallation

| ID | Requirement |
| --- | --- |
| PR-INS-10 | Every execution reports completed, skipped, failed, and restored items; silent partial states are prohibited. |
| PR-INS-11 | When atomic completion is impossible, the result makes actual state and available recovery explicit. |
| PR-INS-12 | Repeating the same valid install or reinstall request is idempotent: it converges to the same result without duplicating assets, expanding scope, or overwriting user-managed configuration. |
| PR-INS-13 | A retry after failure preserves the same scope and distinguishes completed work from pending work. |

### 1.5 Observable CLI Contract

| ID | Requirement |
| --- | --- |
| PR-INS-14 | The CLI exposes selected scope, plan, authorization requirement, result, and recovery details via standard output and exit status. |
| PR-INS-15 | Invocations missing an explicit valid target or authorization perform no mutation and report the reason. |
| PR-INS-16 | Exit status zero means the approved result succeeded; failed or partial results return a non-zero exit status. |
| PR-INS-42 | The CLI is non-interactive: complete invocations run without prompts, and invocations missing required inputs or authorizations fail non-zero instead of waiting or opening the TUI. |
| PR-INS-43 | Non-interactive CLI invocations cannot accept drift risk or authorize discarding user content, even via explicit flags. When a plan requires such a decision, the CLI fails non-zero before mutation and directs the user to the TUI. |
| PR-INS-44 | CLI output is linear human-readable text without animations, cursor control sequences, or color dependency when non-interactive or redirected. |

### 1.6 External Changes and Explicit Reset

| ID | Requirement |
| --- | --- |
| PR-INS-17 | The installer inspects the live environment for external changes, version drift, and prerequisite availability rather than trusting prior installation records alone. |
| PR-INS-45 | Each scope maintains a persistent installation record (managed choices, installed version, asset inventory, and incomplete-mutation marker). Managed choices define expected configuration and never count as external drift. |
| PR-INS-18 | Externally modified content is always preservable in full and never silently overwritten merely because Takt originally installed it. |
| PR-INS-19 | Detected drift is never reported as verified functional state; incompatibilities and uncertainty remain distinct from verified functionality. |
| PR-INS-20 | Overwriting or resetting externally modified content requires an explicit user decision in the approved plan. Content written between plan validation and application start is the `PR-INS-47` exception: it is preserved in full and reported before replacement without requiring a renewed decision. |
| PR-INS-21 | Drift unrelated to the requested operation neither triggers a repair prompt nor blocks the task, leaving the affected content intact. |
| PR-INS-22 | When external drift causes uncertainty on a still-feasible composition, the installer explains the impact and offers scoped correction or informed retention without re-asking prior same-scope acceptances absent new evidence. Known deterministic incompatibilities are rejected with viable alternatives; preference for the default stack never blocks a feasible custom choice. |
| PR-INS-23 | Accepting drift risk never authorizes overwriting retained content or claiming unverified functionality as verified. Plans separate feasible actions from uncertain or unavailable outcomes, and acknowledged drift alone does not trigger `PR-INS-6` validation failure. |

### 1.7 Operation Success and Functional Readiness

| ID | Requirement |
| --- | --- |
| PR-INS-24 | Operation completion and functional readiness are reported separately. Applying all approved changes while preserving user-retained drift succeeds as an operation, while exposing functional uncertainty as a distinct warning. |
| PR-INS-25 | A CLI operation meeting `PR-INS-24` exits zero while printing the functional warning. Accepting drift risk never masks execution failures. |
| PR-INS-26 | Retaining drift never blocks returning to the TUI to request explicit drift correction later, nor authorizes automatic correction on subsequent runs. |

### 1.8 Drift Correction

| ID | Requirement |
| --- | --- |
| PR-INS-27 | Drift correction restores affected managed assets to the canonical definition for their installed version and user configuration without resetting unrelated customizations to defaults. |
| PR-INS-29 | A correction plan names affected assets and the target version reference. If that version reference cannot be resolved, the application reports the limitation rather than substituting a newer version or default reset. |

### 1.9 Clean Removal and Deliberate Retention

| ID | Requirement |
| --- | --- |
| PR-INS-32 | Within the removal scope, uninstallation without external changes removes Takt's footprint and configuration contributions while preserving unrelated user and third-party state. |
| PR-INS-33 | For externally modified Takt-installed assets, uninstallation lets the user choose removal or retention rather than deciding from Takt origin. |
| PR-INS-34 | Uninstallation reports user-retained assets separately from incomplete cleanup; intended retention never counts as cleanup failure, and unintended leftovers never appear as deliberate retention. |
| PR-INS-35 | Valuable user-generated data such as accumulated memory is distinguished from disposable installation files and requires an explicit retention choice before removal. |
| PR-INS-36 | When memory or data retention is chosen, uninstallation places it in one identified directory outside the installation footprint, reports its path, and counts it as an agreed result. |

### 1.10 Cooperative Cancellation

| ID | Requirement |
| --- | --- |
| PR-INS-37 | Cancellation during execution stops work at the nearest stable state rather than interrupting mid-mutation and corrupting state. |
| PR-INS-38 | If cancellation leaves a partial state, the result reports what completed and offers supported rollback or retention with explicit complete, partial, or unavailable scope. Cancellation never implies automatic rollback. |
| PR-INS-39 | If execution finishes before cancellation takes effect, the installer reports actual completion rather than inventing cancellation or undoing finished work. |

### 1.11 Interrupted Operations

| ID | Requirement |
| --- | --- |
| PR-INS-40 | Recovery after abrupt termination uses the same live-environment detection, drift inspection, preservation, and idempotent reconciliation rules as ordinary operations. |
| PR-INS-41 | When the installation record flags an incomplete mutation, the application offers rollback before a clean retry while still checking live state and honoring user preservation choices. |

### 1.12 Upgrade

| ID | Requirement |
| --- | --- |
| PR-INS-28 | Drift correction and upgrade are distinct operations. Version drift is resolved only by upgrade when the running binary is newer; if the installed version is newer or unorderable, this binary reports that it can neither correct nor upgrade it. |
| PR-INS-30 | Before mutating on upgrade, the installer backs up all affected assets including external modifications; if backup fails, upgrade aborts without changes. Managed prerequisites replaced by acquisition are backed up first and restored if upgrade applies nothing. |
| PR-INS-31 | Upgrades involving retained external modifications follow the risk-acceptance policy in `PR-INS-22` through `PR-INS-24`. |
| PR-INS-46 | Upgrade preserves Takt-managed choices including exclusions and model assignments rather than resetting to defaults. Authorization follows `PR-INS-5` and external-change choices follow `PR-INS-22`. |
