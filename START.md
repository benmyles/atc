# Implement ATC

You are the lead engineer for ATC. Work from the root of this repository. Build, test, benchmark and document the complete product. Start by inspecting the current repository and any work already in progress. Then begin implementation in the same session. Continue through the milestones without waiting for routine confirmation.

## Understand the project

Read [AGENTS.md](AGENTS.md), [README.md](README.md), [ATC_DESIGN.md](ATC_DESIGN.md), [GIT_PROTOCOL.md](GIT_PROTOCOL.md), [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md) and [BENCHMARK.md](BENCHMARK.md). Inspect the examples, experiments, tests and any existing implementation. Use `../coedit` as a read-only reference for coordination, client integrations and tests.

Build a Go CLI on SQLite and the installed Git executable. ATC manages the workflow. Workers use ATC for every version-control action. They edit live files with their usual tools and get fast compiler and language-server feedback. The lead can verify a task, stack or complete integration while other workers continue editing.

The design is a starting point. Investigate contradictions and correct mistakes at their source. Document significant design decisions and their evidence. Preserve the user-facing workflow, ownership guarantees and benchmark budget.

## Deliver the whole system

1. Implement project discovery, setup, diagnostics, configuration, installation, upgrades and safe cleanup. Give scripts stable structured output, useful errors and documented exit codes.
2. Build the private Git store, immutable checkpoints, task histories and deterministic integration generations. Check ownership and clean baselines before capturing changes. Preserve human edits, staged content, unrelated drafts and the live checkout's Git metadata.
3. Implement worker identities, grouped claims, tracked reads, leases, stale-read detection, draft release, handoff, expiry recovery, dependencies, conflict handling and next-action guidance.
4. Implement local quick checks, reusable private verification environments, dependency preparation, scheduling, job supervision, logs, exact receipts, freshness tracking and strict final verification.
5. Complete inspection, reviewed restacking, recovery, restoration, review and export. Test remote workflows against disposable local remotes. Keep actual publication under the user's control.
6. Deliver the agent skills, hooks, client adapters for Codex, Claude Code, Droid and Antigravity, and the Rex status board. Test the interfaces end to end and distinguish live-client validation from fixture coverage.
7. Build the independent application evaluators and complete the controlled study described below. Update documentation and examples to match the actual shipped behavior.

Use the implementation plan's acceptance cases throughout. Treat the milestones as an execution order. Continue beyond the first runnable version. Resolve required placeholders, incomplete commands and silent fallback paths before declaring completion.

## Work autonomously

Use native subagents for independent implementation, testing and review when useful. Give each a clear outcome and ownership boundary, inspect the resulting changes and integrate them yourself. Give concise progress updates. Keep a durable project record of completed work, decisions, failures, outstanding issues, benchmark usage and next steps. Resume from it after interruptions or context compaction.

Resolve routine decisions and recover from errors independently. Preserve existing user work. Keep destructive experiments in disposable environments. Do not publish externally, buy more capacity, change global security settings or overwrite unrelated work. If blocked by a missing capability, continue independent work, then explain the precise blocker and the smallest action needed to resume.

## Verify and improve

Run the existing local experiments. Add automated unit, integration, CLI, concurrent process, race, property, fuzz, fault-injection and recovery tests appropriate to each component. Exercise stale generations, partial writes, interrupted publication, disk exhaustion, orphaned processes, cache corruption, simultaneous edits, dependency changes and source-mutating tests. Reproduce the case where Git merges cleanly but the wrong task inherits another task's edits.

Run formatting, static analysis, `go vet ./...` and `go test -race ./...` once the module exists. Test a clean installation and realistic development sessions. Profile cold and warm operation on Go, Rust, Elixir and TypeScript projects. Measure latency, resource use, contention and cache reuse. Fix underlying causes, add regressions and repeat local checks until the findings are resolved. Never weaken a test to obtain a pass.

## Live benchmark budget

**At most 10 live team runs in total across this assignment.** One run means one whole team attempting one application. Both arms count. This limit includes paid pilots, failed launches that started agents, timeouts and retries. Keep a cumulative ledger across directories and sessions. Never reset the allowance by generating another plan. Use simulations, fixture tests and offline replay freely.

- Use Codex for both teams. One `gpt-6.2-sol` lead runs at `xhigh`. Four simultaneous `gpt-6.2-sol` workers run at `high`. Keep the same sessions for follow-up turns. Verify the actual settings and metering. No model substitutions.
- Compare conventional Git coordination against ATC. Use the four substantial application ports specified in [BENCHMARK.md](BENCHMARK.md). Give both arms identical requirements, initial files, tools, resources, grading and budgets. Isolate runs from one another. Keep reference answers and held-out cases out of agent reach.
- Validate the evaluator and orchestration offline first. Freeze the build and protocol. Use the default ten-run schedule with seed 71. Run one matched pair per app, then a second ripgrep pair with reversed order. There is no additional paid pilot. If any allowance has already been spent, stay within the remainder and document incomplete coverage.
- Run the real comparisons when the binary, independent judges, approved compute and isolated environments are ready. Stay within existing authorized usage. Report failed attempts, correctness, time and tokens per successful port, costs, contention and reviewer effort.
- Aim for 20% less elapsed time and 15% fewer tokens per correct port without reducing correctness. Treat ten runs as directional evidence. Report unfavorable and inconclusive outcomes honestly. Never rerun until the numbers look good.
- Investigate regressions and improve the implementation. Repeat local tests and offline reproductions. Separate results for different builds. Once the live allowance is spent, continue all remaining engineering work. Additional live runs require new explicit authorization.

## Finish and report

Arrange independent review of the Git protocol, coordination, crash recovery, usability, performance and benchmark validity. Address significant findings and repeat affected tests. Keep issues open when evidence is missing. A disappointing benchmark calls for investigation, and the budget still applies.

Before finishing, reconcile the implementation with every required acceptance case. Deliver a concise engineering report with what works, exact validation commands, measured results by application, budget consumed, remaining limitations and any work that could not be verified. Clearly distinguish simulated checks from real agent results.

Begin now. Read the project, record the execution plan and proceed directly with the work.
