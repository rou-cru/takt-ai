# Product Master Index and Authoritative Map

This document is the Single Source of Truth for the structure and responsibility boundaries of the Takt AI product corpus, and defines how normative conflicts are resolved.

## Corpus contract

Every document states only its assigned formal contract in simple present active voice for binding obligations, `may` for explicit permissions, and `must not` or `never` for prohibitions. Every obligation has one definitional owner; other documents reference that owner's ID rather than restating the rule. Reports, historical notes, opinions, implementation details, and open questions are excluded.

## 1. Two Systems, One Product

Takt comprises two systems governed by the same Constitution and engineering doctrine:

- **Application (`app/`):** installs and configures Takt, including the installation lifecycle, CLI contract, and TUI.
- **Meta harness (`meta-harness/`):** extends OpenCode v2 with agent context, memory, orchestration, workflows, sensors, and runtime guardrails.

### Execution Boundaries

| Aspect | Application | Installed meta harness |
| :--- | :--- | :--- |
| Responsibility | Plan, authorize, apply, and report installation operations. | Extend OpenCode v2 and regulate crew execution toward the goal. |
| Events and state | Navigation, selections, forms, and installation results. | Dispatch, agent lifecycle, tool activity, progress evidence, and control actions. |
| Timing | Local application flows. | Crew work, work-measured windows, and progress budgets. |
| Interaction | Installation CLI and TUI. | Crew dialogue and escalation through OpenCode v2. |

Shared patterns such as state machines or declarative tables do not merge the two runtimes, clocks, controllers, or event buses.

## 2. Document Map and Authority

Requirement identifiers are immutable references. They are never renumbered or reused: removing a requirement retires its ID, and a new requirement takes the next free number. Every requirement in this corpus is binding within its declared scope.

