# PRD: Live DAG Projection in the OpenCode v2 TUI

## 1. Outcome

**PR-DTUI-1.** Takt provides a read-only OpenCode v2 TUI view rendering the execution DAG as a graph (never just a list) showing declared routes alongside harness-observed state without allowing edits, node actions, or execution control.

**PR-DTUI-2.** The view excludes session navigation, execution controls, route editing, cost/token analytics, and direct reads of OpenCode v2's private database.

## 2. Authority and invariants

**PR-DTUI-3.** The view displays only facts from Takt's history-derived snapshot and never infers execution, closure, or success from missing events, chat text, elapsed time, or OpenCode v2 UI state. Refresh age and transport latency appear only as capture metadata.

## 3. Entry points

**PR-DTUI-4.** The view is accessible as a full route (command and optional key binding) and as a compact graph in the session sidebar. Both render fan-out, fan-in, multiple roots, parallel branches, capture states (`current`, `empty`, `stale`, `unavailable`, `uncertain`), and `unmonitored` execution.

## 4. Graph layout

**PR-DTUI-5.** The view renders work-unit nodes and directed prerequisite edges explicitly; a list alone does not satisfy this contract.

**PR-DTUI-6.** Independent DAG components render separately without interleaving layers. Within the full route, layers flow cleanly without horizontal overflow (wrapping across stacked bands when needed and scrolling vertically). Directed edges follow layer flow without crossing through boxes, merging unrelated routes, or conflating crossings with junctions. Withdrawn units are omitted. Each unit node displays its state glyph and bounded name (`PR-DAG-REP-8`), while orchestrator activities render in a separate non-DAG track without agent names, wave labels, or width annotations.

**PR-DTUI-7.** The host sidebar's fixed narrow width renders compactly without row wrapping:

- Header displaying `DAG` and snapshot unit counts (excluding withdrawn units) or capture health when degraded; the full-route header shows the same counts.
- Top-down compact track graph of the active frontier (in-flight, planned, and non-completed settled units) showing state glyphs, unit names (no agent names), and prerequisite tracks, degrading wide layers to grouped glyph rows or flat dependency lists when tracks exceed sidebar width.
- A separate compact track for orchestrator activities.

## 5. Graph semantics

**PR-DTUI-8.** Prerequisite edges run from prerequisite `A` to dependent `B` for every declared dependency without granting the harness scheduling authority.

**PR-DTUI-9.** Layout layer depth equals zero for root units and one greater than the deepest prerequisite otherwise, supplied by the snapshot rather than recomputed by the view.

**PR-DTUI-10.** Layout stays stable across node-state transitions; only topology revisions or withdrawals (`PR-DTUI-6`) recompute layout.

**PR-DTUI-11.** Activity track updates never alter work-unit graph layout or reorder units by lifecycle state.

## 6. Node states

**PR-DTUI-12.** The view renders orchestrator delegation and history temporal states without collapsing distinct in-flight conditions (`PR-DAG-TMP-1`); acceptance and verification verdicts stay outside this view.

### 6.1 Work source

**PR-DTUI-13.** Every DAG node has kind `delegated`; direct orchestrator work appears solely as an `orchestrator` activity.

| Record | Kind | Meaning |
|---|---|---|
| Work-unit node | `delegated` | Work delegated via dispatch, including simplification. |
| Activity | `orchestrator` | Direct work performed by the orchestrator. |

**PR-DTUI-14.** Record kind is independent of temporal state, scheduling, or depth; session and revision events never become nodes. Activities render by activity identity with standard state glyphs in the separate track with no prerequisite edges.

## 7. Observability required by the view

**PR-DTUI-15.** The view consumes complete history snapshots rather than raw OpenCode v2 event streams, keeping any metadata content-free.

## 8. Snapshot contract

**PR-DTUI-16.** Takt exposes a read-only snapshot query scoped by workspace, private state, and root session without side effects.

**PR-DTUI-17.** Snapshots scope strictly to the requested root session, including prior history only when session continuity is declared (`PR-DAG-USE-1`, reading the continuity link from its memory-service owner rather than copying it). Empty sessions show an empty DAG; switching sessions discards prior graphs and resets displayed revision.

**PR-DTUI-18.** Each snapshot provides:

| Field | Content |
| :--- | :--- |
| Schema & revision | Contract version, monotonic projection revision, and execution-history position. |
| Session & capture | Target root session ID and snapshot capture health (`current` when nominal). |
| Nodes | Per unit: identity, kind, temporal state, in-flight condition (including `unmonitored`), session, attempt, launch status, prerequisites, layer, and admitted agent label (`PR-DTUI-21`). |
| Edges | Directed source-to-target dependency records (empty when no plan is committed). |
| Counts | Totals for planned, in-flight, completed, failed, backtracked, interrupted, and separate withdrawn units. |
| Activities | List of orchestrator activities (empty if none) with identity, kind, state, and in-flight condition or outcome. |

**PR-DTUI-19.** Projection revision advances monotonically for its scope with every reflected history entry; the view updates only on strictly newer revisions while local capture health (`stale`, `unavailable`) applies immediately.

**PR-DTUI-20.** History position denotes ordering and provenance only, never elapsed time or timeouts.

**PR-DTUI-21.** The unit `agent` field holds the admitted specialist's short label once admitted and stays absent while planned.

## 9. Live update behavior

**PR-DTUI-22.** Snapshot refresh intervals are transport concerns only and never feed DAG state, budgets, detectors, or enforcement.

**PR-DTUI-23.** The view avoids concurrent overlapping snapshot fetches, discards older revisions, renders snapshots atomically without redundant redraws on unchanged revisions, shares refreshes across co-open views, and stops refreshing when all DAG views close.

## 10. OpenCode v2 surface

**PR-DTUI-24.** The view uses supported OpenCode v2 TUI plugin mechanisms (route/command/binding registration, sidebar slot, lifecycle cleanup, optional non-blocking notices) rather than private internal components.

**PR-DTUI-25.** OpenCode v2 events may trigger snapshot refreshes without acting as authoritative DAG state; the view never opens sessions.

## 11. Failure behavior

**PR-DTUI-26.** Telemetry or DAG-view failures never interrupt crew execution.

**PR-DTUI-27.** Display mapping per failure condition:

| Condition | Required display |
|---|---|
| No snapshot yet | `waiting for confirmed projection` |
| Valid query | Render returned graph and revision |
| Refresh fails after valid snapshot | Keep prior graph marked `stale` |
| Projection unavailable | Mark `unavailable`; infer nothing |
| Uncertain execution | Mark affected node `uncertain` |
| Unmonitored execution | Mark affected node/activity `unmonitored`, never `hung`/`failed` or agent-blamed |
| Empty valid plan | Explicit empty DAG state |
| Invalid topology | Reject snapshot with projection error; render no partial graph |
| OpenCode v2 stream unavailable | Continue via Takt snapshot without blaming agents |
