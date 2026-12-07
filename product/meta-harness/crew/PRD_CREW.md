# PRD: Crew Role Classes and Permission Profiles

## 1. Functional Requirements

### 1.1 Role Classes

| ID | Requirement |
| --- | --- |
| PR-CRW-1 | Every canonical specialty declares its admitted role classes. Each dispatched instance receives one admitted class and its permission profile for its entire lifetime; planning and implementation require separate instances. |
| PR-CRW-2 | The role classes are **orchestrator**, **direct interlocutor**, **planning author**, **execution**, **verification**, **quality assurance**, and **maintenance**. |
| PR-CRW-3 | Role class fixes non-VFS permissions and interaction class; VFS capabilities are granted separately per exact instance ID. Specialty sets expertise without creating new role classes or permission profiles. |
| PR-CRW-4 | Adding a specialist to the catalog never introduces a new permission profile. |

### 1.2 Permission Profiles

| ID | Requirement |
| --- | --- |
| PR-CRW-5 | **Orchestrator.** Owns crew direction, dispatch, integration, planning-lane coherence, and the user-facing completion report. Native filesystem and shell actions stay within the execution boundary (`PRD_HARNESS.md`). |
| PR-CRW-6 | **Direct interlocutor.** Includes PM, architect, and product designer. Speaks directly with the user to align intent, architecture, or scope. Mutates configuration only while holding the interface within user-authorized scope (`PR-HAR-14`); Git mutation is denied. Holds no VFS binding, records authored artifacts as standalone memory entries, and writes repository copies only on explicit user request. Without an upstream invariant, authors from specialty judgment and brief. During slice execution, acts only as a read-only advisor on demand unless convened for a lent session or user-originated requirement change. |
| PR-CRW-7 | **Planning author.** Includes spec, TPM, QA lead, and analyst. Authors specifications, technical designs, contracts, and evidence; Git read is allowed, Git mutation is denied, and VFS is unbound. Authors from specialty judgment and brief when no upstream invariant exists; bound by active invariants passed by entry ID, creating new versions when modifying them or reporting conflicts. Persists artifacts as standalone memory entries (and repo copies only if user-requested) and reports to the orchestrator when dispatched internally. |
| PR-CRW-21 | Each planning-lane artifact records only its specialty's decisions (rules, limits, interfaces, acceptance criteria) rather than work belonging to downstream lanes. |
| PR-CRW-8 | **Execution.** Implements frozen contracts and delivers revision-bound evidence. Mutates workspace through VFS (`PRD_VFS.md`), denies config and Git mutation, and reports to the orchestrator. |
| PR-CRW-9 | **Verification.** Judges identified revisions against applicable invariants. Gate mode inspects each author's staged VFS revision and issues one revision-bound verdict per author; its shell checks observe only the physical workspace without staged content, so criteria requiring staged execution report unverified and failures include reproduction evidence. Acceptance mode executes materialized results. Both modes use native shell with native edit denied, leave the workspace unmodified, and deliver reports by entry ID. |
| PR-CRW-19 | **Quality assurance.** Performs mutation analysis, exploration, or non-functional analysis on materialized results. Uses native shell with native edit denied, works in an external copy when project changes are needed, leaves the workspace unmodified, issues evidence reports by entry ID without gate verdicts, and holds only bind/read/inspect VFS access. |
| PR-CRW-16 | **Maintenance.** Runs harness-controlled workspace GC or memory dreaming (`PRD_GC.md`, `PRD_DREAMING.md`). Workspace edits use VFS; memory edits use only harness-validated dreaming operations; Git read is allowed; Git and config mutation are denied. Restrictions bind the maintenance role instance rather than other instances of the same specialty. |
| PR-CRW-10 | Every role operates inside the harness execution boundary, restricted by its permission profile and oracle isolation. |

### 1.3 Interaction and Invocability

| ID | Requirement |
| --- | --- |
| PR-CRW-11 | Direct interlocutors are user-invocable and may hold the lent interface. Planning authors and execution specialists are user-invocable for initial sessions but operate internally once dispatched. Verification, quality-assurance, and maintenance instances are exclusively internal (`PR-CRW-17`). |
| PR-CRW-17 | Maintenance instances are not user-invocable and never enter the interlocutor stack; this applies to the role instance, not the specialty as a whole. |
| PR-CRW-12 | The independent verifier is never an implementation author of the evaluated work (`PR-QA` / `PR-VFS`), though it may share the author's specialty. Self-checks never constitute independent acceptance. |
| PR-CRW-20 | The PM instance authoring user stories and the PM instance formalizing business documents are distinct; the harness rejects self-consumption of the story entry and directs delegation to a fresh PM instance. |

### 1.4 Unavailable Seats and High-Stakes Verification

| ID | Requirement |
| --- | --- |
| PR-CRW-13 | The installed crew is complete and every role-class task routes to an instance of that class rather than being absorbed by another instance. When a non-orchestrating instance fails to run, the orchestrator restores its seat using the minimum correction: ask the user to reassign its model when present, or autonomously assign a session-proven working model (preferring a different model family for evaluators, and choosing its own model only if independently best). If no reassignment works, dispatch a non-orchestrating substitute with the same instance ID, role class, VFS grants, baseline, and role skills without specialist persona, recording the degraded substitution in execution history and the completion report. Retries consume slice budget; declining delivery because a specialist failed is a failure. If the orchestrator cannot run, execution stops, the harness preserves state, and the user decides recovery. Unverified executable changes never pass acceptance or verdict-gated consolidation (`PR-CRW-12`). |
| PR-CRW-14 | Reviewers inspect identified diffs in isolated contexts without implementer history. Semantic critique is advisory; functional defects block integration only with an executable reproduction, and invariant conflicts return to the contract owner. Blind review pairs use two independent verification instances under identical briefs without sharing identity or findings, returning separate unmerged reports; agreement alone is not computational acceptance. |
| PR-CRW-15 | Blind pairs activate only on concrete evidence of unknown-extent damage or unresolved divergence requiring extra assurance, never for concurrency width. Both reports close one review round within the existing slice budget, and the harness selects reviewers without orchestrator override. |

### 1.5 VFS Grants

| ID | Requirement |
| --- | --- |
| PR-CRW-18 | Every deployed instance declares its operation-level VFS capabilities (`PR-VFS-COL-6`) by exact instance ID with no inheritance or default; missing declarations fail catalog validation, and empty lists deny all VFS operations. |
