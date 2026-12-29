// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// advisoryLockClass and advisoryLockID match core's schema bootstrap lock
	// (schemaBootstrapAdvisoryLockClass/ID) so a core bootstrapper and this tool
	// serialize against the same database.
	advisoryLockClass = 5318
	advisoryLockID    = 0
	// ledgerVariant is the variant core records for a full (non-deferred)
	// migration.
	ledgerVariant = "full"
)

// ledgerTableSQL matches core's schemaMigrationsTableSQL.
const ledgerTableSQL = `CREATE TABLE IF NOT EXISTS %s (
    path TEXT NOT NULL,
    variant TEXT NOT NULL,
    checksum_sha256 TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (path, variant)
)`

func quoteIdent(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

// applyMigrations applies migrations to the database at dsn on one pinned
// connection that owns core's schema advisory lock. Each file is sent whole as
// one argument-less Exec (simple protocol, so multi-statement files and a lone
// CREATE INDEX CONCURRENTLY both work) and its receipt is recorded afterwards.
//
// Deviations from core's tracked applier, all inert on a fresh disposable
// database: no per-statement lock_timeout or 55P03 retry, no invalid
// concurrent-index recovery, no 169 phase split, no 515/516/517/517b deferral,
// and no superseded-checksum aliasing.
func applyMigrations(ctx context.Context, dsn string, migrations []migration) (err error) {
	ctx, cancel := context.WithTimeout(ctx, bootstrapTimeout)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", sanitize(err, dsn))
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer closeCancel()
		err = errors.Join(err, conn.Close(closeCtx))
	}()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1, $2)", advisoryLockClass, advisoryLockID); err != nil {
		return fmt.Errorf("acquire schema bootstrap lock: %w", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer unlockCancel()
		if _, unlockErr := conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1, $2)",
			advisoryLockClass, advisoryLockID); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("release schema bootstrap lock: %w", unlockErr))
		}
	}()

	var schema string
	if err := conn.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil || schema == "" {
		return errors.Join(errors.New("read current schema"), err)
	}
	table := quoteIdent(schema) + ".eshu_schema_migrations"
	if _, err := conn.Exec(ctx, fmt.Sprintf(ledgerTableSQL, table)); err != nil {
		return fmt.Errorf("create schema migration ledger: %w", err)
	}
	recorded, err := loadLedger(ctx, conn, table)
	if err != nil {
		return err
	}
	pending, err := planMigrations(recorded, migrations)
	if err != nil {
		return err
	}
	for _, m := range pending {
		if _, err := conn.Exec(ctx, m.SQL); err != nil {
			return fmt.Errorf("apply %s: %w", m.Path, err)
		}
		if _, err := conn.Exec(ctx,
			"INSERT INTO "+table+" (path, variant, checksum_sha256) VALUES ($1, $2, $3)",
			m.Path, ledgerVariant, m.Checksum,
		); err != nil {
			return fmt.Errorf("record schema migration %s: %w", m.Path, err)
		}
	}
	return nil
}

func loadLedger(ctx context.Context, conn *pgx.Conn, table string) (map[string]string, error) {
	rows, err := conn.Query(ctx, "SELECT path, checksum_sha256 FROM "+table+" WHERE variant = $1", ledgerVariant)
	if err != nil {
		return nil, fmt.Errorf("read schema migration ledger: %w", err)
	}
	defer rows.Close()
	recorded := make(map[string]string)
	for rows.Next() {
		var path, checksum string
		if err := rows.Scan(&path, &checksum); err != nil {
			return nil, fmt.Errorf("scan schema migration ledger: %w", err)
		}
		recorded[path] = checksum
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schema migration ledger rows: %w", err)
	}
	return recorded, nil
}

// sanitize keeps the DSN out of error text: pgx parse errors can quote it.
func sanitize(err error, dsn string) error {
	if err == nil || dsn == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), dsn, "<dsn>"))
}
