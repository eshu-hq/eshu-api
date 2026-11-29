// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

// ConnectObserver receives one call per failed pool connect: the pool
// that failed and the closed adminwrite reason label its ConnectError
// carries. It runs on the goroutine that dialed, which can be
// database/sql's background opener, so it must be safe for concurrent
// use and must not block.
type ConnectObserver func(pool Pool, reason string)

// SetConnectObserver installs fn as the connect-failure observer, or
// clears it when fn is nil. It binds late: the boot opens the pools
// before the OTEL providers exist and sets the observer once they do
// (cmd/eshu-api/auth_g2_boot.go). Nothing is missed in between, because
// the pools never dial before first use. It is safe to call
// concurrently with connects. A nil p, or a Pools not built by Open, is
// a no-op.
func (p *Pools) SetConnectObserver(fn ConnectObserver) {
	if p == nil || p.observer == nil {
		return
	}
	if fn == nil {
		p.observer.Store(nil)
		return
	}
	p.observer.Store(&fn)
}

// connectFailed reports one failed connect to the observer, if any. It
// runs only on the failure path, so a healthy connect pays nothing.
func (p *Pools) connectFailed(pool Pool, reason string) {
	if p.observer == nil {
		return
	}
	if fn := p.observer.Load(); fn != nil {
		(*fn)(pool, reason)
	}
}
