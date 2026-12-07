# PRD: Independent Memory Service

## 1. Functional Requirements

### 1.1 Service Boundary

| ID | Requirement |
| --- | --- |
| PR-MSV-1 | The memory service is an independent process and the sole owner of the memory store, exposing `ARCH_MEMORY.md` operations exclusively via MCP. |
| PR-MSV-2 | Only the memory service opens the memory store. Unavailability surfaces as an explicit unavailable error rather than creating an empty replacement store. |

### 1.2 Clients

| ID | Requirement |
| --- | --- |
| PR-MSV-40 | The crew integration and external clients share the same MCP interface over the same memory store; external clients need neither the crew nor OpenCode. |
| PR-MSV-41 | Clients depend solely on the MCP interface, never on the service's internal files or process state. |
| PR-MSV-42 | The service assigns attribution and session membership for every external-client entry, treating external clients like the stack base for their own sessions while blocking them from writing into, continuing, or closing crew sessions. |
| PR-MSV-43 | The service supports two deployment forms over one MCP interface. Packaged locally, it accepts connections only from local user processes. Deployed remotely, it uses encrypted transport with verified server identity and per-connection authentication before reads or writes (`PR-MSV-42`). |
| PR-MSV-44 | All crew instances, the harness, and external clients of a team share one service and store regardless of concurrency or host location (`PR-MSV-40`). |
| PR-MSV-45 | When deployed apart, the service runs, scales, and restarts independently of crews. Installations manage lifecycle and backups only for services they own. |

### 1.3 Availability, Durability, and Diagnostics

| ID | Requirement |
| --- | --- |
| PR-MSV-35 | Service startup is explicit and idempotent: repeated starts reuse the active owner and confirm readiness before reporting success. |
| PR-MSV-36 | Committed entries survive process or host failure without concurrent write corruption; blocked writes fail as retryable with no partial state. Store corruption surfaces explicitly without resetting data, and stores written by newer versions are rejected untouched. |
| PR-MSV-37 | The service generates consistent backups of committed memory for uninstallation retention (`PR-INS-36`). |
| PR-MSV-32 | The service exposes version, readiness, semantic coverage, and bounded diagnostics over MCP for setup and diagnostics. |
| PR-MSV-33 | Diagnostics distinguish `ready`, `not ready`, `unreachable`, `malformed response`, and `newer store` outcomes unambiguously, never defaulting to healthy. |

## 2. Failure Behavior

| Situation | Expected Behavior |
| --- | --- |
| An external client tries to write into, continue, or close a crew session | Reject without side effects and return the operations valid on the client's own sessions. |
| The local semantic model is unavailable during write | Store the entry as explicitly uncovered and term-retrievable, reporting the coverage gap in diagnostics. |
