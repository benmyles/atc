# Working on ATC

ATC is a local coordinator for coding agents in a shared checkout. The Go CLI lives in `cmd/atc` and `internal/`. Use ordinary development tools while building it. See the README and operator guide for the implemented interface and the design documents for its rationale.

## Start here

- Run `atc doctor --json` if ATC is installed. In an initialized checkout, use the installed `atc` on `PATH` for coordination and version control. Check `atc status`, start your assigned task and claim exact paths before editing. Review `atc diff --mine` before checkpointing. See `atc help lead` and `atc help worker` for the workflow.
- In a native client, start with a standalone `atc --as W1 start 12` using your actual label and task. Keep that label on each call. Use the checkout root to copy displayed paths. For handed-off drafts, use one `read` per path, then `claim --review` the whole group together. Send progress to the default lead with `task note 12 TEXT --to lead`. Labels are case-sensitive. Reserve `task ask` for blocking decisions.
- Exercise development builds such as `bin/atc` in disposable repositories with separate state. Keep the installed coordinator stable while workers are active. Project hooks allow common read-only Git commands. Use the Go and Python fixtures for Git writes in disposable projects. A direct Git write in a client shell can be denied even when it targets another directory.
- Read [README.md](README.md) and the relevant section of [ATC_DESIGN.md](ATC_DESIGN.md).
- For changes to storage, checkout ownership, integration or export, read [GIT_PROTOCOL.md](GIT_PROTOCOL.md).
- Follow the acceptance cases for your increment in [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md).
- For swarm or performance work, read [BENCHMARK.md](BENCHMARK.md). Keep executable fixtures, scoring rules, sample commands and the documentation consistent.

## Development boundaries

- Build the product as a Go CLI using SQLite and the installed Git executable. Keep the Python experiments independently runnable with the standard library. The worker-facing interface is `atc`.
- Check the existing working tree before editing. Preserve user edits and unrelated drafts. Exercise Git writes in disposable repositories and keep test state outside real checkouts. Never use destructive cleanup on the live project.
- Keep task identity stable across handoffs and restacks. Scope claims to checkout, session and generation. Treat expired or interrupted edits as drafts needing review.
- Capture only owned, reviewed bytes. Test same-file contamination, pre-existing human changes, additions and deletions. Refuse ambiguous selections. A release frees claims. A checkpoint records a private local revision. Neither authorizes publication.
- Retain immutable Git objects before making them visible in SQLite. Keep transactions short. Use generation comparisons and idempotent recovery. Never retry an ambiguous history update blindly.
- Pin the specific input revision before acknowledging a check. Keep command success, input integrity and current applicability separate. Keep live development dependencies separate from the verification installation.
- Keep agent adapters small. Prefer explicit argument arrays, structured events and reproducible results. Avoid leaking private file contents, credentials or prompts into logs.
- Keep design changes, implementation and experiments distinguishable. Report what you ran and which assumptions remain untested.

## Agent usability

Treat repeated help lookups, rejected commands and misunderstandings as product feedback. When an agent makes a mistake, reproduce the interaction in a disposable checkout, improve the relevant default, guidance or error at its source, and add a regression or an executable example. Check the recovery path too. Keep claims, full plan validation, review and publication boundaries intact. Use synthetic examples and summarized counts. Keep raw sessions private and never change a running team's frozen build.

For separately authorized individual usability exercises, follow the [controller guide](experiments/swarm/CONTROLLER.md#individual-usability-sessions). Verify the resulting files, inbox recipients and applicable receipts independently. Keep the [individual observations](docs/agent-usability.md) separate from the closed team study.

## Everyday validation

Run from the repository root. These commands need Python 3.12 or newer and a recent Git. They use local temporary data and no paid inference.

```sh
python3 -I experiments/native-git.py
python3 -B experiments/swarm/test_study.py -v
python3 -B experiments/swarm/codex_team.py --describe
```

Run `gofmt` on edited Go files, `go vet ./...` and `go test -race ./...`. Include fault injection for changes to the checkpoint or runner protocol. An experiment passing is evidence for its tested cases only.

## Benchmark discipline

Both arms use Codex with one `gpt-6.2-sol` lead at `xhigh` and four `gpt-6.2-sol` workers at `high`. The Git control and ATC treatment must receive the same source tree, application contract, tools, worker count and grading criteria. Measure elapsed time and tokens until completion with no aggregate team cutoff. Start one explicit ordinal at a time and investigate failures before advancing. The control uses normal Git. Treatment workers use ATC for all version control. Do not silently substitute models, effort, agents or missing tools.

Count every live team launch against the ten-run limit for the implementation effort, including pilots, failures and retries. Track the cumulative count across sessions. Rehearse offline. Run paid swarms only as part of an explicitly requested benchmark, with a real ATC build, authorized budget, isolated execution and an independent evaluator. Keep the full four-application port suite separate from repairs, smoke tests and simulated runs. Never train on held-out cases, remove losing trials, or relax the threshold after seeing results. Report per-application correctness, time and tokens, including failed attempts. An honest negative or inconclusive result is useful.
