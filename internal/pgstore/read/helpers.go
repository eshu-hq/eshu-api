// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgread

import (
	"context"
	"log/slog"
	"time"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	payloadstore "github.com/eshu-hq/eshu-api/internal/pgstore/facts/payload"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// ServiceIncidentRecord is one service-scoped incident routing evidence row.
type ServiceIncidentRecord struct {
	Provider           string
	ProviderIncidentID string
	Slot               string
	EvidenceKind       string
	EvidenceID         string
	TruthLabel         string
	ProviderObjectID   string
	DeclaredMatchState string
	RedactionState     string
	Retired            bool
}

// ServiceScopedIncidentEvidenceLoader loads durable service-scoped incident evidence.
type ServiceScopedIncidentEvidenceLoader interface {
	LoadServiceIncidentEvidence(ctx context.Context, serviceID string) ([]ServiceIncidentRecord, error)
}

const listFactsByKindPageSize = 500

// FactStore is a read-only handle over Postgres fact records for manifest dependency reads.
type FactStore struct {
	database             db.ExecQueryer
	instruments          *telemetry.Instruments
	logger               *slog.Logger
	impactStaticSnapshot bool
}

// NewFactStore returns a read-only FactStore backed by q.
func NewFactStore(q db.ExecQueryer) FactStore {
	return FactStore{database: q}
}

// WithInstruments attaches telemetry instruments to a copy of the FactStore.
func (s FactStore) WithInstruments(instruments *telemetry.Instruments) FactStore {
	s.instruments = instruments
	return s
}

// WithLogger attaches a logger to a copy of the FactStore.
func (s FactStore) WithLogger(logger *slog.Logger) FactStore {
	s.logger = logger
	return s
}

func scanFactEnvelope(rows db.Rows) (factmeta.Envelope, error) {
	var (
		factID           string
		scopeID          string
		generationID     string
		factKind         string
		stableFactKey    string
		schemaVersion    string
		collectorKind    string
		fencingToken     int64
		sourceConfidence string
		sourceSystem     string
		sourceFactKey    string
		sourceURI        string
		sourceRecordID   string
		observedAt       time.Time
		isTombstone      bool
		rawPayload       []byte
	)
	if err := rows.Scan(
		&factID,
		&scopeID,
		&generationID,
		&factKind,
		&stableFactKey,
		&schemaVersion,
		&collectorKind,
		&fencingToken,
		&sourceConfidence,
		&sourceSystem,
		&sourceFactKey,
		&sourceURI,
		&sourceRecordID,
		&observedAt,
		&isTombstone,
		&rawPayload,
	); err != nil {
		return factmeta.Envelope{}, err
	}
	payload, err := payloadstore.UnmarshalFactPayload(rawPayload)
	if err != nil {
		return factmeta.Envelope{}, err
	}
	return factmeta.Envelope{
		FactID:           factID,
		ScopeID:          scopeID,
		GenerationID:     generationID,
		FactKind:         factKind,
		StableFactKey:    stableFactKey,
		SchemaVersion:    schemaVersion,
		CollectorKind:    collectorKind,
		FencingToken:     fencingToken,
		SourceConfidence: sourceConfidence,
		ObservedAt:       observedAt.UTC(),
		Payload:          payload,
		IsTombstone:      isTombstone,
		SourceRef: factmeta.Ref{
			SourceSystem:   sourceSystem,
			ScopeID:        scopeID,
			GenerationID:   generationID,
			FactKey:        sourceFactKey,
			SourceURI:      sourceURI,
			SourceRecordID: sourceRecordID,
		},
	}, nil
}
