// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// pinValidator returns the ValidateConnect chain every physical connection
// runs. Order: refuse a superuser login (a server parameter, so no query),
// refuse a standby, refuse a read-only primary, then run the validator the
// DSN itself produced. In pgx, target_session_attrs=read-write is nothing
// more than the read-write validator, so the pin is that setting made
// impossible to omit. The probe statements live inside pgx.
func pinValidator(parsed pgconn.ValidateConnectFunc) pgconn.ValidateConnectFunc {
	return func(ctx context.Context, conn *pgconn.PgConn) error {
		if conn.ParameterStatus("is_superuser") == "on" {
			return ErrSuperuser
		}
		if err := pgconn.ValidateConnectTargetSessionAttrsPrimary(ctx, conn); err != nil {
			return pinRefusal(ErrNotPrimary, pgconn.ErrStandbyConnection, err)
		}
		if err := pgconn.ValidateConnectTargetSessionAttrsReadWrite(ctx, conn); err != nil {
			return pinRefusal(ErrReadOnly, pgconn.ErrReadOnlyConnection, err)
		}
		if parsed != nil {
			return parsed(ctx, conn)
		}
		return nil
	}
}

// pinRefusal maps a pgx validator refusal to the package sentinel while
// keeping the pgx error matchable. Any other error (a transport failure
// during the probe) passes through unchanged.
func pinRefusal(sentinel, pgxErr, err error) error {
	if errors.Is(err, pgxErr) {
		return fmt.Errorf("%w: %w", sentinel, err)
	}
	return err
}
