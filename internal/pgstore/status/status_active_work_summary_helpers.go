// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/scalars"

	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/queue"
)

// add decodes one section row into the summary.
func (s *activeWorkSummary) add(section string, raw string) error {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var row map[string]any
	if err := decoder.Decode(&row); err != nil {
		return err
	}
	r := &activeWorkRow{fields: row}
	switch section {
	case activeWorkSectionStage:
		s.StageCounts = append(s.StageCounts, statuspkg.StageStatusCount{
			Stage:  r.text("stage"),
			Status: r.text("status"),
			Count:  r.count("count"),
		})
	case activeWorkSectionBacklog:
		s.DomainBacklogs = append(s.DomainBacklogs, statuspkg.DomainBacklog{
			Domain:      r.text("domain"),
			Outstanding: r.count("outstanding_count"),
			InFlight:    r.count("in_flight_count"),
			Retrying:    r.count("retrying_count"),
			DeadLetter:  r.count("dead_letter_count"),
			Failed:      r.count("failed_count"),
			OldestAge:   scalars.DurationFromSeconds(r.float("oldest_outstanding_age_seconds")),
		})
	case activeWorkSectionQueue:
		s.Queue = statuspkg.QueueSnapshot{
			Total:                                 r.count("total_count"),
			Outstanding:                           r.count("outstanding_count"),
			Pending:                               r.count("pending_count"),
			InFlight:                              r.count("in_flight_count"),
			Retrying:                              r.count("retrying_count"),
			Succeeded:                             r.count("succeeded_count"),
			DeadLetter:                            r.count("dead_letter_count"),
			Failed:                                r.count("failed_count"),
			ProvenanceEdgeIdentityUpgradeApplied:  r.flag("provenance_edge_identity_upgrade_applied"),
			ProvenanceEdgeIdentityUpgradeRequired: r.count("provenance_edge_identity_upgrade_required"),
			OldestOutstandingAge:                  scalars.DurationFromSeconds(r.float("oldest_outstanding_age_seconds")),
			OverdueClaims:                         r.count("overdue_claim_count"),
		}
	case activeWorkSectionBlockage:
		s.Blockages = append(s.Blockages, queue.Blockage{
			Stage:          r.text("stage"),
			Domain:         r.text("domain"),
			ConflictDomain: r.text("conflict_domain"),
			ConflictKey:    r.text("conflict_key"),
			HolderDomain:   r.optionalText("holder_domain"),
			Blocked:        r.count("blocked_count"),
			OldestAge:      scalars.DurationFromSeconds(r.float("oldest_blocked_age_seconds")),
		})
	case activeWorkSectionFailure:
		failure := queue.FailureSnapshot{
			Stage:          strings.TrimSpace(r.text("stage")),
			Domain:         strings.TrimSpace(r.text("domain")),
			Status:         strings.TrimSpace(r.text("status")),
			WorkItemID:     strings.TrimSpace(r.text("work_item_id")),
			ScopeID:        strings.TrimSpace(r.text("scope_id")),
			GenerationID:   strings.TrimSpace(r.text("generation_id")),
			FailureClass:   strings.TrimSpace(r.text("failure_class")),
			FailureMessage: strings.TrimSpace(r.text("failure_message")),
			FailureDetails: strings.TrimSpace(r.text("failure_details")),
		}
		updatedAt, err := r.timestamp("updated_at")
		if err != nil {
			return err
		}
		failure.UpdatedAt = updatedAt
		s.LatestFailure = &failure
	case activeWorkSectionMode:
		s.Mode = r.text("mode")
		if r.err == nil && s.Mode != activeWorkModeGrouped && s.Mode != activeWorkModeDetail {
			return fmt.Errorf("mode: want %q or %q, got %q", activeWorkModeGrouped, activeWorkModeDetail, s.Mode)
		}
		s.Estimate = r.float("estimate")
	default:
		return fmt.Errorf("unknown section %q", section)
	}
	return r.err
}

// activeWorkRow reads typed fields from one decoded section row and keeps the
// first conversion error.
type activeWorkRow struct {
	fields map[string]any
	err    error
}

// lookup returns the value for key, recording an error when the key is absent
// so a renamed or dropped SELECT alias fails loudly (the standalone reads'
// positional Scan did) instead of decoding as a zero value.
func (r *activeWorkRow) lookup(key string) (any, bool) {
	value, ok := r.fields[key]
	if !ok {
		r.fail(fmt.Errorf("missing key %q", key))
	}
	return value, ok
}

// fail records the first decode error on the row.
func (r *activeWorkRow) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *activeWorkRow) text(key string) string {
	value, ok := r.lookup(key)
	if !ok {
		return ""
	}
	text, isText := value.(string)
	if !isText {
		r.fail(fmt.Errorf("%s: want text, got %T", key, value))
	}
	return text
}

// optionalText reads a text field a stored row written before the field existed
// may lack: a missing key is empty, a wrongly typed value still fails the row.
func (r *activeWorkRow) optionalText(key string) string {
	if _, ok := r.fields[key]; !ok {
		return ""
	}
	return r.text(key)
}

func (r *activeWorkRow) flag(key string) bool {
	value, ok := r.lookup(key)
	if !ok {
		return false
	}
	flag, isBool := value.(bool)
	if !isBool {
		r.fail(fmt.Errorf("%s: want boolean, got %T", key, value))
	}
	return flag
}

// count reads a bigint/numeric count. The standalone reads scanned counts into
// int64 and converted to int.
func (r *activeWorkRow) count(key string) int {
	number := r.number(key)
	if number == "" {
		return 0
	}
	value, err := number.Int64()
	if err != nil {
		r.fail(fmt.Errorf("%s: %w", key, err))
	}
	return int(value)
}

// float reads a JSON number as float64: ages in seconds and the gate
// estimate. The standalone reads scanned age numerics into float64, which pgx
// converts with strconv.ParseFloat on the decimal text; parsing the jsonb
// number text the same way yields the same float.
func (r *activeWorkRow) float(key string) float64 {
	number := r.number(key)
	if number == "" {
		return 0
	}
	value, err := strconv.ParseFloat(number.String(), 64)
	if err != nil {
		r.fail(fmt.Errorf("%s: %w", key, err))
	}
	return value
}

// number reads a JSON number, recording an error for a missing key or any
// other JSON type.
func (r *activeWorkRow) number(key string) json.Number {
	value, ok := r.lookup(key)
	if !ok {
		return ""
	}
	number, isNumber := value.(json.Number)
	if !isNumber {
		r.fail(fmt.Errorf("%s: want number, got %T", key, value))
	}
	return number
}

// timestamp reads a timestamptz rendered by to_jsonb. JSON null yields the
// zero time, matching the standalone read's sql.NullTime handling; a missing
// key or a non-text value is an error.
func (r *activeWorkRow) timestamp(key string) (time.Time, error) {
	value, ok := r.lookup(key)
	if !ok || value == nil {
		return time.Time{}, nil
	}
	text, isText := value.(string)
	if !isText {
		return time.Time{}, fmt.Errorf("%s: want timestamp text, got %T", key, value)
	}
	parsed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: %w", key, err)
	}
	return parsed.UTC(), nil
}
