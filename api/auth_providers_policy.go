// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// failClosedPolicy wraps the store's sign-in policy port for one
// request. The library consults it after the provider listing
// succeeds and, on a read error, fails OPEN (local login stays
// offered). The wrapper records the error so the lane can discard
// the library answer and close to the local 503, and also answers
// RequireSSO=true on the error leg so no captured body can offer
// local login. It is per request and used by one goroutine, so it
// holds no lock.
type failClosedPolicy struct {
	inner coreserve.SignInPolicyReadStore
	err   error
}

// GetSignInPolicy implements coreserve.SignInPolicyReadStore.
func (p *failClosedPolicy) GetSignInPolicy(ctx context.Context, tenantID string) (coreserve.SignInPolicy, error) {
	policy, err := p.inner.GetSignInPolicy(ctx, tenantID)
	if err != nil {
		p.err = err
		return coreserve.SignInPolicy{RequireSSO: true}, err
	}
	return policy, nil
}
