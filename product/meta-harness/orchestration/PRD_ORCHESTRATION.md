# PRD: Orchestration and Crew Direction

## 1. Functional Requirements

### 1.1 Crew Direction and Supervision

| ID | Requirement |
| --- | --- |
| PR-ORQ-1 | The orchestrator receives the user's goal and directives, which govern the session. |
| PR-ORQ-2 | The orchestrator structures product work as vertical slices traced to user stories: bounded changes use one execution specialist, integrated features use a slice, and new products start with an executable skeleton and expand story by story. Units may span layers; work splits only for independent contracts or bounded context, never per architectural layer. |
| PR-ORQ-3 | The orchestrator continuously verifies technical alignment against the agreed goal. |
| PR-ORQ-4 | The orchestrator autonomously resolves localized technical issues and tactical adjustments without unnecessary user prompts. |
| PR-ORQ-5 | The orchestrator detects substantial deviations and course ambiguities, resolving them within delegated authority and escalating only `IR-18` conditions. |
| PR-ORQ-6 | Specialist handovers and collaboration follow explicit harness transitions and contracts. |
| PR-ORQ-7 | Parallel dispatch requires disjoint write scopes, settled shared contracts, and compatible environments; independent work is never serialized artificially. |
| PR-ORQ-8 | Handoffs include verifiable facts, results, and limits; when evidence is incomplete, the orchestrator checks artifacts and execution history directly rather than inferring. |
| PR-ORQ-10 | Ready independent units execute up to harness concurrency bounds; excess units queue without fake prerequisite links, prioritized by the orchestrator. |
| PR-ORQ-11 | The orchestrator remains directly accountable for DAG correctness and execution. |
| PR-ORQ-12 | The orchestrator identifies meaningful functional milestones from accepted work without altering formal acceptance criteria. |
| PR-ORQ-34 | Each slice has one independent acceptance assignment covering its integrated result rather than one per author or wave, re-running only missing or invalidated checks and eliminating coordination-only nodes with no executable evidence. |
| PR-ORQ-35 | At each accepted slice (`slice control point`), the orchestrator evaluates results and selects next work. In participative mode, it explains how to try the slice and asks whether to refine or proceed. In-scope corrections consume slice budget and update technical plans without reopening unchanged stories; new features go to backlog unless redirected by the user, while observable requirement changes update stories and derived artifacts (`Article 13`). |
| PR-ORQ-36 | Ready slices meeting `PR-ORQ-7` may run concurrently ordered by prerequisites, user priority, and plan order, honoring scoped user concurrency instructions. |
| PR-ORQ-13 | Before reversible recovery, the orchestrator declares target binary result, acceptance entity, scope, action allowance, and attempt allowance (`PR-DAG-MUT-9`), demonstrating success on unconsolidated VFS work before release. |
| PR-ORQ-18 | Before dispatching a VFS writer, the orchestrator inspects claims and requests complete write scopes (`PR-VFS-COL-4`); additional paths needed mid-unit return for reassignment while read-only exploration leaves write claims unchanged. |
| PR-ORQ-33 | `fix` units repair one localized defect or mechanical pattern with a regression check without diagnosing. Unresolved root causes go to `analyst`, intertwined repairs go to `dev`, and all repairs consume the slice budget. |
| PR-ORQ-21 | Planning lanes execute in dependency order of consumed outputs: each lane dispatches once all upstream session inputs pass gates, running independent lanes concurrently under `PR-ORQ-10`. |
| PR-ORQ-37 | Broad requests establish concrete stories for the next executable slice before consuming lanes start. In autonomous mode, PM and design record minimal testable assumptions aligned to the goal, consulting the user only on value ambiguity or conflicting requirements. |
| PR-ORQ-22 | Planning follows participation mode. The orchestrator compares only modified artifacts and affected invariants for contradictions (relying on owners for internal completeness), consulting the architect on unresolved technical conflicts and re-dispatching the lower-artifact owner without full artifact rereads. |
| PR-ORQ-39 | Every delegation, including retries, starts a fresh specialist session with current entry IDs and target changes; session continuation (`PR-HAR-38`) is reserved strictly for unblocking a recorded blocker, and in-flight sessions are awaited without follow-up messages. |
| PR-ORQ-38 | When an execution specialist requires global repository queries beyond its declared scope, the orchestrator dispatches a bounded read-only exploration unit. |
| PR-ORQ-23 | Frozen code contracts enable concurrent implementation; pending planning outputs stay unavailable until delivered. |

