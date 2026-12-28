// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package bootstrapauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/crypto/bcrypt"

	"github.com/eshu-hq/eshu-api/internal/auth"
	pgstatus "github.com/eshu-hq/eshu-api/internal/pgstore/auth"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/secretcrypto"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// Bootstrap identity seeding (epic #4962). The self-hosted deployment model
// is single-tenant: the bootstrap admin always lands in the fixed
// (tenant_id, workspace_id) slot. There is no per-deployment override env
// pair for it; the env surface is ESHU_ADMIN_USERNAME/PASSWORD[_FILE] and
// ESHU_AUTH_BOOTSTRAP_MODE.
const (
	bootstrapAdminDefaultLoginID = "admin"
	bootstrapAdminMFAFactorKind  = "recovery_code"

	adminUsernameEnv     = "ESHU_ADMIN_USERNAME"
	adminPasswordEnv     = "ESHU_ADMIN_PASSWORD"      // #nosec G101 -- environment variable name, not a credential
	adminPasswordFileEnv = "ESHU_ADMIN_PASSWORD_FILE" // #nosec G101 -- environment variable name, not a credential

	generatedPasswordBytes     = 24
	generatedRecoveryCodeBytes = 20
)

// SeedAdminBootstrap runs the bootstrap identity seeding stage once per
// process startup, after stores exist and before serving traffic. It never
// re-generates an existing admin: BootstrapLocalIdentity's own
// advisory-locked check-then-insert is the single source of truth, so a
// restart before first login is idempotent by construction.
func SeedAdminBootstrap(
	ctx context.Context,
	identityDB db.ExecQueryer,
	getenv func(string) string,
	instruments *telemetry.Instruments,
	logger *slog.Logger,
	auditAppender GovernanceAuditAppender,
) error {
	tracer := otel.Tracer(telemetry.DefaultSignalName)
	ctx, span := tracer.Start(ctx, "auth.bootstrap_seed")
	defer span.End()

	mode, err := auth.LoadBootstrapMode(getenv)
	if err != nil {
		return finishSeed(ctx, span, instruments, logger, auditAppender, "error", err)
	}
	store := pgstatus.NewIdentitySubjectStore(identityDB)
	now := time.Now().UTC()
	tenantCount, err := store.ReconcileBuiltInAuthorizationCatalog(ctx)
	if err != nil {
		return finishSeed(ctx, span, instruments, logger, auditAppender, "error",
			fmt.Errorf("reconcile authorization catalog: %w", err))
	}
	if logger != nil {
		logger.InfoContext(ctx, "authorization catalog reconciliation complete",
			"tenant_count", tenantCount,
		)
	}

	username, password, ok, err := adminCredentialFromEnv(getenv)
	if err != nil {
		return finishSeed(ctx, span, instruments, logger, auditAppender, "error", err)
	}
	if ok {
		outcome, err := seedAdminFromEnv(ctx, store, username, password, now, logger)
		return finishSeed(ctx, span, instruments, logger, auditAppender, outcome, err)
	}
	switch mode {
	case auth.BootstrapModeSSOOnly, auth.BootstrapModeDisabled:
		if logger != nil {
			logger.Info("local admin bootstrap seeding skipped",
				telemetry.EventAttr("auth.bootstrap_seed.skipped"), slog.String("mode", mode))
		}
		return finishSeed(ctx, span, instruments, logger, auditAppender, "skipped_"+mode, nil)
	case auth.BootstrapModeGenerated:
		outcome, err := seedAdminGenerated(ctx, store, getenv, now, logger, instruments, auditAppender)
		return finishSeed(ctx, span, instruments, logger, auditAppender, outcome, err)
	default:
		return finishSeed(ctx, span, instruments, logger, auditAppender, "error",
			fmt.Errorf("unsupported bootstrap mode %q", mode))
	}
}

