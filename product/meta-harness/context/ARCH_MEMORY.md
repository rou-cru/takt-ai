# Architecture Standard: Agent Long-Term Memory (LTM)

## 1. Principles

Long-term memory retains durable knowledge across sessions with explicit authorship and recorded evolution.

## 2. Scope & Memory Tiering

| ID | Requirement |
| --- | --- |
| MEM-SCP-1 | Memory is partitioned into two tiers: **Global Tier** (cross-project, scoped to the user or organization) and **Workspace Tier** (isolated to the active project workspace). |
| MEM-SCP-2 | Global Tier stores durable user preferences, communication habits, environment quirks, and cross-project technical playbooks. It excludes raw project business logic, proprietary code snippets, and verbatim Workspace entries. |
| MEM-SCP-3 | Workspace Tier stores repository architectural invariants, technical constraints, and domain models. |
| MEM-SCP-4 | Tier writes are one-directional: workspace agents read Global Tier but never write workspace artifacts into it. Workspace knowledge promotes to Global Tier only as playbooks derived by macro consolidation. |

## 3. Multi-Agent Authorship & Attribution

| ID | Requirement |
| --- | --- |
| MEM-AUT-1 | Any active crew role outside maintenance reads and writes memory within its operational scope. Maintenance reads its declared maintenance scope through the harness and never writes entries directly (`PR-CRW-16`, `PR-DRM-16`). |
| MEM-AUT-2 | Every entry permanently records its authoring specialist, session, and chronological position, distinguishing the writer from the supporting authority or source (such as a user decision). |
| MEM-AUT-3 | Anonymous or unattributed memory entries are prohibited. |
| MEM-AUT-4 | Entries from different specialists remain individually distinguishable even inside consolidated groups, preserving full content, authorship, provenance, chronology, nature, and evolution links without blending stances. |
| MEM-AUT-5 | Session, history, and group reads preserve chronological and authorial order; search reads order by relevance. |
| MEM-AUT-6 | Which entries each session and author created is recorded deterministically without relying on agent declarations. |
| MEM-AUT-7 | The runtime assigns authorship, session, and entry structure from writer identity; agents supply only intent and content. |

## 4. Memory Typology & Ingestion Protocols

| ID | Requirement |
| --- | --- |
| MEM-TYP-1 | **Protocol Memories:** routine structured entries emitted at lifecycle events such as session close, milestone completion, or verified handoffs. |
| MEM-TYP-2 | **User-Prompted Memories:** an interlocutor detecting durable user preferences or guidance requests positive confirmation through deterministic harness tooling before persisting. |
| MEM-TYP-3 | User-prompted memories have no conciseness cap and retain user-specified detail. |
| MEM-TYP-4 | Workflow frameworks neither grant nor restrict memory write rights; any specialist persists its own work products attributed to itself. |
| MEM-TYP-5 | Every entry carries its scope and nature: **proposal** (unadopted), **formalized decision** (approved choice), **verified observation** (evidence-backed), or **hypothesis** (awaiting verification), with attributable approval or evidence rather than numeric hardness scores. |
| MEM-TYP-6 | Nature and applicability remain separate: a decision may be superseded while a proposal stays pending. Recording or consolidating an entry never promotes a proposal or hypothesis. |
| MEM-TYP-7 | Entries record past or current facts anchored at write time (ideas explored, facts verified, decisions taken, artifacts changed), never next steps, plans, or predictions unless ordered directly by the user. |
| MEM-TYP-8 | Per-specialist guidance defines what each specialty records and omits, referencing one shared definition of entry formatting rules (`STR-1`). |

## 5. Operational Lifecycle & Mutation Rules

| ID | Requirement |
| --- | --- |
| MEM-OPS-1 | **Append-Only Operation:** active agents never delete or overwrite existing entries, including entries created in the current session. |
| MEM-OPS-2 | Corrections and evolution append linked new entries specifying whether they correct, supersede, supplement, add a scoped exception, or record unresolved disagreement. Correcting or superseding entries carry the complete standalone artifact; supplementing adds a separate artifact. Neither timestamps nor assertions settle disagreements alone. |
| MEM-OPS-3 | Session close never drops content. Outside Deep Dream and the mechanical removals of `PR-MNT-23` in [PRD_DREAMING.md](../maintenance/PRD_DREAMING.md), grouping retains full entry content regardless of age. |
| MEM-OPS-4 | Only the base of the interlocutor stack (`IR-14`) acting from the root session records a session close narrative (objective and final state) covering entries since the previous close. Reading the close derives past-tense entry chronology with links and applicability without restating, merging, promoting, or adding future steps. |
| MEM-OPS-5 | Every entry belongs to one session; sessions and closes never appear in entry search results. The base of the interlocutor stack may link continuity to a closed session (including across workspaces), becoming permanent upon the current session's first new entry and remaining isolated otherwise. |

## 6. Retrieval & Context Integration

| ID | Requirement |
| --- | --- |
| MEM-RET-2 | Memory recall runs on demand through lightweight indexing and targeted retrieval. |
| MEM-RET-3 | When an uncompacted memory entry conflicts factually with verified repository source code, the active codebase prevails. |
| MEM-RET-4 | Retrieval distinguishes active knowledge, superseded history, and unresolved disagreements via scope, supporting authority or evidence, and evolution links without silently settling disagreements by recency. |
| MEM-RET-5 | Current applicability resolves from recorded evolution links even before consolidation runs; non-governing entries remain retrievable as history with original attribution. |
| MEM-RET-6 | Retrieval filters by scope and applicability before ranking or loading entry bodies so cost scales with currently applicable entries in the requested scope rather than superseded history. |
| MEM-RET-7 | Each entry receives a local semantic representation with zero network egress tagged by generating model identity. Model changes trigger maintenance reindexing without altering entry content. |
| MEM-RET-8 | Artifacts are retrieved by entry ID, section, and active version plus current supplements without loading whole sessions or groups. Empty sessions leave no record, unclosed sessions remain interrupted without synthesized narratives, and execution plans, budgets, and pending work stay in execution history rather than memory. |
| MEM-RET-9 | Semantic representations are derived artifacts that never replace source content, determine applicability, or authorize promotion or deletion. Entries lacking a representation remain explicitly uncovered and retrievable by terms. |

## 7. Consolidation Requirements

| ID | Requirement |
| --- | --- |
| MEM-DRM-2 | Deep Dream (`PR-DRM-14`) is the only mode permitted to delete or reduce entries on judgment; mechanical removals in `PR-MNT-23` are the sole exception. Deletions in Deep Dream require explicit user validation. |
| MEM-DRM-3 | Periodic Simple Mode (`PRD_DREAMING.md`) groups related entries losslessly, retaining full constituent content and identity outside `PR-MNT-23`. |
| MEM-DRM-4 | Consolidated groups support targeted retrieval of constituent entries without loading the entire group or obscuring provenance and evolution. |
| MEM-DRM-5 | Superseded preferences cease governing current behavior and may be moved out of the active retrieval path by Periodic Simple Mode, remaining historically retrievable until user-validated deletion in Deep Dream. |
| MEM-DRM-7 | Macro consolidation derives Global Tier playbooks from closed session narratives and execution history (including DAG mutation classification), comparing observed execution against orchestrator rationale while citing source sessions and leaving underlying entries intact. |
| MEM-DRM-8 | Tools for mutating or deleting entries, passive capture, or conflict judgment are exposed only inside Deep Dream cycles. This agent tool restriction does not prevent harness mechanical removals under `PR-MNT-23`. |
