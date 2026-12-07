# PRD: Setup Experience and Stack Selection

## 1. Functional Requirements

### 1.1 Setup Modes

| ID | Requirement |
| --- | --- |
| PR-SET-1 | Setup offers the Takt default stack and optional customization over that same stack. Customization preserves prepared choices and returns to the same review rather than creating a separate expert mode or restricted simple mode. |
| PR-SET-2 | The Takt default stack includes specialist definitions, proactive orchestration workflow skills, essential MCP integrations for memory and codebase exploration, optional curated MCP integrations supported by the host, and curated skills for consistent cross-model work. |
| PR-SET-3 | The Takt default stack includes official OpenCode v2 runtime extensions, customization details, and role-appropriate permission settings. |
| PR-SET-4 | OpenCode v2 setup offers an optional model-assignment tool. |

### 1.2 Detection and User Choice

| ID | Requirement |
| --- | --- |
| PR-SET-5 | Setup detects OpenCode v2 availability and reports the result before installation. Detection never authorizes installation or expands scope (`PR-INS-1`). |
| PR-SET-6 | If OpenCode v2 is unavailable, setup explains the missing prerequisite before mutation. Deterministically incompatible compositions fail before mutation with the impediment and a viable alternative identified. |

### 1.3 OpenCode v2 Model Assignment

| ID | Requirement |
| --- | --- |
| PR-SET-7 | Declining explicit model assignment never blocks setup or requires opening the assignment tool. Takt defers to the default model resolved by OpenCode v2. |
| PR-SET-8 | When unassigned, the orchestrator and specialists use the OpenCode v2 default model until changed explicitly. Setup never requires per-specialist assignment before exploring the stack. |

### 1.4 Completion and Handoff

| ID | Requirement |
| --- | --- |
| PR-SET-9 | The ordinary default path lets the user inspect the OpenCode v2 scope and prepared plan, customize optionally while preserving choices, and authorize installation without per-capability steps or decisionless confirmation screens. |
| PR-SET-10 | After setup, the application provides a direct route to further configuration, immediate optional model assignment, or exit to use the installed stack. |
| PR-SET-32 | After applying the plan, setup verifies the installed result against live runtime state: each installed MCP integration completes an OpenCode protocol handshake, and the Takt orchestrator is confirmed selectable as a session agent. Setup reports each capability as verified, not verified, or not verifiable, and never presents unverified results as ready. |
| PR-SET-11 | Successful OpenCode v2 handoff leaves the Takt orchestrator selectable and installed MCP integrations functional with no extra Takt setup steps. |
| PR-SET-37 | Setup connects the crew to the memory service, starts it when packaged with the installation, and confirms readiness before reporting ready under `PR-SET-32`. |

### 1.5 Custom Capability Composition

| ID | Requirement |
| --- | --- |
| PR-SET-12 | The default stack equals the mandatory core plus all host-supported optional capabilities from the same catalog. Custom setup retains the mandatory core: the complete canonical crew, the memory service, local dreaming inference assets, codebase navigation, and core workflow skills. Core workflow skills depend only on mandatory core capabilities. |
| PR-SET-13 | Custom setup allows omitting optional capabilities without leaving the mandatory core dependent on absent tools or skills. The crew is never omittable. |
| PR-SET-14 | Optional capabilities are presented by user-facing purpose so users can adjust selections without assembling technical dependencies manually. |
| PR-SET-15 | For each selected capability, setup composes the minimum supporting managed assets required for a functional result and includes them in the reviewable plan. Invalid compositions with unresolved dependencies are rejected before mutation. |
| PR-SET-16 | Each installable capability defines a clear responsibility and adapts to available capabilities without silently producing a degraded or broken function. |
| PR-SET-17 | Setup resolves dependencies internally where possible. If deselecting a capability breaks other selected optional capabilities, setup drops those dependent optional capabilities from the draft, states the affected items and reason briefly, and never silently restores an excluded item. |
| PR-SET-31 | A versioned manifest declares each catalog capability's user-facing purpose, mandatory or optional status, and capability/asset dependencies. Setup resolves composition against that manifest. |
| PR-SET-34 | A capability may declare a host hardware requirement. Such capabilities are always optional: included in the default stack only when supported, omittable in custom setup, and listed as unavailable with a one-line reason when unsupported without breaking other capabilities. |
| PR-SET-18 | Dependency reconciliation updates only the draft plan before authorization (`PR-INS-4`). |

