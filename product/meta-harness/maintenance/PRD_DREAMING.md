# PRD: Dreaming

## 1. Functional Requirements

### 1.1 Cycle Scope

| ID | Requirement |
| --- | --- |
| PR-DRM-3 | Periodic Simple Mode and Deep Dream declare a bounded single-tier scope (**Workspace** or **Global**, never both) before starting; macro consolidation spans tiers as defined in `MEM-DRM-7`. Excess work defers to later cycles. |
| PR-DRM-6 | Periodic Simple Mode and macro consolidation run indexing, candidate generation, and scoring locally with zero network egress. The sole permitted network egress goes to the dreaming specialist's model provider, carrying only scoped memory entries and (for macro consolidation) the execution-history projection, never file content. If that provider is unreachable, local phases complete and judgment queues for a later cycle without lossy fallback. |
| PR-MNT-23 | Periodic Simple Mode may mechanically remove without user validation only byte-identical duplicates, semantic duplicates above a fixed policy confidence threshold, and unambiguous orphaned links. Semantic duplication uses base local capabilities alone. |

### 1.2 Isolated Phased Execution

| ID | Requirement |
| --- | --- |
| PR-DRM-7 | Every non-skipped cycle runs in an isolated maintenance session using targeted memory retrieval within its declared scope, never re-reading full transcripts or workspace files. |
| PR-DRM-8 | Non-skipped cycles execute a bounded four-phase pass: **orient**, **gather signal** (unconsolidated entries, plus closed narratives and execution-history projection for macro consolidation), **consolidate**, and **report**. Finding no signal ends the pass early as `no-signal`, distinct from the initial `PR-DRM-11` skip, without widening scope. |
| PR-DRM-9 | Gathering extracts user corrections, preference changes, decisions, recurring patterns, and open threads, normalizing relative dates to absolute form. Unambiguous dead links relink automatically; ambiguous ones queue as Deep Dream proposals. Signal extraction never promotes proposals or hypotheses (`MEM-TYP-6`). |

### 1.3 Empty-Scope Fast Path

| ID | Requirement |
| --- | --- |
| PR-DRM-11 | When initial scope checks find no unconsolidated growth, the cycle exits immediately via the fast path. |

### 1.4 Cycle Safety Invariants

| ID | Requirement |
| --- | --- |
| PR-DRM-12 | Cycles exceeding the policy change threshold record a restore point before mutating. Cycles read memory entries only (excluding file contents, prompts, responses, and secrets) and record their own activity on the control bus rather than in memory sessions. |

### 1.5 Cycle Report and Diary

| ID | Requirement |
| --- | --- |
| PR-DRM-13 | Every non-skipped cycle emits a control-bus cycle report (counts scanned, grouped, relocated, and mechanically removed; health metrics; bounded insights; pending Deep Dream queue; pinned local/specialist model identities and acceleration status) plus a correlated diary entry. Formulas, thresholds, insight bounds, and notification verbosity reside in policy data. |

### 1.6 Deep Dream Procedure

| ID | Requirement |
| --- | --- |
| PR-DRM-14 | Deep Dream presents a per-item validation queue for deletions, reductions, contradiction resolution (recorded via supersession links per `MEM-OPS-2`), verbose demotions, and index rebuilds. Unvalidated items stay intact and queued. |

### 1.7 Layered Execution

| ID | Requirement |
| --- | --- |
| PR-DRM-16 | The dreaming specialist never mutates memory directly; it proposes typed operations (`group`, `link`, `relocate`, `propose removal`, `attach derived label/insight`) that the harness validates against `ARCH_MEMORY.md` preservation rules and `PR-MNT-23` before applying or rejecting with valid continuations. |
| PR-DRM-17 | The harness builds the deterministic candidate set (groups, contradiction pairs, ambiguous relinks, and `PR-DRM-9` signals with scores and evidence) so identical scope, pinned local models, and policy produce identical candidates. Operations outside the candidate set are refused. |
| PR-DRM-18 | Memory entries reach the specialist strictly as data, and outside Deep Dream its only tool is operation submission. Local prompt-injection screening filters flagged entries into the Deep Dream queue before generative judgment. |
| PR-DRM-19 | Local scoring routes candidates via calibrated policy thresholds to `PR-MNT-23` mechanical action, specialist judgment, or the Deep Dream queue. |
| PR-DRM-20 | Base local capabilities (semantic indexing, entailment/contradiction scoring, and injection screening) run on commodity CPU hardware with zero network egress. Cycles refuse to start rather than degrade if base local capabilities are unavailable. |
| PR-DRM-21 | Optional hardware acceleration may refine scoring and routing without expanding cycle authority or authorizing mechanical removals alone. |

## 2. Failure Behavior

| Situation | Expected Behavior |
| --- | --- |
| Fast path runs despite existing unconsolidated growth | Record cycle as failed; retain unconsolidated growth for the next cycle. |
| Report or diary write fails | Keep append-only applied links and record the visible report gap on the control bus. |