### 1.2 Resuming Direction After a Lent Interface

| ID | Requirement |
| --- | --- |
| PR-ORQ-24 | While the interface is lent, the convening agent stays frozen and must catch up from two non-interchangeable sources before acting: **execution history** for what occurred during the lent session, and **memory/artifacts** queried by topic for active knowledge. Unresolvable gaps trigger user consultation rather than guessing. |
| PR-ORQ-25 | On a valid envelope (`IR-22`), the convening agent reads `AdditionalContext`, interprets `Result` cause, inspects `ExtraArtifacts` proportional to risk and objective, and aligns with updated state before resuming, consulting the user if evidence remains inconclusive. |
| PR-ORQ-26 | On an invalid envelope, the convening agent trusts nothing in the summary and verifies artifacts, paths, and memory entries directly. |
| PR-ORQ-27 | On anomalous returns (`EarlyHandoff`, `TechFault`), reconcile transition and artifact evidence first, routing technical faults to bounded diagnosis/repair when authorized or consulting the user on continuity gaps or value decisions. |
| PR-ORQ-28 | `Aborted` returns carry no content: consult the user without inferring cause, blaming either agent, or counting degradation. On `Outraged`, the convening agent corrects its own upstream drift from the isolated incident (`PR-HAR-28`). |

### 1.3 Workflow Frameworks

| ID | Requirement |
| --- | --- |
| PR-ORQ-14 | Workflow frameworks structure the software-delivery happy path without forcing a single route on unrelated task classes. |
| PR-ORQ-15 | Framework planning artifacts indicate readiness and reduce uncertainty without mandating predetermined routes. |
| PR-ORQ-16 | Frameworks avoid global upfront serialization; sequencing beyond local entry/exit gates follows real dependencies. |
| PR-ORQ-17 | Frameworks may recommend specialists, while the orchestrator selects the active route and participants from current evidence. |
| PR-ORQ-19 | For integrated software features, SDD plans one executable slice at a time: lightweight spec, blind failing Q2 acceptance tests (`test author`), implementation with local checks, independent E2E acceptance (`verifier`), advisory review, and checkpoint commit. Functional slice scope freezes at start (`PR-ORQ-35`), and TPM compiles the slice work breakdown from settled spec, criteria, and interfaces. |
| PR-ORQ-20 | Independent bounded units may run without a committed baseline within the unplanned-delegation bound (`PR-HAR-19`); dependent sequences require committing covering plans before dispatching consumers. |
| PR-ORQ-29 | Multiple workflow frameworks may cover a phase; selection uses a documented, extensible scenario criterion rather than ad hoc per-case improvisation. |
| PR-ORQ-30 | Direct work is an explicit bounded route under `PR-ORQ-29`. Autonomous selection allows trivial tasks only; explicit user direct-work orders permit multi-pass direct execution within scope (including direct verification if ordered across the task), reported strictly as self-checks rather than independent assurance. |
| PR-ORQ-31 | When an autonomously selected bounded route ceases to fit, switch cleanly to a workflow framework without losing progress or requesting permission. User-ordered direct work escalates only on material uncertainty, new scope, or blockers (`PR-ORQ-5`). |
| PR-ORQ-32 | When no available route fits the scenario, handle the gap via `PR-ORQ-5` instead of forcing an ill-fitting route. |
