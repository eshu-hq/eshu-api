// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deltaunionread

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// Open builds the lazily connecting, primary-pinned reader pool. It never
// dials and never pings: pgxpool.NewWithConfig connects on first use, so
// a primary outage cannot block the boot. Every connection starts with
// search_path=public and refuses a superuser login, a standby, and a
// read-only primary (adminwrite's pin, installed once through
// PinnedConnConfig). An absent Config is refused.
func Open(cfg Config) (*pgxpool.Pool, error) {
	if !cfg.Configured() {
		return nil, fmt.Errorf("deltaunionread: %s is not set", DSNEnv)
	}
	poolCfg, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, fmt.Errorf("deltaunionread: build pool configuration: %v", err)
	}
	poolCfg.ConnConfig = adminwrite.PinnedConnConfig(appName, cfg.conn)
	poolCfg.MaxConns = int32(cfg.maxConns)
	return pgxpool.NewWithConfig(context.Background(), poolCfg)
}
