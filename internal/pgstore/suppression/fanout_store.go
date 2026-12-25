// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package suppression

import (
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// SupplyChainImpactFanOutStore provides Postgres holder reopen support for
// vulnerability suppression mutations.
type SupplyChainImpactFanOutStore struct {
	Beginner    db.Beginner
	DB          db.ExecQueryer
	LeaseOwner  string
	Now         func() time.Time
	Instruments *telemetry.Instruments
	ReadTimeout time.Duration
}

func (s SupplyChainImpactFanOutStore) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
