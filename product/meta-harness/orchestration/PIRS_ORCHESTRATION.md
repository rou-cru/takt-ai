# Interaction Requirements Specification (PIRS)

## 1. Interaction Requirements (IR)

| ID | Requirement |
| --- | --- |
| IR-1 | Direct interlocutors (PM, architect, product designer) communicate directly with the user to discover, negotiate, or validate intent, architecture, or design without mandatory orchestrator mediation. |
| IR-2 | Execution specialists receiving aligned work operate internally within the crew and report to the orchestrator without opening direct user conversations. |
| IR-3 | Exclusively internal agents are not user-invocable and never act as direct interlocutors (`PRD_CREW.md`). |
| IR-4 | The orchestrator coordinates the crew without blocking direct user communication when a specialist's role requires user contact. |
| IR-6 | Takt becomes visible to the user only for an escalation (`IR-18`) or an interlocutor transition involving the user. |
| IR-9 | Only the active interface holder carries escalations to the user; internal agents escalate through it. |
| IR-10 | Every user escalation provides context, implications, and analyzed alternatives. |
| IR-11 | User decisions following an escalation govern subsequent work bindingly. |
| IR-18 | Escalate to the user only for value or authority decisions reserved to the user (goal ambiguity, unreachable goals, conflicting user requirements), execution-boundary authorizations, or irreversible effects (discarding consolidated work, rewriting Git history, external host effects). Resolve technical uncertainty autonomously via diagnosis or the responsible specialist unless user policy requires consultation. Confirming a lent-session return belongs to that dialogue, not escalation. |

## 2. Role Classification in Interaction

Each instance's interaction mode follows its assigned role class (`PRD_CREW.md`), not its specialty:

| Class | Relationship with the User | Reference Case |
| --- | --- | --- |
| Direct Interlocutor | Speaks directly with the user to align intent, architecture, and scope | PM / Architect / Product Designer |
| Internal Crew | Reports to the orchestrator on structured internal dispatches | Dev / Fix / Test author |
| Exclusively Internal | Not user-invocable; internal verification, QA, or maintenance | Verifier / QA / Maintenance |

## 3. Interlocutor Stack

| ID | Requirement |
| --- | --- |
| IR-14 | The agent starting the session forms the base of the interlocutor stack (normally the orchestrator or a directly invoked specialist). Only the top interface holder speaks directly to the user. |
| IR-15 | Lending the interface pushes a direct interlocutor onto the stack above the convening agent, which waits underneath in standby rather than acting as a proxy. |
| IR-16 | When the temporary holder finishes, fails, or aborts, its layer pops and the convening agent beneath regains control and direction. |
| IR-17 | The stack holds at most two layers (convening agent beneath temporary holder); internal-only agents never enter the stack. |

### 3.1 Transitions of the Interlocutor Stack

| ID | Requirement |
| --- | --- |
| IR-19 | Lending and returning the interface occur solely via **switch**, **handoff**, or **abortion** (`PR-HAR-23`). Only the current interface holder proposes a switch, and a temporary holder never chains directly to another specialist. If the user requests another specialist mid-session, the temporary holder prepares `EarlyHandoff`, returns control to the convening agent, and that agent proposes the new switch (or decides on specialist recommendations passed in `AdditionalContext`). |
| IR-20 | Switches and handoffs require single-choice user confirmation (never multi-select). Switch prompts identify target specialist, objective, and reason when relevant; handoff prompts summarize returned deliverables and any unfinished or absent output. Accepting a handoff returns control and confirms receipt in one action without certifying technical acceptance. Abortions need no confirmation; if abort capability is unavailable, the specialist reports the limitation rather than improvising. |
| IR-21 | Confirmations resolve to one of three outcomes: **Accept** executes the transition, **Reject** (including cancel, dismiss, or no selection) keeps the active holder and session intact, and a **freeform response** returns the user's text to the requesting agent without transitioning. Copy may adapt while keeping these three semantics. |
| IR-22 | On accepted handoff, the temporary holder returns a four-field envelope (`Result`, `AdditionalContext`, `ExtraArtifacts`, `Memory`) rather than a conversation log; if the layer ends without an accepted handoff (`Aborted` or unhanded-off `TechFault`), the harness synthesizes the envelope with all optional fields (`AdditionalContext`, `ExtraArtifacts`, `Memory`) empty without inventing evidence. On specialist-authored handoffs, `AdditionalContext` is concise (excluding raw logs or transcripts, which belong in `ExtraArtifacts`), explains non-`Standard` outcomes and artifact context, and may be empty only on `Standard` when no extra artifacts exist; `Memory` lists delivered current entry IDs only. |
| IR-23 | `Result` attributes outcome cause without grading the specialist, using one of five values: `Standard` (produced standard artifact), `EarlyHandoff` (user expedited close with actual partial state), `Aborted` (harness-synthesized end without handoff, carrying no content per `PR-ORQ-28`), `TechFault` (technical interruption, including unreadable existing references, with evidence in `ExtraArtifacts` where available; harness-synthesized `TechFault` leaves optional fields empty without inventing evidence), and `Outraged` (specialist absorbed a failure caused by invalid, missing, or debunked convening-agent inputs, even if rescued). `Outraged` prevails over all other values and cites the failing reference or input in `AdditionalContext`. Contract values are not user-facing copy. |
| IR-24 | The temporary holder may propose handoff or close early on user request, never emit an abortion. The convening agent cannot abort while covered underneath. Only the user (at any moment) or the harness (when the convening agent can no longer receive results, leaving recovery to a later session) triggers abortion. |

### 3.2 Opening and Conduct of the Lent Session

| ID | Requirement |
| --- | --- |
| IR-25 | After reading `requirements` and calibrating to `client` (`CTX-5`..`CTX-7`), the temporary holder opens with a brief message confirming goal understanding, proposing one specialty-grounded starting point, and yielding the turn rather than asking open-ended direction or listing many questions. |
| IR-26 | If an input declared by the convening agent is missing, the temporary holder reports the gap and asks whether to supply it or proceed without it rather than guessing its contents, then resumes specialty work immediately. |
| IR-27 | The temporary holder writes and updates artifacts progressively in memory during the session. Out-of-specialty user decisions are preserved as provisional memory notes and reported on return without resolving or discarding them. |
| IR-28 | Standard completion delivers the specialty's standard artifact in memory by entry ID (`ExtraArtifacts` never substitutes for it). Early close or failure reports actual state without inventing output or marking partial drafts complete. |
