// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package support

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/answer"
)

// defaultFlatLiveStory returns the exact flat JSON payload shape that
// GET /api/v0/services/{name}/story writes by default (no envelope negotiation
// header): service_identity + story fields + answer_packet carrying a clone of
// the canonical TruthEnvelope.
func defaultFlatLiveStory() map[string]any {
	raw := answer.ServiceStoryAnswerData("checkout", liveStoryData(), liveTruthEnvelope())
	encoded, err := json.Marshal(raw)
	if err != nil {
		panic(err)
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		panic(err)
	}
	return out
}

// TestComposeEndpointAcceptsDefaultFlatLiveStory13682 pins #13682:
// passing a default live GET /api/v0/services/{name}/story response directly
// in {"dossier": ...} (without a separate truth field or envelope header) must
// extract the canonical TruthEnvelope from dossier.answer_packet.truth and
// compose a supported report instead of marking every section unsupported.
func TestComposeEndpointAcceptsDefaultFlatLiveStory13682(t *testing.T) {
	t.Parallel()

	t.Run("default_flat_story_with_answer_packet_truth_composes_supported", func(t *testing.T) {
		t.Parallel()
		body := mustJSON(t, map[string]any{
			"dossier": defaultFlatLiveStory(),
		})
		report := composeReportData(t, body)
		if got := report["supported"]; got != true {
			t.Fatalf("supported = %v, want true for default flat live /story; report=%v", got, report)
		}
		if got := report["truth_class"]; got == "unsupported" || got == "" {
			t.Fatalf("truth_class = %v, want classified non-unsupported class", got)
		}
	})

	t.Run("large_flat_story_above_1mib_succeeds_under_8mib_cap", func(t *testing.T) {
		t.Parallel()
		dossier := defaultFlatLiveStory()
		// ~2 MiB payload mirrors large repository stories (>1 MiB, <8 MiB).
		dossier["story"] = strings.Repeat("s", 2<<20)
		body := mustJSON(t, map[string]any{
			"dossier": dossier,
		})
		report := composeReportData(t, body)
		if got := report["supported"]; got != true {
			t.Fatalf("supported = %v, want true for 2 MiB flat live /story", got)
		}
	})

	t.Run("explicit_request_truth_takes_precedence_over_answer_packet_truth", func(t *testing.T) {
		t.Parallel()
		overrideTruth := &querycontract.TruthEnvelope{
			Level:      querycontract.TruthLevelDerived,
			Basis:      querycontract.TruthBasisHybrid,
			Capability: "platform_impact.context_overview",
			Freshness:  querycontract.TruthFreshness{State: querycontract.FreshnessFresh},
		}
		body := mustJSON(t, ComposeRequest{
			Dossier: defaultFlatLiveStory(),
			Truth:   overrideTruth,
		})
		report := composeReportData(t, body)
		if got := report["supported"]; got != true {
			t.Fatalf("supported = %v, want true", got)
		}
		if got := report["truth_class"]; got != string(querycontract.AnswerTruthDerived) {
			t.Fatalf("truth_class = %v, want %q from explicit request truth", got, querycontract.AnswerTruthDerived)
		}
	})

	t.Run("bare_dossier_without_truth_or_answer_packet_stays_unsupported", func(t *testing.T) {
		t.Parallel()
		body := mustJSON(t, map[string]any{
			"dossier": liveStoryData(),
		})
		report := composeReportData(t, body)
		if got := report["supported"]; got != false {
			t.Fatalf("supported = %v, want false when neither truth nor answer_packet.truth is present", got)
		}
		if got := report["truth_class"]; got != string(querycontract.AnswerTruthUnsupported) {
			t.Fatalf("truth_class = %v, want unsupported", got)
		}
	})

	t.Run("malformed_answer_packet_truth_fails_closed_400", func(t *testing.T) {
		t.Parallel()
		cases := map[string]any{
			"non_object": "not-an-object",
			"missing_level": map[string]any{
				"basis": "authoritative_graph",
			},
			"unknown_nested_field": map[string]any{
				"level":     "exact",
				"basis":     "authoritative_graph",
				"freshness": map[string]any{"state": "fresh", "bogus": true},
			},
		}
		for name, badTruth := range cases {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				dossier := liveStoryData()
				dossier["answer_packet"] = map[string]any{
					"truth_class": "exact",
					"supported":   true,
					"truth":       badTruth,
				}
				body := mustJSON(t, map[string]any{"dossier": dossier})
				rec := serveRequest(t, http.MethodPost, "/api/v0/service/report/compose", body, querycontract.EnvelopeMIMEType)
				requireBadRequest(t, rec.Body.Bytes(), rec.Code, "compose answer_packet.truth "+name)
				if !strings.Contains(rec.Body.String(), "dossier answer_packet truth") {
					t.Fatalf("error body = %q, want mention of dossier answer_packet truth", rec.Body.String())
				}
			})
		}
	})
}
