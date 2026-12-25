// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
	pgread "github.com/eshu-hq/eshu-api/internal/pgstore/read"
	"github.com/eshu-hq/eshu-api/internal/query/cicd"
	"github.com/eshu-hq/eshu-api/internal/query/codemodel"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/entity"
	"github.com/eshu-hq/eshu-api/internal/query/entity/content/fallback"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/search/unscoped"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
	"github.com/eshu-hq/eshu-api/internal/searchembedruntime"
	"github.com/eshu-hq/eshu-api/internal/serviceintelhttp"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// NewCodeContentReader returns the Postgres content store over a guarded
// read-only query port with the host's instruments applied. A nil db returns
// a literal nil interface so mounted handlers answer fail-closed 503s.
func NewCodeContentReader(db *sql.DB, instruments *telemetry.Instruments) codequery.ContentStore {
	if db == nil {
		return nil
	}
	return NewContentReaderWithReadStore(pgutil.NewSQLReadStore(db)).WithInstruments(instruments)
}

// NewCodeFlowReader returns the Postgres code-flow read admission over a
// guarded read-only query port. A nil db returns a literal nil interface.
func NewCodeFlowReader(db *sql.DB) codequery.CodeFlowReadAdmission {
	if db == nil {
		return nil
	}
	return codequery.NewCodeFlowReadAdmissionWithReadStore(pgutil.NewSQLReadStore(db))
}

// NewCodeHybridRankerFromEnv returns the optional find_code hybrid re-ranker
// gated by searchembedruntime.ConfigFromEnv. Invalid or disabled config fails
// closed to nil so lexical content order stays intact.
func NewCodeHybridRankerFromEnv(getenv func(string) string) codemodel.CodeResultReranker {
	config, err := searchembedruntime.ConfigFromEnv(getenv, nil)
	if err != nil || !config.Enabled {
		return nil
	}
	return codemodel.NewCodeHybridRanker(true)
}

// NewCodeContentRelationshipBuilder returns the content-fallback relationship
// builder wired into code relationship mounts.
func NewCodeContentRelationshipBuilder() querycontract.ContentRelationshipBuilder {
	return fallback.Builder{}
}

// ServiceIntelligenceReportDeps carries the inputs MountServiceIntelligenceReport
// needs to wire GET /api/v0/services/{service_name}/intelligence-report.
type ServiceIntelligenceReportDeps struct {
	DB                    *sql.DB
	SupplyChainDB         *sql.DB
	Graph                 GraphQuery
	GraphBackend          GraphBackend
	ReadImpactFromWinners bool
	Profile               QueryProfile
	Getenv                func(string) string
	Instruments           *telemetry.Instruments
	Logger                *slog.Logger
}

// MountServiceIntelligenceReport registers ONLY
// GET /api/v0/services/{service_name}/intelligence-report on mux through
// serviceintelhttp.ReportHandler and entity.Handler.
func MountServiceIntelligenceReport(mux *http.ServeMux, deps ServiceIntelligenceReportDeps) error {
	if mux == nil {
		return errors.New("query: MountServiceIntelligenceReport requires a non-nil mux")
	}
	handler, err := buildServiceIntelligenceReportHandler(deps)
	if err != nil {
		return err
	}
	handler.Mount(mux)
	return nil
}

func buildServiceIntelligenceReportHandler(deps ServiceIntelligenceReportDeps) (*serviceintelhttp.ReportHandler, error) {
	if deps.Graph == nil {
		return nil, errors.New("query: service intelligence report graph query is required")
	}
	getenv := deps.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	contentSearchBudget, err := unscoped.BudgetFromEnv(getenv)
	if err != nil {
		return nil, fmt.Errorf("configure content search budget: %w", err)
	}
	profile := deps.Profile
	if profile == "" {
		profile = ProfileProduction
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	entities := &entity.Handler{
		GraphBackend:         deps.GraphBackend,
		Neo4j:                deps.Graph,
		Profile:              profile,
		Logger:               logger,
		Instruments:          deps.Instruments,
		ContentRelationships: fallback.Builder{},
	}

	var incidents serviceintelhttp.IncidentEvidenceSource
	if deps.DB != nil {
		reader := pgutil.NewSQLReadStore(deps.DB)
		entities.Content = NewContentReaderWithReadStore(reader).
			WithInstruments(deps.Instruments).
			WithUnscopedSearch(contentSearchBudget, logger)
		entities.CICDRunCorrelations = cicd.NewPostgresRunCorrelationStoreWithReadStore(reader)
		entities.ContainerImageIdentities = NewPostgresContainerImageIdentityStoreWithReadStore(reader)
		entities.SBOMAttachments = NewPostgresSBOMAttestationAttachmentStoreWithReadStore(reader)
		incidents = serviceintelhttp.NewDurableIncidentEvidenceSource(
			pgread.NewServiceCatalogIDResolver(reader),
			pgread.NewServiceIncidentEvidenceLoader(reader),
			logger,
		)
	}

	var supplyChain serviceintelhttp.SupplyChainEvidenceSource
	supplyDB := deps.SupplyChainDB
	if supplyDB == nil {
		supplyDB = deps.DB
	}
	if supplyDB != nil {
		supplyReader := pgutil.NewSQLReadStore(supplyDB)
		aggregates := impact.NewPostgresAggregateStoreWithReadStore(supplyReader, deps.ReadImpactFromWinners)
		aggregates.Logger = logger
		aggregates.Instruments = deps.Instruments
		supplyChain = serviceintelhttp.NewDurableSupplyChainEvidenceSource(aggregates, logger)
	}

	return &serviceintelhttp.ReportHandler{
		Entities:    entities,
		Incidents:   incidents,
		SupplyChain: supplyChain,
	}, nil
}
