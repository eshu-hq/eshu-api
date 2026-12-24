# internal/pgstore/pgutil

Lightweight `*sql.DB` / `*sql.Tx` adapters (`SQLDB`, `SQLTx`, `SQLQueryer`, `NewSQLReadStore`) and OpenTelemetry wrappers (`InstrumentedDB`, `InstrumentedQueryer`) implementing `internal/pgstore/db` contracts, including `db.Beginner`, `db.ReadOnlyRepeatableReadBeginner`, and `Conn` forwarding.

See `doc.go` for package overview.
