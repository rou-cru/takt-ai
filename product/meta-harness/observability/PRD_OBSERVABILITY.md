# PRD: Observability and Session Feedback Control Plane

## 1. Functional Requirements

### 1.1 Telemetry Envelope

| ID | Requirement |
| --- | --- |
| PR-OBS-ENV-1 | All OpenCode v2 and Takt session telemetry normalizes into one envelope schema before evaluation, carrying timestamps, source plane/runtime, acting agent and role, event class, applicable correlation IDs (never inventing work units for session events), and redacted attributes. |
| PR-OBS-ENV-2 | The canonical definition fixes the adopted OpenCode v2 event attribute subset and Takt extensions, changed only through canonical updates. |
| PR-OBS-ENV-3 | OpenCode v2 signals are captured via projected native hooks or telemetry config without unsupported runtime patches, reporting any capture gaps explicitly. |
| PR-OBS-ENV-4 | Takt-native signals (VFS journal, denials, gates, collisions, dispatches, consolidations) enter the same envelope, referencing Action Journal entries rather than duplicating them. |
| PR-OBS-ENV-5 | Every event attributes the acting agent and separates actor from decision authority on user decisions. |

### 1.2 Control Bus

| ID | Requirement |
| --- | --- |
| PR-OBS-BUS-1 | The control plane operates locally as one deterministic control point per session owned by Takt infrastructure, independent of platform runtimes. |
| PR-OBS-BUS-2 | Envelope, detector, and control evaluation operate locally with zero network egress; external export is an optional non-blocking consumer. |
| PR-OBS-BUS-4 | Policy tables (signals, conditions, thresholds, actions) live as canonical data rather than hardcoded orchestration branches. |
| PR-OBS-BUS-5 | Control-plane or stream loss degrades visibly via health status and control-bus liveness events, marking affected execution unmonitored while static admission limits hold. |
| PR-OBS-BUS-3 | Events evaluate in strict order; detectors are pure deterministic functions of the stream, policy data, and prior control state so replay reproduces identical decisions. |
| PR-OBS-BUS-6 | Stream EOF, inactivity, transport disconnect, and confirmed session closure are distinct states. Reconciliation after abrupt loss records capture uncertainty, verifies execution liveness before releasing capacity, and appends discovered gaps without falsifying history or blaming agents for missing telemetry. |
| PR-OBS-BUS-7 | When capture fails, preserve confirmed evidence, mark execution unmonitored under static bounds, and allow serialized new admission only once capacity and consumption are reconciled. |

### 1.3 Progress Definition and Action Accounting

| ID | Requirement |
| --- | --- |
| PR-OBS-PRG-1 | Functional progress requires newly verified acceptance criteria or feature-checklist progress backed by revision-bound evidence; tool calls, dispatches, and consolidations alone record activity or delivery. Planning progress requires a deterministic check pass on the artifact's contract. |
| PR-OBS-PRG-3 | Specialist progress claims require corroborating result events or consolidated deltas before driving subsequent work. |
| PR-OBS-PRG-4 | Per-unit duration, token, and event baselines derive from envelopes for calibration and analysis only, never as enforcement expiries or agent budgets. |
| PR-OBS-PRG-2 | One action is one control-bus tool execution within the measured scope; a script that runs other tools counts as the executions it makes, or as one when it makes none. All agent execution budgets and control-plane enforcement windows count harness-recorded actions (never agent self-counts or wall-clock time); runtime transport and tool-call timeouts stay outside this agent-budget rule. Recorded consumption is monotonic across idle periods and restarts, persisted for replay, and blocks new budgeted admission while reconciliation after failure is pending. |

### 1.4 Control Actions and Autonomy Split

| ID | Requirement |
| --- | --- |
| PR-OBS-CTL-1 | Control actions escalate in intrusion (`OBSERVE`, `THROTTLE`, `CONTAIN`, `ROLLBACK`, `GATE`, `ESCALATE`), selecting the minimum sufficient action (`GATE` and `ESCALATE` reserved for `IR-18` conditions). |
| PR-OBS-CTL-2 | Control actions stay inside the harness execution boundary and remaining allowances unless gated for wider user authorization. |
| PR-OBS-CTL-4 | Every control action logs class, trigger, policy ref, acting agent, correlation IDs, and Action Journal links where file-scoped. |
| PR-OBS-CTL-5 | Control actions beyond `OBSERVE` emit typed events back onto the control bus so subsequent evaluation observes post-action state. |
| PR-OBS-CTL-6 | `ESCALATE` payloads carry the detector evidence that triggered them. |
| PR-OBS-CTL-3 | `ROLLBACK` applies solely to unconsolidated staged VFS deltas. |

### 1.5 Data Governance

| ID | Requirement |
| --- | --- |
| PR-OBS-DAT-1 | Envelopes exclude file contents, prompts, model responses, secrets, and credentials, identifying subjects via paths, hashes, classes, and counters. |
| PR-OBS-DAT-2 | Extended content capture is opt-in, explicit, and purpose-scoped; default posture is content-free. |
| PR-OBS-DAT-3 | Hot telemetry is session-scoped. |
| PR-OBS-DAT-5 | Telemetry never enters long-term memory tiers or governs behavior outside recorded control-plane policy. |
| PR-OBS-DAT-4 | External telemetry export is opt-in per destination and counts/surfaces export errors without interrupting the control loop. |

