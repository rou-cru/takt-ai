# Takt AI: Brand Identity and Design Foundations

## 1. Product identity

Takt AI's identity is precise, sober, and consistent across surfaces. Claims describe observable capability without promising identical model results or unverified guarantees.

## 2. Character and operating principles

**Personality: calm competence.** Professional, accessible, and plainspoken.

| ID | Principle | Design consequence | How to recognize a deviation |
|---|---|---|---|
| B01 | Precision without friction | Every action identifies its object, scope, and result. | Vague labels or steps with no real decision. |
| B02 | Power without clipping | The common path is streamlined while specific adjustments remain available. | A simple mode that blocks capabilities. |
| B03 | Consistency without forced uniformity | Concepts keep their name and behavior across surfaces. | Switching surfaces forces relearning shared concepts. |
| B04 | Control without micromanagement | Automate known defaults and ask only on new uncertainty. | Repeated confirmations or silent impactful edits. |
| B05 | Present identity, clear operation | Keep the logo and visual character while prioritizing the task. | Anonymous screens or branding that obstructs actions. |
| B06 | Recovery without reproach | Explain current state and next steps before attributing causes. | Blaming copy or dead ends. |
| B07 | Durable intention | Explicit user decisions persist across upgrades. | Reinstalling excluded items on upgrade. |
| B08 | Functional honesty | Distinguish viable, uncertain, and unfeasible states. | Presenting an unavailable configuration as valid. |

Visual simplification never justifies hiding necessary state, reducing contrast, or omitting labels.

## 3. Verbal identity

### 3.1 Name, descriptor, and messages

- Formal name: **Takt AI** (short form: **Takt** once context is established). Avoid variants like `TAKT`, `Takt.ai`, or `TaktAI` in prose; code identifiers keep their exact spelling.
- Technical descriptor: **Meta harness for agent teams**.
- First-contact explanation: "Takt coordinates specialized agents and working capabilities on top of OpenCode v2 and the models you choose."
- Operational views omit decorative slogans or greetings; every displayed string contributes task-relevant information.

### 3.2 Voice and tone

The voice is direct, considerate, and calm. Tone adapts to context:

| Context | Tone | Example |
|---|---|---|
| Presentation | Clear and concrete | "A team of agents on top of the tools you choose." |
| Configuration | Brief and decision-oriented | "We will use these models. You can change any of them." |
| Warning | Concrete and proportional | "This file has external changes. Keeping them may affect compatibility." |
| Error | Calm and resolutive | "The change could not be applied. Check the connection and try again." |
| Recovery | Neutral and useful | "You can keep your version or restore Takt's." |
| Success | Sober and verifiable | "Configuration applied. It will be used in your next session." |

Messages match what the system verifies; partial or unknown states are reported explicitly.

### 3.3 Microcopy rules

1. Use concrete verb-object labels ("Apply changes", "Restore agent"); avoid vague labels like "OK" or "Process" when consequences differ.
2. Reserve "Continue" for advancing without applying edits, "Save" for persisting drafts, and "Apply" for making configuration effective.
3. Use sentence case without sustained capitals, routine exclamations, emojis, or celebratory copy.
4. Keep one primary sentence per message with extensive diagnostics in a secondary layer, never hiding affected objects, risks, or recovery options.
5. Format errors as: **what happened, what changed or did not change, what you can do**.
6. Never blame the user or hype features as "smart" or "magical".

### 3.4 Vocabulary and localization

Each surface declares its supported locales and avoids mixing languages within a view except for proper names, code, and untranslatable technical terms.

## 4. Signature and recognition

The canonical logo asset is preserved and never replaced by source artwork or running text on the entry view. Compact or monochrome variants preserve recognition.

- **Entry view:** the canonical logo is prominent beside or above actions depending on available width.
- **Operational views:** logos are omitted from individual panels, dialogs, and notices; continuity relies on layout structure, headers showing the `Takt AI` wordmark, and shared chromatic tokens.

## 5. Chromatic system

### 5.1 Foundation

The palette defines a **petrol-blue brand family** (`P`), a **mineral neutral family** (`N`), and functional families for success (`G`), warning (`A`), and error (`R`). Information uses petrol rather than a sixth family. Levels 50 to 950 strictly decrease in relative luminance. Components consume semantic tokens rather than raw hex values.

### 5.2 Complete primitive palette

