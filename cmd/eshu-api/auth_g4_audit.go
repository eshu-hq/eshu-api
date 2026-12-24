// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
)

// authG4AuditAppendTimeout bounds one G4 wiring audit append. It is core's
// own append bound (core: internal/query/auth_audit.go
// governanceAuditAppendTimeout), so the decorator never holds an audit
// connection longer than the library's chain appends do.
const authG4AuditAppendTimeout = 500 * time.Millisecond

// authG4AuditStore is the G4 wiring's GovernanceAudit (G4 ruling section
// 5): a decorator around the AUDIT-pool governance audit store (role
// INSERT plus SELECT(event_id)), never a store over session_write.
//
// The four token routes append their token_lifecycle row through the
// wiring's GovernanceAudit with the raw request context and drop the error
// (core: internal/query/local/helpers.go auditLocalIdentity). Under the
// lane budget that context can already be over when a token write
// committed, and the raw store is uncounted, so a committed write would
// lose its audit row silently. The decorator therefore:
//
//   - runs every Append on context.WithoutCancel(ctx) bounded by
//     authG4AuditAppendTimeout, so the row survives an expired request;
//   - counts the events by result on the one
//     eshu_api_auth_audit_events_total series the chain's appender
//     registered (a sibling countingAuditAppender sharing its counter),
//     and logs the same closed-reason WARN on a failure;
//   - forwards Summary to the audit-pool store unchanged.
//
// The library reaches Append only through a type assertion on this value
// (core: internal/query/serve_adapters_core.go coreRecoveryAuditAppender),
// so the decorator must implement both methods.
type authG4AuditStore struct {
	store   authhttp.GovernanceAuditSummaryReader
	counted *countingAuditAppender
}

// newAuthG4AuditStore wraps the audit-pool store. shared is the chain's
// counted appender, whose counter the decorator reuses.
func newAuthG4AuditStore(store authhttp.GovernanceAuditSummaryReader, shared *countingAuditAppender) (*authG4AuditStore, error) {
	if store == nil {
		return nil, errors.New("auth-G4 governance audit store is nil")
	}
	appender := authhttp.CoreGovernanceAuditAppender(store)
	if appender == nil {
		return nil, errors.New("auth-G4 governance audit store has no append surface")
	}
	if shared == nil {
		return nil, errors.New("auth-G4 governance audit counter is not registered")
	}
	return &authG4AuditStore{
		store: store,
		counted: &countingAuditAppender{
			next: appender, counter: shared.counter, ok: shared.ok, failed: shared.failed, log: shared.log,
		},
	}, nil
}

// Summary implements authhttp.GovernanceAuditSummaryReader.
func (s *authG4AuditStore) Summary(ctx context.Context) (governanceaudit.Summary, error) {
	return s.store.Summary(ctx) //nolint:wrapcheck // decorator: callers get the store's error unchanged.
}

// Append implements authhttp.GovernanceAuditAppender on a context the
// request's end cannot cancel, bounded by authG4AuditAppendTimeout.
func (s *authG4AuditStore) Append(ctx context.Context, events []governanceaudit.Event) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), authG4AuditAppendTimeout)
	defer cancel()
	return s.counted.Append(ctx, events)
}
