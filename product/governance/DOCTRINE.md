# Engineering Doctrine of Takt AI

## 1. Structural Norms

| ID | Norm |
| --- | --- |
| STR-1 | **Single definition.** Every fact, rule, and structure has one definitional home; all other sites reference it instead of restating it or adding a reconciliation layer. |
| STR-2 | **Fail fast by design.** Reject invalid states where they first become representable instead of tolerating and compensating for them downstream. |
| STR-3 | **Data contracts.** Producers emit data matching the declared contract shape, and consumers rely on that contract without re-validating or re-normalizing its guarantees. |
| STR-4 | **Validation at acquisition.** Validate and normalize external, user-supplied, or inferred data at the point it enters logic already under way. |
| STR-5 | **Present requirement only.** Build capability only for existing requirements. Justify abstraction by existing multiplicity, excluding single-implementation interfaces, single-product factories, and constant-value configuration. |
| STR-6 | **Reuse before creation.** Reuse or extend existing workspace code before creating an equivalent. |
| STR-11 | **Skill segmentation.** Each skill declares one responsibility: a *routing* skill selects another skill when choice requires one; a *flow* skill states normal procedure for its scope; an *exception* skill pairs with one flow skill, stays shorter than it, and handles actual deviations. |
| STR-12 | **Cross-reference direction.** A skill references only whole, more-specific skills downward (general doc to specific skill, or flow skill to its paired exception skill or capable route). Skills never cross-reference mutually or prescribe another role's internal steps. |
| STR-13 | **No orphan skill.** Every skill has at least one declared consumer agent or is declared common to all agents. |
| STR-14 | **Prohibition states its alternative.** Any instruction forbidding an action names the valid replacement action or how to choose one. |
| STR-15 | **Single authority for state.** Every runtime fact a decision depends on has one owner store, read directly when acting. Copies, caches, mirrors, or local projections never authorize, block, or admit work; remove competing writers or copies rather than synchronizing them. This norm admits no exception. |
| STR-16 | **Concurrency controlled by design.** Concurrent access to shared facts defines an explicit serialization point (lock, queue, or transaction) containing both the decision read and authorized action. Bound contention waits and fail with a retry call rather than proceeding unserialized. |

## 2. Limits

| ID | Limit |
| --- | --- |
| STR-7 | The doctrine governs structure, not taste. Naming, formatting, file layout, language idiom, and technology choices belong to the project's tooling and configuration. No agent extends this document by inference. |

## 3. Binding Surface

| ID | Requirement |
| --- | --- |
| STR-10 | Structural norms bind through Takt's canonical agent definitions, shipped skills, and deterministic harness behavior, and are never written into user repositories. Skill rules (`STR-11`..`STR-14`) bind Takt's shipped skills only. |

## 4. Resolution of doubts

When structural norms pull apart, the reading leaving less structure prevails unless it removes a guarantee required by a product requirement, `STR-15`, or `STR-16`.
