// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

func TestValidateProductionQueryProfile(t *testing.T) {
	t.Run("accepts blank and production", func(t *testing.T) {
		for _, val := range []string{"", "   ", "production", "  production  "} {
			get := bootEnv(map[string]string{"ESHU_QUERY_PROFILE": val})
			if err := validateProductionQueryProfile(get, "test lane"); err != nil {
				t.Fatalf("profile %q refused: %v", val, err)
			}
		}
	})

	t.Run("refuses non-production naming variable and symptom", func(t *testing.T) {
		for _, val := range []string{"local_lightweight", "development", "PRODUCTION"} {
			get := bootEnv(map[string]string{"ESHU_QUERY_PROFILE": val})
			err := validateProductionQueryProfile(get, "test lane")
			if err == nil {
				t.Fatalf("profile %q unexpectedly accepted", val)
			}
			for _, want := range []string{"ESHU_QUERY_PROFILE", "truth.profile", "production"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want substring %q", err, want)
				}
			}
		}
	})

	t.Run("nil getenv reads process environment", func(t *testing.T) {
		t.Setenv("ESHU_QUERY_PROFILE", "local_lightweight")
		err := validateProductionQueryProfile(nil, "test lane")
		if err == nil || !strings.Contains(err.Error(), "ESHU_QUERY_PROFILE") {
			t.Fatalf("nil getenv err = %v, want ESHU_QUERY_PROFILE refusal", err)
		}
	})
}

// TestMergedLocalComputeLanesRefuseNonProductionQueryProfile pins #719:
// every merged production-profile local compute lane ignores
// ESHU_QUERY_PROFILE when its flag is OFF, refuses boot naming
// ESHU_QUERY_PROFILE and truth.profile when its flag is ON with a
// non-production profile, and proceeds past the profile guard when
// ESHU_QUERY_PROFILE is unset or "production".
func TestMergedLocalComputeLanesRefuseNonProductionQueryProfile(t *testing.T) {
	t.Parallel()

	discard := slog.New(slog.NewTextHandler(io.Discard, nil))

	type laneCase struct {
		name     string
		flag     string
		onEnv    map[string]string
		alwaysOn bool
		apply    func(get func(string) string) error
	}
	cases := []laneCase{
		{
			name:  "impact",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://impact:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyImpactCompute(srv, get, "", nil, nil, nil, discard)
			},
		},
		{
			name:  "repositories",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://repositories:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyRepositoriesCompute(srv, get, "", nil, nil, nil, discard)
			},
		},
		{
			name:  "code_call_chain",
			onEnv: map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCodeCallChainCompute(srv, get, nil, discard)
			},
		},
		{
			name:  "code_routes_callers",
			onEnv: map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCodeRouteCallersCompute(srv, get, nil, discard)
			},
		},
		{
			name:  "code_detect_changes",
			onEnv: map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCodeDetectChangesCompute(srv, get, nil, discard)
			},
		},
		{
			name:  "code_repo_map",
			onEnv: map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCodeRepoMapCompute(srv, get, nil, discard)
			},
		},
		{
			name:  "code_call_graph_metrics",
			onEnv: map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCodeCallGraphMetricsCompute(srv, get, nil, discard)
			},
		},
		{
			name:  "code_imports_investigate",
			onEnv: map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCodeImportsInvestigateCompute(srv, get, nil, discard)
			},
		},
		{
			name:     "capabilities",
			alwaysOn: true,
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCapabilitiesCompute(srv, get, "", nil, discard)
			},
		},
		{
			name:  "codeowners",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://codeowners:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCodeownersCompute(srv, get, "", nil, nil, nil, discard)
			},
		},
		{
			name:  "compare",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://compare:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyCompareCompute(srv, get, "", nil, nil, nil, discard)
			},
		},
		{
			name:  "correlations_kubernetes",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://corr:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
					api.WaveLaneKubernetes: wireCorrelationsWaveLane,
				}, waveLaneBootDeps{
					Boot: &boot{}, Server: srv, Getenv: get, APIKey: "", Log: discard,
				})
			},
		},
		{
			name:  "correlations_observability",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://corr:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
					api.WaveLaneObservability: wireCorrelationsWaveLane,
				}, waveLaneBootDeps{
					Boot: &boot{}, Server: srv, Getenv: get, APIKey: "", Log: discard,
				})
			},
		},
		{
			name:  "dependencies",
			onEnv: map[string]string{graphread.EnvURI: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyDependenciesCompute(srv, get, "", nil, nil, discard)
			},
		},
		{
			name:  "findings",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://findings:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyFindingsLanes(&boot{}, srv, get, "", nil, nil, discard)
			},
		},
		{
			name:  "graph_entities",
			onEnv: map[string]string{graphread.EnvURI: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyGraphEntitiesCompute(srv, get, "", nil, nil, discard)
			},
		},
		{
			name:  "package_registry",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://pkgreg:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyPackageRegistryCompute(srv, get, "", nil, nil, nil, discard)
			},
		},
		{
			name:  "runtime_declarations",
			onEnv: map[string]string{graphread.EnvURI: "bolt://127.0.0.1:1"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
					api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
				}, waveLaneBootDeps{
					Boot: &boot{}, Server: srv, Getenv: get, APIKey: "", Log: discard,
				})
			},
		},
		{
			name:  "status",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://status:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applyStatusCompute(srv, get, "", nil, discard)
			},
		},
		{
			name:  "supply_chain",
			onEnv: map[string]string{pgpools.ReadDSNEnv: "postgres://supply:1/eshu?sslmode=disable"},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applySupplyChainCompute(srv, get, "", nil, discard)
			},
		},
		{
			name:  "supply_chain_suppression",
			onEnv: map[string]string{pgpools.AdminWriteDSNEnv: suppressionWriterDSN},
			apply: func(get func(string) string) error {
				srv := api.NewServer("key")
				return applySupplyChainSuppressionCompute(srv, get, "", nil, nil, discard)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if !tc.alwaysOn {
				// Absent flag/DSN ignores ESHU_QUERY_PROFILE.
				if err := tc.apply(bootEnv(map[string]string{"ESHU_QUERY_PROFILE": "local_lightweight"})); err != nil {
					t.Fatalf("inactive lane with non-production profile refused: %v", err)
				}
			}

			// Active lane with non-production profile refuses boot naming variable and symptom.
			badVars := map[string]string{"ESHU_QUERY_PROFILE": "local_lightweight"}
			if tc.flag != "" {
				badVars[tc.flag] = "1"
			}
			for k, v := range tc.onEnv {
				badVars[k] = v
			}
			err := tc.apply(bootEnv(badVars))
			if err == nil {
				t.Fatalf("active lane (%s) with ESHU_QUERY_PROFILE=local_lightweight unexpectedly passed", tc.name)
			}
			for _, want := range []string{"ESHU_QUERY_PROFILE", "truth.profile"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want substring %q", err, want)
				}
			}

			// Active lane with production profile clears the profile guard.
			goodVars := map[string]string{"ESHU_QUERY_PROFILE": "production"}
			if tc.flag != "" {
				goodVars[tc.flag] = "1"
			}
			for k, v := range tc.onEnv {
				goodVars[k] = v
			}
			if err := tc.apply(bootEnv(goodVars)); err != nil {
				t.Fatalf("active lane (%s) with ESHU_QUERY_PROFILE=production refused: %v", tc.name, err)
			}
		})
	}
}

