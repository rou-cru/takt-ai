# PRD: Quality Assurance and Testing

## 1. Functional Requirements

### 1.1 Organizational Test Strategy

| ID | Requirement |
| --- | --- |
| PR-QA-2 | Testing divides into four quadrants (`Q1`–`Q4`), each owned by one specialty below. Except `Q1`, no quadrant is owned by the implementing specialty. `Q2` acceptance tests belong to every SDD slice; other quadrants run only when planned for objective risk, never as unsolicited overhead. |
| PR-QA-3 | Test levels span component (`Q1`), integration/contract at frozen interfaces (`Q2`), and system/acceptance against specifications (`Q2`), selected per objective in the test plan. |
| PR-QA-4 | Full **QA planned** activates only on exception signals (multi-contract criteria, low-value test bloat, high complexity, severe regression, legacy refactor, or user request; consult QA lead or architect when uncertain), while individual QA specialists remain delegable anytime. Under QA planned: test plan and traceability matrix become required invariants (`WORKFLOW_SELECTION.md`); `QA lead` plans once specs exist, `test author` writes once contracts freeze and the matrix exists, `mutation analyst` runs when `Q2` passes on rows the test plan assigns to mutation, `explorer` runs on `Q3` materialized outputs, and `quality analyst` measures named `Q4` characteristics. Unplanned objectives follow the baseline Definition of Done. |
| PR-QA-5 | Baseline Definition of Done requires passing acceptance/regression checks and independent verifier E2E execution for executable changes (or deterministic criteria checks for non-executable deliverables). With a test plan, every traceability row requires evidence, all planned quadrants must complete, and must-not-fail rows the test plan assigns to mutation tolerate zero surviving non-equivalent mutants. Failed, blocked, impossible, or unverified criteria stay unmet (`Q4` criteria lacking executable measurement are advisory residual risk). Test plans may tighten but never relax this baseline. |
| PR-QA-21 | `QA lead` is a planning author; `test author` is an execution instance; `mutation analyst`, `explorer`, and `quality analyst` belong to the quality-assurance role class (`PR-CRW-19`). |

| Quadrant | Orientation | Purpose | Owner |
| --- | --- | --- | --- |
| Q1 | Technology-facing, supporting | Unit tests of delivered code | `dev` |
| Q2 | Business-facing, supporting | Acceptance and contract tests | `test author` writes blind; `verifier` executes and judges |
| Q3 | Business-facing, critiquing | Exploratory testing | `explorer` |
| Q4 | Technology-facing, critiquing | Non-functional analysis | `quality analyst` |

### 1.2 Test Policy

| ID | Requirement |
| --- | --- |
| PR-QA-6 | Each workspace maintains one test policy in Workspace Tier memory, authored once by the QA lead on first QA-planned objective from repository facts and tooling, establishing the workspace's default Definition of Done (`PR-QA-5`). |

### 1.3 Test Plan and Environment

| ID | Requirement |
| --- | --- |
| PR-QA-7 | The QA lead authors one logical test plan per QA-planned objective from specs, frozen interfaces, and test policy, partitioned by story and slice (quadrants, levels, entry/exit criteria, must-not-fail risks, effective DoD) and delivered before the next slice's test author begins. |
| PR-QA-8 | The QA lead declares non-trivial environment requirements from analyst facts so the orchestrator provisions them before dependent checks run. Checks failing verification due to missing environments open an explicit provisioning work unit and re-run after provisioning. |

### 1.4 Requirements Traceability

| ID | Requirement |
| --- | --- |
| PR-QA-9 | Each QA-planned objective maintains one slice-partitioned requirements traceability matrix (`requirement`, `test condition`, `owning DAG node`, `evidence`). Columns have strict single writers: `QA lead` creates rows and must-not-fail flags, `TPM` assigns owning nodes (even without `Q2`), and `verifier` records scoped evidence; non-owning authors log disputes instead. |
| PR-QA-10 | Matrix updates append via supplementing memory entries rather than overwriting; missing conditions, unowned rows, or missing evidence stay visibly flagged at closure. |

### 1.5 Test Authorship and Oracle

| ID | Requirement |
| --- | --- |
| PR-QA-11 | `Q1` unit tests and `fix` regression tests are black-box against the unit's public interface rather than internals. |
| PR-QA-12 | `test author` derives `Q2` tests strictly from slice specifications, acceptance criteria, frozen interfaces, and applicable traceability rows (when QA is planned per `PR-QA-9`) without access to implementation code (isolated by harness read views), recording a failing baseline for missing behavior distinct from environment errors before implementation starts. The harness protects the `Q2` acceptance suite from implementer writes through author-bound read-only views. |
| PR-QA-13 | `Q2` tests act as an immutable oracle for implementers (`dev` never edits tests to pass). On spec-vs-test contradiction, the implementer returns a blocker naming both; only the contract owner rules whether `test author` updates the test. |
| PR-QA-14 | Genuine `Q2` failures require implementation fixes (`PR-QA-13`). |

### 1.6 Mutation Adequacy

| ID | Requirement |
| --- | --- |
| PR-QA-15 | `mutation analyst` evaluates `Q2` fault detection over its mutation scope: the rows the test plan assigns to mutation, or, without a test plan, the critical behaviors its assignment names. It runs targeted mutants over the code backing that scope in an isolated copy outside the project, filtering out equivalent mutants; a re-run replays every survivor of the earlier report, so none leaves the scope unresolved. |
| PR-QA-16 | Surviving mutants route to `test author` (never `dev`). Strengthened tests must compile, pass repeatedly on the original implementation, and increase coverage or kill surviving mutants within atomically declared strengthening-round membership (`PR-HAR-29`). Failed original baselines route to implementation repair instead. |

### 1.7 Exploration and Non-functional Analysis

| ID | Requirement |
| --- | --- |
| PR-QA-17 | `Q3` runs chartered exploratory sessions naming target area, risk, and heuristics on the materialized workspace, delivering findings by entry ID. |
| PR-QA-18 | `Q4` measures test-plan non-functional criteria and reports `verified`, `failed`, or `unverified` with evidence; failed criteria block acceptance only with executable measurement evidence and otherwise record as advisory risk. |

### 1.8 Test Completion Report

| ID | Requirement |
| --- | --- |
| PR-QA-19 | `QA lead` compiles the test completion report from verifier acceptance evidence and selected `Q2`–`Q4` reports (testing performed, deviations, exit status, residual risk, reusable assets, lessons), delivering its entry ID to the orchestrator. Completing an audit alone does not accept the product. |

### 1.9 QA Workflow

| ID | Requirement |
| --- | --- |
| PR-QA-20 | The QA workflow cycles through `assess`, `plan`, `author`, `accept`, `critique`, `strengthen`, `close`, and `report`, declaring specialist, bounded inputs, exit state, and destination per state. Failed results route per `PR-ORQ-33`, missing environments per `PR-QA-8`, and other unverified results by cause (missing criteria to QA lead, ambiguous spec to spec, code defects to fix, capture gaps to re-run). `close` returns to the slice control point; `report` closes the objective; assessment-only objectives report findings without repairs or `Q2`; critiques with unmet entry gates skip explicitly; and exhausted work never certifies unmet criteria. |
