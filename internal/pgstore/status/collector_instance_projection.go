// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type collectorInstanceProjection struct {
	extensionHosted       bool
	scanInterval          time.Duration
	scanIntervalSet       bool
	scanIntervalMalformed bool
}

func isComponentActivationConfig(raw string) bool {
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
	if strings.TrimSpace(cfg.SchemaVersion) == "" && strings.TrimSpace(cfg.ComponentID) == "" {
		return false
	}
	return strings.TrimSpace(cfg.ComponentID) != "" || strings.TrimSpace(cfg.SchemaVersion) == "eshu.component.activation/v1"
}

func parseScanIntervalValue(rawValue json.RawMessage) (time.Duration, bool, error) {
	if len(rawValue) == 0 {
		return 0, false, nil
	}
	var text string
	trimmed := strings.TrimSpace(string(rawValue))
	if err := json.Unmarshal(rawValue, &text); err != nil || trimmed == "" || trimmed[0] != '"' {
		return 0, false, fmt.Errorf("scan_interval must be a duration string")
	}
	value := strings.TrimSpace(text)
	if value == "" {
		return 0, false, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, false, fmt.Errorf("scan_interval: %w", err)
	}
	return parsed, true, nil
}

func deriveCollectorInstanceProjection(canonicalConfiguration string, scanInterval sql.NullString) collectorInstanceProjection {
	projection := collectorInstanceProjection{
		extensionHosted: isComponentActivationConfig(canonicalConfiguration),
	}
	if !scanInterval.Valid {
		return projection
	}
	interval, set, err := parseScanIntervalValue(json.RawMessage(scanInterval.String))
	switch {
	case err != nil:
		projection.scanIntervalMalformed = true
	case set:
		projection.scanInterval = interval
		projection.scanIntervalSet = true
	}
	return projection
}