// TestReorderedLanesIgnoreProfileWhenPrimaryInputAbsent pins ADR-0003 §2
// across every store-backed lane reordered to check DSN / graph URI
// presence before validating ESHU_QUERY_PROFILE.
func TestReorderedLanesIgnoreProfileWhenPrimaryInputAbsent(t *testing.T) {
	t.Parallel()

	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	env := bootEnv(map[string]string{"ESHU_QUERY_PROFILE": "local_lightweight"})

	waveLanes := []api.WaveComputeLane{
		api.WaveLaneKubernetes,
		api.WaveLaneObservability,
		api.WaveLaneImages,
		api.WaveLaneImagesTagHistory,
		api.WaveLaneIncident,
		api.WaveLaneRelationshipsCatalog,
		api.WaveLaneRelationshipsEdges,
		api.WaveLaneRuntimeDeclarations,
		api.WaveLaneCloudInventory,
		api.WaveLaneCloudResources,
		api.WaveLaneCloudSSMHostInventory,
		api.WaveLaneCloudRuntimeDrift,
		api.WaveLaneManifest,
		api.WaveLaneEvidenceAdmissionDecisions,
		api.WaveLaneEvidenceBundle,
		api.WaveLaneEvidenceRelationships,
		api.WaveLaneEvidenceCitations,
		api.WaveLaneWorkloadsContext,
		api.WaveLaneWorkloadsStory,
		api.WaveLaneSemanticCodeHints,
		api.WaveLaneSemanticDocumentationObservations,
		api.WaveLaneInfraResourcesCount,
		api.WaveLaneInfraResourcesInventory,
		api.WaveLaneInfraRelationships,
		api.WaveLaneInfraResourcesSearch,
		api.WaveLaneInvestigationsDeployableUnit,
		api.WaveLaneInvestigationsDrift,
		api.WaveLaneInvestigationsServices,
		api.WaveLaneInvestigationsSupplyChainImpact,
	}
	for _, lane := range waveLanes {
		t.Run(string(lane), func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("key")
			b := &boot{api: srv}
			err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
				lane: waveLaneWirers[lane],
			}, waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: env, APIKey: "key", Log: discard,
			})
			if err != nil {
				t.Fatalf("lane %s with absent DSN/graph URI refused non-production profile: %v", lane, err)
			}
		})
	}
	t.Run("status", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("key")
		if err := applyStatusCompute(srv, env, "key", nil, discard); err != nil {
			t.Fatalf("status with absent DSN/graph URI refused non-production profile: %v", err)
		}
	})
	t.Run("supply_chain", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("key")
		if err := applySupplyChainCompute(srv, env, "key", nil, discard); err != nil {
			t.Fatalf("supply_chain with absent DSN/graph URI refused non-production profile: %v", err)
		}
	})
}