| Level | Mineral `N` | Petrol `P` | Success `G` | Warning `A` | Error `R` |
|---|---|---|---|---|---|
| 50 | `#F5F7F7` | `#EFF8F9` | `#ECFDF5` | `#FFFBEB` | `#FEF2F2` |
| 100 | `#E8EDED` | `#D9EEF0` | `#D1FAE5` | `#FEF3C7` | `#FEE2E2` |
| 200 | `#D2DCDD` | `#B3DDE1` | `#A7F3D0` | `#FDE68A` | `#FECACA` |
| 300 | `#ADBDC0` | `#80C3CB` | `#6EE7B7` | `#FCD34D` | `#FCA5A5` |
| 400 | `#82979C` | `#4BA3B0` | `#34D399` | `#FBBF24` | `#F87171` |
| 500 | `#61777E` | `#2E8394` | `#10B981` | `#F59E0B` | `#EF4444` |
| 600 | `#485C63` | `#226A7D` | `#059669` | `#D97706` | `#DC2626` |
| 700 | `#35464D` | `#205566` | `#047857` | `#B45309` | `#B91C1C` |
| 800 | `#25343A` | `#204653` | `#065F46` | `#92400E` | `#991B1B` |
| 900 | `#18262C` | `#1E3B46` | `#064E3B` | `#78350F` | `#7F1D1D` |
| 950 | `#101B20` | `#102630` | `#022C22` | `#451A03` | `#450A0A` |

Auxiliaries: `white = #FFFFFF`, `black = #000000` (monochrome or accessibility fallback). The TUI dark canvas `#0D0D0D` is the sole terminal-specific background value.

### 5.3 Semantic tokens: light and dark themes

`N900` means Mineral level 900. Semantic names form the stable contract.

| Token | Light | Dark |
|---|---|---|
| `bg.canvas` | `N50` | `N950` |
| `bg.surface` | `white` | `N900` |
| `bg.raised` | `white` | `N800` |
| `bg.sunken` | `N100` | `N950` |
| `bg.hover` | `N100` | `N800` |
| `text.primary` | `N900` | `N50` |
| `text.secondary` | `N700` | `N200` |
| `text.muted` | `N600` | `N300` |
| `border.subtle` | `N200` | `N700` |
| `border.control` | `N500` | `N400` |
| `brand.ink` | `P700` | `P300` |
| `link.default` | `P700` | `P300` |
| `link.hover` | `P800` | `P200` |
| `focus.ring` | `P600` | `P300` |
| `action.primary.bg` | `P700` | `P300` |
| `action.primary.hover` | `P600` | `P200` |
| `action.primary.pressed` | `P800` | `P400` |
| `action.primary.fg` | `white` | `P950` |
| `selection.bg` | `P100` | `P900` |
| `selection.fg` | `P900` | `P100` |
| `selection.border` | `P600` | `P300` |
| `disabled.bg` | `N100` | `N800` |
| `disabled.fg` | `N600` | `N300` |
| `info.bg` | `P50` | `P950` |
| `info.fg` | `P700` | `P300` |
| `success.bg` | `G50` | `G950` |
| `success.fg` | `G800` | `G300` |
| `warning.bg` | `A50` | `A950` |
| `warning.fg` | `A800` | `A300` |
| `danger.bg` | `R50` | `R950` |
| `danger.fg` | `R700` | `R300` |
| `action.danger.bg` | `R700` | `R300` |
| `action.danger.hover` | `R600` | `R200` |
| `action.danger.pressed` | `R800` | `R400` |
| `action.danger.fg` | `white` | `R950` |

Application rules:
- `border.subtle` separates already grouped content; `border.control` marks control boundaries.
- `text.muted` stays legible without reduced opacity; semantic backgrounds pair strictly with their matching `*.fg`.
- Focus, selection, and hover remain distinct states: focus marks keyboard target, selection persists with a marker, and hover is transient.
- Disabled actions provide an accessible reason rather than relying on faint styling alone.
- In dark TUI views, the wordmark signature uses `P400` (`6.63:1` on `#0D0D0D`) rather than `P300`, leaving `P300` distinct for `focus.ring` and its other dark semantic roles.

### 5.4 Contrast and degradation

- Informative text meets at least `4.5:1` sRGB contrast across all semantic backgrounds.
- Control boundaries and focus indicators meet at least `3:1` contrast against adjacent backgrounds.
- Color never replaces textual labels, shapes, or markers. Surfaces remain operable in monochrome and respect environment color limits without assuming terminal ANSI palettes match sRGB hex values.

## 6. Layout grammar and shared interaction

### 6.1 Universal hierarchy

Every operating view follows this reading order across visual, keyboard, and assistive navigation:

1. **Context:** title, target object, and scope.
2. **State or decision:** current state, conflict, or main content.
3. **Actions:** pertinent actions with at most one primary intent per region, or neutral options when equal in rank.
4. **Details:** explanations, history, or diagnostics on demand.

### 6.2 Pattern selection

