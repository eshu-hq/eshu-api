// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package telemetry provides eshu-api's slim OpenTelemetry and Prometheus
// telemetry facade built on github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract
// and github.com/eshu-hq/eshu-api/internal/otelsdk (Refs eshu-hq/eshu-api#890).
//
// It re-exports the shared span, log-key, metric-dimension, and logging
// contracts from runtimecontract/telemetrycontract and exposes only the
// query, auth, ask, read-store, and admin-mutation Instruments subset
// required by eshu-api, avoiding core's pipeline-only telemetry footprint.
//
// All recording helpers and *Instruments methods are nil-receiver and
// nil-instrument safe.
package telemetry
