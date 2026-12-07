# PRD: Release Experience Validation

## 1. Requirements

### 1.1 First-Use Integration Image

| ID | Requirement |
| --- | --- |
| PR-REL-1 | Release validation requires a container integration-test image built from the candidate change containing OpenCode v2 and the Takt application ready for initial setup. |
| PR-REL-2 | The integration-test image starts without completed onboarding so testers exercise first-use navigation, installation, and configuration directly. |
| PR-REL-3 | Validation installs and configures inside the isolated test environment, never targeting the host's OpenCode v2 setup. Any repository inside the image is an explicit test input, not an expansion of setup scope. |

### 1.2 Final Manual Check

| ID | Requirement |
| --- | --- |
| PR-REL-4 | Manual integration validation runs after all automated CI, unit, and end-to-end checks pass, acting as a final release gate rather than replacing automated tests. |
| PR-REL-5 | The tester completes first-use configuration, adjusts settings, opens OpenCode v2, and runs real work through the Takt stack; inspecting generated files alone does not satisfy this gate. |
| PR-REL-6 | Hands-on validation evaluates the setup-to-harness user journey as one workflow while keeping application and harness boundaries distinct. |
| PR-REL-7 | A release is not approved until this manual experience check passes. |

### 1.3 Required and Expected Compatibility

| ID | Requirement |
| --- | --- |
| PR-REL-8 | Release validation covers every required support target in `PR-SET-26`. Linux container results never count as evidence of native macOS compatibility. |
| PR-REL-9 | Results for expected compatibility targets (`PR-SET-26`) remain separate from required targets and do not block release on their own. |
| PR-REL-10 | Project tests and CI never depend on a developer's host installation; OS and architecture validation uses isolated environments. |

### 1.4 Brand-derived surface validation

| ID | Requirement |
| --- | --- |
| PR-REL-11 | Release evidence covers applicable acceptance criteria in [VDS_TUI](tui/VDS_TUI.md) §§5–6, recording build, terminal profile, dimensions, steps, results, open gaps, and upgrade scenarios. |
| PR-REL-12 | Validation exercises default install, personalization/return, model adjustment, uncertain feasible drift vs deterministic incompatibility, scoped restore, and injected partial failure/cancellation across monochrome, long-text, minimum terminal sizes (`120×32`, `80×24`, `60×20`), below-minimum handling, and linear output. Hidden risks, silent intent loss, invalid configs presented as valid, trapped exits, illegible text, or fake recovery block approval. |

### 1.5 Test Image Reuse and Public Image

| ID | Requirement |
| --- | --- |
| PR-REL-13 | The integration-test image is reusable for automated end-to-end tests alongside manual release checks. |
| PR-REL-14 | A separate public release image ships OpenCode v2 and Takt preconfigured with the base stack and selected project language toolchains (Python, TypeScript, Go) ready for immediate use without replacing the first-use test image. |
| PR-REL-17 | A dedicated benchmark environment provides extended benchmark dependencies separately from the first-use test and public release images. |

### 1.6 Crew Convergence Validation

| ID | Requirement |
| --- | --- |
| PR-REL-15 | Automated reference scenarios cover a bounded change and a multi-feature greenfield MVP across two model families, pinning inputs, model identities, policy, and evidence scope. Scenarios record control-bus metrics: tokens per task, orchestrator context per dispatch, interactive requests per session, computationally validated features, deferred E2E failures, stagnation events, and DAG nodes per delivered feature. |
| PR-REL-16 | Reference scenarios verify that executable units emit result evidence, unverified criteria never count as accepted, corrections terminate within bounds, and in-boundary work requires no interaction. Reports include nodes per feature and actions to first executable slice with raw counts and denominators. |
