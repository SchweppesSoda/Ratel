# Cleanup performance baselines

These measurements use anonymous record counts. Each benchmark has its own store layout, engine, operating system and completion condition.

## August 19, 2026

Deleting 53 root actions in one physical Codex store took 901.777 seconds, about 17.015 seconds per action. The executor already had a complete snapshot, but each action guard scanned the complete adapter and rebuilt the plan. The planner now reads the catalog once per store. The healthy native path has one full pass for planning and one for final verification. Anomaly scanners can require additional source-specific reads. Each action still checks its own physical store, identity, active references and relationship closure.

## September 10, 2026

The `python-dev` baseline uses the benchmark script (`python-dev:tools/benchmark_cleanup.py`) with temporary SQLite and JSONL stores.

```powershell
python tools/benchmark_cleanup.py --sizes 10 100 --repeat 1
```

The script injects a simulated Codex deletion service and client checks. Each JSONL row identifies the client, size, phase, duration, goal status, deletion request count and number of thread queries from `codex_state`. The `run` phase includes planning, execution and final verification. The `plan_one` phase selects one record from the sample. Use the same interpreter, sample and load for comparisons. A SQL statement count only covers instrumented Python calls. A WHERE clause alone says little about SQLite's execution plan.

On Windows with Python 3.12.10, the following medians came from three runs on 100 independent healthy records using `--sizes 100 --repeat 3`. The comparison used legacy revisions `0132a5f` and `5179d6f`. Background load was uncontrolled.

| Client and phase | Before (s) | After (s) | Outcome |
|---|---:|---:|---|
| Codex list | 0.274 | 0.057 | Both completed |
| Codex plan one | 0.529 | 0.100 | Both ready |
| Codex plan all | 4.198 | 0.122 | Both ready |
| Codex run | 12.702 | 6.667 | Both complete |
| Cindy list | 0.405 | 0.064 | Both completed |
| Cindy plan one | 1.067 | 0.170 | Both ready |
| Cindy plan all | 5.432 | 0.346 | Both ready |
| Cindy run | 17.593 | 11.745 | Previously unknown, then complete |

In all three earlier Cindy runs the service received 100 deletes but the scanner lost coverage when the native store became empty. It returned `terminal_scan_incomplete`. Preserving proof of a successfully scanned empty store fixed the outcome. All six later native/Cindy runs completed with exactly 100 requests and one simulated server per run. A transient Windows journal replace error (`WinError 5`) was reproduced. The fix retries replacement of the same flushed temporary file, leaving engine requests undisturbed.

For 100 records, unconditional `threads` queries inside `codex_state` fell from 604 to 204. All its thread queries fell from 1,105 to 705. Fresh relationship reads immediately before and after mutation still require `2N + 4` unconditional queries to detect new descendants and boundary edges. Candidate merging, overlap checks and selection use indexed identities. A 1,000-action regression extracts each identity once, with a path cache scoped to a single inventory. In a single larger run on 1,000 records, listing took 0.467 seconds for native and 0.537 for Cindy. Full planning took 1.113 and 3.477 seconds respectively.

The tests exercise drift, frozen scope, recovery of uncertain outcomes, empty-store completion, query counts, progress and journal publication failure. Process timeouts used a simulation. Real app-server latency and private store I/O were outside this benchmark. See the [optimization plan](performance-optimization-plan.md).

## November 11, 2026 — T3 diagnostic copy

A complete private copy contained 70,035 rows in 18 historical JSON families, including mirrored events. Python SQLite counts, candidate counts and stack samples at 0.2-second intervals were collected. Planning took 392.291 seconds. Execution and failed finalization took 2,597.585 seconds. Twelve real native API calls accounted for 28.062 seconds. Historical references were scanned 75 times during planning and 608 times during execution. The execution scans alone took 1,528.352 seconds. Top-level native catalog counts were one and two.

Repeated work was traced to `describe_adapter → describe_client → snapshot_references → history_references` and repeated capability restriction for copies of the same engine context. T3 now describes protected roots from its qualified binding manifest. Capability and reference checks still read current references and failures. Actions in the same context reuse its bound restriction. Tests cover zero historical scans in the description stage, detection of later drift, two Claude deletions in one batch and an unselected sentinel.

This run ended without verified completion. SQL counts covered Python connections, and directory counts covered `Path.iterdir`. Native services, Chromium and other traversal APIs were outside those counts. Rehearse a fresh consistent copy for a new run, then verify from a cold process.

## November 27, 2026 — T3 synthetic database

Windows, Python 3.12.10, SQLite 3.49.1 and a temporary copy of Codex 0.172.0. The fixture had 70,035 rows in the 18 tables with `payload_json`, distributed across messages, turn items and two event mirrors. The scope selected eight T3 threads and four Codex, one Claude and three Antigravity native records. One T3 thread was retained. Each CLI phase used a new process.

| Phase | Seconds |
|---|---:|
| Build and inspect the frozen plan | 31.06 |
| Apply the original plan once | 86.37 |
| Reopen and verify in a separate process | 20.66 |
| Check retained rows, files and desktop store | 1.46 |

Apply and cold verification both returned `complete`. All 64,167 retained history rows matched their pre-execution digests across all fields in table/row order. Checks also covered retained native records, attachments, shared sessions, search results and desktop LevelDB. Other regressions ran concurrently on the machine. The November 11 copy had a different distribution and outcome.

In `apply.jsonl`, inventories took about 15.0 seconds before the write and 15.3 seconds during verification. The frontend batch took about 18.5 seconds, and the batch containing four native Codex records took about 2.7 seconds. Further profiling can separate historical reference reads, snapshot checks and DB writes while preserving fresh evidence across phases.

```powershell
$env:LAM_REHEARSAL_CODEX_BINARY = '<absolute-path-to-codex>'
python -m tests.t3code_benchmark --history-rows 70035 --runs 1 --output '<new-results-directory>'
```

The runner copies the supplied executable. When omitted, the result reports `real_codex_app_server: false`. The desktop sample uses the project's LevelDB test runtime. The new output directory contains `samples.json` with timings, table counts and retained digests.
