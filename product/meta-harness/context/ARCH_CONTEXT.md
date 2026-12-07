# Context Architecture: Principles and SSOT

## 1. Relevance

Agents receive only the rules, capabilities, and information pertinent to their active task.

| ID | Requirement |
| --- | --- |
| REL-1 | Persistent agent context excludes rules, tools, and information outside the active task. |
| REL-2 | Operational constraints reach the agent as clear semantic guidance before execution, backed by deterministic harness controls. |

## 2. Recency

Context separates ephemeral runtime noise, durable knowledge, and session-scoped intermediate state.

| ID | Requirement |
| --- | --- |
| REC-1 | Resolved confirmations, transient clarifications, and fulfilled operational noise are dropped from active context once their purpose ends. |
| REC-2 | Durable technical knowledge, explicit user preferences, and empirical constraint evidence are persisted. |
| REC-3 | Intermediate state retention follows role needs and workflow progress. |
| REC-4 | Takt avoids rigid universal retention rules when relevance depends on task context. |
| REC-5 | Compaction is a recorded transition. Scheduled compaction waits for a completed slice boundary with no open incident; runtime-forced compaction may interrupt a slice and uses the same recorded procedure. Compaction proceeds in order: mask obsolete observations, hand off structured artifacts by entry ID, and summarize remaining context while preserving the goal, applicable invariants, evidence references, current work position, and remaining budgets without increasing repeated calls or denials. |

## 3. Ranking

| ID | Requirement |
| --- | --- |
| RNK-1 | When instructions conflict or risk misinterpretation, the instruction architecture provides a deterministic resolution rule so no agent remains in decisional ambiguity. |
| RNK-2 | Arbitrary numeric weights or rigid section hierarchies are avoided. |

## 4. Retrieval

| ID | Requirement |
| --- | --- |
| RET-1 | Capabilities are advertised via lightweight descriptors in base context, loading full specifications only when activated. |
| RET-2 | Capability visibility adapts by agent role, task state, and environment policy. |
| RET-4 | The harness injects each activated skill deterministically once per work unit and canonical revision, reusing loaded content until changed or compacted and reporting load failures explicitly. Static prompt prefixes stay invariant across turns. Agents call exact deployed tool identifiers rather than capability descriptors. |

## 5. Single Source of Truth (SSOT)

A **projected artifact** derives from the canonical definition into OpenCode v2's native representation while preserving capability contracts, exclusions, and evidence.

| ID | Requirement |
| --- | --- |
| SSOT-1 | Agent identities, base instructions, permissions, model configs, skills, workflows, and harness policies derive from one canonical source. |
| SSOT-2 | Any model or instance variant is generated from the canonical source without independent maintenance branches. |
| SSOT-4 | Every specialist's canonical definition declares identity, permissions, and skills, and every projection preserves them. |

## 6. Minimal Static Context

| ID | Requirement |
| --- | --- |
| CTX-1 | Takt minimizes permanent static context while preserving identity, judgment, capabilities, and output quality. |
| CTX-2 | Context reduction is judged by task completion accuracy and low friction rather than token count alone. |
| CTX-3 | Static context reduction never compromises reasoning quality, coherence, or operational safety. |
| CTX-4 | Static context matches what each role needs for its position in the crew rather than whether it carries an identity. Internal-only agents receive instructions aligned to agent-facing output rather than user-facing voice. |

## 7. Input Context of a Temporary Holder

When a switch lends the chat interface to a specialist, its starting context is composed cleanly rather than inherited.

| ID | Requirement |
| :--- | :--- |
| CTX-5 | A temporary holder receives four items: its role, its skills, the context envelope (`CTX-6`, `CTX-7`), and an introductory prompt of at most one paragraph explaining who is convened, why, and what the user needs. The convening agent never redefines role or skills. The harness appends the `CTX-9` goal card to each turn independently. |
| CTX-6 | `requirements` carries required documents and invariants via `CTX-10`, evaluating to explicit emptiness when none exist. Before switching, the convening agent may run bounded preparation tool calls up to a configurable ceiling; it never delegates prior exploration or continues speculative searches past the ceiling, proceeding with any already-known required documents and invariants (passing explicit empty `requirements` only when none exist or were found, without fabricating references). |
| CTX-7 | `client` is always present and calibrates the session with the user's knowledge level, intent, preferences, and concerns. It carries no technical requirements or normative authority. If user level or intent is unknown, the convening agent states that explicitly instead of guessing. |
| CTX-8 | The temporary holder never receives the convening agent's conversation history. Needed context travels strictly through `requirements` and `client`. |

## 8. Operational Context

| ID | Requirement |
| --- | --- |
| CTX-9 | The harness appends one fixed-structure goal card at the end of each turn's context containing active objective, current slice, feature checklist, and remaining budgets from their owners. The goal card is orientation only and never admits or blocks actions. Tool descriptions and memory reminders are not repeated every turn. |
| CTX-10 | Specialist inputs are referenced by producer unit or current entry ID (`PR-HAR-37`), binding each author separately in multi-author reviews. Invariants and artifacts pass by entry ID without orchestrator paraphrase, retrieving relevant sections while keeping full source access. Work breakdowns partition by slice so each unit receives only its own contract and prerequisites. User-supplied external documents enter memory before passing onward by entry ID. |
| CTX-11 | Handoffs pass explicit state and evidence pointers rather than transcripts or raw command outputs. Runtime transitions refresh only changed context, and reading inputs requires no persistence side effects. |
