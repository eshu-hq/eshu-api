// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestImagesCombinedLive is the Lane 2D live Community Neo4j proof for #231
// (GET /api/v0/images) and #232 (GET /api/v0/images/tag-history) with zero
// PostgreSQL. It seeds disposable ContainerImage and
// ContainerImageTagObservation nodes (including a null-first_observed_at tail
// row), boots the real binary (srv.build) with ESHU_API_IMAGES_COMPUTE=1 and
// ESHU_API_IMAGES_TAG_HISTORY_COMPUTE=1, and proves:
//   - #231 returns 200 plain & envelope with seeded rows, 400 on bad limit,
//     404 on trailing slash, and emits "images graph read" Neo4j spans
//   - #232 returns 200 plain & envelope, keyset cursor pagination across
//     timestamped and null-tail rows (nil Cursors on shared-key AllScopes),
//     400 on missing params, and 404 on trailing slash
//   - zero core-origin HTTP hits under screaming core when ON
//   - flag OFF forwards both routes to core
//
// Selected by the live-impact CI job (^Test.*CombinedLive$ in ./cmd/eshu-api/)
// where ESHU_TEST_NEO4J_URI points at the pinned Community Neo4j container.
// Skips cleanly when unset.
func TestImagesCombinedLive(t *testing.T) {
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: images live proof needs a live Neo4j container")
	}
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw neo4j driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })

	suffix := liveHex(t, 4)
	repoID := "oci-registry://ghcr.io/eshu-live/images-" + suffix
	tag := "v1-" + suffix
	imageRef := "ghcr.io/eshu-live/images-" + suffix + ":" + tag
	params := map[string]any{
		"img1ID": "img-live-1-" + suffix, "img1UID": "uid-img-live-1-" + suffix, "d1": "sha256:1111" + suffix,
		"img2ID": "img-live-2-" + suffix, "img2UID": "uid-img-live-2-" + suffix, "d2": "sha256:2222" + suffix,
		"repoID": repoID, "tag": tag, "imageRef": imageRef,
		"obs1UID": "obs-live-1-" + suffix, "obs2UID": "obs-live-2-" + suffix, "obs3UID": "obs-live-3-" + suffix,
		"d3": "sha256:3333" + suffix,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (:ContainerImage {
	id: $img1ID, uid: $img1UID, digest: $d1, repository_id: $repoID,
	name: 'images-live', source_tag: $tag, media_type: 'application/vnd.oci.image.manifest.v1+json',
	config_digest: 'sha256:cfg1', size_bytes: 1024, source_system: 'oci'
})
CREATE (:ContainerImage {
	id: $img2ID, uid: $img2UID, digest: $d2, repository_id: $repoID,
	name: 'images-live', source_tag: 'v2', media_type: 'application/vnd.oci.image.index.v1+json',
	config_digest: 'sha256:cfg2', size_bytes: 2048, source_system: 'oci'
})
CREATE (:ContainerImageTagObservation {
	uid: $obs1UID, image_ref: $imageRef, tag: $tag, repository_id: $repoID,
	resolved_digest: $d1, previous_digest: '', mutated: false,
	first_observed_at: '2026-01-01T00:00:00Z', identity_strength: 'digest'
})
CREATE (:ContainerImageTagObservation {
	uid: $obs2UID, image_ref: $imageRef, tag: $tag, repository_id: $repoID,
	resolved_digest: $d2, previous_digest: $d1, mutated: true,
	first_observed_at: '2026-01-02T00:00:00Z', identity_strength: 'digest'
})
CREATE (:ContainerImageTagObservation {
	uid: $obs3UID, image_ref: $imageRef, tag: $tag, repository_id: $repoID,
	resolved_digest: $d3, previous_digest: $d2, mutated: true,
	identity_strength: 'digest'
})`, params)
	t.Cleanup(func() {
		statusGraphExec(ctx, t, raw, `
MATCH (n) WHERE n.uid IN [$img1UID, $img2UID, $obs1UID, $obs2UID, $obs3UID]
DETACH DELETE n`, params)
	})

	clearOtherFlags := func(t *testing.T) {
		t.Helper()
		for _, lane := range api.WaveComputeLanes() {
			t.Setenv(api.WaveComputeEnvVar(lane), "")
		}
		for _, k := range []string{
			api.ImpactComputeEnvVar, api.RepositoriesComputeEnvVar, api.StatusComputeEnvVar,
			api.DeltaUnionComputeEnvVar, api.SecretsIAMComputeEnvVar, api.IaCComputeEnvVar,
			api.DocumentationComputeEnvVar, api.PackageRegistryComputeEnvVar, api.GraphEntitiesComputeEnvVar,
			g2PureQueryProfileEnv,
		} {
			t.Setenv(k, "")
		}
	}

	buildWith := func(t *testing.T, coreURL, flag string) (*boot, *bytes.Buffer) {
		t.Helper()
		clearOtherFlags(t)
		for k, v := range statusGraphGates(neoURI, user, pass) {
			t.Setenv(k, v)
		}
		t.Setenv(api.ImagesComputeEnvVar, flag)
		t.Setenv(api.ImagesTagHistoryComputeEnvVar, flag)
		var logs bytes.Buffer
		s := newServer(coreURL, "live-key", slog.New(slog.NewJSONHandler(&logs, nil)))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(flag=%q): %v\nlogs:\n%s", flag, err, logs.String())
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, s.log) })
		return b, &logs
	}

	get := func(b *boot, target, accept string, spanRec *storespans.RecordingStoreSpans) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if spanRec != nil {
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), spanRec))
		}
		req.Header.Set("Authorization", "Bearer live-key")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		return rec
	}

	thQuery := "?repository_id=" + url.QueryEscape(repoID) + "&tag=" + url.QueryEscape(tag)

	t.Run("flag on serves live Neo4j with zero core hits under screaming core", func(t *testing.T) {
		screamCore := screamingCore(t)
		defer screamCore.Close()
		b, _ := buildWith(t, screamCore.URL, "1")

		// #231 GET /api/v0/images (plain + envelope + v1 + 400 + 404).
		imgQuery := "?repository_id=" + url.QueryEscape(repoID)
		for _, accept := range []string{"", api.EnvelopeMIME} {
			spanRec := &storespans.RecordingStoreSpans{}
			rec := get(b, "/api/v0/images"+imgQuery, accept, spanRec)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), params["d1"].(string)) || !strings.Contains(rec.Body.String(), params["d2"].(string)) {
				t.Fatalf("#231 accept=%q = %d %q, want 200 with seeded digests", accept, rec.Code, rec.Body.String())
			}
			if accept == api.EnvelopeMIME && !strings.Contains(rec.Body.String(), `"authoritative_graph"`) {
				t.Errorf("#231 envelope missing authoritative_graph: %s", rec.Body.String())
			}
			spans := spanRec.Snapshot()
			if len(spans) == 0 || spans[0].System != storespans.StoreSystemNeo4j || spans[0].Name != imagesGraphSpanName {
				t.Errorf("#231 spans = %+v, want neo4j %q", spans, imagesGraphSpanName)
			}
		}
		if rec := get(b, "/api/v1/images"+imgQuery, "", nil); rec.Code != http.StatusOK {
			t.Errorf("#231 v1 = %d %q, want 200", rec.Code, rec.Body.String())
		}
		if rec := get(b, "/api/v0/images?limit=0", "", nil); rec.Code != http.StatusBadRequest {
			t.Errorf("#231 bad limit = %d, want 400", rec.Code)
		}
		if rec := get(b, "/api/v0/images/", "", nil); rec.Code != http.StatusNotFound {
			t.Errorf("#231 trailing slash = %d, want 404", rec.Code)
		}

		// #232 GET /api/v0/images/tag-history (plain + envelope + cursor pages + v1 + 400 + 404).
		for _, accept := range []string{"", api.EnvelopeMIME} {
			rec := get(b, "/api/v0/images/tag-history"+thQuery, accept, nil)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), params["d1"].(string)) || !strings.Contains(rec.Body.String(), params["d3"].(string)) {
				t.Fatalf("#232 accept=%q = %d %q, want 200 with 3 seeded observations", accept, rec.Code, rec.Body.String())
			}
		}
		var p1, p2 struct {
			NextCursor string `json:"next_cursor"`
		}
		r1 := get(b, "/api/v0/images/tag-history"+thQuery+"&limit=1", "", nil)
		if r1.Code != http.StatusOK || json.Unmarshal(r1.Body.Bytes(), &p1) != nil || p1.NextCursor == "" {
			t.Fatalf("#232 page1 = %d %q", r1.Code, r1.Body.String())
		}
		r2 := get(b, "/api/v0/images/tag-history"+thQuery+"&limit=1&cursor="+url.QueryEscape(p1.NextCursor), "", nil)
		if r2.Code != http.StatusOK || !strings.Contains(r2.Body.String(), params["d2"].(string)) || json.Unmarshal(r2.Body.Bytes(), &p2) != nil || p2.NextCursor == "" {
			t.Fatalf("#232 page2 = %d %q", r2.Code, r2.Body.String())
		}
		r3 := get(b, "/api/v0/images/tag-history"+thQuery+"&limit=1&cursor="+url.QueryEscape(p2.NextCursor), "", nil)
		if r3.Code != http.StatusOK || !strings.Contains(r3.Body.String(), params["d3"].(string)) {
			t.Fatalf("#232 page3 (null tail) = %d %q", r3.Code, r3.Body.String())
		}
		if rec := get(b, "/api/v1/images/tag-history"+thQuery, "", nil); rec.Code != http.StatusOK {
			t.Errorf("#232 v1 = %d %q, want 200", rec.Code, rec.Body.String())
		}
		if rec := get(b, "/api/v0/images/tag-history", "", nil); rec.Code != http.StatusBadRequest {
			t.Errorf("#232 missing params = %d, want 400", rec.Code)
		}
		if rec := get(b, "/api/v0/images/tag-history/", "", nil); rec.Code != http.StatusNotFound {
			t.Errorf("#232 trailing slash = %d, want 404", rec.Code)
		}
	})

	t.Run("flag off forwards both routes to core", func(t *testing.T) {
		core, coreHits := countingCore(t)
		b, _ := buildWith(t, core.URL, "")
		for _, target := range []string{"/api/v0/images", "/api/v0/images/tag-history" + thQuery} {
			rec := get(b, target, "", nil)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("flag OFF %s = %d %q, want relayed 200", target, rec.Code, rec.Body.String())
			}
		}
		if got := coreHits.Load(); got != 2 {
			t.Errorf("flag OFF core hits = %d, want 2", got)
		}
	})
}
