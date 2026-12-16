# VDS: TUI Surface Profile (Takt AI)

**Surface:** installation and configuration TUI/CLI.

## 1. Purpose and extension contract

This profile applies [brand.md](../../brand.md) to the Takt installation and configuration TUI/CLI for OpenCode v2.

| Contract field | Surface application |
| --- | --- |
| Users and tasks | Users installing, configuring, and maintaining Takt for OpenCode v2 on their machine; §4 maps tasks. |
| Brand assets | Canonical logo per [brand.md](../../brand.md) §4 and terminal representation (`PR-UX-2A`); no custom variants. |
| Principles & patterns | `B01`–`B08`; `L03`–`L09`. |
| Tokens | Dark semantic tokens mapped in §3 on terminal canvas `#0D0D0D`; host terminal controls font and cell geometry. |
| Language | English TUI/CLI copy; additional locales require complete translations and expansion testing. |
| Evidence | §6 defines required surface acceptance evidence; terminal accessibility is verified directly rather than from web contrast math. |
| Extensions | Host-library defaults (key bars, list titles, form chrome) never override §§2–3. |

## 2. Visual and Interactive Requirements

### 2.1 Visual Foundations

| ID | Requirement |
| --- | --- |
| PR-UX-1 | Screens render a brief header, a dominant panel-grouped task body, and optional action buttons below the panel. No key bar or decorative branding band is rendered. Scrolling preserves reading order and keeps focused controls reachable. |
| PR-UX-2 | Operational screens center bounded-width bordered panels without panel titles, left-aligned content inside panels, and centered action buttons below. Side-by-side list-detail layouts require at least 100 columns (`>= 32` list, `>= 48` detail, plus margins); narrower terminals open detail as a nested view preserving return context. |
| PR-UX-2A | The home screen displays the approved canonical logo representation (keeping its colors and rings without relying on font fallback) beside the menu when width allows, or stacked above it on narrow widths, with no `Takt AI` text signature line. When width falls below the smallest logo variant, the menu displays cleanly without layout corruption. Operational screens omit the logo and convey continuity via layout, wordmark header, and accent tokens. |
| PR-UX-3 | The TUI uses a single dark theme consuming the dark semantic tokens of [brand.md](../../brand.md) §5.3 with painted terminal canvas `#0D0D0D` and panel surfaces (`bg.surface`). No light theme, inherited terminal background, or per-screen hex values are permitted. |
| PR-UX-4 | Color communicates semantic role only (`brand` petrol for orientation/focus, `success` green, `warning` amber, `danger` red). Focus, selection, info, success, warning, and failure remain legible through markers and labels without color. |
| PR-UX-5 | Use the host monospace font with text hierarchy (`text.primary` bold headings, `text.primary` content, `text.secondary`, `text.muted`), spacing, and `P400` signature on `#0D0D0D`. Never use reduced-opacity styling on functional text or impose font sizes. |
| PR-UX-26 | Reduced terminal color capability never blocks startup. Apply §3 capability fallback (verified mapping or monochrome) while preserving semantic labels and markers. |
| PR-UX-6 | Baseline glyphs work in pure ASCII: `>` for focus, `[x]`/`[ ]` for multi-selection, `┃` (ASCII `\|`) beside focused fields, and `✓` (ASCII `x`) / `*` for completed and active execution steps. Unicode glyphs never replace text labels or require Nerd Fonts. |

### 2.2 Hierarchy, Spacing, and Focus

| ID | Requirement |
| --- | --- |
| PR-UX-7 | Home identifies Takt AI via `PR-UX-2A`; operational headers show `Takt AI` on the left and step name in sentence case on the right without repeating either in the body. Bodies lead with state or decision; no key bars, health badges, or movement hints appear. |
| PR-UX-8 | Separate closely related items by 1 column, horizontal groups by 2 columns, and vertical groups by 1 blank row, with 3-column lateral margins (2 at narrow widths). Descriptions, risks, and recovery wrap cleanly without clipping. |
| PR-UX-9 | Only the active region displays focus (`>` on list rows, left bar on form fields, filled background on focused buttons via `focus.ring`), independent of terminal cursor visibility. Focused checked rows retain `[x]` and `success` styling while `>` stays in the gutter. |
| PR-UX-10 | States distinguish focus, selection, pending work, success, warning, failure, and relevant unavailability (`Unavailable: <reason>`). Inapplicable tasks are omitted; unavailable relevant tasks remain visible with reason and resolution path. Validation errors appear below their field prefixed with `*` in danger styling. |

### 2.3 Keyboard Interaction

