// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/status/summary"
	statestore "github.com/eshu-hq/eshu-api/internal/pgstore/terraform/state"
	coordinatorsnapshot "github.com/eshu-hq/eshu-api/internal/pgstore/workflow/snapshot"
	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/queue"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/tfstate"
)

// decodeActiveWorkEntries decodes stored entries with the live read's decoder.
func decodeActiveWorkEntries(entries []summary.Entry) (activeWorkSummary, error) {
	work := activeWorkSummary{
		StageCounts:    []statuspkg.StageStatusCount{},
		DomainBacklogs: []statuspkg.DomainBacklog{},
		Blockages:      []queue.Blockage{},
	}
	for _, entry := range entries {
		if err := work.add(entry.Section, entry.JSON); err != nil {
			return activeWorkSummary{}, fmt.Errorf("decode stored active work summary %s row %d: %w", entry.Section, entry.Ordinal, err)
		}
	}
	return work, nil
}

// clone returns a copy that shares no slice or pointer with s.
func (s activeWorkSummary) clone() activeWorkSummary {
	s.StageCounts = slices.Clone(s.StageCounts)
	s.DomainBacklogs = slices.Clone(s.DomainBacklogs)
	s.Blockages = slices.Clone(s.Blockages)
	if s.LatestFailure != nil {
		failure := *s.LatestFailure
		s.LatestFailure = &failure
	}
	return s
}

// readTerraformState returns the Terraform-state admin evidence and where it
// came from: the stored terraform_state row when every fence passes, otherwise
// the two live statements. The row has its own as_of and digest, so this
// decision is independent of the active-work one.
func (s StatusStore) readTerraformState(ctx context.Context, asOf time.Time) (statestore.TerraformStateAdminEvidence, statuspkg.ActiveWorkSource, error) {
	if s.startupErr != nil {
		return statestore.TerraformStateAdminEvidence{}, statuspkg.ActiveWorkSource{}, s.startupErr
	}
	result, err := s.summaryReader.terraformModel().Read(ctx, asOf, summary.Hooks[statestore.TerraformStateAdminEvidence]{
		Select: func(ctx context.Context) (summary.Selection, error) {
			q, done := s.read(ctx, statusReadTerraformStateModel)
			selection, err := summary.Select(ctx, q, summary.SelectConfig{
				ModelKey: summary.ModelTerraformState, SourceSHA256: statestore.SummarySourceSHA256(),
				StaleAfter: s.summaryReader.terraform.Config.StaleAfter,
			})
			return selection, done(err)
		},
		Decode: statestore.DecodeSummaryEntries,
		Live: func(ctx context.Context) (statestore.TerraformStateAdminEvidence, error) {
			q, done := s.read(ctx, statusReadTerraformState)
			evidence, err := statestore.ReadTerraformStateAdminEvidence(ctx, q, tfstate.MaxRecentWarnings, asOf)
			return evidence, done(err)
		},
		Clone: func(e statestore.TerraformStateAdminEvidence) statestore.TerraformStateAdminEvidence {
			e.LastSerials = slices.Clone(e.LastSerials)
			e.RecentWarnings = slices.Clone(e.RecentWarnings)
			return e
		},
		Observe: func(ctx context.Context, selection summary.Selection) {
			summary.Observe(ctx, s.Instruments, summary.Observation{
				ModelKey: summary.ModelTerraformState, SpanPrefix: "status.terraform_state",
				Source: selection.Source, Reason: selection.Reason,
				AsOf: selection.AsOf, Age: selection.Age, SignedAge: selection.SignedAge,
			})
		},
	})
	return result.Value, statuspkg.ActiveWorkSource{
		Source: string(result.Source), Reason: string(result.Reason), AsOf: result.AsOf, Age: result.Age,
	}, err
}

