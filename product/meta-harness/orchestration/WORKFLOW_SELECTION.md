# Workflow selection

## 1. Decision tree

**PR-WFS-1.** At each planning or implementation boundary, the orchestrator selects the route using this tree and re-evaluates only when the goal, required inputs, or route-fit evidence changes.

| Step | Question | Outcome |
| --- | --- | --- |
| 1 | Did the user explicitly request direct work for this phase? | Planning without specialists selects **bounded planning**. Implementation without delegation selects **bounded workflow**. Otherwise go to step 2. |
| 2 | Are invariants needed for the next executable slice missing or invalid? | If yes, select **invariant planning**, then return to step 1 once invariants are delivered. Require formal user stories only when the expected result leaves open value or product questions rather than by request size alone: surgical technical orders need none, brief ambiguities ask the user directly first, and unresolved product scope runs invariant planning. When SDD follows invariant planning, specifications (plus test plan and traceability rows when QA is planned per `PRD_QA.md`) feed TPM as SDD's entry point. Otherwise go to step 3. |
| 3 | What work remains? | Independent bounded units delegate within `PR-HAR-19` using a compact plan for diagnosis, implementation, and verification. Integrated features run the **SDD workflow** once slice specs and acceptance criteria exist (otherwise select **invariant planning** to produce them); when QA is planned, development finishes through the **QA workflow**. Assessment, testing, or hardening uses the QA workflow when QA is planned, or the relevant QA specialist otherwise. When nothing remains, return the result. |

**PR-WFS-2.** Phase-specific direct-work orders do not spill into other phases. QA planning applies at the objective level (`PR-QA-4`), consulting the QA lead when unclear; focused reviews never activate full QA workflow. Committed checks remain intact (`PR-QA-13`), and findings alone never authorize repair or certification.

**PR-WFS-3.** Consumed invariants are referenced by resolved version rather than regenerated. Bounded routes are never chosen by convenience, cost avoidance, or missing specialists, and SDD and bounded routes never govern the same implementation together.

## 2. Return from an adopted route

**PR-WFS-4.** When an adopted route returns:

| Situation | Outcome |
| --- | --- |
| Route reports a misfit with evidence | Re-enter step 1 with updated constraints; never re-select the failed route under identical evidence. |
| Only previously misfit routes apply and remaining edit is trivial (one file, one concern, no contract change or specialty judgment) | Adopt the phase's bounded route for that single change. |
| Only previously misfit routes apply and work is bounded non-trivial units within unplanned limits | Delegate to required specialists (single planning specialties still go to their specialist). |
| Persistent uncertainty or no route fits | Resolve within delegated authority or escalate value decisions (`IR-18`). |
| Proceeding requires altering an explicit user order | Consult the user with evidence and alternatives. |
