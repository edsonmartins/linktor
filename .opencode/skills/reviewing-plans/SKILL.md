---
name: reviewing-plans
description: Use when an implementation plan needs review before coding or after a revision, especially when its alignment with the originating spec or its assumptions about the codebase are in question.
---

# Reviewing Plans

Review how the author intends to implement the spec before coding starts. PR review evaluates how the change was actually implemented. Stay read-only: report findings without changing the plan, spec, or source.

## Review procedure

1. Read the implementation plan, its originating spec, and the project instructions for the target branch or worktree. If the plan, spec, or relevant source cannot be inspected, report the missing evidence as a blocker.
2. Trace each spec requirement, constraint, and acceptance criterion to plan tasks and objective verification. Trace each task back to a requirement or a necessary technical prerequisite.
3. Inspect the relevant source, callers, data contracts, tests, and dependency declarations. Confirm that files and symbols presented as existing actually exist, that APIs and installed libraries support the claimed operations, and that the proposed contracts match the real ones. Look for reusable code and unintended side effects. Ground material assumptions in source evidence; if a material claim cannot be confirmed, identify what evidence is needed.
4. Apply the criteria below to the proposed change. Use applicable project principles: KISS, YAGNI, DRY, SOLID, TDD (tests before implementation), separation of concerns, least privilege, fail fast, and backward compatibility. Apply each principle to a concrete decision in the plan.

## Criteria

| Area | Questions |
|---|---|
| Spec, scope, and traceability | Does the plan cover every requirement and acceptance criterion? Is every task justified? Are any unrequested features or changes included? |
| Architecture, feasibility, and reuse | Does the design fit the existing architecture? Can the current APIs and libraries support it? Is there a simpler, equally effective approach using existing components? |
| Completeness, consistency, and sequencing | Are steps or prerequisites missing? Do decisions contradict each other? Are dependencies ordered correctly, including tasks that must not run concurrently? |
| Compatibility and deployment | Are existing interfaces, contracts, and behaviors preserved? Where applicable, does the plan cover configuration, migration, compatibility during rollout, and rollback? |
| Security and data integrity | Where applicable, does it cover authentication, authorization, validation, and data isolation? Does it account for consistency, transactions, migrations, and potential data loss? |
| Concurrency and resilience | Does it address relevant races, atomicity, contention, failures, timeouts, retries, and recovery? |
| Performance and scalability | Are likely bottlenecks and resource waste addressed? Does the design meet expected demand without premature complexity? |
| Testability and observability | Do verification steps specify observable outcomes? Are logs, metrics, or traces planned where needed? |

## Verdict

Start with `APROVADO` if there are no blockers, or `REJEITADO` if there is a material gap, contradiction, or unverified premise. For each blocker, give the plan location or task, the relevant spec or source reference, the impact, and the required correction. For approval, briefly state what you checked. Label optional suggestions separately.

Example: `REJEITADO` — Task 2 calls `exportAll()`, but `src/export.ts:12` only exposes `exportForUser(userId)`, and the spec limits exports to the signed-in user's data. Use the existing user-scoped function and verify that another user's records are excluded.
