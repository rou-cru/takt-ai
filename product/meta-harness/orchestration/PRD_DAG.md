# PRD: Execution History and DAG Projection

## 1. Functional Requirements

### 1.1 Responsibility Boundary

| ID | Requirement |
| --- | --- |
| PR-DAG-AUT-1 | The orchestrator owns dispatch, dependency evaluation, recovery choices, and plan revisions. The harness reads execution history directly to enforce admission, termination, budget, contest, and unplanned-delegation bounds (`STR-15`) without scheduling or evaluating route merit. |
| PR-DAG-AUT-2 | The harness records observable orchestrator actions and declarations, including actions diverging from the plan, without suppressing dispatches, rewriting history, or inferring motives. Structural mutation labels (`PR-DAG-MUT-4`) reflect recorded prerequisite diffs; rationales record as declarations. |
| PR-DAG-AUT-3 | Execution history is authoritative over what happened, never over route quality. Independent analysis evaluates history without trusting orchestrator self-reports. |

### 1.2 Execution History Representation

| ID | Requirement |
| --- | --- |
| PR-DAG-REP-1 | The execution DAG is a deterministic projection derived from an append-only, totally ordered execution history rather than a mutable document. Replaying the same prefix with its pinned policy/version references produces the exact same projection without wall-clock time or unrecorded state, preserving visible unmonitored gaps and inconsistencies. |
| PR-DAG-REP-2 | Execution history starts from a committed baseline or empty set and logs admission, dispatch, consolidation, revision, verification, result events, session lifecycle, reconciliation, and control actions. Session/plan records name their actual scope without inventing work units. History references telemetry envelopes and Action Journal entries without duplicating content, secrets, prompts, or entering memory tiers. |
| PR-DAG-REP-3 | Committed units declare explicit prerequisite IDs; every entry records scope, actor, authority (distinguishing user orders), and causal status (referenced cause, explicit baseline/no-cause declaration, or uncaptured cause) from structured inputs rather than prose. Work, attempt, plan-version, and evidence IDs are unique across root sessions and declared continuity, never reused after withdrawal or failure. Unit identity derives from plan node (or admission when unplanned) and binds to its acceptance entity; invalid or duplicate plan IDs are rejected, and unplanned work records observed causal links without inventing prerequisites. |
| PR-DAG-REP-4 | Causal associations stay separate from planned prerequisite edges. Focused repairs link to their target unit without altering downstream prerequisites; retries append attempt history to the same unit without creating nodes. Only explicit orchestrator plan revisions change prerequisites, leaving prior executed history intact. |
| PR-DAG-REP-5 | Every entry carries one semantic author sequenced and appended exclusively by the harness: **orchestrator** (plan commitment, dispatch, retry, repair, consolidation, revision, declared backtracking), **harness** (admission/denials, start/termination, forced backtracking, suspension, capture gaps, reconciliation, local/staged checks, control-action refs), or **verifier** (gate verdicts, acceptance results, contest evidence). Unproven interruptions record as capture uncertainty rather than terminal failures. |
| PR-DAG-REP-6 | Dispatch, plan commitment, activity, recovery, and control responses return identity, transition, revision, bounded delta, active limits, and valid continuations without raw command output. Read queries support paginated history and full DAG snapshots. |
| PR-DAG-REP-7 | Acceptance entities hold immutable identities bound to story, slice, and root session across plan edits and declared continuity; description edits never reset budgets. |
| PR-DAG-REP-8 | Work-unit names are single-line labels up to 26 display cells with no control characters, validated on plan commitment and unplanned admission (refused rather than truncated if invalid). Orchestrators are instructed to use space-separated words; hyphens or underscores are not rejected by the harness. |

### 1.3 Non-Unit Activities

| ID | Requirement |
| --- | --- |
| PR-DAG-ACT-1 | Direct orchestrator work records under its own activity identity (session ID, activity ID, kind, history position, lifecycle state) without inventing work units or attempt fields. |
| PR-DAG-ACT-2 | Direct activities record idempotently via `start` and `finish` (`completed`, `failed`, `interrupted`) naming root session, stable activity ID, and orchestrator kind. Completed activities carry no result event and remain unverified. Delegated work never records as an activity. |

### 1.4 Plan Commitment and Mutation Discipline

