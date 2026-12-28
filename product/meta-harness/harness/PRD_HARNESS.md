# PRD: Harness, Security, and Customization

## 1. Functional Requirements

### 1.1 Instructions and Deterministic Harness

| ID | Requirement |
| --- | --- |
| PR-HAR-1 | Deterministic harness guardrails enforce critical execution limits. |
| PR-HAR-2 | Permission profiles govern individual actions within tools, not only whole-tool access. |
| PR-HAR-3 | Mutating Git operations are restricted to the orchestrator. |
| PR-HAR-4 | Textual instructions never grant an agent a capability blocked by the harness. |
| PR-HAR-7 | Blocked actions return a visible denial naming the acting role, denied scope, and a valid continuation call (never suggesting an unavailable capability or returning scope to the orchestrator when reassignment is needed). User-owned decisions trigger one scoped confirmation call. |
| PR-HAR-8 | Every governed action resolves to **allowed**, **denied**, or **approval-gated** for the acting role. Approval-gating applies only to execution-boundary crossings and user-owned decisions, identifying the agent, action, and rationale via deterministic prompting. |
| PR-HAR-9 | User approvals apply strictly to the granted persistence scope (one-time execution or persistent **Allow always** for that exact action, resource, role, and policy scope) without silently broadening scope. |

### 1.2 Capability Taxonomy

| ID | Requirement |
| --- | --- |
| PR-HAR-10 | The harness enforces VFS isolation, strips server, inference, publication, and infrastructure credentials (including home-directory credential files) from specialist shell environments, and gates execution-boundary crossings. Process and network isolation belong to the runtime environment (the host locally, or an unprivileged restricted container/pod per workspace in Kubernetes), where external infrastructure credentials are brokered strictly through a configured gateway rather than entering crew containers or shells. Actions inside the execution boundary run unattended under the role's profile. |
| PR-HAR-11 | Shell confinement enforces execution-boundary path restrictions in the runtime kernel per role profile (`Seatbelt` on macOS, `Landlock` on Linux and Kubernetes) alongside launcher environment filtering (`PR-HAR-10`), capturing workspace writes for VFS-governed specialists over an isolated staged view (`PR-VFS-STG-5`). Specialist shells write only inside their staged view, the `PR-VFS-STG-10` drop-zone where permitted, `$TMPDIR`, or the temporary directory the platform advertises to agents, and block writes outside those approved paths; uncaptured external or publishing actions run only through the orchestrator under scoped authorization (`PR-CRW-5`). Verification, QA, and planning shell rules follow `PRD_CREW.md`. |
| PR-HAR-39 | Only the orchestrator manipulates sensitive data directly; it is never delegated, so the orchestrator scopes delegations that do not need it and every other role is denied it through native tools, VFS, and shell. Classification names only what is a credential by definition (home credential stores and their workspace copies, dotenv files other than templates, private-key files); a name ordinary work also uses (certificates, CA bundles, templates, toolchains, repository internals) is never classified, since a false positive that blocks work is a defect. |

### 1.3 Customization and Conflict Management

| ID | Requirement |
| --- | --- |
| PR-CFG-2 | When a Takt update conflicts with user customization, the harness detects the incompatibility deterministically and suspends unilateral application. |

### 1.4 Recovery Budgets, Admission, and Continuity

