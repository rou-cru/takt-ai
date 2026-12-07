# PRD: Virtual File System (VFS) and Action Journaling

## 1. Functional Requirements

### 1.1 Git Boundary & Mutation Restriction

| ID | Requirement |
| --- | --- |
| PR-VFS-GIT-1 | Execution specialists must not execute mutating or destructive Git commands (`commit`, `reset`, `restore`, `clean`, `checkout`, `rebase`). |
| PR-VFS-GIT-2 | Execution specialists may run read-only Git inspection commands (`diff`, `log`, `show`, `blame`, `status`). |
| PR-VFS-GIT-3 | When a feature achieves computational acceptance and advisory review closes without a reproduction-backed defect, the orchestrator creates a local checkpoint commit on the authorized working branch (reverting via revert commit on rollback), separate from consolidation. Unverified or failing work is never checkpointed unless user instruction overrides frequency. |
| PR-VFS-GIT-4 | Git worktree creation for isolation is prohibited during standard DAG execution; isolation uses VFS and contract boundaries. |
| PR-VFS-GIT-5 | Local checkpoint commits on the authorized working branch need no per-commit prompt; Git commands that publish, rewrite history, or discard physical work require explicit scoped authorization. |
| PR-VFS-GIT-6 | Commits use Conventional Commits format, concise, without signature or attribution trailers unless instructed otherwise. |

### 1.2 Active Virtualization & Staging

| ID | Requirement |
| --- | --- |
| PR-VFS-STG-1 | File mutations by VFS-governed specialists apply inside VFS staging before touching disk, except eligible artifacts in the `PR-VFS-STG-10` drop-zone. Orchestrator native actions stay outside VFS. |
| PR-VFS-STG-2 | Physical workspace files stay untouched during in-flight specialist work until consolidation conditions pass, except `PR-VFS-STG-10` drop-zone outputs and direct orchestrator actions. |
| PR-VFS-STG-3 | Staged reads overlay authorized staged deltas onto an identified physical base revision without being altered by concurrent changes mid-inspection. |
| PR-VFS-STG-4 | Erroneous staged deltas revert inside VFS without destructive host disk operations; unwanted drop-zone outputs are removed by the orchestrator under `PR-VFS-STG-10`. |
| PR-VFS-STG-5 | Execution-specialist shell workspace mutations capture into VFS staging just like file-tool mutations, excluding `PR-VFS-STG-10` drop-zone writes. |
| PR-VFS-STG-6 | Reversible recovery points capture prior unconsolidated VFS state and recovery-scope deltas. Restoration discards only scoped virtual deltas after confirming affected executions terminated, preserves concurrent work outside scope, records confirmation in the Action Journal, and never claims restoration if unconfirmed. |
| PR-VFS-STG-7 | Ordinary failed or unsatisfactory staged deltas remain retained unless repair clearly exceeds redoing cost, without overriding mandatory recovery (`PR-VFS-STG-6`) or GC full-cycle discard. |
| PR-VFS-STG-8 | Retries and partial scope reassignments preserve existing staged deltas under their author keys (splitting paths cleanly to new owners when reassigned). Releasing an active unit's claim is refused with the abandonment call; claims holding deltas must be consolidated, reassigned, or discarded before release. |
| PR-VFS-STG-9 | Private Takt VFS, execution history, and telemetry state reside outside the workspace tree. |
| PR-VFS-STG-10 | All VFS-compatible changes stage through VFS. For VFS-incompatible generated binary assets, the workspace provides one dedicated workspace drop-zone outside VFS claims where specialists may write only those assets for orchestrator inspection, promotion, and cleanup. |

### 1.3 Concurrency Protection & Safety Net

| ID | Requirement |
| --- | --- |
| PR-VFS-COL-1 | VFS enforces exclusive write claims per file scope; read inspection acquires no write claim. |
| PR-VFS-COL-2 | Conflicting writes and overlapping claim requests fail immediately with a typed collision identifying path, target, and owning session/unit without blocking unrelated work. Read queries and code-graph searches run against consistent non-blocking views. |
| PR-VFS-COL-3 | Intercepted VFS collisions never leak partial or corrupted state to the physical filesystem. |
| PR-VFS-COL-4 | The orchestrator inspects claims, atomically assigns disjoint scopes before binding targets, and revokes claims explicitly by key. The harness validates only against held/pending claims without auto-planning or expiring claims. |
| PR-VFS-COL-5 | Claim revocation follows `PR-VFS-STG-8`; claims persist across VFS close and reopen. |
| PR-VFS-COL-6 | Each VFS operation requires explicit instance-level grants (`PR-CRW-18`): `bind`, `claim list`, `claim assign`, `claim release`, `read`, `inspect`, `write`, `delete`, `discard`, `verify`, `consolidate`. Scope reservation requires `bind` and `write` on the target; mutations require path ownership; `inspect` reads journal/history metadata only. |
| PR-VFS-COL-7 | Units declare required materialized or staged read views before dispatch. The harness grants them excluding protected oracle or implementation content, returning missing-scope continuation calls on unauthorized requests without locking the workspace. |

### 1.4 Physical Consolidation (1:1 Materialization)

| ID | Requirement |
| --- | --- |
| PR-VFS-CSL-1 | Consolidation flushes released staged revisions 1:1 to disk atomically with respect to Takt operations, pausing Takt observers/mutations during flush and recording a pre-flush recovery manifest. Partial flush failures block affected new work until explicit recovery succeeds, and incompatible external changes halt consolidation untouched. |
| PR-VFS-CSL-2 | Specialists deliver identified staged revisions with local-check evidence; the orchestrator resolves release before dispatching dependent consumers while independent work continues. |
| PR-VFS-CSL-3 | Consolidation requires current passing local checks for executable changes, a passing verification verdict where planned, valid ownership, and an unchanged physical base. Independent verifiers receive pre-bound revision views and applicable invariants without managing author bindings. |
| PR-VFS-CSL-4 | After consolidation, disk contents match the released revision; materialization alone never certifies acceptance. |
| PR-VFS-CSL-5 | Reproduced check failures block consolidation, preserve evidence, and open correction work (`PR-VFS-STG-7`). |
| PR-VFS-CSL-6 | Execution specialists run bounded local checks over an isolated merged staged view; global suites and independent slice acceptance run on the materialized workspace. Post-consolidation failures require forward repair rather than destructive host rollback. |
| PR-VFS-CSL-7 | Gate verdicts and acceptance results bind strictly to the evaluated unit, attempt, artifact revision, and invariant version. Modified artifacts or invariants invalidate prior passes; late evidence stays bound to its evaluated subject. Evidence confirming that repair `R` satisfies `A`'s unchanged contract links both without erasing `A`'s failure. |

### 1.5 Action Journaling & Audit Trail

| ID | Requirement |
| --- | --- |
| PR-VFS-JRN-1 | The harness maintains an immutable, append-only Action Journal recording every VFS read, mutation, verification, and recovery action; claims and bindings live in the claim registry. |
| PR-VFS-JRN-2 | Each journal entry records timestamp, acting agent and role, operation kind, affected path when file-scoped, and before/after content integrity hashes. |
| PR-VFS-JRN-3 | The Action Journal is readable for post-mortem audit and replanning without exposing sensitive credentials. |
| PR-VFS-JRN-4 | Shell journaling records one transaction per command (input revision, resulting delta hashes, agent identity, command outcome) rather than per-syscall traces; failing commands may retain unverified deltas. |