### 1.6 Returning to an Existing Installation

| ID | Requirement |
| --- | --- |
| PR-SET-19 | The TUI always opens on the task-selection menu. Installation detection adjusts available entries per `PR-SET-33` instead of jumping into automatic onboarding or reconfiguration. |
| PR-SET-33 | When uninstalled, the task menu offers `Install`. When installed, its vocabulary is `Configure installation`, `Assign models`, `Check for drift` (`PR-SET-22`), `Upgrade`, `Uninstall`, `Diagnostics`, and `Quit`. Inapplicable tasks are omitted; temporarily unavailable relevant tasks stay visible with their reason. |
| PR-SET-20 | Configuration flows load and display current installation state as the starting point without resetting choices to defaults. |
| PR-SET-21 | Adjusting an existing installation starts at the chosen scope, preserves unrelated choices (`PR-INS-3`), applies changes once without repeating onboarding, reports when changes take effect in OpenCode v2, and preserves parent state when returning from nested edits. |

### 1.7 Correction Choices

| ID | Requirement |
| --- | --- |
| PR-SET-22 | The TUI exposes drift correction (`PR-INS-27`, `PR-INS-28`) as an explicit operation distinct from upgrade and never converts it into a full default reset. |

### 1.8 Installation Scope

| ID | Requirement |
| --- | --- |
| PR-SET-23 | Official integration supports global user-level OpenCode v2 installation only. Project-scoped installation is unsupported and never offered. |
| PR-SET-24 | Using a repository inside the Docker integration environment does not constitute or imply project-scoped installation support. |
| PR-SET-26 | Required release-blocking targets are ARM64 on both the latest validated macOS major release and the latest validated Ubuntu Server LTS. AMD64 (including Ubuntu on AMD64), other Linux distributions (such as Fedora), and WSL are expected compatibility targets rather than release-blocking targets, and must not be claimed as verified support. Native Windows is unsupported. |

### 1.9 Acquisition Responsibility

| ID | Requirement |
| --- | --- |
| PR-SET-28 | Takt acquires and configures selected MCP integrations and supporting assets within the authorized plan without requiring manual environment setup beyond OpenCode v2 integration. |
| PR-SET-29 | Takt TUI operations never require user credentials or API tokens, and setup never adds a credential-entry or account-provisioning prerequisite. |
| PR-SET-30 | LLM provider authentication remains OpenCode v2's responsibility at invocation time. Setup neither requires nor proves LLM authentication. |

### 1.10 Execution-Policy Delivery

| ID | Requirement |
| --- | --- |
| PR-SET-35 | Setup installs the canonical admission policy and execution-boundary configuration as functional dependencies, propagating adjusted values to runtime enforcement and crew guidance. Optional hardware-conditional sensors never waive deterministic control or result-sensing obligations. |
| PR-SET-36 | Every limit in the canonical admission policy is adjustable from the TUI using the same override pattern as model assignments. |

## 2. Failure Behavior

| Situation | Expected Behavior |
| --- | --- |
| OpenCode v2 cannot resolve a usable model for unassigned `PR-SET-7` | Report the limitation as a warning separate from operation completion; never treat setup as failed or report it as ready to work. |
| A selected MCP prerequisite is missing during planning | Fail before mutation, naming the affected capability and missing prerequisite. |
| A selected MCP prerequisite becomes unavailable during execution | Report a visible partial result naming the affected capability and remaining working features. |
