// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contract

import "github.com/eshu-hq/eshu-api/internal/query/metrics"

func init() {
	register(metricsTimeSeriesCapability, metrics.Support())
}
