# Product Glossary

Shared definitions for Takt-specific terms used across the product corpus. This glossary creates no obligations.

## 1. Systems and Destinations

| Term | Definition |
| :--- | :--- |
| **meta harness** | Takt's layer of coordinated specialists and capabilities running over OpenCode v2 and user-chosen inference. |
| **base harness** | OpenCode v2, the runtime Takt extends with its agents and capabilities. |
| **platform** | The OpenCode v2 integration destination of the Takt application. |
| **target** | The concrete destination of an installation operation within an OpenCode v2 setup. |
| **scope** | The OpenCode v2 target together with the managed assets applicable to it. |
| **workspace** | The project directory tree under the active session's root, whether or not it is a Git repository. |
| **memory service** | The independent process that owns the memory store and serves memory operations over MCP to Takt and external clients. |

## 2. What Is Installed

| Term | Definition |
| :--- | :--- |
| **capability** | An installable unit with a user-facing purpose, such as a specialist or workflow. |
| **managed asset** | A concrete file or configuration entry that Takt installs and tracks within a scope. |
| **user-managed configuration** | OpenCode v2 configuration owned by the user outside Takt-managed assets. |
| **Takt default stack** | The complete curated capability selection offered by default setup. |
| **mandatory core** | The non-omittable subset of capabilities required by custom setup. |
| **hardware-conditional capability** | An optional capability that requires specific host hardware support. |

## 3. Installation State

| Term | Definition |
| :--- | :--- |
| **Takt-managed choice** | An explicit user configuration decision recorded by Takt, including model assignments and exclusions. |
| **Takt configuration** | The set of installation and behavior decisions managed by Takt. |
| **external modification** | A change to a managed asset made outside Takt's configuration mechanisms. |
| **canonical version** | The reference definition distributed by Takt for an identified release version. |
| **restore / sync** | Restoring canonical content in an explicit scope rather than undoing the previous operation. |
| **drift** | Factual divergence between an installed managed asset and its expected definition for the installed version and configuration. |
| **version drift** | A difference between the installed Takt version and the running binary version. |
| **drift correction** | Restoring affected managed assets to the expected definition for their installed version without upgrading. |
| **upgrade** | Adopting a newer version of installed capabilities. |
| **operation completion** | Whether all approved installation changes were applied. |
| **functional readiness** | Whether the resulting installation passes checks required to work as designed. |

## 4. Crew Execution

