# PRD: Garbage Collection Cycles

## 1. Functional Requirements

### 1.1 Cycle Control

| ID | Requirement |
| --- | --- |
| PR-MNT-33 | GC acts on the workspace estimate (`PR-OBS-EST-1`) to remove accumulated structural entropy so crew capability stays sustainable. |
| PR-MNT-34 | Cycle launches derive deterministically from the recorded estimate (`PR-OBS-EST-9`): entropy level, rate of change, route exposure (`PR-OBS-EST-7`), and capability alarms (`PR-MNT-9`, `PR-MNT-10`) rather than elapsed time or raw activity volume. Each decision records estimate, uncertainty, policy reference, target region, mandate class, and authority mode. |
| PR-MNT-35 | The control law suppresses noise by ignoring variations within deadband, applying launch/release hysteresis, waiting to measure a prior cycle's effect on a region before re-launching there, and suppressing autonomous launches while uncertainty exceeds policy bounds. |
| PR-MNT-36 | GC cycles run in isolated maintenance sessions only when no crew session is active on the workspace; decisions triggered mid-session wait and re-evaluate once idle. |
| PR-MNT-37 | Launch authority follows user mode: **manual** (user triggers), **assisted** (harness proposes with evidence; user decides), or **autonomous** (harness launches). Estimation and control law remain identical across modes. |

### 1.2 Scope

| ID | Requirement |
| --- | --- |
| PR-MNT-4 | Each cycle declares one bounded mandate class (dead code, complexity, duplication, documentation, or analyzer integrity) over one selected region followed outward along reachability, deferring overflow to subsequent cycles. |

### 1.3 Collector (Workspace)

| ID | Requirement |
| --- | --- |
| PR-MNT-13 | Within a GC cycle, the collector realigns crew-built code to `DOCTRINE.md` without changing design or behavior: removing dead code, cleaning verbose generated comments, extracting magic values, deduplicating logic, pruning redundant downstream checks, simplifying unjustified abstractions, and reducing cyclomatic complexity. |
| PR-MNT-14 | Every GC delta is strictly behavior-preserving and leaves public contracts intact; behavior changes are rejected as damage, and findings needing design or behavioral edits are reported without applying. |
| PR-MNT-15 | The collector mutates through VFS; before consolidation, an independent verification instance evaluates the delta and runs behavior-preservation checks against an isolated merged view. |
| PR-MNT-16 | Deltas failing verification or regressing checks are discarded completely after confirming effective termination; discarded cycles count as problem-rate signals. |
| PR-MNT-17 | The collector applies autonomous fixes only for tool-checkable declared norms or unrefuted analyzer facts (`PR-MNT-24`). Prose-only norms and borderline findings become proposals without blocking remaining admissible work, never invented collector norms. |
| PR-MNT-24 | Dead-code, complexity, and duplication findings originate strictly from language-appropriate static analysis (code graph and language analyzers), never agent guesswork. The specialist investigates each finding for unseen usage (dynamic dispatch, reflection, config wiring, entrypoints, serialization, re-exports) and records refutations. Missing language analyzer coverage records as an explicit gap. |
| PR-MNT-25 | Code outside public contracts whose only callers are tests is classified by evidence as test-support code or masked dead code (computed excluding the test tree); only masked dead code is targeted. Any test broken solely by removing dead code is trimmed only in a follow-up delta after the removal's verdict so suites never validate their own trimming. |
| PR-MNT-26 | Newly added unconsumed pending code is not dead code and must not be removed under `PR-MNT-25`. |
| PR-MNT-27 | Complexity and duplication fixes apply the smallest localized cleanup around the finding; broader refactoring is reported as design work under `PR-MNT-14`. |
| PR-MNT-28 | Crew-touched files retain complete, accurate docstrings: the collector adds missing docstrings and replaces redundant, implementation-narrating, or historical-noise docstrings with concise statements of purpose. |
| PR-MNT-30 | Findings requiring broad codebase investigation, architectural changes, or large multi-module edits leave the collector's mandate as reported proposals for ordinary crew work rather than delaying the cycle or converting it into planning. |
| PR-MNT-31 | Post-GC re-edits to a file consolidated by a GC cycle are attributed back to that cycle and its mandate class. |
| PR-MNT-29 | Newly introduced analyzer suppressions, exclusions, or neutralizations (`PR-MNT-24`) are flagged as findings and proposed for removal under `PR-MNT-17`. |

### 1.4 Automatic Demotion

| ID | Requirement |
| --- | --- |
| PR-MNT-32 | A mandate class whose attributed reversions (`PR-MNT-31`) exceed the policy rate over the minimum work threshold is automatically demoted to proposal-only until re-authorized, recording counts, range, rate, threshold, and policy reference deterministically. |

## 2. Failure Behavior

| Situation | Expected Behavior |
| --- | --- |
| Investigation refutes an analyzer finding | Discard the finding and record the refutation without counting it as a problem-rate signal. |
