# PRD: TUI Architecture and State Machines

## 1. Functional Requirements

### 1.1 Navigation Architecture and Control Stack

| ID | Requirement |
| --- | --- |
| PR-TUI-1 | The TUI shell manages a stack of independent flow screens above the main menu. The shell owns and renders the main menu when the stack is empty. |
| PR-TUI-2 | Opening a flow screen pushes it onto the stack, sizes it to the current terminal, and makes it the active target for rendering and input. |
| PR-TUI-3 | Closing a flow screen pops it through a uniform mechanism, restoring the screen beneath it or the main menu when empty. |
| PR-TUI-4 | Flow screens communicate with the shell solely via typed navigation requests (back, close, or cross-flow jump) without direct sibling coupling. |
| PR-TUI-5 | Screens remain decoupled from origin and destination flow internals. |
| PR-TUI-18 | A cross-flow jump (such as opening model assignment from an installation result) replaces the stack with the destination flow so closing it returns to the main menu rather than the completed origin flow. |

### 1.2 Per-Flow Finite State Machines (FSM)

| ID | Requirement |
| --- | --- |
| PR-TUI-6 | Each task flow (installation, configuration, drift correction, uninstallation) operates as an independent FSM whose state maps to the active screen. |
| PR-TUI-7 | Every screen and nested sub-flow transition (confirm, back, discard, typed results, routing, and pending-change guards) is declared in an explicit transition table keyed by `(state, event)`. |
| PR-TUI-8 | Each table rule maps an accepted event in a state to the next state and any side-effect commands, deriving transitions from flow data where needed (such as skipping conflict review when none exist). Within-screen cursor movement, focus changes, toggling, text entry, and scrolling stay outside the table. |
| PR-TUI-9 | Backward navigation is declared explicitly in each flow's transition table: from the first local state it pops the flow; otherwise it transitions to the prior local state. |
| PR-TUI-10 | Nested sub-flows and detail pickers run as sub-FSMs within their parent flow without pushing onto the shell's global stack unless invoking an independent flow. |

### 1.3 Event Loop, Dispatch, and Side Effects

| ID | Requirement |
| --- | --- |
| PR-TUI-11 | Interactive TUI execution runs within a single declarative event loop with explicit I/O handles and interactive vs linear output selection before startup; non-interactive output never falls back to terminal acquisition. |
| PR-TUI-12 | Environment mutations, subprocesses, network I/O, and runtime calls run asynchronously outside the event loop and return typed completion or error messages. Read-only inspection of local installation state may run synchronously during update. |
| PR-TUI-13 | View rendering is derived solely from the active screen state. The shell owns terminal-level display configuration while the foreground screen supplies content-level view settings (cursor, progress, title, colors), defaulting to the main menu when the stack is empty. |
| PR-TUI-19 | Events are processed sequentially in delivery order. Global exit or close requests pass through the active flow's pending-change guard without bypassing text-input focus; interrupts during mutation become cooperative cancellation requests. Terminal resizes reach all stacked screens, paste enters focused text fields as text rather than control keys, and terminal color-profile updates remain in the shell. |
| PR-TUI-20 | Navigation and application exit are disabled during mutation. Interrupts trigger one cooperative cancellation request and display pending cancellation until a typed result confirms a stable stop or completion, explaining non-interruptible phases and ignoring duplicate requests. |
| PR-TUI-22 | Pre-commitment edits stay in draft state. Returning from a nested editor preserves parent draft state, while leaving an unapplied edit scope via back, close, or exit prompts to keep editing or discard without mutating persistent state. |
| PR-TUI-23 | Terminal resizes and capability changes preserve draft values, focus, filters, and operation state. Insufficient display size never implicitly authorizes or cancels an operation. |
| PR-TUI-21 | Flows validate that incoming asynchronous results match their pending request and ignore unmatched results. |

## 2. Failure and Anomalous Event Behavior

| Situation | Expected Behavior |
| --- | --- |
| Failure in an async runtime command | Emit a typed error result and transition to the flow's result screen showing the failure and available recovery. |

## 3. Success Criteria

- **Total declarativity:** 100% of flow, sub-flow, routing, result, discard, and guard transitions are enumerable in transition tables and testable without running the UI loop.
- **Zero cross-coupling:** Flow screens have no direct dependencies on sibling flows.
- **Deterministic testability:** Transition-table tests cover every reachable `(screen, event)` pair.
- **Deterministic routing:** Every message reaches only the recipients assigned by `PR-TUI-19`, and no navigation or exit executes during active mutation.