| Term | Definition |
| :--- | :--- |
| **specialist** | A crew agent with a canonical specialty. |
| **specialty** | The canonical expertise and admitted role classes of a specialist, distinct from a permission profile. |
| **instance** | A concrete agent created for one assignment with a single admitted role class and permission profile. |
| **role class** | An instance's assigned responsibility class, which fixes its non-VFS permissions and interaction class. |
| **Takt operation** | A deterministic mutation performed by Takt itself, such as installation, projection, or harness enforcement. |
| **memory nature** | The classification of a memory entry's assertion: proposal, formalized decision, verified observation, or hypothesis. |
| **entry ID** | The persistent identifier of a memory entry used to pass and retrieve artifacts and evidence. |
| **Global Tier / Workspace Tier** | The two memory partitions: Global holds cross-project preferences and playbooks; Workspace holds project invariants and domain knowledge. |
| **external client** | A user or automation connecting directly to the memory service over MCP outside the crew. |
| **session narrative** | The objective and final-state summary recorded when a session closes, paired with the chronology of entries committed since the previous close. |
| **maintenance cycle** | A bounded harness-controlled run: workspace GC or memory dreaming. |
| **collector** | The simplification instance participating in a GC cycle. |
| **structural doctrine** | The engineering standard in `DOCTRINE.md` governing how work is structured. |
| **mandate class** | A bounded category of cleanup work in a GC collector's mandate. |
| **workspace analyzer** | The static analysis layer over workspace code that produces GC findings, distinct from control-bus detectors. |
| **masked dead code** | Code outside public contracts whose only callers are tests. |
| **crew capability** | The sustained ability of the crew and harness to complete user work at stable problem rates. |
| **workspace entropy** | Structural degradation relative to codebase size that reduces crew capability. |
| **disturbance** | A workspace change observed by the estimator that is not attributed to crew work. |
| **base sensor** | The content-derived workspace sensor that operates without Git, VFS, or optional tools. |
| **workspace estimate** | The persisted, uncertainty-bearing estimate of workspace entropy and crew capability used by GC control. |
| **execution route** | The settled, in-flight, and planned work recorded in the execution DAG. |
| **change scan** | A fast check comparing workspace file metadata and changed files against the previous manifest. |
| **full verification** | A complete content hash over the workspace bounding what a change scan can miss. |
| **preflight** | The session-opening change scan and background full verification run concurrently with the first exchange. |
| **dreaming** | The memory consolidation lifecycle comprising Periodic Simple Mode, Deep Dream, and macro consolidation. |
| **Periodic Simple Mode** | The unattended, lossless background dreaming cycle. |
| **Deep Dream** | The interactive dreaming cycle that validates removals and conflict resolutions with the user. |
| **macro consolidation** | The dreaming cycle over closed sessions that derives Global Tier playbooks from Workspace Tier entries. |
| **dreaming operation** | A typed memory maintenance action proposed by the dreaming specialist, distinct from VFS consolidation. |
| **candidate set** | The reproducible set of groups, contradiction pairs, relinks, and signals prepared by the harness for dreaming judgment. |
| **action** | One tool execution recorded on the control bus, used as the work unit for control-plane budgets. |
| **problem rate** | The ratio of deterministic problem signals to recorded work units. |
| **abortion** | Ending a temporary holder's session layer without handoff, negotiation, or output artifact. |
| **acceptance entity** | The persisted identity of a story or slice acceptance scope to which attempts, evidence, and budgets bind. |
| **Action Journal** | The append-only record of VFS operations. |
| **claim** | The VFS record granting one agent instance exclusive write ownership of a file scope. |
| **consolidation** | The deterministic flush of released VFS staged changes onto the physical filesystem, distinct from committing. |
| **control bus** | The local, ordered event stream carrying normalized runtime events and result events. |
| **control plane** | The Takt layer that senses execution on the control bus, runs detectors, and applies control actions. |
| **contest** | The orchestrator's formal request to verify an identified harness terminal failure against preexisting invariants. |
| **convening agent** | The interface holder that proposes a switch to lend the chat interface to a specialist. |
| **DAG** | The directed acyclic graph of work units derived as a projection of the execution history. |
| **DAG projection** | The graph state computed deterministically from execution history, distinct from platform projection into OpenCode v2. |
| **envelope** | The four-field outcome a temporary holder returns to the convening agent on handoff. |
| **execution boundary** | The isolation perimeter around crew execution covering authorized workspace, scratch paths, network, and external effects. |
| **execution history** | The append-only record of observed execution events and unit states. |
| **goal card** | The fixed-structure summary placed by the harness at the end of each turn showing objective, slice, feature checklist, and remaining budgets. |
| **handoff** | The negotiated return of the chat interface and envelope from a temporary holder to the convening agent. |
| **harness** | The deterministic Takt layer around the crew covering admission, enforcement, execution history, and VFS. |
| **interface holder** | The agent at the top of the interlocutor stack holding user chat control. |
| **interlocutor** | An agent permitted to speak directly with the user. |
| **interlocutor stack** | The ordered stack of the convening agent and, when lent, the temporary holder above it. |
| **invariant** | An authoritative artifact or specification against which work is judged. |
| **Kev** | The optional local semantic sensor consulted by the control plane on policy alerts. |
| **business document** | A formal invariant, such as a PRD or brief, detailing user stories within its scope. |
| **participation mode** | Whether the user takes part in slice decisions (participative) or delegates them within crew authority (autonomous). |
| **planning lane** | A planning assignment that produces an invariant before implementation. |
| **slice control point** | The evaluation of an accepted vertical slice and selection of subsequent work. |
| **SMC** | Sliding-mode control applied by the control plane to the orchestrator over established result sensors. |
| **stagnation** | Recorded work yielding no new acceptance evidence and no feature-checklist progress. |
| **orchestrator** | The crew agent that dispatches work units, decides the DAG route, and keeps deliverables aligned to the goal. |
| **projection** | Delivering Takt's canonical agents and capabilities into OpenCode v2 using native mechanisms and extensions. |
| **result event** | A typed outcome record for a check, verification, or end-to-end run on the control bus. |
| **switch** | Lending the chat interface to a specialist by pushing it onto the interlocutor stack. |
| **temporary holder** | A specialist holding the lent chat interface until handoff, early close, failure, or abortion. |
| **verdict** | A verification instance's judgment on an identified revision against applicable invariants. |
| **VFS** | The virtual file system that stages file mutations, enforces write claims, and consolidates to disk. |
| **work unit** | A unit of delegated work dispatched under a contract and tracked in the execution history. |
| **admission policy** | The canonical policy data setting finite admission and recovery limits. |
| **canonical definition** | The single source from which Takt projects agents, permissions, skills, and policies. |
| **capture uncertainty** | The recorded state when the harness cannot establish whether execution occurred or ended. |
| **compaction** | Reducing an agent's active context while retaining its goal, invariants, and evidence references. |
| **direct work** | Work the orchestrator performs itself instead of delegating. |
| **effective termination** | Recorded confirmation that an execution has ended or can no longer act. |
| **escalation** | Carrying a user-owned decision to the user through the interface holder. |
| **execution specialist** | An instance of the execution role class: dev, fix, test author, or ordinary simplification. |
| **feature checklist** | The tracked list of objective features and their acceptance state. |
| **lent session** | The session in which a temporary holder holds the chat interface. |
| **permission profile** | The set of allowed, denied, and approval-gated actions assigned to a role class. |
| **root session** | The session in which an objective's execution history is rooted. |
| **skill** | A unit of procedural guidance loaded on demand by an agent. |
| **staged delta** | A file mutation held in VFS before physical consolidation. |
| **standard artifact** | The primary document a temporary holder's specialty produces during a lent session. |
| **unplanned delegation** | Dispatching a work unit not covered by a committed plan. |

