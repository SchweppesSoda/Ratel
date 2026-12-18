# Codex and Cindy cleanup performance

The optimization series reduced repeated work while listing records, preparing plans and deleting batches. Frozen identities, closure and approval still bind each mutation. A stale plan blocks, an uncertain mutation requires status and verification, and progress remains separate from structured stdout. The [performance baselines](performance-baseline.md) record inputs, timings, counters and outcomes.

## Initial observations

On temporary Windows stores with 500 records, one inventory took 1.440 seconds for native Codex and 2.177 seconds for Cindy. Selecting one of 500 for a plan took 2.956 and 6.123 seconds respectively. Profiling a 100-record plan took 5.132 and 7.387 seconds. Repeated physical path resolution during pairwise cascade merging consumed roughly 72–85% of the profiled work. In simulated healthy native runs with 1, 10 and 100 records, the `codex_state` module made 10, 64 and 604 unconditional thread queries. Top-level catalog counters still met the two-pass test.

## Changes and acceptance conditions

| Work | Behavior to verify |
|---|---|
| Index candidates by store and record | Keep selection, overlaps and conflict detection equivalent for 1, 10, 100 and larger batches. Count identity resolution calls. |
| Combine duplicate relationship reads | Keep fresh checks for newly linked records, drift, timeouts and uncertain outcomes. Count the lower-level queries. |
| Retry transient Windows journal replacement | Retry the same temporary file for a bounded period. Exhaustion reports a blocker without resending a business mutation. |
| Expose phase and waiting progress | Keep stdout parseable and send progress to stderr. Bound waits for a host process and surface timeout evidence. |
| Reuse metadata within one inventory | Check equivalent native and Cindy results on identical temporary data. Discard caches at the evidence boundary. |

Every mutation still proves the entire authorized relationship closure. A timeout or incomplete scan cannot prove absence. The simulated service receives the original approved scope once. A reliable comparison uses the same interpreter, input, commands and machine, with separate timings for inventory, planning and execution including verification. Use deterministic query, path-resolution and enumeration counts for regression assertions. Explain every remaining whole-store read that grows with the number of actions. Measure real API and filesystem costs separately before adopting a persistent index.
