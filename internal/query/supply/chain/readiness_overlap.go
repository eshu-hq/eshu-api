// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package chain

import (
	"context"
	"net/http"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
)

// defaultReadinessReadBudget caps one readiness snapshot read. The snapshot
// runs many focused statements on one repeatable-read transaction, so it
// cannot be split across connections; the budget keeps a stalled statement
// from taking the request with it. A read cut at the budget returns the
// existing readiness_unavailable envelope beside the already-read page.
const defaultReadinessReadBudget = 6 * time.Second

func (h *Handler) readinessReadBudget() time.Duration {
	if h.readinessBudget > 0 {
		return h.readinessBudget
	}
	return defaultReadinessReadBudget
}

// pendingReadinessRead is one readiness snapshot read running beside the
// findings read.
type pendingReadinessRead struct {
	done     chan struct{}
	snapshot packet.ReadinessSnapshot
	err      error
}

// wait blocks until the read finishes and returns its snapshot and error.
func (p *pendingReadinessRead) wait() (packet.ReadinessSnapshot, error) {
	<-p.done
	return p.snapshot, p.err
}

// startReadinessSnapshot begins the readiness snapshot read for scope on its
// own goroutine and connection, with its own stage timer and budget. The
// returned release cancels the read and waits for it, so no read outlives the
// handler; call it when leaving, whether or not wait ran.
func (h *Handler) startReadinessSnapshot(
	r *http.Request,
	scope packet.TargetScope,
	operation string,
	repositoryID string,
) (*pendingReadinessRead, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	pending := &pendingReadinessRead{done: make(chan struct{})}
	readRequest := r.WithContext(ctx)
	go func() {
		defer close(pending.done)
		timer := startSupplyChainQueryStage(ctx, h.Logger, operation, repositoryID, "readiness_snapshot")
		pending.snapshot, pending.err = h.readSupplyChainImpactReadinessSnapshot(readRequest, scope)
		doneReadinessStage(ctx, timer, pending.err, len(pending.snapshot.EvidenceSources))
	}()
	return pending, func() {
		cancel()
		<-pending.done
	}
}