| ID | Requirement |
| --- | --- |
| PR-UX-11 | `Enter` opens destinations, submits focused single/multi-select fields, opens nested detail, or activates the focused button. Cursor movement alone never confirms or applies. `Space` toggles multi-select; `Enter` submits and advances without applying. |
| PR-UX-12 | `Esc` returns one level or cancels edit scope, preserving parent selections and cursor on nested return. Leaving dirty drafts prompts `Keep editing` or `Discard changes`; clean exits need no prompt. |
| PR-UX-13 | Arrow keys navigate lists; `Tab`/`Shift+Tab` move between regions in reading order. Optional `j`/`k` aliases never intercept text-field input, and arrow navigation remains sufficient without aliases. |
| PR-UX-14 | `Space` toggles multi-select independently of `Enter`. Printable keys (`q`, `j`, `k`, `?`, space) and pasted input insert text whenever a text field has focus rather than triggering shortcuts. |
| PR-UX-15 | Selection fields have no `Continue` button (`Enter` submits and advances without applying). Review, result, and blocked screens expose explicit action buttons below the panel (`Install`, `Apply changes`, `Personalize`, result actions) rather than relying solely on `Enter`. Single-value nested pickers return to their parent draft upon explicit selection. |
| PR-UX-29 | The main menu ends with `Quit` (`q` optional alias). `Ctrl+B` returns to menu via the pending-change guard. Before mutation, `Ctrl+C` exits safely via the dirty-draft guard; during mutation it triggers cooperative interruption (`PR-UX-25`). `PgUp`/`PgDn` scroll overflowing regions keeping focus visible and showing position. |

### 2.4 Components and Nested Selection

| ID | Requirement |
| --- | --- |
| PR-UX-16 | Checklists show `[x]`/`[ ]` with `success.fg` on checked labels and optional muted description below. Single selectors mark value via `>`. Multi-file decision screens mark each file's chosen value with `•` in selection colors distinct from `>`, advancing file by file on `Enter` until all viable choices are resolved. Overflowing lists show `n / total` and preserve chosen values across filtering with an explicit empty-filter state. |
| PR-UX-17 | Review, execution, and result views follow [brand.md](../../brand.md) §7 component contracts and [PRD_INSTALLATION.md](../installation/PRD_INSTALLATION.md) scope, consequence, and readiness separation. |
| PR-UX-28 | Nested editors (such as model assignment per specialist) identify the edited object and preserve parent draft state, filter, and cursor on return without rebuilding unrelated assignments. |

### 2.5 Capability Selection Clarity

| ID | Requirement |
| --- | --- |
| PR-UX-20 | Custom setup groups capabilities by user-facing purpose (placing foundational items like memory early) without implying optional items are mandatory or framing depth as an expert mode. |
| PR-UX-21 | Capability labels and dependency reconciliation feedback explain draft effects in user terms per `PR-SET-17` without exposing raw dependency graphs. |

### 2.6 Drift Visibility

| ID | Requirement |
| --- | --- |
| PR-UX-22 | Relevant external modifications display a discreet textual marker alongside color. |
| PR-UX-23 | Conflict views lead with source, affected scope, and known vs uncertain compatibility before presenting neutral choices; full diffs stay secondary while decisive risks remain visible. |
| PR-UX-27 | Under `Capabilities`, list each item checked under `PR-SET-32` once by user-facing name with color-independent markers: `✓` verified, `✗` not working (`danger`), and `?` not checked (`warning`), showing explanation text only on the last two. One single verdict line precedes the list (`not ready` if any failed, `unconfirmed` if any unchecked, or scope note if all passed). |
| PR-UX-24 | Results report operation completion separately from functional readiness per `PR-INS-24` and state when changes take effect without implying unsupported live reloads. |

### 2.7 Cancellation Feedback

| ID | Requirement |
| --- | --- |
| PR-UX-25 | `Ctrl+C` during mutation displays `Cancellation requested` and any uninterruptible active phase until a typed result confirms stopped, partial, or complete state, surfacing only supported recovery scope (`PR-INS-38`). |

## 3. Native token and capability mapping

