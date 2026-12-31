# Does ATC help a Codex team deliver a correct port faster?

**Study protocol. No live performance result yet.** The scored unit is a working multi-file application rebuilt in another language. Count the cost of planning, editing, coordination, debugging and integration. Correctness comes first. An experiment can fail to demonstrate an improvement.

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

The [Codex driver](experiments/swarm/codex_team.py) uses [noninteractive Codex](https://developers.openai.com/codex/noninteractive/) with explicit model and effort for every turn. The lead establishes interfaces and assigns work. The four workers run concurrently in fresh sessions. The same lead resumes to integrate and verify. It can request one more parallel repair round with the same workers and then finish. There are six or eleven turns per arm. Disable extra subagents, prior memories and web search in both arms.

- **Control.** Normal Git, ordinary development commands and the same shared checkout. The lead can coordinate freely under the same time and tool budgets. No ATC tools or ATC project guidance.
- **Treatment.** ATC for version control, claims, handoffs and verification. The lead initializes the checkout and creates tasks. All workers still have their native compiler and editor tools. Include ATC initialization and preparation in elapsed time.
- **Fixed conditions.** Same release bytes, role prompts except the coordination instructions, target toolchains, host class, CPU, memory, model access, service tier, worker count, network rules, dependency allowlist, output contract and wall budget. Freeze Codex and ATC builds, package versions, approved command profiles and evaluator version. Keep any initial package cache read-only and identical. Give every arm fresh private writable caches and sessions. Separate cold and warm studies.
- **Isolation.** Run the controller on a dedicated benchmark host. Isolate each team from the other, the evaluator, answer keys, previous sessions, user credentials and development repositories. Do not expose the ATC repository's own AGENTS.md to the control. Use approved dependencies and allow inference through the Codex harness. Keep code execution and evaluation offline. The Python controller is not a sandbox.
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

## Procedure and decision rule

1. Run an unscored, balanced pilot to establish practical limits, exercise the hidden tests and resolve tool availability. Check that both teams can complete the tasks. If either cannot, investigate comparability before freezing the protocol.
2. Preregister the workload version, study seed, team settings, judge, token ceiling, wall limit, budget and thresholds. Enforce the token ceiling and isolation through the host. The controller enforces the wall limit. Schedule at least 20 pairs per application. Randomize the blocks and balance control-first and ATC-first within each app. Never run opposite arms concurrently on the same hardware.
3. Start the clock immediately before launching the driver on a fresh source copy. Stop at submission, including team setup, preparation, all tool calls and retries. Exclude matching fixture preparation and independent judging from the primary time metric. Measure those separately. Keep the same grading budget in both arms.
4. Count unsuccessful submissions at the full time limit. Sum measured tokens across all sessions including failures. Divide each arm's charged seconds and total tokens by its number of accepted submissions. Report the ATC/control ratios for both metrics. Resample whole matched pairs within each app 2,000 times for one-sided 95% upper bounds. These describe these tasks and conditions. They do not predict every project.
5. **Proposed substantial improvement threshold per app** · At least 90% control acceptance, ATC acceptance at least as high, time ratio ≤ 0.80 and token ratio ≤ 0.85, with both upper bounds below 1. This means at least 20% less time and 15% fewer tokens per correct port. All four apps must qualify for the overall claim. Require the manual audit of model settings, correctness, scope and infrastructure as well as the automated score.
6. Report failures and timeouts by cause, median and p95 latency, cost per accepted port, conflict retries, setup and verification overhead and reviewer intervention. Never drop a failed pair. A missing usage record, a crashed evaluator, an unmetered timeout or version mismatch makes the study inconclusive. Preserve it and fix the instrumentation before a fresh study.

## Running the harness

Use Python 3.12+, Git and a separate results directory. These commands check the harness and prepare inputs. `fetch` downloads the four pinned public archives. Planning writes a schedule without starting Codex.

```sh
B=experiments/swarm
LAB=$(mktemp -d)
python3 -B "$B/test_study.py" -v
python3 -B "$B/codex_team.py" --describe
python3 -B "$B/fixtures.py" fetch --cache "$LAB/cache"
python3 -B "$B/fixtures.py" gojq --cache "$LAB/cache" --out "$LAB/example"
python3 -B "$B/study.py" plan "$LAB/pilot" --pairs 2 --seconds 7200 --seed 71
```

The pilot schedule has 16 team runs. A 20-pair study has **160 team runs and 800 distinct sessions**, before follow-up turns. Use the pilot to estimate costs before authorizing the full study. Use a new directory for every schedule.

### Live runs require a working ATC build and an independent judge

The [study controller](experiments/swarm/study.py) calls the fixed Codex driver. Provision a dedicated environment with approved Codex access, the pinned CLI, a real `atc` on PATH, the target toolchains and isolated per-run state. Provision the same reviewed profiles for offline tests in both arms. The treatment needs an ATC checkout initialized with the agreed project policy and writable `ATC_STATE_DIR`. The host must isolate credentials, artifacts and grading data. Audit the run before publishing a result.

A trusted evaluator is supplied as an executable with arguments `CASE PUBLIC_SEED SUBMISSION_DIR GRADE_JSON`. The controller passes the contents of `port/`. The judge must use only that submission and its independent fixtures. Exit 1 for a rejected submission and 2 or higher for a judge fault. On exit 0 write the following JSON fields with measured values. The sample shows the minimum passing values.

```json
{
  "clean_build": true, "native_tests": true, "standalone": true,
  "cross_module_review": true, "scope_preserved": true,
  "implementation_files": 8, "subsystems": 6, "integration_scenarios": 3,
  "groups_passed": 8, "held_out_passed": 100, "held_out_total": 100
}
```

Only the following `run` command launches teams and incurs model usage. The included tests use simulated events. The repository does not yet supply a production ATC binary or the independent application-specific evaluators.

```sh
python3 -B "$B/study.py" run "$LAB/pilot" --cache "$LAB/cache" --judge "$JUDGE"
python3 -B "$B/study.py" score "$LAB/pilot"
```

Each study directory retains the plan, harness hashes, per-arm usage, driver and judge logs, and ordered JSONL results. The host and judge must retain sanitized submissions and supporting evidence before their temporary directories are removed. A score below threshold exits 1. Pilot scores always fall below the minimum sample size.
