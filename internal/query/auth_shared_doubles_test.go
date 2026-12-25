// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"

	"github.com/eshu-hq/eshu-api/internal/query/testutil"
)

// fakeScopedTokenResolver adapts testutil.FakeScopedTokenResolver to the
// lowercase field names package query's scoped-token tests use.
type fakeScopedTokenResolver struct {
	context AuthContext
	ok      bool
	err     error

	delegate testutil.FakeScopedTokenResolver
}

func (f *fakeScopedTokenResolver) ResolveScopedToken(
	ctx context.Context,
	token string,
) (AuthContext, bool, error) {
	return f.delegate.ResolveAnswering(ctx, token, f.context, f.ok, f.err)
}
