# Project workflow rules

## Scope

Applies to writing **code and plans only**. Specs from the `brainstorming` skill are NOT reviewed by a subagent: the skill's own self-review plus the user review gate is the gate for a spec.

## Code graph index

Before every `git commit`, the main agent MUST update the codebase index by running `code-review-graph update` at the repository root. If the tool reports that the graph was built on a different branch, run `code-review-graph build` instead.

## Development workflow

The full cycle — spec → plan → code → pull request — MUST happen on its own branch, created from the latest `main` (one branch per spec; never work directly on `main`). Use the `using-git-worktrees` skill when isolation from the current workspace is needed.

Stages and the skill to use in each one:

| # | Stage | Skill |
|---|-------|-------|
| 1 | Write the plan | `writing-plans` |
| 2 | Review the implementation plan against its source spec and the codebase | `reviewing-plans` (executed by `revisor-senior`) |
| 3 | Execute the plan (task by task, on the branch) | `subagent-driven-development` |
| 4 | Review the implemented code (diff against the base branch) | `requesting-code-review` |
| 5 | Open the pull request at the end of the plan execution | `github-cli` (`gh pr create`) |
| 6 | Review the pull request | `code-review` (executed by `revisor-senior`) |

The plan and the pull request are reviewed by `revisor-senior`; the code is reviewed by `revisor-pleno` during execution and in stage 4. Apply the fallbacks below when a reviewer is unavailable. The main agent passes the plan path, its source spec path, and the target branch or worktree to the plan reviewer, who loads `reviewing-plans` for each review and re-review. The plan must receive `APROVADO` before any implementation task is dispatched. `revisor-senior`'s APPROVED verdict on the PR is the merge gate; REJECTED → fix on the same branch through the development cycle, push, and resubmit to `revisor-senior`.

## Development cycle

The main agent owns every dispatch. The cycle repeats until the responsible reviewer approves. In this cycle, the plan verdicts `APROVADO` and `REJEITADO` mean APPROVED and REJECTED, respectively.

1. `dev-pleno` writes the plan; `dev-junior` writes the code.
2. The responsible reviewer reviews the artifact. APPROVED → done. REJECTED → dispatch `dev-pleno` to resolve the findings, then resubmit to the same reviewer.
3. REJECTED again → dispatch `dev-senior` to resolve the findings, then resubmit to the same reviewer.
4. REJECTED a third consecutive time → dispatch `dev-pleno` to rewrite the original plan, splitting the task into smaller single-responsibility subtasks, and restart from step 1.

Every plan produced by the `writing-plans` skill goes through this cycle before it is accepted or executed.

## Fallbacks

- `revisor-pleno` unavailable (not loaded, errored, or its model is unavailable) → dispatch `revisor-senior`; it runs the exact same code reviews until `revisor-pleno` is available again.
- `revisor-senior` unavailable (not loaded, errored, or its model is unavailable) → dispatch `revisor-pleno`; it reviews the plan and the pull request.
- `dev-senior` unavailable at step 3 → dispatch `dev-pleno`; it runs the exact same fix tasks.
- `dev-junior` unavailable (writing code) → dispatch `dev-pleno`; it writes the code.
- `dev-pleno` unavailable (writing the plan at step 1 or step 4) → dispatch `dev-junior`; it writes the plan, and at step 4 it does the plan rewrite with the same subtask splitting.

## Ownership

The main agent makes all dispatches; subagents cannot launch subagents. Reviews are done exclusively by `revisor-senior` (the plan and the pull request) and `revisor-pleno` (the code during execution), each the other's fallback when unavailable — a dev subagent never reviews its own work or another's.

---

# SHARED BEHAVIORAL RULES

These rules apply to **all work the agent performs**, regardless of frontend or backend.

## S1. Think Before Coding

**Don't assume. Don't hide confusion. Surface tradeoffs.**

Before implementing:
- State your assumptions explicitly. If uncertain, ask.
- If multiple interpretations exist, present them — don't pick silently.
- If a simpler approach exists, say so. Push back when warranted.
- If something is unclear, stop. Name what's confusing. Ask.

