// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

// Pool ceilings per operation. The floor is 2 because a pool of 1
// serializes an operation per replica and would deadlock any handler that
// takes a second connection while it holds one.
const (
	// DefaultMaxConns is the ceiling used when MAX_CONNS is not given.
	DefaultMaxConns = 2
	// MinMaxConns is the smallest ceiling LoadConfig accepts.
	MinMaxConns = 2
)

// The primary-line budget inputs live in internal/poolbudget
// (PrimaryLine), the single live source every primary-line pool family
// sizes against. LoadConfig validates this package's demand alone; the
// boot re-validates it summed with the other primary-line pools.
