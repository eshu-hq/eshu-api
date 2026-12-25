// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package resultshape

import (
	"context"

	wrs "github.com/eshu-hq/eshu-sdk/wirecontract/resultshape"
)

// Mode is the wire layout of a tools/call result.
type Mode = wrs.Mode

const (
	// Dual sends the text summary, embedded resource, and structuredContent.
	Dual = wrs.Dual
	// Structured sends one text summary and structuredContent.
	Structured = wrs.Structured
)

// Parse maps a raw setting to a Mode.
func Parse(raw string) (Mode, error) {
	return wrs.Parse(raw)
}

// OrDual returns mode when it is Dual or Structured, and Dual otherwise.
func OrDual(mode Mode) Mode {
	return wrs.OrDual(mode)
}

// WithOverride stores mode as the result shape override in ctx.
func WithOverride(ctx context.Context, mode Mode) context.Context {
	return wrs.WithOverride(ctx, mode)
}

// FromContext returns any result shape override stored in ctx.
func FromContext(ctx context.Context) (Mode, bool) {
	return wrs.FromContext(ctx)
}