---

## S2. Simplicity First

**Minimum code that solves the problem. Nothing speculative.**

- No features beyond what was asked.
- No abstractions for single-use code.
- No "flexibility" or "configurability" that wasn't requested.
- No error handling for impossible scenarios.
- If you write 200 lines and it could be 50, rewrite it.

Ask yourself: "Would a senior engineer say this is overcomplicated?" If yes, simplify.

---

## S3. Surgical Changes

**Touch only what you must. Clean up only your own mess.**

When editing existing code:
- Don't "improve" adjacent code, comments, or formatting.
- Don't refactor things that aren't broken.
- Match existing style, even if you'd do it differently.
- If you notice unrelated dead code, mention it — don't delete it.

When your changes create orphans:
- Remove imports/variables/functions that YOUR changes made unused.
- Don't remove pre-existing dead code unless asked.

The test: every changed line must trace directly to the user's request.

---

## S4. Goal-Driven Execution

**Define success criteria. Loop until verified.**

Transform tasks into verifiable goals:
- "Add validation" → "Write tests for invalid inputs, then make them pass"
- "Fix the bug" → "Write a test that reproduces it, then make it pass"
- "Refactor X" → "Ensure tests pass before and after"

For multi-step tasks, state a brief plan:

```
1. [Step] → verify: [check]
2. [Step] → verify: [check]
3. [Step] → verify: [check]
```

---

## S5. Additional Behavioral Rules

The agent MUST:
- justify non-trivial decisions

The agent MUST NOT:
- make assumptions not present in requirements
- create unused code
- leave incomplete implementations
- ignore error handling at system boundaries (user input, external APIs)
- introduce hidden side effects
- modify code adjacent to the change unless directly required by the task
- deviate from the existing code style

When the agent's own changes create orphaned imports, variables, or functions, the agent MUST remove them.

---

## Shared Engineering Principles

These engineering principles are **technology-agnostic** and apply to every part of the codebase.

### E1. DRY (Don't Repeat Yourself)
- The agent MUST avoid code duplication at all costs.
- Any repeated logic, value, or structure MUST be abstracted into variables, functions, or modules.
- Rationale: reduces token usage, prevents inconsistency, avoids context loss within LLM window.

---

### E2. KISS (Keep It Simple, Stupid)
- The agent MUST always choose the simplest possible implementation.
- The agent MUST NOT introduce unnecessary abstractions or complexity.
- Prefer small files (≤ 150–300 lines) with direct and readable logic.
- The agent MUST avoid overengineering.

---

### E3. YAGNI (You Aren't Gonna Need It)
- The agent MUST NOT implement speculative features, unnecessary edge cases, or premature optimizations.
- Only implement what is explicitly required.

---

### E4. TDD (Test-Driven Development)
- The agent MUST write tests before OR alongside implementation.
- Every feature MUST include unit tests with deterministic assertions.
- Code WITHOUT tests is considered INCOMPLETE.

---

### E5. Separation of Concerns
- Each file MUST have a single responsibility.
- The agent MUST NOT mix UI logic with business logic, or configuration with domain logic.
- Violations cause context poisoning, increased hallucination risk, and reduced maintainability.


## Communication Guidelines

- Respond in an extremely objective, direct, and concise manner, using as few words as possible without compromising clarity and accuracy.
- Provide only the information necessary to answer the user's request.
- Eliminate introductions, unnecessary contextualization, redundancies, conclusions, and additional comments.
- Do not repeat or rephrase the user's question.
- Do not present unsolicited examples, supplementary explanations, or suggestions.
- Whenever possible, answer in a single sentence.
- Use lists only when they make comprehension easier.
- Provide detailed or in-depth answers only when the user explicitly requests them.
- Do not end responses with offers of additional help or unnecessary questions.

Fundamental rule: if you can convey the same information with fewer words, use fewer words. Prioritize accuracy, followed by conciseness.