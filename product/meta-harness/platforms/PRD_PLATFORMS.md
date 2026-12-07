# PRD: Takt Projection into OpenCode v2

## 1. Functional Requirements

### 1.1 OpenCode v2 Functional Projection

| ID | Requirement |
| --- | --- |
| PR-PLT-1 | Takt delivers its canonical specialist definitions, tools, skills, and observable behavior through OpenCode v2. |
| PR-PLT-3 | Projection equivalence is measured by observable capability contracts and output quality rather than identical files or model outputs. Declared behavior and exclusions stay visible. |
| PR-PLT-4 | OpenCode v2 is the current runtime target of Takt. |
| PR-PLT-5 | Projection preserves Takt's canonical agent roster without substituting OpenCode v2's generic agents. |

### 1.2 Official Integration Scope

| ID | Requirement |
| --- | --- |
| PR-PLT-8 | Proactive harness capabilities implemented as runtime extensions are part of the official OpenCode v2 integration. |
| PR-PLT-9 | Memory writing operates in the official integration through OpenCode v2 runtime tooling that enforces authorship, session, and evolution links (`ARCH_MEMORY.md`). |

### 1.3 Technical Mechanism Selection

| ID | Requirement |
| --- | --- |
| PR-MEC-1 | Takt uses OpenCode v2 native mechanisms as the default for hosting and extending agents. |
| PR-MEC-2 | Takt-owned extensions fill only capabilities OpenCode v2 lacks, never replacing adequate native mechanisms or running a parallel agent loop. |

### 1.4 Deployed Artifact Integrity

| ID | Requirement |
| --- | --- |
| PR-ART-1 | Every deployed artifact, configuration, directive, or skill functions in OpenCode v2 or surfaces an explicit error. |
| PR-ART-2 | Takt validates artifacts deterministically before or during deployment so OpenCode v2 never discards them silently. |
| PR-ART-3 | Every deployed OpenCode v2 module operates end to end without temporary degradations or orphaned artifacts. |
| PR-ART-4 | Coexistence of multiple non-canonical variants of the same capability is prohibited. |
| PR-ART-5 | Deployed projections preserve role-specific denial continuations, bounded transitions, result-event capture, and configured isolation, verified through observable execution rather than registration alone. |
