// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// FailureClassOperatorRetiredUnclaimed labels workflow work items the
// sanctioned operator disposition retired before any collector claimed them.
const FailureClassOperatorRetiredUnclaimed = "operator_retired_unclaimed"

// FailureOperationOperatorRetire is the bounded claim-stage token recorded on
// operator-retired unclaimed workflow work items.
const FailureOperationOperatorRetire = "operator_retire"

// WorkflowControlStore exposes the admin-mutation subset of the workflow
// control plane (retiring never-claimed work items of a deconfigured instance).
type WorkflowControlStore struct {
	database    db.ExecQueryer
	Instruments *telemetry.Instruments
}

// NewWorkflowControlStore constructs a Postgres-backed workflow control store.
func NewWorkflowControlStore(database db.ExecQueryer) *WorkflowControlStore {
	return &WorkflowControlStore{database: database}
}

// WithInstruments attaches telemetry instruments for unclaimed-retirement
// counters. Nil leaves telemetry disabled.
func (s *WorkflowControlStore) WithInstruments(instruments *telemetry.Instruments) *WorkflowControlStore {
	if s == nil {
		return nil
	}
	s.Instruments = instruments
	return s
}
