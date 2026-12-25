// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package metricsenv

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/scope"
)

// CollectorMode describes the operating mode of a collector instance.
type CollectorMode string

// DesiredCollectorInstance captures one collector instance declaration parsed
// from ESHU_COLLECTOR_INSTANCES_JSON (Seam 9: inlined from internal/workflow
// so eshu-api never pulls the core workflow coordinator package).
type DesiredCollectorInstance struct {
	InstanceID    string
	CollectorKind scope.CollectorKind
	Mode          CollectorMode
	Enabled       bool
	Bootstrap     bool
	ClaimsEnabled bool
	DisplayName   string
	Configuration string
}

type desiredCollectorInstanceConfig struct {
	InstanceID    string          `json:"instance_id"`
	CollectorKind string          `json:"collector_kind"`
	Mode          string          `json:"mode"`
	Enabled       bool            `json:"enabled"`
	Bootstrap     bool            `json:"bootstrap"`
	ClaimsEnabled bool            `json:"claims_enabled"`
	DisplayName   string          `json:"display_name"`
	Configuration json.RawMessage `json:"configuration"`
}

// ParseDesiredCollectorInstancesJSON parses operator-supplied collector
// instance JSON into desired collector instance entries.
func ParseDesiredCollectorInstancesJSON(raw string) ([]DesiredCollectorInstance, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}

	var decoded []desiredCollectorInstanceConfig
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return nil, fmt.Errorf("parse collector instances JSON: %w", err)
	}

	instances := make([]DesiredCollectorInstance, 0, len(decoded))
	for _, candidate := range decoded {
		instance := DesiredCollectorInstance{
			InstanceID:    strings.TrimSpace(candidate.InstanceID),
			CollectorKind: scope.CollectorKind(strings.TrimSpace(candidate.CollectorKind)),
			Mode:          CollectorMode(strings.TrimSpace(candidate.Mode)),
			Enabled:       candidate.Enabled,
			Bootstrap:     candidate.Bootstrap,
			ClaimsEnabled: candidate.ClaimsEnabled,
			DisplayName:   strings.TrimSpace(candidate.DisplayName),
			Configuration: string(candidate.Configuration),
		}
		if strings.TrimSpace(instance.Configuration) == "" {
			instance.Configuration = "{}"
		}
		instances = append(instances, instance)
	}
	return instances, nil
}