| Document | Type | Authoritative Scope | Out of Scope |
| :--- | :--- | :--- | :--- |
| `brand.md` | BRAND | Shared product identity, chromatic system, verbal identity, and common interaction contracts. | Functional obligations, implementation details, and PRD waivers. |
| `GLOSSARY.md` | GLOSSARY | Canonical definitions of Takt-specific terms used across the corpus. | Normative obligations, requirement definitions, and system behavior. |
| `governance/CONSTITUTION.md` | CONST | User authority, value definition, crew identity, judgment, and value-conflict resolution. | System behavior, flows, context/memory schemas, screens, and platform mechanics. |
| `governance/DOCTRINE.md` | DOCTRINE | Structural norms governing work built by the crew and shipped Takt assets. | Naming, formatting, technology selection, and behavioral requirements. |
| `meta-harness/context/ARCH_CONTEXT.md` | ARCH | 4R context principles, SSOT projection invariant, minimal static context, and temporary-holder inputs. | Authority governance, interaction flows, memory lifecycle, and implementations. |
| `meta-harness/context/ARCH_MEMORY.md` | ARCH | Long-term memory tiers, authorship, entry typology, append-only evolution, and retrieval. | Storage schemas, paths, vector math, and dreaming runtime mechanics. |
| `meta-harness/context/PRD_MEMORY_SERVICE.md` | PRD | Independent MCP memory service boundary, clients, deployment forms, durability, and diagnostics. | Memory semantics (`ARCH_MEMORY.md`), host projection, and setup lifecycle. |
| `meta-harness/crew/PRD_CREW.md` | PRD | Specialties, role classes, non-VFS permissions, invocability, verification independence, and VFS grants. | Concrete roster, model assignments, orchestration algorithms, and prompt copy. |
| `meta-harness/harness/PRD_HARNESS.md` | PRD | Deterministic guardrails, execution-boundary isolation, budgets, admission, and transition arbitration. | Conversation flows, orchestration logic, and file mutation mechanics. |
| `meta-harness/harness/PRD_VFS.md` | PRD | Virtual file system, Git boundary, staging, ownership claims, consolidation, and Action Journal. | Memory structures, binary formats, kernel drivers, and diff UIs. |
| `meta-harness/maintenance/PRD_GC.md` | PRD | Workspace GC cycle control, collector mandate, behavior verification, and automatic demotion. | Ordinary simplification (`PRD_CREW.md`), dreaming (`PRD_DREAMING.md`), and estimation (`PRD_OBSERVABILITY.md`). |
| `meta-harness/maintenance/PRD_DREAMING.md` | PRD | Isolated dreaming cycles, empty-scope fast path, Deep Dream validation, and layered local execution. | Memory preservation rules (`ARCH_MEMORY.md`), GC (`PRD_GC.md`), and permissions (`PRD_CREW.md`). |
| `meta-harness/observability/PRD_OBSERVABILITY.md` | PRD | Telemetry envelope, control bus, work-axis accounting, stability, detectors, SMC/Kev, and workspace estimation. | Memory tiers, orchestration algorithms, dashboards, and GC cycle control. |
| `meta-harness/orchestration/PRD_ORCHESTRATION.md` | PRD | Crew direction, slicing, dispatch, lent-interface resumption, and workflow frameworks. | Harness arbitration, dialogue surface (`PIRS_ORCHESTRATION.md`), and context composition. |
| `meta-harness/orchestration/PRD_DAG.md` | PRD | Append-only execution history, deterministic DAG projection, temporal states, and plan-mutation discipline. | Dispatch logic (`PRD_ORCHESTRATION.md`), telemetry (`PRD_OBSERVABILITY.md`), and VFS journal. |
| `meta-harness/orchestration/PRD_DAG_TUI.md` | PRD | Read-only live DAG view in OpenCode v2 TUI: snapshot contract, graph layout, and refresh handling. | Session navigation, node actions, graph editing, and execution control. |
| `meta-harness/orchestration/WORKFLOW_SELECTION.md` | PRD | Decision tree selecting the route before each planning or implementation phase. | Internal rules of each adopted route. |
| `meta-harness/orchestration/PIRS_ORCHESTRATION.md` | PIRS | Dialogue model, escalation protocol, interlocutor-stack transitions, output envelope, and lent-session conduct. | Orchestration logic, harness arbitration, input composition, and UI copy. |
| `meta-harness/platforms/PRD_PLATFORMS.md` | PRD | Takt projection into OpenCode v2, native mechanism selection, and deployed artifact integrity. | Local OpenCode v2 policies, interaction flows, and installation lifecycle. |
| `meta-harness/quality/PRD_QA.md` | PRD | Test strategy, quadrants, policy/plan, traceability matrix, blind Q2 oracle, mutation, Q3/Q4, and QA workflow. | Role profiles (`PRD_CREW.md`), staging (`PRD_VFS.md`), route selection, and test removal by GC. |
| `app/installation/PRD_INSTALLATION.md` | PRD | Installation lifecycle (scope, plan, authorization, preservation, drift, removal, upgrade) and CLI contract. | TUI architecture, visual styles, storage formats, and execution algorithms. |
| `app/PRD_SETUP.md` | PRD | Setup modes, catalog composition, initial model assignment, readiness verification, and OpenCode v2 handoff. | Mutation/recovery mechanics, projection mechanics, crew runtime, and TUI internals. |
| `app/PRD_RELEASE_VALIDATION.md` | PRD | Isolated first-use test image, ready public image, benchmark environment, and release validation gates. | Application flow logic, runtime contracts, and CI/Docker implementation details. |
| `app/tui/PRD_TUI.md` | PRD | TUI navigation model stack, per-flow state transitions, event-loop boundaries, and async side effects. | Visual styles, themes, keyboard grammar, library APIs, and business logic. |
| `app/tui/VDS_TUI.md` | VDS | TUI visual and keyboard profile: tokens, hierarchy, focus, components, states, and verification evidence. | Navigation architecture, state ownership, event dispatch, and business logic. |
| `app/web/VDS_WEB.md` | VDS | Public website visual profile: palette exception, content sourcing, claims, motion, and acceptance evidence. | Shared identity and tokens (`brand.md`), reference documentation content, and hosting. |

## 3. Hierarchy and Conflict Resolution Rules

Apply the following precedence order within the relevant system when documents disagree:

1. **Authority or value conflict:** `governance/CONSTITUTION.md` prevails.
2. **Implementation shape conflict:** `governance/DOCTRINE.md` prevails, except where an owning requirement mandates the behavior itself.
3. **Context or memory conflict:** `meta-harness/context/ARCH_CONTEXT.md` prevails for base context and SSOT; `meta-harness/context/ARCH_MEMORY.md` prevails for long-term memory.
4. **Crew interaction or visibility conflict:** `meta-harness/orchestration/PIRS_ORCHESTRATION.md` prevails for crew dialogue; `app/installation/PRD_INSTALLATION.md` governs installation output.
5. **Functionality or observable behavior conflict:** the domain `PRD` prevails.
6. **Identity and shared design conflict:** `brand.md` prevails; a surface `VDS` applies it locally without overriding functional PRDs.
