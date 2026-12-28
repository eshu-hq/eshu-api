// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"github.com/eshu-hq/eshu-api/internal/auth"
	"github.com/eshu-hq/eshu-api/internal/auth/declarative"
	"github.com/eshu-hq/eshu-api/internal/bootstrapauth"
	pgstatus "github.com/eshu-hq/eshu-api/internal/pgstore/auth"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/secretcrypto"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"
)

// authLifecycleCloser is the drain closer name of the OIDC session refresh
// worker, in the closed vocabulary of the "pool close timed out" log line.
// It is opened after the cohesive pools, so the drain stops the worker
// before it closes the pools the worker queries.
const authLifecycleCloser = "auth_lifecycle"

// authLifecycleTimeout bounds the synchronous seed and declarative stages
// so a hung writer pool cannot wedge the boot indefinitely.
const authLifecycleTimeout = 2 * time.Minute

// Boot seam, swapped by unit tests (the pgPoolsProbe pattern): staged
// builds over scripted pools stub the seed because their fake handles
// never serve real queries.
var authLifecycleSeed = bootstrapauth.SeedAdminBootstrap

// applyAuthLifecycle runs the startup authentication lifecycle eshu-api
// absorbed from cmd/core-api (Wave 1B): bootstrap admin seeding (which
// reconciles the built-in authorization catalog first), declarative IdP
// reconciliation, then the OIDC session refresh worker. It runs once,
// after the cohesive pools open and before any HTTP serving.
//
// With no usable auth writer pool (the zero-DSN boot, an unconfigured
// role, or a failed schema probe) it skips every stage and returns nil:
// the auth lanes keep answering the local fail-closed 503 and the boot
// never fails for a lifecycle it cannot run. With a ready auth writer, a
// seed or declarative failure refuses the boot, exactly as core-api did.
func applyAuthLifecycle(b *boot, getenv func(string) string, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if b == nil || b.pgPools == nil {
		return nil
	}
	authDB, miss := b.pgPools.AuthWrite()
	if len(miss) > 0 || authDB == nil {
		log.Info("auth lifecycle skipped; auth writer pool not configured",
			localtelemetry.EventAttr("auth.lifecycle.skipped"))
		return nil
	}
	var instruments *localtelemetry.Instruments
	if tel := b.pgPools.Telemetry(); tel != nil {
		instruments = tel.instruments
	}
	auditDB, auditMiss := b.pgPools.AuditOrAuthWrite()
	if len(auditMiss) > 0 {
		auditDB = nil
	}
	appender := bootstrapauth.GovernanceAuditStore(auditDB, instruments, log)
	identityDB := auth.InstrumentedDB(authDB, instruments, "identity_subjects")

	ctx, cancel := context.WithTimeout(context.Background(), authLifecycleTimeout)
	defer cancel()
	if err := authLifecycleSeed(ctx, identityDB, getenv, instruments, log, appender); err != nil {
		return fmt.Errorf("eshu-api: auth lifecycle: seed initial admin: %w", err)
	}
	if err := reconcileDeclarativeProviders(ctx, identityDB, getenv, log, appender); err != nil {
		return fmt.Errorf("eshu-api: auth lifecycle: %w", err)
	}
	return startOIDCSessionRefresh(b, getenv, authDB, instruments, log)
}

// reconcileDeclarativeProviders runs the declarative identity-provider
// reconciler once per startup, after the seed has reconciled the built-in
// authorization catalog, so declared group-to-role mappings resolve
// against seeded roles. With ESHU_AUTH_PROVIDERS_DECLARATIVE_FILE unset it
// returns immediately and the deployment stays in local-user mode; the
// keyring is not even read in that case, so an unrelated DEK problem
// cannot change behavior for deployments that never opted in.
func reconcileDeclarativeProviders(
	ctx context.Context,
	identityDB db.ExecQueryer,
	getenv func(string) string,
	logger *slog.Logger,
	auditAppender bootstrapauth.GovernanceAuditAppender,
) error {
	if strings.TrimSpace(getenv(declarative.FileEnv)) == "" {
		return nil
	}
	tracer := otel.Tracer(localtelemetry.DefaultSignalName)
	ctx, span := tracer.Start(ctx, "auth.declarative_reconcile")
	defer span.End()

	keyring, err := secretcrypto.KeyringFromEnv(getenv)
	if errors.Is(err, secretcrypto.ErrKeyNotConfigured) {
		// A nil keyring is handed to the reconciler, which fails closed
		// with an actionable error if the file enables any provider and
		// stays a no-op when it enables none.
		keyring = nil
	} else if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("configure declarative provider secret keyring: %w", err)
	}

	store := pgstatus.NewIdentitySubjectStore(identityDB)
	store.SetProviderSecretKeyring(keyring)
	reconciler := &declarative.Reconciler{
		Store:   store,
		Keyring: keyring,
		Logger:  logger,
	}
	if auditAppender != nil {
		reconciler.Audit = auditAppender
	}
	if _, err := reconciler.ReconcileFromEnv(ctx, getenv); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("reconcile declarative auth providers: %w", err)
	}
	return nil
}

// startOIDCSessionRefresh starts the background OIDC active-session
// revocation refresh worker when configured (ESHU_AUTH_OIDC_SESSION_
// REFRESH_ENABLED). A nil worker (the feature is off) starts nothing. The
// worker runs on its own cancellable context; the drain closer cancels it
// and waits for Run to return before the pools close.
func startOIDCSessionRefresh(
	b *boot,
	getenv func(string) string,
	authDB *sql.DB,
	instruments *localtelemetry.Instruments,
	logger *slog.Logger,
) error {
	worker, err := auth.NewOIDCSessionRefreshWorker(getenv, authDB, instruments, logger)
	if err != nil {
		return fmt.Errorf("eshu-api: auth lifecycle: configure oidc session refresh: %w", err)
	}
	if worker == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()
	b.opened(authLifecycleCloser, func(closeCtx context.Context) {
		cancel()
		select {
		case <-done:
		case <-closeCtx.Done():
		}
	})
	logger.Info("oidc session refresh worker started",
		localtelemetry.EventAttr("auth.oidc.session_refresh.started"))
	return nil
}
