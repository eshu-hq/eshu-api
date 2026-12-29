// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package storespans is the stdlib-only store-query span seam: the
// OTel-style (db.system, db.operation) pair plus a span name,
// recorded through the request context so the zero-core harness can
// assert store evidence without importing OTEL before that
// dependency lands. Production store-backed leaves emit through
// RecordStoreSpan on their query path; outside an instrumented chain
// the emit is a nil-safe no-op, so prod paths stay safe with no
// recorder attached.
package storespans