// seedAdminFromEnv seeds the first local admin from
// ESHU_ADMIN_USERNAME/PASSWORD. It generates and prints a one-time MFA
// recovery code but never seals a bootstrap-credential envelope: the
// operator already holds the password in their own environment.
func seedAdminFromEnv(
	ctx context.Context,
	store *pgstatus.IdentitySubjectStore,
	username, password string,
	now time.Time,
	logger *slog.Logger,
) (string, error) {
	recoveryCode, recoveryHash, err := generateSecret(generatedRecoveryCodeBytes)
	if err != nil {
		return "error", fmt.Errorf("generate bootstrap recovery code: %w", err)
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "error", fmt.Errorf("hash bootstrap admin password: %w", err)
	}
	record := newLocalIdentityRecord(username, string(passwordHash), []string{recoveryHash}, now, true)
	if err := store.BootstrapLocalIdentity(ctx, record); err != nil {
		if errors.Is(err, pgstatus.ErrLocalIdentityBootstrapCompleted) {
			logAlreadyProvisioned(logger)
			return "sealed_existing", nil
		}
		return "error", fmt.Errorf("bootstrap local admin from env: %w", err)
	}
	printBootstrapBanner(bannerLines{
		Username:     username,
		RecoveryCode: recoveryCode,
		EnvSeeded:    true,
	})
	return "seeded_env", nil
}

// seedAdminGenerated seeds the first local admin with a crypto/rand-generated
// password and recovery code, sealing the bundle into
// identity_bootstrap_credentials. It requires a configured DEK: a generated
// admin with no retrievable credential would be a lockout.
func seedAdminGenerated(
	ctx context.Context,
	store *pgstatus.IdentitySubjectStore,
	getenv func(string) string,
	now time.Time,
	logger *slog.Logger,
	instruments *telemetry.Instruments,
	auditAppender GovernanceAuditAppender,
) (string, error) {
	exists, err := store.HasBootstrappedLocalIdentity(ctx)
	if err != nil {
		return "error", fmt.Errorf("check existing local identities: %w", err)
	}
	if exists {
		logAlreadyProvisioned(logger)
		return "sealed_existing", nil
	}
	keyring, err := secretcrypto.KeyringFromEnv(getenv)
	if err != nil {
		return "error", fmt.Errorf(
			"ESHU_AUTH_BOOTSTRAP_MODE=generated requires a configured data-encryption key: %w", err)
	}
	username := strings.TrimSpace(getenv(adminUsernameEnv))
	if username == "" {
		username = bootstrapAdminDefaultLoginID
	}
	password, _, err := generateSecret(generatedPasswordBytes)
	if err != nil {
		return "error", fmt.Errorf("generate bootstrap admin password: %w", err)
	}
	recoveryCode, recoveryHash, err := generateSecret(generatedRecoveryCodeBytes)
	if err != nil {
		return "error", fmt.Errorf("generate bootstrap recovery code: %w", err)
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "error", fmt.Errorf("hash bootstrap admin password: %w", err)
	}
	record := newLocalIdentityRecord(username, string(passwordHash), []string{recoveryHash}, now, false)
	// #nosec G117 -- bootstrap credential sealed immediately via keyring.Seal; only the sealed envelope, hashes, and key ID persist, never the plaintext payload.
	payload, err := json.Marshal(struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		RecoveryCode string `json:"recovery_code"`
	}{Username: username, Password: password, RecoveryCode: recoveryCode})
	if err != nil {
		return "error", fmt.Errorf("encode bootstrap credential payload: %w", err)
	}
	aad := pgstatus.BootstrapCredentialAAD(pgstatus.BootstrapAdminTenantID, pgstatus.BootstrapAdminWorkspaceID)
	sealed, err := keyring.Seal(payload, aad)
	recordSecretSealResult(ctx, instruments, err)
	if err != nil {
		return "error", fmt.Errorf("seal bootstrap credential: %w", err)
	}
	keyID := secretcrypto.EnvelopeKeyID(sealed)
	if keyID == "" {
		return "error", fmt.Errorf("resolve sealed bootstrap credential key id: malformed sealed envelope")
	}
	inserted, err := store.GenerateBootstrapAdminWithCredential(ctx, record, pgstatus.BootstrapCredentialSeal{
		TenantID:         pgstatus.BootstrapAdminTenantID,
		WorkspaceID:      pgstatus.BootstrapAdminWorkspaceID,
		SubjectIDHash:    record.SubjectIDHash,
		UsernameHash:     IdentityHash(username),
		SealedCredential: sealed,
		KeyID:            keyID,
		GeneratedAt:      now,
	})
	if err != nil {
		if errors.Is(err, pgstatus.ErrLocalIdentityBootstrapCompleted) {
			logAlreadyProvisioned(logger)
			return "sealed_existing", nil
		}
		auditCredentialGenerated(ctx, auditAppender, keyID, err)
		return "error", fmt.Errorf("bootstrap generated local admin with credential: %w", err)
	}
	auditCredentialGenerated(ctx, auditAppender, keyID, nil)
	recordCredentialGenerated(ctx, instruments, inserted)
	if !inserted {
		if logger != nil {
			logger.Warn("bootstrap credential row already existed for a freshly bootstrapped admin",
				telemetry.EventAttr("auth.bootstrap_seed.credential_conflict"))
		}
		logAlreadyProvisioned(logger)
		return "generated", nil
	}
	printBootstrapBanner(bannerLines{
		Username:     username,
		Password:     password,
		RecoveryCode: recoveryCode,
		EnvSeeded:    false,
	})
	return "generated", nil
}

