// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package poolbudget

import (
	"fmt"
	"math"
)

// Budget pins the global connection arithmetic from ADR-0002: the
// chart sets a per-replica ceiling such that the whole fleet plus the
// standing core-api consumers and headroom fits the server's
// max_connections. A bare per-pod number is not a budget; Validate
// rejects anything that does not carry the multiplier math.
//
// The same formula validates the primary line (read-write pool plus
// core-api budget) and the replica line (read-list pool): only the
// inputs differ.
type Budget struct {
	// ServerMaxConnections is the PostgreSQL max_connections of the
	// server this line targets. Zero or negative fails closed:
	// without a measured ceiling no budget is safe.
	ServerMaxConnections int
	// CoreAPIBudget reserves connections for the standing core-api
	// consumers sharing the server. Zero on the replica line.
	CoreAPIBudget int
	// Headroom reserves connections for ops (migrations, psql).
	Headroom int
	// MaxReplicas is the maximum steady-state eshu-api replica
	// count the chart allows (the HPA ceiling when autoscaling
	// lands; the Deployment replica count until then).
	MaxReplicas int
	// SurgeReplicas is the extra pods a rollout may add above
	// MaxReplicas (maxSurge).
	SurgeReplicas int
	// PerReplicaMaxConns is the per-pod pool ceiling being sized.
	PerReplicaMaxConns int
}

// Formula publishes the arithmetic Validate enforces, so chart
// comments and the PR body can quote it instead of a magic number.
func (b Budget) Formula() string {
	return "PerReplicaMaxConns x (MaxReplicas + SurgeReplicas) + CoreAPIBudget + Headroom <= ServerMaxConnections"
}

// Total is the fleet-wide connection demand this budget implies. Every
// add and multiply saturates at math.MaxInt (or math.MinInt), so an
// oversized ceiling reads as an oversized demand instead of wrapping
// negative and slipping under ServerMaxConnections.
func (b Budget) Total() int {
	replicas := SaturatingAdd(b.MaxReplicas, b.SurgeReplicas)
	fleet := SaturatingMul(b.PerReplicaMaxConns, replicas)
	return SaturatingAdd(SaturatingAdd(fleet, b.CoreAPIBudget), b.Headroom)
}

// SaturatingAdd returns a+b clamped to [math.MinInt, math.MaxInt]. It
// never wraps.
func SaturatingAdd(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	if b < 0 && a < math.MinInt-b {
		return math.MinInt
	}
	return a + b
}

// SaturatingMul returns a*b clamped to [math.MinInt, math.MaxInt]. It
// never wraps.
func SaturatingMul(a, b int) int {
	if a == 0 || b == 0 {
		return 0
	}
	p := a * b
	if (a == -1 && b == math.MinInt) || (b == -1 && a == math.MinInt) || p/b != a {
		if (a > 0) == (b > 0) {
			return math.MaxInt
		}
		return math.MinInt
	}
	return p
}

// Validate fails closed on any budget that overflows the server
// ceiling or rests on unmeasured inputs.
func (b Budget) Validate() error {
	if b.ServerMaxConnections <= 0 {
		return fmt.Errorf("poolbudget: server max_connections unknown, refusing to size pools")
	}
	if b.MaxReplicas < 0 || b.SurgeReplicas < 0 {
		return fmt.Errorf("poolbudget: negative replica counts (max=%d surge=%d)", b.MaxReplicas, b.SurgeReplicas)
	}
	if b.PerReplicaMaxConns <= 0 {
		return fmt.Errorf("poolbudget: per-replica ceiling must be positive")
	}
	if b.CoreAPIBudget < 0 || b.Headroom < 0 {
		return fmt.Errorf("poolbudget: negative shared budget entry (core=%d headroom=%d) would shrink demand and void the formula",
			b.CoreAPIBudget, b.Headroom)
	}
	if total := b.Total(); total > b.ServerMaxConnections {
		return fmt.Errorf("poolbudget: pool demand %d exceeds server max_connections %d (%s)",
			total, b.ServerMaxConnections, b.Formula())
	}
	return nil
}
