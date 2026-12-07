# Legacy SQLite runtime

The native Go API uses github.com/ncruces/go-sqlite3 v0.32.0 with its embedded SQLite WebAssembly build, github.com/tetratelabs/wazero v1.11.0, and github.com/ncruces/julianday v1.0.0. Their license notices are retained here. SQLite itself is in the public domain; see the go-sqlite3 README and embedded build sources for provenance.

The original legacy schema/import behavior comes from @futo-org/backups-orchestrator-api 1.18.1 under the separately retained Source First License 1.1. Captured migration names and source hashes are in the embedded legacy_sqlite_migrations.json manifest. No Node.js process executes this import in the Go API.
