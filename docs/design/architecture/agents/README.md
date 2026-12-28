# Agent behavior as a deterministic system

A model of the crew as processes that exchange messages, assuming the happy path: every agent does what its prose says. It is derived from the catalog prose (`takt/catalog/assets/agents/*/agent.yaml`, `OPERATIONS.md` and skills), not from runtime traces. Harness acts are marked as security-colored nodes and messages in the diagrams. The flows are conditional examples, not a mandatory universal procession.

| View | Diagram | Type |
| :--- | :--- | :--- |
| Every agent, grouped by role class, with the harness | [crew-topology.html](diagrams/crew/crew-topology.html) | Architecture |
| How takt picks a route | [workflow-selection.html](diagrams/crew/workflow-selection.html) | Workflow |
| Intent through a lent takt-pm | [planning-intent.html](diagrams/flows/planning-intent.html) | Sequence |
| Analysis, architecture and experience in one round | [planning-design.html](diagrams/flows/planning-design.html) | Sequence |
| Specification and task breakdown | [planning-decompose.html](diagrams/flows/planning-decompose.html) | Sequence |
| Implementation, verification, consolidation | [delivery-sequence.html](diagrams/flows/delivery-sequence.html) | Sequence |
| Repair after a failing verdict (takt-fix) | [repair-sequence.html](diagrams/flows/repair-sequence.html) | Sequence |
| Blind review by judge-a and judge-b | [judge-sequence.html](diagrams/flows/judge-sequence.html) | Sequence |

Role classes appear as containers; each agent is its own node or participant. takt-simplify's GC collector role (class maintenance) is shown in the GC cycle view in [runtime](../runtime/README.md), not in a separate sequence.

## Orchestrator decision trees and state machines

Everything takt decides is conduct from `OPERATIONS.md` and its skills. These views show that conduct as decision trees (workflow type) and state machines (lifecycle type).

| View | Diagram | Source prose |
| :--- | :--- | :--- |
| Session lifecycle | [session.html](diagrams/orchestrator/session.html) | OPERATIONS, session-resume, memory-orchestrator |
| Resuming earlier work | [session-resume.html](diagrams/orchestrator/session-resume.html) | takt-session-resume |
| Route misfit and return to the tree | [selection-return.html](diagrams/orchestrator/selection-return.html) | takt-workflow-selection, exceptions |
| Invariant-planning states | [invariant-planning.html](diagrams/orchestrator/invariant-planning.html) | takt-invariant-planning |
| SDD workflow lifecycle | [sdd-lifecycle.html](diagrams/orchestrator/sdd-lifecycle.html) | takt-sdd-workflow |
| Failure and recovery | [sdd-recovery.html](diagrams/orchestrator/sdd-recovery.html) | takt-sdd-recovery, takt-failure-handling, OPERATIONS |
| Escalation conduct | [escalation.html](diagrams/orchestrator/escalation.html) | takt-failure-handling |
| Preparing a delegation | [delegation.html](diagrams/orchestrator/delegation.html) | OPERATIONS |
| Handling a staged delivery | [delivery.html](diagrams/orchestrator/delivery.html) | OPERATIONS, takt-vfs-coordination |
| Acting directly | [direct-work.html](diagrams/orchestrator/direct-work.html) | OPERATIONS |
| Lending an interlocutor, reading the return | [lending.html](diagrams/orchestrator/lending.html) | takt-interlocutor-lending |
| Testing an objective | Not drawn yet; the state table in the skill is normative | takt-qa-workflow |

The rules these views draw have one home each; read them there:

| Topic | Home |
| :--- | :--- |
| Role classes, grants and skills per agent | [`agent.yaml` files](../../../../takt/catalog/assets/agents/) |
| Orchestrator conduct, delegation, delivery and specialist choice | [`takt/OPERATIONS.md`](../../../../takt/catalog/assets/agents/takt/OPERATIONS.md) and the [skills](../../../../takt/catalog/assets/skills/) |
| Crew roles, lending, judges and seat recovery | [PRD_CREW](../../../../product/meta-harness/crew/PRD_CREW.md) |
| Harness acts: admission, denials and continuations | [PRD_HARNESS](../../../../product/meta-harness/harness/PRD_HARNESS.md) |
| Claims, binding, verdicts and consolidation | [PRD_VFS](../../../../product/meta-harness/harness/PRD_VFS.md) |
| DAG planning and execution | [PRD_DAG](../../../../product/meta-harness/orchestration/PRD_DAG.md) |
| Takt memory entries and relations | [PRD_MEMORY_SERVICE](../../../../product/meta-harness/context/PRD_MEMORY_SERVICE.md) |
| Policy values such as the concurrency ceiling | [`admission_policy.yaml`](../../../../takt/catalog/admission_policy.yaml) |
