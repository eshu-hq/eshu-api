// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package audit_test

import (
	"github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/kubernetes"
	obsassets "github.com/eshu-hq/eshu-api/internal/query/observability/assets"
	"github.com/eshu-hq/eshu-api/internal/query/store/audit"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// The builders below mirror the KubernetesHandler and ObservabilityAssets
// literals in serve_router.go (completeCoreReadRouter). Every Postgres port
// reads through the probe's SQL recorder and every graph port through its
// graph recorder.

func wiredKubernetesHandler(reader db.ReadStore, graph *audit.GraphRecorder) *query.KubernetesHandler {
	repoBinder, topology := kubernetes.NewGraphReaders(graph)
	return &query.KubernetesHandler{
		Correlations: kubernetes.NewPostgresCorrelationStoreWithReadStore(reader),
		LiveObjects:  kubernetes.NewPostgresLiveObjectStoreWithReadStore(reader),
		RepoBinder:   repoBinder,
		Topology:     topology,
	}
}

func wiredObservabilityAssetsHandler(reader db.ReadStore, graph *audit.GraphRecorder) *obsassets.Handler {
	return &obsassets.Handler{
		Assets: obsassets.NewPostgresAssetStoreWithReadStore(reader),
		Binder: obsassets.NewGraphAssetBinder(graph),
	}
}
