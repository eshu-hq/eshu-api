// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package resultshape

import (
	"context"
	"testing"
)

func TestResultShapeDelegatesToWirecontract(t *testing.T) {
	t.Parallel()

	mode, err := Parse("structured")
	if err != nil || mode != Structured {
		t.Fatalf("Parse(structured) = (%q, %v)", mode, err)
	}
	if OrDual("") != Dual || OrDual(Structured) != Structured {
		t.Fatal("OrDual mismatch")
	}
	ctx := WithOverride(context.Background(), Structured)
	got, ok := FromContext(ctx)
	if !ok || got != Structured {
		t.Fatalf("FromContext = (%q, %v)", got, ok)
	}
}
