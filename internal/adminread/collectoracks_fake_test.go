// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// acksFakePool answers the three acknowledgements statements from staged
// records keyed by the exact statement text, so a drifted SQL constant
// fails on an unknown statement instead of reading canned rows. It
// reuses the collector-failures fake's open-set bookkeeping (state) and
// rows, so a statement issued while an earlier result set is open fails
// with errFailuresFakeOverlap.
type acksFakePool struct {
	state     failuresFakePool
	inRecov   bool
	acks      [][]any
	instances [][]any
	queryErr  map[string]error
	rowsErr   map[string]error
}

func (p *acksFakePool) Query(_ context.Context, statement string, args ...any) (pgx.Rows, error) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	p.state.calls = append(p.state.calls, failuresFakeCall{sql: statement, args: args})
	if p.state.open != 0 {
		return nil, errFailuresFakeOverlap
	}
	if err := p.queryErr[statement]; err != nil {
		return nil, err
	}
	rows := &failuresFakeRows{pool: &p.state, err: p.rowsErr[statement]}
	switch statement {
	case terminalFailurePrimaryQuery:
		rows.records = [][]any{{p.inRecov}}
	case terminalFailureAckListQuery:
		rows.records = p.acks
	case ackInstanceProjectionQuery:
		rows.records = p.instances
	default:
		return nil, fmt.Errorf("collector-acks fake pool: unknown statement %q", statement)
	}
	p.state.open++
	p.state.maxOpen = max(p.state.maxOpen, p.state.open)
	return rows, nil
}

func (p *acksFakePool) Close() {}

// statements returns the issued statement texts in order.
func (p *acksFakePool) statements() []string { return p.state.statements() }

// argsOf returns the arguments of the first call of statement.
func (p *acksFakePool) argsOf(statement string) []any { return p.state.argsOf(statement) }

// acksNow is the fixed acknowledgement time of the staged records.
var acksNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// ackRow stages one list record in core column order: collector_kind,
// collector_instance_id, scope_id, failure_class, failure_at,
// work_item_id, reason, actor_class, the coalesced correlation_id,
// acknowledged_at.
func ackRow(kind, instance, scope, class string) []any {
	return []any{
		kind, instance, scope, class, acksNow.Add(-time.Hour), "w-" + scope, "reason-" + scope,
		"shared_token", "corr-" + scope, acksNow,
	}
}

// ackInstanceRow stages one instance record in column order:
// instance_id, collector_kind, extension_hosted, projection_current. nil
// is SQL NULL.
func ackInstanceRow(instance, kind string, hosted, current any) []any {
	return []any{instance, kind, hosted, current}
}