## 5. Specialties and Routes

| Term | Definition |
| :--- | :--- |
| **PM** | Specialty defining product intent, value, scope, priorities, user stories, and business documents. |
| **product designer** | Specialty defining user and developer experiences. |
| **architect** | Specialty defining architecture, boundaries, data flow, and interface contracts, and resolving technical contradictions on request. |
| **analyst** | Specialty resolving technical uncertainty through codebase evidence and root-cause analysis. |
| **spec** | Specialty translating product intent into observable behavior and acceptance scenarios. |
| **TPM** | Specialty decomposing requirements into scoped, traceable work units with dependencies. |
| **QA lead** | Specialty authoring the workspace test policy, objective test plans, traceability matrix, and test completion report. |
| **test author** | Specialty writing Q2 acceptance and contract tests blind from specifications and frozen contracts. |
| **dev** | Specialty implementing requested changes and verifying them against contracts. |
| **fix** | Specialty repairing one localized defect or mechanical pattern with a regression check. |
| **simplification** | Specialty focused on cleanup, deduplication, and structural simplification in ordinary work or GC. |
| **verifier** | Specialty independently judging invariants, staged gates, and end-to-end slice acceptance. |
| **judge** | A verifier instance convened for independent adversarial review. |
| **mutation analyst** | Quality-assurance specialty checking whether acceptance tests kill targeted faults. |
| **explorer** | Quality-assurance specialty conducting chartered exploratory testing over the deliverable. |
| **quality analyst** | Quality-assurance specialty measuring named non-functional quality characteristics. |
| **dreaming specialist** | Specialty judging the candidate set to propose dreaming operations. |
| **SDD** | Specification-driven development delivering an objective one executable vertical slice at a time against invariants. |
| **route** | The workflow selected before a planning or implementation phase: bounded planning, bounded workflow, invariant planning, SDD workflow, or QA workflow. |
| **SDD workflow** | Route delivering an integrated objective slice by slice under SDD. |
| **invariant planning** | Route producing missing or invalid invariants needed for the next executable slice. |
| **bounded planning / bounded workflow** | Direct-work routes for planning without specialists or implementation without delegation. |

## 6. Quality and Testing

| Term | Definition |
| :--- | :--- |
| **blind test authorship** | Writing Q2 acceptance and contract tests from specifications, frozen contracts, and traceability rows without access to implementation code. |
| **environment requirements** | Non-trivial services, data, configuration, or platforms needed by a test plan beyond repository defaults. |
| **QA planned** | An objective whose acceptance uses the multi-quadrant QA workflow rather than standalone checks. |
| **QA workflow** | The state machine managing assessment, planning, blind test authorship, acceptance, critique, strengthening, closure, and reporting. |
| **quality assurance (role class)** | Role class of mutation analyst, explorer, and quality analyst, which inspect materialized outputs without modifying the project. |
| **organizational test strategy** | Takt's baseline testing standard across all workspaces. |
| **requirements traceability matrix (RTM)** | The structured link between requirements, test conditions, owning work units, and evidence. |
| **test completion report** | The QA lead's record of testing executed, deviations, exit evaluation, and residual risk, distinct from the orchestrator's completion report. |
| **test plan** | The per-objective selection of quadrants, levels, entry/exit criteria, must-not-fail risks, and Definition of Done. |
| **test policy** | A workspace's project-specific adaptation of the organizational test strategy and default Definition of Done. |
| **testing quadrant** | One of four test classes (Q1 to Q4) separated by business/technology orientation and team-support/critique purpose. |