| ID / situation | Base pattern | Leads with | Deferred | Avoid |
|---|---|---|---|---|
| L03 · Choose destination | Navigation list | Task name and scope | Distinguishing description | Cards or dashboards |
| L04 · Configure an object | Grouped form | Current values and fields | Secondary settings | Wizard for independent edits |
| L05 · Prepare a dependent set | Staged flow | Current decision and progress | Editable summary | Decisionless "next" steps |
| L06 · Compare or reassign items | Table or structured list | Identity and comparable column | Item detail | Cards blocking comparison |
| L07 · Resolve a conflict | Focused comparison | Difference and viable choices | Full diff | Dumping whole files first |
| L08 · Execute an operation | Focused state | Active phase and real progress | Expandable logs | Invented percentages |
| L09 · Recover from a problem | Result and exit | Outcome, state, and next step | Technical diagnostics | Blaming copy or dead ends |

### 6.3 Interaction and trust contract

- Functional confirmation models follow **prepare, review when needed, apply, report result, recover**. Confirmations reflect real uncertainty or new consequences, never habit.
- Functional lifecycle rules for scope, risk acceptance, cancellation, backup, restore, and upgrade are defined by [PRD_INSTALLATION.md](app/installation/PRD_INSTALLATION.md) and [PRD_SETUP.md](app/PRD_SETUP.md).
- Back returns one level, cancel abandons the active operation, and exit leaves the application; these verbs are never conflated.
- Menus navigate, selectors change values, and buttons execute actions. Shortcuts accelerate visible actions without hiding capabilities.

## 7. Reusable component contracts

Surfaces map these contracts to native controls and omit non-applicable states rather than fabricating them:

| Component | Mandatory behavior |
|---|---|
| View header | Concrete title, scope when ambiguous, and optional non-redundant description. |
| Navigation list | Recognizable destination, focus distinct from active state, stable order. |
| Field | Persistent label, value, relevant help, and field-linked error. |
| Single selector | Unambiguous current value; moving focus never confirms or applies. |
| Multiple selection | Independent option states distinct from focus. |
| Primary action | Verb and object; one primary intent per region; immediate feedback. |
| Destructive action | Visible scope and consequence before commitment; no automatic double confirmation. |
| Notice | Named state, consequence, and action if required. |
| Change summary | Categorized additions, modifications, kept items, and removals; omits empty categories. |
| Comparison / diff | Identifies origin and versions; summarizes before raw detail without relying solely on color. |
| Progress | Active operation and phase; percentage only with a real denominator. |
| Result | Success, partial, or failure with real scope and next step. |

Every data view covers initial loading, content, empty state with guidance, no-filter-results, failure, and partial results where applicable.

## 8. Perceptual resilience and accessibility

- Every operation is completable by keyboard with visible focus, logical order, and no traps.
- States remain distinguishable without color; crucial information never relies on timers or hover.
- Terminal surfaces require testing with real terminal environments and linear-output alternatives rather than inferring conformity from web contrast checks.
- Long identifiers and paths wrap or expose full values without hiding decisive differences; secrets are excluded from default summaries and logs.

## 9. Governance and acceptance verification

Surface profiles reference this document's tokens and patterns rather than duplicating them, and record any platform limitation as an explicit gap with mitigation rather than silently altering shared semantics.

| ID | Verifiable criterion | Minimum evidence |
|---|---|---|
| V01 | The surface declares its task and maps to an `Lxx` pattern. | Surface specification and main walkthrough. |
| V02 | Users identify object, state, and next action without external explanation. | Target-user task walkthrough recording doubts and detours. |
| V03 | No local colors or tokens conflict with the shared palette. | Token and style review. |
| V04 | Text, controls, and focus meet contrast requirements in all states. | Theme contrast tests (`takt/tui/theme/theme_test.go`) and rendered contrast verification. |
| V05 | Focus, selection, error, and progress read clearly without color. | Monochrome captures and colorless walkthrough. |
| V06 | All flows complete with primary keyboard input and assistive linear routes. | Keyboard and assistive evaluation. |
| V07 | Decisive content remains legible at minimum sizes and with long strings. | Minimum-dimension and long-text captures. |
| V13 | Components handle applicable empty, loading, error, and disabled states. | State fixtures and visual checks. |
| V14 | Signature, voice, and product claims avoid exaggeration. | Editorial review against scope. |
| V15 | Home displays the canonical logo cleanly; operational views avoid logo repetition. | Size and monochrome captures. |
| V16 | Takt AI remains recognizable as distinct from the base harness. | Entry and operation recognition check. |
| V17 | Brand presence hides no actions, impedes no reading, and adds no artificial waits. | Functional walkthrough and editorial review. |

Functional installation criteria (`PR-INS-*`, `PR-SET-*`) are evidenced under [PRD_INSTALLATION.md](app/installation/PRD_INSTALLATION.md) and [PRD_SETUP.md](app/PRD_SETUP.md).