| ID | Requirement |
| --- | --- |
| PR-HAR-6 | The harness enforces declared recovery attempt and action allowances (`PR-ORQ-13`). Each distinct admitted attempt and recorded scoped action consumes budget once; duplicate requests consume nothing extra. Reaching the attempt limit lets the final attempt finish while actions remain. Exhaustion without a demonstrated result forces abandonment, effective termination, and virtual restoration. |
| PR-HAR-16 | Admission reserves capacity atomically in the execution history. The concurrent-specialist ceiling is **4**, counting admitted pending-launch, running, and pending-termination units. Pending admissions never report as already running. |
| PR-HAR-17 | Repeating the same admission, launch, or contest request returns the recorded disposition without duplicating execution or budget consumption; new attempts must be distinct. Uncertain launches after communication failure require reconciliation before any retry, retaining capacity until non-start or termination is confirmed. Denied requests consume no capacity or budget. |
| PR-HAR-38 | A specialist returning a blocker marks its delivery accordingly in the execution history. Continuing a returned specialist session is admitted only when that delivery recorded a blocker; otherwise the harness denies it and directs delegating the unit in a new session (`PR-ORQ-39`). |
| PR-HAR-18 | Cancellation, suspension, and backtracking requests are not effective termination; the harness holds capacity and write ownership until termination is confirmed. Termination and resolution controls stay available when the concurrency ceiling is full without requiring another specialist slot. |
| PR-HAR-19 | Unplanned delegation is capped at **4 distinct admitted work units per session** across work classes (including uncovered repairs and pending launches). Retries of the same unit do not consume extra slots; each newly admitted unit counts even if canceled. Committing a plan covers subsequent planned work without resetting prior unplanned consumption, and stopping delegation or escalating never reopens the bound. |
| PR-HAR-20 | At most **3 distinct contests per session** may be admitted (including upheld contests), subject to finite scoped user exceptions (`PR-HAR-22`). Transport duplicates and denied requests consume no allowance. |
| PR-HAR-21 | Two consecutive failed recoveries on the same acceptance entity close autonomous recovery for that entity (`PR-HAR-31`) unless extended by a finite scoped user exception; unrelated progress does not clear the failure streak. |
| PR-HAR-22 | Limits, consumption, and failure streaks persist across runtime restarts, specialist replacements, renames, class changes, and declared session continuity. Finite user exceptions specify the affected bound, scope, and additional unit allowance (never a time duration) without erasing prior consumption or bypassing `PR-HAR-9` approvals. Default limits (`PR-HAR-16`, `PR-HAR-19`..`21`, and per-recovery ceilings of **200 actions** and **3 attempts**) live in canonical policy data. |

### 1.5 Shell Capture and Configuration Custody

| ID | Requirement |
| --- | --- |
| PR-HAR-15 | The harness denies execution-specialist shell mutations uncapturable by VFS outside the `PR-VFS-STG-10` drop-zone, returning a capturable alternative or reassignment scope instead of running unstaged. |
| PR-HAR-14 | Configuration mutation belongs solely to the active interface holder when its role class permits it (`PR-CRW-6`, `PR-CRW-8`), shifting on switch and return; waiting agents beneath and internal agents cannot mutate configuration. |
| PR-CFG-1 | The harness identifies user-managed configuration deterministically and blocks unauthorized mutation or removal. |

### 1.6 Arbitration of Interlocutor Transitions

| ID | Requirement |
| --- | --- |
| PR-HAR-23 | Interlocutor transitions (`IR-19`..`IR-24`) take effect only as structured harness events from the active interface holder, never from free-form chat text or agent-initiated abortions. Invalid or out-of-context requests fail before confirmation without altering sessions, returning a valid continuation call without rewriting or fabricating payloads. The harness owns session IDs, parent-child links, and control state. |
| PR-HAR-24 | Completed lent-session results deliver through current entry IDs recorded in that session rather than chat or filesystem copies alone; coherent empty outcomes on early close or failure are permitted without fabricated placeholders. |
| PR-HAR-25 | The harness validates envelope structure (`IR-22`) before delivery and rejects malformed envelopes deterministically without judging semantic correctness. Where no specialist remains (`Aborted` or unhanded-off `TechFault`), the harness synthesizes the envelope with empty optional fields. |
| PR-HAR-26 | Transition requests carry an idempotency operation key: identical replays return the recorded disposition once, and reusing a key with a different payload fails. Repeated aborts against an already terminated session return the same result without side effects. |
| PR-HAR-27 | Transitions commit atomically only once target-session activation succeeds, leaving the prior session intact on failure. Accepted switches and handoffs update control, view, and lifecycle in one observable step and record session-lifecycle facts in execution history. |
| PR-HAR-28 | The harness records every `Outraged` result with its evidence, origin session, and specialist outside agent write scope and maintenance reach, delivering only the isolated incident to the convening agent without aggregates or thresholds. |

### 1.7 Slice Admission and Correction

| ID | Requirement |
| --- | --- |
| PR-HAR-29 | Canonical admission policy defines finite limits per slice and plan, cumulative correction dispatches, correction actions, and QA-strengthening rounds (counted once per round on its first admitted authoring unit). Plan revisions or renames never reset consumption; missing or invalid limits deny admission with a configuration error naming the policy entry. |
| PR-HAR-30 | Recovery, QA rounds, and correction budgets bind atomically to persisted acceptance-entity identities during admission. Planned dispatches match declared unit IDs or return valid alternatives. |
| PR-HAR-31 | When a bound is reached, the harness blocks further consumption and the orchestrator reroutes within remaining authority or emits a closing report recording unmet criteria, consulting the user only if policy requires it. |
| PR-HAR-37 | Admission accepts declared inputs by current entry ID or producer unit from the same root session (resolving each producer's latest non-blocker delivery and current entry versions), refusing only nonexistent entries. |
