// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

// Delta-union ACTIVE-read bounds (deltaunion.go): the two fail-closed
// caps and their unit texts. Split out of deltaunion.go to keep both
// files under the repository 500-line cap.

// DefaultDeltaUnionFactRowCap bounds one ACTIVE read to 300,000 fact
// rows. Sizing (recorded in docs/decisions/admin-p0-census.md #169):
// cap = floor(0.5 x pod memory limit / (admission x peak bytes per
// row)) with a 2Gi limit, admission 2, and 1662 B/row, the worst
// measured peak live heap (831 B/row, BenchmarkDeltaUnionFactRowBytes)
// doubled for the GOGC=100 heap goal: floor(1073741824 / 3324) =
// 323,026, rounded down.
const DefaultDeltaUnionFactRowCap = 300000

// DeltaUnionFactRowCapUnit is the unit text of the fact-row cap error.
// With AtLeast set (apilib v0.5.2) it renders as core's lower-bound
// text: "covers at least N fact rows, past the M cap".
const DeltaUnionFactRowCapUnit = "fact rows"

// DefaultDeltaUnionScopeCap bounds the active scopes one ACTIVE read
// lists, mirroring core's defaultMaxDeltaUnionActiveScopes (#12300):
// the generations query asks for cap+1 rows and one row past the cap
// fails closed with a scopes cap error instead of silently truncating
// the tail.
const DefaultDeltaUnionScopeCap = 2000

// DeltaUnionScopeCapUnit is the unit text of the scope cap error.
const DeltaUnionScopeCapUnit = "scopes"

// scopeCap returns the configured scope cap, or the default.
func (s *Store) scopeCap() int {
	if s.deltaUnionScopeCap > 0 {
		return s.deltaUnionScopeCap
	}
	return DefaultDeltaUnionScopeCap
}

// factRowCap returns the configured cap, or the default.
func (s *Store) factRowCap() int {
	if s.deltaUnionFactRowCap > 0 {
		return s.deltaUnionFactRowCap
	}
	return DefaultDeltaUnionFactRowCap
}