| Terminal use | Token(s) | Non-color equivalent |
| --- | --- | --- |
| Canvas and panels | `#0D0D0D` canvas; `bg.surface` (`N900`) inside panels; `border.control` borders | Untitled bordered panels; no shadows |
| Text hierarchy | `text.primary`, `text.secondary`, `text.muted` | Order, bold headings, explicit labels |
| Home logo | Canonical artwork colors on `#0D0D0D` per `PR-UX-2A` | Canonical representation; no signature line |
| Focus | `focus.ring` for `>` and focused field bar | `>` beside row; bar beside field |
| Checked option | `success.fg` label; `text.muted` marker | `[x]` distinct from `>` |
| Focused button | `bg.canvas` text on `focus.ring` fill | Concrete verb-object label; filled background |
| Unfocused button | `text.secondary`, no fill | Concrete verb-object label |
| Disabled control | `disabled.bg` / `disabled.fg` | `Unavailable: <reason>`; non-activatable |
| Status and alerts | `info`, `success`, `warning`, `danger` `.bg`/`.fg` pairs | Explicit state text and reason |
| Destructive action | `action.danger` `.bg`/`.fg` pair | Explicit destructive verb, scope, consequence |
| Separator | `border.subtle` | Optional; never sole control boundary |

### Capability selection policy

1. Non-TTY or redirected output runs the linear CLI contract (`PR-INS-44`), never interactive alternate-screen rendering.
2. Explicit linear-output flags or modes take priority over TUI mode and are documented.
3. Interactive TTY mode uses the dark theme (`PR-UX-3`). Non-empty `NO_COLOR`, dumb-terminal signals, or explicit monochrome flags force monochrome rendering over any reported color profile.
4. Color depth adapts to the terminal capability reported by the runtime event loop: true color renders the full theme, verified 256-color mappings preserve verified contrast pairs, and lower color depths fall back to monochrome. Nearest-color guessing without verified contrast is never claimed compliant.
5. Baseline progress and spinners work in ASCII without animation; terminal-native animations supplement only when supported and are toggleable off.

## 4. Task composition and semantic prototypes

Brackets denote dynamic placeholders; boxes denote untitled panels; `█ Label █` denotes focused button and `░ Label ░` unfocused button.

| Task | Pattern and commitment | Return/context |
| --- | --- | --- |
| Choose task | L03; `Enter` opens destination without mutation | Preserve menu cursor |
| First install | Opens on plan review (L05), preceded by L07 conflicts if any; `Personalize` opens checklist (L04) and returns to review; `Install` runs L08 → L09 | Preserve prepared choices |
| Adjust install or models | L04/L06 → L08 → L09; single-step apply | Preserve unrelated settings and filters |
| Resolve drift / restore / uninstall | L07 or scoped review showing affected targets and real loss/recovery before commit | Keep unrelated content intact |
| Upgrade | L08 directly unless L07 conflict decision is newly required | Preserve managed choices and exclusions |
| Diagnostics | L06/L09 read-only inspection with optional `Repair` route when checks fail | Return to menu |

### Menu and multi-selection

```text
                                     > Configure installation
                                       Assign models
            [Canonical logo]           Check for drift
                                       Upgrade
                                       Uninstall
                                       Diagnostics
                                       Quit

                                       Change components or reapply Takt's files
```

Logo and menu sit centered as one unit (stacked when required by width). Only the focused option's muted description displays in a fixed slot below the menu so cursor movement never shifts layout.

### Review and nested edit

```text
  Takt AI                                           Review

  ┌──────────────────────────────────────────────────────┐
  │ Install into [target configuration path]             │
  │ for every project                                    │
  │                                                      │
  │ WHAT YOU GET                                         │
  │ [n] agents       1 orchestrator · [n] specialists    │
  │                  [n] on [provider/model]             │
  │                  [n] on OpenCode's default model     │
  │ [n] skills                                           │
  │ [n] MCP servers  [selected MCP list]                 │
  │ [n] integrations [selected integrations]             │
  │                                                      │
  │ WHAT CHANGES ON DISK                                 │
  │ [n] new files · [n] updated                          │
  │ [config file]    merged, your settings are kept      │
  │ Kept             [path (your version is kept)]       │
  └──────────────────────────────────────────────────────┘

               ░ Personalize ░  █ Install █
```

Review presents user-facing capability counts and disk-impact groups, omitting empty rows or zero counts. User-owned config files indicate merge preservation; Takt-owned files indicate update.

```text
  Takt AI                                           Agents

  ┌──────────────────────────────────────────────────────┐
  │   All agents            [shared model | different models]
  │                                                      │
  │   Orchestrator          [model name]                 │
  │   ───────────────────────────────────────            │
  │ > Analyst               [model name]                 │
  │   PM                  • [newly chosen model name]    │
  │   ───────────────────────────────────────            │
  │   Developer             Default                      │
  └──────────────────────────────────────────────────────┘

                   ░ Apply changes ░
```

Agents use catalog display roles grouped by stage, skipping separator lines on cursor movement. Unassigned rows show muted `Default`; `•` marks pending edits before `Apply changes` commits them together.

