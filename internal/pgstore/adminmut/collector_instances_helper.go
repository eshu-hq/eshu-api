// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/collector"
)

const (
	defaultCoordinatorRecentFailureWindow = 30 * time.Minute
	defaultReconcileInterval              = 30 * time.Second
	terminalFailureWindowCycles           = 3
	componentActivationConfigSchema       = "eshu.component.instance.v1"
)

const workflowCoordinatorCollectorInstancesQuery = `
SELECT
    instance_id,
    collector_kind,
    mode,
    enabled,
    bootstrap,
    claims_enabled,
    COALESCE(display_name, ''),
    last_observed_at,
    updated_at,
    deactivated_at,
    (configuration->'scan_interval')::text,
    configuration::text
FROM collector_instances
ORDER BY collector_kind ASC, instance_id ASC
`

func terminalFailureCutoff(asOf time.Time, scanInterval time.Duration) time.Time {
	if scanInterval <= 0 {
		scanInterval = defaultReconcileInterval
	}
	window := time.Duration(math.MaxInt64)
	if scanInterval <= window/terminalFailureWindowCycles {
		window = terminalFailureWindowCycles * scanInterval
	}
	window = max(window, defaultCoordinatorRecentFailureWindow)
	return asOf.UTC().Add(-window)
}

func isComponentActivationConfiguration(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	var cfg struct {
		SchemaVersion string `json:"schema_version"`
		ComponentID   string `json:"component_id"`
	}
	if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
		return true
	}
	if strings.TrimSpace(cfg.ComponentID) != "" {
		return true
	}
	return strings.TrimSpace(cfg.SchemaVersion) == componentActivationConfigSchema
}

func parseScanIntervalValue(raw sql.NullString) (time.Duration, bool, bool) {
	if !raw.Valid {
		return 0, false, false
	}
	trimmed := strings.TrimSpace(raw.String)
	if trimmed == "" {
		return 0, false, false
	}
	if trimmed[0] != '"' {
		return 0, false, true
	}
	var text string
	if err := json.Unmarshal([]byte(trimmed), &text); err != nil {
		return 0, false, true
	}
	value := strings.TrimSpace(text)
	if value == "" {
		return 0, false, false
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, false, true
	}
	return parsed, true, false
}

func listCoordinatorCollectorInstances(ctx context.Context, queryer db.Queryer) ([]collector.InstanceSummary, error) {
	rows, err := queryer.QueryContext(ctx, workflowCoordinatorCollectorInstancesQuery)
	if err != nil {
		return nil, fmt.Errorf("list coordinator collector instances: %w", err)
	}
	defer func() { _ = rows.Close() }()

	instances := make([]collector.InstanceSummary, 0)
	var malformedScanIntervals []string
	for rows.Next() {
		var instance collector.InstanceSummary
		var deactivatedAt sql.NullTime
		var scanInterval sql.NullString
		var configuration string
		if err := rows.Scan(
			&instance.InstanceID,
			&instance.CollectorKind,
			&instance.Mode,
			&instance.Enabled,
			&instance.Bootstrap,
			&instance.ClaimsEnabled,
			&instance.DisplayName,
			&instance.LastObservedAt,
			&instance.UpdatedAt,
			&deactivatedAt,
			&scanInterval,
			&configuration,
		); err != nil {
			return nil, fmt.Errorf("list coordinator collector instances: %w", err)
		}
		instance.ExtensionHosted = isComponentActivationConfiguration(configuration)
		if deactivatedAt.Valid {
			instance.DeactivatedAt = deactivatedAt.Time.UTC()
		}
		interval, _, malformed := parseScanIntervalValue(scanInterval)
		if malformed {
			malformedScanIntervals = append(malformedScanIntervals, instance.InstanceID)
		}
		instance.ScanInterval = interval
		instances = append(instances, instance)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list coordinator collector instances: %w", err)
	}
	if len(malformedScanIntervals) > 0 {
		slog.DebugContext(ctx, "collector scan_interval unreadable; terminal failure window uses the floor",
			slog.Int("malformed_scan_interval_instances", len(malformedScanIntervals)),
			slog.Any("collector_instance_ids", malformedScanIntervals),
			slog.Duration("window_floor", defaultCoordinatorRecentFailureWindow))
	}
	return instances, nil
}
