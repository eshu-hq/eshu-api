// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"testing"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// TestErrorAccessorsExposeOnlyClosedLabels pins the method surface the
// delta-union route logs through: the closed reason and the Neo.* code,
// never driver text.
func TestErrorAccessorsExposeOnlyClosedLabels(t *testing.T) {
	t.Parallel()

	read := &ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: reasonDeadline, Code: "Neo.ClientError.Transaction.TransactionTimedOut"}
	if read.GraphReason() != reasonDeadline || read.GraphStatusCode() != "Neo.ClientError.Transaction.TransactionTimedOut" {
		t.Errorf("ReadError accessors = (%q, %q)", read.GraphReason(), read.GraphStatusCode())
	}
	overflow := &OverflowError{Cap: 4}
	if overflow.GraphReason() != "overflow" || overflow.GraphStatusCode() != "" {
		t.Errorf("OverflowError accessors = (%q, %q)", overflow.GraphReason(), overflow.GraphStatusCode())
	}
}