// finishSeed records the seed span status and outcome counter, returning the
// original error unchanged.
func finishSeed(
	ctx context.Context,
	span trace.Span,
	instruments *telemetry.Instruments,
	logger *slog.Logger,
	auditAppender GovernanceAuditAppender,
	outcome string,
	err error,
) error {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		if logger != nil {
			logger.Error("bootstrap identity seeding failed",
				telemetry.EventAttr("auth.bootstrap_seed.error"), slog.String("error", err.Error()))
		}
	}
	if instruments != nil && instruments.AuthBootstrapSeedTotal != nil {
		instruments.AuthBootstrapSeedTotal.Add(ctx, 1, metric.WithAttributes(
			attribute.String(telemetry.MetricDimensionOutcome, outcome),
		))
	}
	auditModeChoice(ctx, auditAppender, outcome)
	return err
}

// newLocalIdentityRecord builds the hash-only owner record. mustChangePassword
// forces rotation before this credential can obtain a session (env-seeded
// path only; the generated path goes through the setup wizard instead).
func newLocalIdentityRecord(
	username, passwordHash string,
	recoveryCodeHashes []string,
	now time.Time,
	mustChangePassword bool,
) pgstatus.LocalIdentityBootstrapRecord {
	userID := newBootstrapID()
	factorID := newBootstrapID()
	return pgstatus.LocalIdentityBootstrapRecord{
		TenantID:               pgstatus.BootstrapAdminTenantID,
		WorkspaceID:            pgstatus.BootstrapAdminWorkspaceID,
		UserID:                 userID,
		SubjectIDHash:          IdentityHash(username),
		ProfileHandleHash:      IdentityHash(username),
		PasswordHash:           passwordHash,
		PasswordAlgorithm:      "bcrypt",
		PasswordParametersHash: IdentityHash("bcrypt"),
		MFAFactorID:            factorID,
		MFAFactorKind:          bootstrapAdminMFAFactorKind,
		RecoveryCodeHashes:     recoveryCodeHashes,
		PolicyRevisionHash:     IdentityHash(pgstatus.BootstrapAdminTenantID + ":" + pgstatus.BootstrapAdminWorkspaceID),
		CreatedAt:              now,
		MustChangePassword:     mustChangePassword,
	}
}