| ID | Requirement |
| --- | --- |
| PR-DAG-MUT-1 | Workflow selection governs when plan commitment is required (`WORKFLOW_SELECTION.md`). Valid commitments fix baseline version, unit IDs, contracts, and prerequisites with un-admitted units `planned`. Late commitments preserve prior unplanned history without reclassifying it as planned. |
| PR-DAG-MUT-3 | Work-unit creation and lifecycle transitions derive automatically from admission, dispatch, consolidation, and effective termination without extra bookkeeping calls. |
| PR-DAG-MUT-4 | **Mutations** alter planned route structure (adding/withdrawing units or changing planned contracts/prerequisites); dispatches, consolidations, same-contract retries, and declared focused repairs under unchanged contracts are not mutations. Comparing valid revisions against their immediate prior valid plan classifies prerequisite changes on retained planned units as **strategic**, and contract-only changes or isolated additions/withdrawals as **tactical**. Invalid revisions and unpaired unplanned work never classify as applied mutations. |
| PR-DAG-MUT-5 | Orchestrators may attach a short rationale to dispatches or revisions without altering structural classification; tactical mutations require no rationale. User-directed plan changes record user authority separately from the orchestrator actor. |
| PR-DAG-MUT-6 | Plan revisions apply atomically against an expected prior valid plan version, rejecting cycles, invalid IDs, edits to admitted/executed units, and stale base versions (without silent rebasing). Rejected declarations stay logged alongside any divergent observed execution. Withdrawing a planned unit preserves history and leaves dependent planned units pointing to it unsatisfied until explicitly revised. |
| PR-DAG-MUT-7 | Plan growth or mutation is normal adaptation, never a fault by itself; goal supervision evaluates the substance of new or modified work. |
| PR-DAG-MUT-8 | Retries continue the existing unit under its contract by appending attempt records without creating new nodes or bypassing verification, contests, or superseded branches. Attempt and action usage for bounded recovery remain recoverable from history. |
| PR-DAG-MUT-9 | Reversible recovery declarations record objective ID, scope, binary target result, action allowance, and attempt allowance at the recoverable history point before uncertain work starts. Subsequent work declares scope membership explicitly; closing records separate orchestrator result determination, abandonment, effective termination, and confirmed restoration. |
| PR-DAG-MUT-10 | The projection exposes unplanned-unit counts, bounds, active restrictions, and enabling resolutions independently of concurrency limits, preserving counts across plan commitments. |

### 1.5 Temporal Partitioning of the Projection

| ID | Requirement |
| --- | --- |
| PR-DAG-TMP-1 | Every work unit holds one temporal state: **planned**, **in flight** (distinguishing pending-launch, running, pending-termination, and launch/liveness-uncertain), **settled** (`completed`, `failed`, `unverified`, `backtracked`, `interrupted`), or **withdrawn** (revoked before admission). Unlaunched admissions never appear executed; ongoing retries keep the unit in flight. |
| PR-DAG-TMP-2 | Execution history is append-only and never rewritten. Terminal outcomes follow `PR-DAG-TMP-6` precedence while keeping superseded claims and failing results visible. |
| PR-DAG-TMP-3 | Planned units may change or withdraw until admission; admission freezes contract and prerequisites, even while pending launch. |
| PR-DAG-TMP-4 | Any history prefix resolves exact unit states at that point. Confirmed session closure follows liveness reconciliation leaving zero in-flight units (settling unresolved units as `interrupted` or withholding closure under capture uncertainty without rewriting prior history). |
| PR-DAG-TMP-5 | Branch status (**live** vs **superseded by backtracking**) is orthogonal to temporal state. Declared or forced backtracking names the superseded set and recoverable point, immediately marks the line abandoned while preserving unrelated work, withdraws planned units, awaits effective termination on in-flight units before settling them `backtracked`, and supersedes already-settled outcomes. Restoration applies to scoped staged deltas afterward (`PR-VFS-STG-6`). Abandoned lines reopen only via explicit finite user exceptions (`PR-HAR-22`). |
| PR-DAG-TMP-6 | Among live entries for the same attempt, artifact revision, and invariant scope, verification verdicts and harness terminal failures override orchestrator judgment; equal-authority entries resolve by latest entry; and verification overrides a harness failure only via upheld contest. Evidence for other revisions stays historical, pending verification never passes, and confirmed backtracking supersedes later verdicts. |
| PR-DAG-TMP-7 | The orchestrator may contest an identified harness failure via harness-invoked verification against the preexisting invariants and failing artifact (never substituting weaker invariants or later repairs). Upheld contests resolve only that failure without reopening abandoned work; requests, verdicts, and denials record in history. |
| PR-DAG-TMP-8 | Revision-bound evidence showing repair `R` satisfies `A`'s unchanged contract links `R`, `A`, contract, and evidence without erasing `A`'s historical failure, altering `A`'s outcome, or auto-scheduling downstream dependents. |
| PR-DAG-TMP-9 | Effective termination releases execution capacity independently of acceptance; unverified finishes cannot advance the feature checklist. |

### 1.6 Uses of the Execution History

| ID | Requirement |
| --- | --- |
| PR-DAG-USE-1 | Session continuity reconstructs the projection only upon explicit declaration by the stack base (`IR-14`), referencing the exact prior history prefix and preserving identities, plan versions, uncertainty, and active limits without forking histories or reopening settled/withdrawn units. |
