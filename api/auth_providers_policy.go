// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
)

// failClosedPolicy wraps the store's sign-in policy port for one
// request. The handler consults it after the provider listing
// succeeds and, on a read error, fails OPEN (local login stays
// offered). The wrapper records the error so the lane can discard
// the handler answer and close to the local 503, and also answers
// RequireSSO=true on the error leg so no captured body can offer
// local login. It is per request and used by one goroutine, so it
// holds no lock.
type failClosedPolicy struct {
	inner authhttp.SignInPolicyReadStore
	err   error
}

// GetSignInPolicy implements authhttp.SignInPolicyReadStore.
func (p *failClosedPolicy) GetSignInPolicy(ctx context.Context, tenantID string) (authhttp.SignInPolicy, error) {
	policy, err := p.inner.GetSignInPolicy(ctx, tenantID)
	if err != nil {
		p.err = err
		return authhttp.SignInPolicy{RequireSSO: true}, err
	}
	return policy, nil
}