// adminCredentialFromEnv reads ESHU_ADMIN_USERNAME plus
// ESHU_ADMIN_PASSWORD/ESHU_ADMIN_PASSWORD_FILE (file takes precedence).
// An unreadable ESHU_ADMIN_PASSWORD_FILE fails closed with an error rather
// than silently discarding the configured credential. ok is true only when
// both a username and a password resolved.
func adminCredentialFromEnv(getenv func(string) string) (username, password string, ok bool, err error) {
	username = auth.EnvOrEmpty(getenv, adminUsernameEnv)
	if path := auth.EnvOrEmpty(getenv, adminPasswordFileEnv); path != "" {
		data, readErr := os.ReadFile(path) // #nosec G304 -- path is operator-controlled via env, not request input
		if readErr != nil {
			return "", "", false, fmt.Errorf("read %s: %w", adminPasswordFileEnv, readErr)
		}
		password = strings.TrimSpace(string(data))
		if password == "" {
			return "", "", false, fmt.Errorf("%s is empty", adminPasswordFileEnv)
		}
	} else {
		password = auth.EnvOrEmpty(getenv, adminPasswordEnv)
	}
	return username, password, username != "" && password != "", nil
}

// generateSecret returns a fresh crypto/rand base64url secret of n raw bytes
// plus its IdentityHash.
func generateSecret(n int) (secret, hash string, err error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate bootstrap secret: %w", err)
	}
	secret = base64.RawURLEncoding.EncodeToString(buf)
	return secret, IdentityHash(secret), nil
}

func newBootstrapID() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	return "id_" + hex.EncodeToString(buf[:])
}

// recordSecretSealResult records one eshu_dp_auth_secret_seal_total
// observation for the bootstrap-credential seal operation.
func recordSecretSealResult(ctx context.Context, instruments *telemetry.Instruments, err error) {
	if instruments == nil || instruments.AuthSecretSealTotal == nil {
		return
	}
	result := "success"
	if err != nil {
		result = "error"
	}
	instruments.AuthSecretSealTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String(telemetry.MetricDimensionOperation, "onetime_admin_credential"),
		attribute.String(telemetry.MetricDimensionResult, result),
	))
}

// recordCredentialGenerated records one
// eshu_dp_auth_bootstrap_credential_generated_total observation.
func recordCredentialGenerated(ctx context.Context, instruments *telemetry.Instruments, inserted bool) {
	if instruments == nil || instruments.AuthBootstrapCredentialGeneratedTotal == nil {
		return
	}
	result := "already_provisioned"
	if inserted {
		result = "generated"
	}
	instruments.AuthBootstrapCredentialGeneratedTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String(telemetry.MetricDimensionResult, result),
	))
}

func logAlreadyProvisioned(logger *slog.Logger) {
	if logger == nil {
		return
	}
	logger.Info(
		"local admin identity already provisioned; retrieve the bootstrap credential with `eshu admin initial-credential`",
		telemetry.EventAttr("auth.bootstrap_seed.already_provisioned"),
	)
}

// bannerLines carries the one-time plaintext printed to the startup log.
// This, the `eshu admin initial-credential` CLI, and the operator-managed
// Helm secret are the only three surfaces that ever see this plaintext.
type bannerLines struct {
	Username     string
	Password     string
	RecoveryCode string
	EnvSeeded    bool
}

// bannerWriter is the one-time banner's destination. Production always
// writes to stderr; tests substitute io.Discard or a buffer.
var bannerWriter io.Writer = os.Stderr

func printBootstrapBanner(lines bannerLines) {
	var b strings.Builder
	b.WriteString("\n================ ESHU BOOTSTRAP ADMIN CREDENTIAL (one-time) ================\n")
	fmt.Fprintf(&b, "username:      %s\n", lines.Username)
	if !lines.EnvSeeded {
		fmt.Fprintf(&b, "password:      %s\n", lines.Password)
	}
	fmt.Fprintf(&b, "recovery code: %s\n", lines.RecoveryCode)
	if lines.EnvSeeded {
		b.WriteString("(password was set via ESHU_ADMIN_PASSWORD; only the MFA recovery code is generated)\n")
	} else {
		b.WriteString("Retrieve this again with: eshu admin initial-credential\n")
	}
	b.WriteString("This banner will not be shown again. Save these values now.\n")
	b.WriteString("==============================================================================\n")
	_, _ = fmt.Fprint(bannerWriter, b.String())
}