### 1.6 Measurement of Session Stability

| ID | Requirement |
| --- | --- |
| PR-MNT-7 | The harness tracks problem rate and rate stability. |
| PR-MNT-9 | Problem rate derives from deterministic control-bus signals (regressing checks, post-consolidation re-edits, redone/discarded units, repeated collisions) divided by recorded work (dispatches, consolidations, attempts) alongside raw numerator/denominator counts. Agent self-assessments never enter the rate. |
| PR-MNT-10 | Stability evaluates trend against the established work-interval baseline: flat rates indicate stability; rising rates indicate destabilization. |
| PR-MNT-11 | Model or harness changes establish a new baseline rather than claiming improvement; lower means with higher oscillation or denominator inflation count as regressions or non-improvements until verified against raw counts. |
| PR-MNT-12 | Rising problem rates trigger the minimum sufficient policy action, including bounded correction or safe closure. |

### 1.7 Deterministic Detection

| ID | Requirement |
| --- | --- |
| PR-OBS-DET-1 | Policy tables map every reachable `(signal, control state)` pair to exactly one outcome, verifiable statically without running a crew session. |
| PR-OBS-DET-2 | Policy covers seven families: dispatch yield, stagnation, cost overrun (cumulative usage vs unit budget), collision recurrence, permission friction, contest recurrence, and claim-evidence mismatch. |
| PR-OBS-DET-3 | Agent control-plane detection windows declare thresholds exclusively on work axes (actions, dispatches, consolidations), rejecting time-per-unit thresholds in detector policy data (`PR-OBS-PRG-2`). |
| PR-OBS-DET-4 | Infrastructure or capture failure never classifies unmonitored execution as agent stall, hang, or misbehavior. |

### 1.8 Result Sensing and Advanced Control

| ID | Requirement |
| --- | --- |
| PR-OBS-RES-1 | Every local check, build, lint, typecheck, verifier check, and E2E run emits a typed result (`verified`, `failed`, `blocked`, `impossible`, `unverified`) with entity, attempt, revision, invariant version, outcome, and evidence ref; missing results never imply passes. Harness denials count as permission-friction defects with continuation context rather than immediate agent failure. |
| PR-OBS-RES-2 | Execution history accumulates stagnation count from result events and feature-checklist progress; repeated activity without either leaves it unchanged until policy triggers bounded replanning with a fresh executor context within slice limits. |
| PR-OBS-SMC-1 | Advanced control activates only over established result sensors and reproducible baselines; static counters and bounds always govern otherwise. |
| PR-OBS-SMC-2 | SMC supervises the orchestrator at work events using normalized context occupancy, repeated-call share, malformed outputs, and denials against a one-sided sliding surface defined in policy data; occupancy alone never forces compaction or failure, and missing telemetry records as capture uncertainty. |
| PR-OBS-SMC-3 | Post-intervention surface responses evaluate against target reaching using boundary layers and persistent-drift guards to prevent switching noise, selecting the least intrusive action (`continue`, `interrupt repetition`, `repair`, `checkpoint`) within finite budgets. |
| PR-OBS-SMC-4 | Kev receives only fresh structured state, goal, invariants, and candidate actions (no transcripts) using a pinned model and calibrated thresholds. Deterministic controllers validate state version and permissions, ignoring late or invalid outputs; scores alone never close sessions. |
| PR-OBS-SMC-5 | Exhausting policy-bounded corrections alongside confirmed drift triggers controlled closure: preserving progress, terminating execution capability, and emitting a continuation package verified against owner state on resume (or static closure without drift claims if Kev is unavailable). |

### 1.9 Workspace State Estimation

| ID | Requirement |
| --- | --- |
| PR-OBS-EST-1 | Workspace maintenance regulates **crew capability** (`PR-MNT-9`, `PR-MNT-10`, `PR-OBS-PRG-4`), treating the workspace as its operating environment and workspace entropy as the leading degradation indicator. |
| PR-OBS-EST-2 | A content-derived base sensor always estimates workspace entropy independently of Git, VFS, or optional tools, pairing frequent change scans with full content verification. |
| PR-OBS-EST-3 | Additional workspace sources (Action Journal, tool hooks, code graph, analyzers) fuse when available; sensor loss raises recorded uncertainty without halting estimation. |
| PR-OBS-EST-4 | VFS operations count as attributed crew input; unattributed base-sensor changes register as external disturbances without penalizing the crew. |
| PR-OBS-EST-5 | Sessions open with concurrent preflight: change scan updates the estimate immediately against prior state while full verification runs asynchronously without blocking start. |
| PR-OBS-EST-6 | Sensor pacing adapts to host load without contending with crew work or governing control budgets. |
| PR-OBS-EST-7 | Estimates weight entropy by exposure along the execution DAG route (in-flight/planned risk ahead vs settled risk left behind). |
| PR-OBS-EST-8 | Estimation is deterministic over measurements, policy data, and prior state, tracking uncertainty, starting new workspaces at high uncertainty, and excluding out-of-bound sensor anomalies. |
| PR-OBS-EST-9 | Estimates persist cross-session in one owner store read by every preflight and GC decision, remaining content-free (`PR-OBS-DAT-1`) and separate from session telemetry (`PR-OBS-DAT-3`). |
