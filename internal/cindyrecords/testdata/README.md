# Cindy Windows SQLite fixtures

The Windows Cindy 0.1.172 metadata capture read only `sqlite_schema` on an immutable, read-only connection. The catalog contained 320 definitions.
To build `cindy_0176_empty.db.gz`, omit the five 0177 definitions, execute the remaining table, index and trigger DDL in a new SQLite database, and let FTS5 and Cindy’s packaged vec0 module create their shadow tables and indexes.
The 315 reconstructed definitions match the prior approved schema (`d721f9bb365956a5cdbf02e573d144171808e9ba632b291dbdb3f87ab3e21e69`). Every business table is empty. Only FTS5 configuration/data and vec0 version metadata have rows.
The SQL fixture combines Cindy’s [0177 migration](https://api.github.com/repos/makecindy/cindy/git/blobs/7d17218477d9e5b70417b1e4fe873abdf3f2a190) and the literal SQL from its [trigger script](https://api.github.com/repos/makecindy/cindy/git/blobs/b850df59db81053fbb6899f7fd5b65f8e4eda984) at tag `v0.1.172`.
Tests replay that migration, verify the 320-definition fingerprint (`177a2ed9a1b1b344cfd1f0a24e9ec1cb51985e7e1c1109becd0c95f3b60df1e6`), and insert synthetic records. The bundled fixture carries the vec0 shadow tables, so the tests run with the repository’s Go SQLite driver alone.
Cindy’s upstream [LICENSE](LICENSE) and [NOTICE](NOTICE) accompany the fixtures.
