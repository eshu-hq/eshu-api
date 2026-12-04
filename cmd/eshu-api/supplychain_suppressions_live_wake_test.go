// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// suppProjectorWakeChannel is the channel core's ProjectorQueue.Enqueue
// notifies after it inserts a work item (go/internal/storage/postgres/wake
// ChannelProjector at the v0.8.1 parent).
const suppProjectorWakeChannel = "eshu_work_wake_projector"

// requireSuppressionProjectorWake proves the v0.8.1 enqueue wake on the
// least-privilege writer: a create that enqueues projector work delivers
// one pg_notify on the projector channel at commit, and an unchanged
// repeat, which enqueues nothing, delivers none. The writer role holds
// only the supplywrite manifest, so the create also proves that
// pg_notify rides PostgreSQL's default PUBLIC EXECUTE with no grant row.
func requireSuppressionProjectorWake(t *testing.T, db *retireLiveDB, handler http.Handler) {
	t.Helper()
	suppReset(t, db)
	conn, err := pgx.Connect(db.ctx, db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open listener connection: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	if _, err := conn.Exec(db.ctx, "LISTEN "+suppProjectorWakeChannel); err != nil {
		t.Fatalf("LISTEN %s: %v", suppProjectorWakeChannel, err)
	}

	if rec := suppPostLive(handler, "key", suppLivePath, suppBody("wake-1", "wake"), ""); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %q, want 201", rec.Code, rec.Body.String())
	}
	waitCtx, cancel := context.WithTimeout(db.ctx, 5*time.Second)
	note, err := conn.WaitForNotification(waitCtx)
	cancel()
	if err != nil {
		t.Fatalf("no projector wake after an enqueuing create: %v", err)
	}
	if note.Channel != suppProjectorWakeChannel || note.Payload != "" {
		t.Fatalf("wake = channel %q payload %q, want %q with an empty payload", note.Channel, note.Payload, suppProjectorWakeChannel)
	}

	if rec := suppPostLive(handler, "key", suppLivePath, suppBody("wake-1", "wake"), ""); rec.Code != http.StatusOK {
		t.Fatalf("unchanged repeat = %d %q, want 200", rec.Code, rec.Body.String())
	}
	quietCtx, cancel := context.WithTimeout(db.ctx, 500*time.Millisecond)
	extra, err := conn.WaitForNotification(quietCtx)
	cancel()
	if err == nil {
		t.Fatalf("unchanged repeat delivered wake %q, want none (nothing enqueued)", extra.Channel)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting out the unchanged repeat: %v, want the quiet-window deadline", err)
	}
}
