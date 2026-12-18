# T3 project history fixture

`projects.db.gz` contains only public schema definitions and migration names.
It was assembled from [T3 Code 5413](https://github.com/pingdotgg/t3code/tree/v0.1.14-nightly.20261128.5413/apps/server/src/persistence) under the accompanying [MIT license](LICENSE).
No installed database or client process supplied any data.

Use an empty SQLite database with FTS5 trigrams and the Effect SQL migration
ledger. Apply the DDL from migrations 1 through 120 in manifest order, including
the ordered substeps of migration 55. Use the final search triggers from
`orchestration-v2/messageSearchIndex.ts` with the search_text column, the two
partial index predicates from the corresponding message modules, and the literal
attachment placeholder from `packages/shared/src/composerContextReferences.ts`.
Insert the 120 manifest IDs and names with a synthetic timestamp. The 219
non-internal definitions must match the digest in `projects.go`. The tests
insert business rows after expanding the fixture. Recheck the upstream SQL
and event semantics before qualifying any change to either digest.