### Execution, conflict, and result

```text
  Takt AI                                       Installing

  ┌──────────────────────────────────────────────────────┐
  │ ✓ Checking OpenCode connection                       │
  │ ✓ Preparing managed files                            │
  │ ⠋ Applying installation files                        │
  │   ████████████████████░░░░░░░░░░  67%                │
  │   [current file]                                     │
  └──────────────────────────────────────────────────────┘

                       █ Cancel █
```

```text
  Takt AI                                   Existing files

  ┌──────────────────────────────────────────────────────┐
  │ [asset path]                                         │
  │ Source: [human summary]                              │
  │ Affects: [scope]                                     │
  │ [Known consequence / explicit uncertainty]           │
  │ ┃ > Keep my version                                  │
  │   Restore Takt version                               │
  └──────────────────────────────────────────────────────┘
```

For a shared JSON configuration, `Affects` names the agents, servers, or settings whose fields both sides changed; keeping retains only those fields and applies the rest.

```text
  Takt AI                                           Result

  ┌──────────────────────────────────────────────────────┐
  │ Success: Takt AI is installed in OpenCode.           │
  │ Warning: Some checks could not run, so those         │
  │ capabilities are unconfirmed, not failed.            │
  │                                                      │
  │ Capabilities                                         │
  │ ✓ Memory                                             │
  │ ✗ Code navigation, not working                       │
  │   [why]                                              │
  │ ? Skills, not checked                                │
  │   [why]                                              │
  └──────────────────────────────────────────────────────┘

       █ [Available next action] █  ░ Back to menu ░  ░ Quit ░
```

## 5. Component state contract

Non-applicable states are omitted rather than fabricated.

| Component/view | Required states and behavior | Not applicable |
| --- | --- | --- |
| Navigation list | Idle, focus, unavailable with reason, scroll position, empty destination guidance with exit | Persistent selection, hover |
| Single/multiple selector | Checked state distinct from focus, unavailable with reason, dirty draft, loading, empty, no filter results, load failure | Hover |
| Field/search | Label, value, focus, dirty, field-bound validation error, preserve text on error | Checked state, hover |
| Action | Idle, focus, activation feedback, pending, unavailable with reason, duplicate-activation guard | Checked state, hover |
| Review/conflict | Categorized changes, no-op state, unknown origin, uncertain vs incompatible outcomes, keep/discard guard | Percentage, decorative loading |
| Progress | Step list (done, current, pending), percentage only with real denominator, cancellation requested, stable stop/completion, non-animated fallback | Selection, hover |
| Result/diagnostic | Success, partial, failure, unconfirmed verification, supported recovery, no secrets in default output | Timed auto-dismissal |

## 6. Verification and release evidence

Tests record build, OS/architecture, terminal capability profile, dimensions, input sequence, and observed state across reproducible visual captures.

| Axis | Minimum evidence |
| --- | --- |
| Dimensions | `120×32`, `80×24`, `60×20`; resize during edit/execution; readable below-minimum notice with documented linear fallback and no accidental mutation |
| Layout | Single column below list-detail threshold; long paths/labels; scrolling reaches all risks, actions, and recovery items |
| Color | Dark theme true color, verified reduced-color fallback or monochrome, `NO_COLOR`, and ANSI-free redirected CLI output |
| Glyph/motion | ASCII fallback without Nerd Fonts; animation-free progress mode |
| Keyboard | Arrows, `Space`, `Enter`, `Tab`/`Shift+Tab`, `Esc`, `Ctrl+C`, `Ctrl+B`, shortcut letters inside text inputs, paste entry, dirty exits, and busy interruption races |
| Accessibility | Keyboard-only task completion, assistive linear-output exercise, and explicit record of any TUI-only risk steps |
| Environment | Required OS/architecture targets (`PR-SET-26`) in isolated environments |

### Acceptance criteria mapping

| Criterion | Required proof |
| --- | --- |
| Pattern match and task clarity | Pattern/task mapping and user walkthrough confirming clear object, state, and next action |
| Token, contrast, and no-color conformity | Palette check, real-render contrast verification, and monochrome state captures |
| Keyboard and assistive completion | Real-terminal keyboard/assistive runs across minimum sizes, long text, dirty exits, interrupt races, and paste |
| Confirmation and upgrade integrity | First-install, scoped apply, upgrade choice preservation, external drift uncertainty vs incompatibility, and injected failure recovery |
| Component state coverage | Fixtures covering applicable §5 states with justified N/A exclusions |
| Editorial honesty | Copy review for Takt naming, sentence case, restrained signature, honest capability claims, and non-blaming recovery |
