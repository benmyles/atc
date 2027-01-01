# Does ATC help a Codex team deliver a correct port faster?

**Study protocol.** The scored unit is a working multi-file application rebuilt in another language. Count the cost of planning, editing, coordination, debugging and integration. Correctness comes first. An experiment can fail to demonstrate an improvement.

See the [controller guide](experiments/swarm/CONTROLLER.md) for the tested
Linux command sequence and [independent judge](experiments/swarm/judge/README.md)
for reference builds, package allowlists, case generation and blinded review.
The [engineering record](WORKLOG.md) tracks actual launches and build identities.

## Workloads

The [pinned manifest](experiments/swarm/apps.json) names the exact releases, commit IDs, archive digests, file selection rules, eight required behavior groups per app, native build commands and executable entry points. Both teams get complete upstream sources, identical instructions and an empty `port/` directory. Deliver a working application for the declared functionality. Upstream features outside the contract are listed in each task.

| Source release | Port | Source files | Physical lines | Integration challenges |
|---|---|---:|---:|---|
| [gojq v0.12.17](https://github.com/itchyny/gojq/tree/f4c2cfe4c7ef54436cc791250bc66cf33dc44c7b) | Go → Rust | 34 | 10,198 | Query grammar, compiler, execution engine, modules and stream I/O |
| [ripgrep 14.1.1](https://github.com/BurntSushi/ripgrep/tree/4649aa9700619f94cf9c66876e9549d83420e16c) | Rust → Go | 87 | 45,298 | Directory traversal, ignore rules, matching, context and output |
| [Credo v1.7.12](https://github.com/rrrene/credo/tree/f731459d4fb5c3359303e99fde9fa1e51d6fbea9) | Elixir → TypeScript | 247 | 28,771 | Source analysis, configuration, twenty named checks and diagnostics |
| [commitlint v19.8.1](https://github.com/conventional-changelog/commitlint/tree/3c302008cabeb0b08cd246b2417a51a9d745a918) | TypeScript → Elixir | 113 | 5,338 | Message parsing, rules, config resolution, history input and reporting |

These are measured sizes of the selected upstream source paths. Physical counts include comments and inline tests. The [fixture builder](experiments/swarm/fixtures.py) excludes standalone test files by naming convention and selected generated files. It checks the pinned digest and measured counts, with floors of 30 source files, 5,000 physical lines and eight behavior groups. The final product is judged on behavior and structure. Padding a submission with files or lines earns no credit.

### Separate smoke workloads

The Python-to-Go Stockroom exercise and the [three-function repairs](experiments/swarm/projects.json) in Prometheus, ripgrep, Ecto and the TypeScript compiler are for debugging adapters and validating tools. Their IDs cannot appear in a scored schedule. The [Stockroom oracle](experiments/swarm/port_cases.py) generates 83 batches including empty inputs, duplicate IDs and long lines. The repair fixtures include visible tests and source gaps. None establishes a team speedup.

## Matched teams

| Role | Sessions per arm | Codex model | Reasoning effort |
|---|---:|---|---|
| Lead | 1 | `gpt-6.2-sol` | `xhigh` |
| Workers W1–W4 | 4 parallel | `gpt-6.2-sol` | `high` |

The [Codex driver](experiments/swarm/codex_team.py) uses [noninteractive Codex](https://developers.openai.com/codex/noninteractive/) with explicit model and effort for every turn. The lead establishes interfaces and assigns work. The four workers run concurrently in fresh sessions. The same lead resumes to integrate and verify. It can request further parallel repairs using the same workers until integration is complete. Disable extra subagents, prior memories and web search in both arms.

- **Control.** Normal Git, ordinary development commands and the same shared checkout. The lead can coordinate freely with the same development tools. No ATC tools or ATC project guidance.
- **Treatment.** ATC for version control, claims, handoffs and verification. The lead initializes the checkout and creates tasks. All workers still have their native compiler and editor tools. Include ATC initialization and preparation in elapsed time.
- **Fixed conditions.** Same release bytes, role prompts except the coordination instructions, target toolchains, host class, CPU, memory, model access, service tier, worker count, network rules, dependency allowlist and output contract. Allow each team to finish. Freeze Codex and ATC builds, package versions, approved command profiles and evaluator version. Keep any initial package cache read-only and identical. Give every arm fresh private writable caches and sessions. Separate cold and warm studies.
- **Isolation.** Prefer a dedicated benchmark host. The operator explicitly selected the local Codex harness on this machine. Bubblewrap gives each role a fresh process and mount namespace. Keep team tools separate from the evaluator, answer keys, previous sessions, user credentials and development repositories. Do not expose the ATC repository's own AGENTS.md to the control. Use approved dependencies and allow inference through the Codex client. Keep code execution and evaluation offline. Report shared host load as a limitation.
- **Accounting.** Record the requested role settings, Codex version, unique thread IDs and per-turn input and output tokens. Cached input and reasoning subtotals are already included in their respective totals. Check effective model and effort against trusted session telemetry before accepting a study. The CLI event stream may omit these fields. Invocation flags alone prove only what was requested. Refuse fallback or missing accounting. Store access-controlled raw records outside the checkout.

## Independent acceptance

Before any paid run, build the pristine reference in isolation. Freeze and hash the reference builds, test corpus, runner images and grading code. Keep hidden case seeds separate from public schedule seeds. Evaluate the same hidden inputs for a matched pair. Run a known-good reference and deliberately faulty implementations through the evaluator. A broken reference or grader invalidates the study.

Judge the submission in a fresh target-only environment. The original source, binary and team state must be absent. Use locked dependencies and inspect the import graph. Disallow calling the original implementation, a substitute implementation, a network service or a checked-in answer table. Reject source/test tampering, missing modules and test suppression. Review the architecture blind to the treatment arm.

Require a clean build, passing native tests, all eight required behavior groups, at least 100 held-out cases with zero mismatches, six real subsystems, eight substantive implementation files and three cross-module tests. Exclude generated, vendored, test-only and empty files from the count. Combine differential tests with targeted assertions for failure handling. The minimum cases cover these behaviors.

| Application | Cases the evaluator must include |
|---|---|
| gojq | Composition of filters across JSON streams, local modules, nested updates, nulls, numeric edge cases, invalid syntax and exit status |
| ripgrep | Nested ignore exceptions, hidden paths, Unicode offsets, capture replacement, binary input, partial failures, sorted and JSON output |
| Credo | Multi-file projects, config overrides, rule interactions, nested scopes, suppressions, exact source positions and strict exits |
| commitlint | Local extends cycles, breaking headers, footers, ignored messages, severity inversion, ranges and per-commit diagnostics |

Normalize only declared incidental differences such as temporary path prefixes. Preserve output ordering where it is part of the contract. Require the judge to record case-level evidence, build logs and a blinded review rationale. Published artifacts must respect upstream licenses and notices.

## Budget and interpretation

**Ten live team runs total.** A run is one team attempting one port. A matched pair uses two runs. The default schedule uses five pairs, ten leads and forty workers. All repairs within the team resume existing sessions. Their time and tokens count toward that run.

| Budget | Use |
|---|---|
| Runs 1–8 | One Git control and one ATC treatment on each of the four apps. Each arm goes first twice. |
| Runs 9–10 | Repeat one app selected by the seed before seeing results. Reverse its order and use fresh sessions. Seed 71 selects ripgrep. |

The ceiling covers this implementation effort, including any live pilot,
failure, timeout or retry. The controller debits the account's cumulative
SQLite ledger before each launch. The ledger covers all local study
directories for the operator. Check `study.py budget` and reconcile any
work done elsewhere. Resume an interrupted study in the same directory.
For two previously spent trials from an earlier schedule, use `--runs 8`
for the remaining four pairs. Never exceed the remaining allowance.
More live runs require separate approval.

**Current protocol (v3).** Time and tokens are measurements. There is no
team deadline, token cutoff or fixed number of repair rounds. Each `run`
invocation accepts one global ledger ordinal and can issue at most one
team. A new invocation with a different ordinal is required to advance.
Investigate a failure before proceeding. Per-response counts disambiguate
cumulative CLI counters on resume. The local subscription does not report
a dollar price for each turn.

The first five launches used v2 with 7,200 seconds and 5,000,000 tokens
per team. These plans are read-only. Their timeouts and original accounting
remain in the record. The operator requested a separate first-case
diagnostic after repairing the harness. Charge that team to the same
ledger, retain its results separately and withhold a pooled comparison.

1. Test provisioning and grading offline. Freeze the build, workload versions, seed, prompts, judge, launch budget and thresholds. Never run opposite arms concurrently on the same hardware.
2. Start the clock immediately before the driver launches on a fresh source copy. Stop at submission. Include team setup, tools, coordination and retries. Measure fixture preparation and independent grading separately under identical conditions.
3. Include measured duration and every measured token for unsuccessful submissions. Divide charged seconds and tokens by accepted submissions in each arm. Report ATC/control ratios per app. When either arm has no successful submission, report counts and failures and leave the ratios undefined.
4. The descriptive target for an app requires every submission in both arms to pass, a time ratio ≤ 0.80 and a token ratio ≤ 0.85. Report whether all four met the targets. Show the two ripgrep pairs individually as well as the combined ripgrep figures. Keep each app equally visible.
5. Investigate regressions, conflicts and reviewer effort. Preserve failures and incomplete runs. Missing usage, invalid grading or changed settings make the study inconclusive. With one or two pairs per app, report observed differences only. These data cannot establish a statistically reliable speedup.

## Running the harness

Use Python 3.12+, Git and a separate results directory. These commands check the harness and prepare inputs. `fetch` downloads the four pinned public archives. Planning writes a schedule without starting Codex.

```sh
B=experiments/swarm
umask 077
export TMPDIR=/var/tmp
LAB=$(mktemp -d "$TMPDIR/atc-study.XXXXXXXX")
python3 -B "$B/study.py" budget
python3 -B "$B/test_study.py" -v
python3 -B "$B/test_meter.py" -v
python3 -B "$B/codex_team.py" --describe
python3 -B "$B/fixtures.py" fetch --cache "$LAB/cache"
python3 -B "$B/fixtures.py" gojq --cache "$LAB/cache" --out "$LAB/example"
python3 -B "$B/study.py" plan "$LAB/study" --runs 10 --seed 71
```

The example allocates the entire ten-run allowance. Omit `--runs` for the same default. Review `plan.json` and the estimated cost of up to 50 agent sessions before launching.

### Live runs require a working ATC build and an independent judge

The [study controller](experiments/swarm/study.py) calls the fixed Codex
driver. Use the installed, signed-in Codex CLI and a frozen ATC executable.
Each trial starts with its own writable package caches. Both arms receive
the same protected task contract, upstream source and reviewed profiles.
Only the treatment receives the ATC binary and state directory. The lead
initializes the treatment during the timed attempt. The controller starts
the clock before team setup. Independent grading starts after submission.

A trusted evaluator is supplied as an executable with arguments `CASE PUBLIC_SEED SUBMISSION_DIR GRADE_JSON`. The controller passes the contents of `port/`. The judge must use only that submission and its independent fixtures. Exit 1 for a rejected submission and 2 or higher for a judge fault. On exit 0 write the following JSON fields with measured values. The sample shows the minimum passing values.

```json
{
  "clean_build": true, "native_tests": true, "standalone": true,
  "cross_module_review": true, "scope_preserved": true,
  "implementation_files": 8, "subsystems": 6, "integration_scenarios": 3,
  "groups_passed": 8, "held_out_passed": 100, "held_out_total": 100
}
```

Follow the evaluator guide to prepare a new private `ATC_JUDGE_DIR`, install
the reviewer queue and seal the application corpora against the public plan.
Build with `go build -trimpath -buildvcs=false -o "$LAB/atc" ./cmd/atc`.
The following verification steps are offline with respect to model
inference.

```sh
"$B/judge/grade.py" --preflight
STUDY_CACHE="$LAB/cache" STUDY_ATC="$LAB/atc" python3 -B "$B/test_study_linux.py" -v
python3 -B "$B/study.py" preflight "$LAB/study" --cache "$LAB/cache" --atc "$LAB/atc"
```

Only `run` launches live teams. Use it only with explicit authorization and
sufficient budget. Monitor `judge/grade.py --pending` and give each anonymous
review packet to a fresh independent reviewer. Keep progress, schedule and
arm hidden from reviewers.

```sh
python3 -B "$B/study.py" run "$LAB/study" --ordinal 1 --cache "$LAB/cache" --atc "$LAB/atc"
python3 -B "$B/study.py" audit "$LAB/study"
python3 -B "$B/study.py" score "$LAB/study"
```

The study directory retains the plan, harness hashes, per-arm usage,
submitted sources, private telemetry, judge logs and ordered JSONL results.
Raw agent records can include prompts and source. Never publish them.
Scoring returns 0 for a descriptive win, 1 for a missed target and 2 for
incomplete or inconsistent evidence. Preserve the measured result even if
a later build addresses the underlying issues.