// readCoordinator returns the workflow coordinator snapshot and where it came
// from: the stored coordinator_snapshot row when every fence passes, otherwise
// the live workflow statements for the whole answer (#8828). The row has its
// own as_of and digest, so this decision is independent of the other models.
// A selection that asks for the stored summary only (the runtime /metrics
// scrape) runs the stored path when the reader is on; with the reader flag
// off it serves a stored row only when the model query returns one, and
// otherwise falls through to the live statements below (reason flag_off)
// instead of presenting a zero snapshot on writer-off deployments (#10872).
// Durations in a stored row are advanced from its as_of to the read; counts
// stay true at as_of, and the source marker's Age is the freshness bound of
// the whole section.
func (s StatusStore) readCoordinator(ctx context.Context, asOf time.Time, selection statuspkg.SnapshotSelection) (*statuspkg.CoordinatorSnapshot, statuspkg.ActiveWorkSource, error) {
	if s.startupErr != nil {
		return nil, statuspkg.ActiveWorkSource{}, s.startupErr
	}
	if selection.StoredActiveWorkOnly {
		reader := s.summaryReader.coordinatorModel()
		if reader == nil {
			return nil, statuspkg.ActiveWorkSource{}, summary.ErrScrapeReaderDisabled
		}
		if reader.Enabled() {
			return s.readCoordinatorScrape(ctx)
		}
		servable, err := s.coordinatorStoredServable(ctx)
		if err != nil {
			return nil, statuspkg.ActiveWorkSource{}, err
		}
		if servable {
			return s.readCoordinatorScrape(ctx)
		}
	}
	result, err := s.summaryReader.coordinatorModel().Read(ctx, asOf, summary.Hooks[*statuspkg.CoordinatorSnapshot]{
		Select: func(ctx context.Context) (summary.Selection, error) {
			q, done := s.read(ctx, statusReadCoordinatorModel)
			selection, err := summary.Select(ctx, q, summary.SelectConfig{
				ModelKey: summary.ModelCoordinatorSnapshot, SourceSHA256: CoordinatorSummarySourceSHA256(),
				StaleAfter: s.summaryReader.coordinator.Config.StaleAfter,
			})
			return selection, done(err)
		},
		Decode: coordinatorsnapshot.Decode,
		Live: func(ctx context.Context) (*statuspkg.CoordinatorSnapshot, error) {
			q, done := s.read(ctx, statusReadCoordinator)
			live, err := readCoordinatorSnapshot(ctx, q, asOf, s.summaryReader.backpressureConfig())
			return live, done(err)
		},
		Clone: coordinatorsnapshot.Clone,
		Observe: func(ctx context.Context, selection summary.Selection) {
			summary.Observe(ctx, s.Instruments, summary.Observation{
				ModelKey: summary.ModelCoordinatorSnapshot, SpanPrefix: "status.coordinator",
				Source: selection.Source, Reason: selection.Reason,
				AsOf: selection.AsOf, Age: selection.Age, SignedAge: selection.SignedAge,
			})
		},
	})
	if result.Source == summary.SourceModel {
		coordinatorsnapshot.AdvanceAges(result.Value, result.Age)
	}
	return result.Value, statuspkg.ActiveWorkSource{
		Source: string(result.Source), Reason: string(result.Reason), AsOf: result.AsOf, Age: result.Age,
	}, err
}

// coordinatorStoredServable reports whether the stored coordinator snapshot
// has a servable row right now: it runs only the cheap model-row select,
// without recording anything. A database error is returned, never hidden:
// like every other status read, a failed model query fails the scrape
// instead of falling back to live.
func (s StatusStore) coordinatorStoredServable(ctx context.Context) (bool, error) {
	q, done := s.read(ctx, statusReadCoordinatorModel)
	selection, err := summary.Select(ctx, q, summary.SelectConfig{
		ModelKey: summary.ModelCoordinatorSnapshot, SourceSHA256: CoordinatorSummarySourceSHA256(),
		StaleAfter: s.summaryReader.coordinator.Config.StaleAfter, DecodeStale: true,
	})
	if err := done(err); err != nil {
		return false, err
	}
	return selection.Stored != nil, nil
}

// readCoordinatorScrape answers the scrape path when the caller already knows
// a stored row is servable (reader on, or reader off with a current row):
// a fresh stored row, else the newest row the process can decode (a stale
// one included), else no snapshot — and never the live statements. The marker
// carries Stale for the last two and the row's age at this read; the durations
// are advanced by that age. Callers with the reader flag off and no servable
// row fall through to the live statements instead of calling here (#10872).
func (s StatusStore) readCoordinatorScrape(ctx context.Context) (*statuspkg.CoordinatorSnapshot, statuspkg.ActiveWorkSource, error) {
	reader := s.summaryReader.coordinatorModel()
	if reader == nil {
		return nil, statuspkg.ActiveWorkSource{}, summary.ErrScrapeReaderDisabled
	}
	result, err := reader.ReadScrape(ctx, summary.ScrapeHooks[*statuspkg.CoordinatorSnapshot]{
		Select: func(ctx context.Context) (summary.Selection, error) {
			q, done := s.read(ctx, statusReadCoordinatorModel)
			selection, err := summary.Select(ctx, q, summary.SelectConfig{
				ModelKey: summary.ModelCoordinatorSnapshot, SourceSHA256: CoordinatorSummarySourceSHA256(),
				StaleAfter: reader.Config.StaleAfter, DecodeStale: true,
			})
			return selection, done(err)
		},
		Decode: coordinatorsnapshot.Decode,
		Observe: func(ctx context.Context, o summary.ScrapeObservation) {
			o.ModelKey = summary.ModelCoordinatorSnapshot
			summary.ObserveScrape(ctx, s.Instruments, o)
		},
	})
	if result.Source != summary.SourceZero {
		coordinatorsnapshot.AdvanceAges(result.Value, result.Age)
	}
	return result.Value, statuspkg.ActiveWorkSource{
		Source: string(result.Source), Reason: string(result.Reason), AsOf: result.AsOf, Age: result.Age, Stale: result.Stale,
	}, err
}
