// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// Route paths of the two read lanes.
const (
	readerFailuresPath  = "/api/v0/admin/collector-failures/query"
	readerAcksPath      = "/api/v0/admin/collector-failures/acknowledgements/query"
	readerNotConfigured = "collector terminal failure acknowledgement is not configured"
)

// TestCollectorFailureReaderLive is the #322/#321 reader lane's live proof
// through the real build(): a scratch database bootstrapped by core at the
// pinned parent and one login role R holding only
// coreserve.CollectorFailureReadGrants plus the schema probe rows. In all
// three plan_cache_mode values the new path (core's reader on the
// dedicated pool) answers every case of the matrix with the same status,
// body bytes, and Content-Type as the unwired mirror store (the
// differential oracle) over the same role. It then proves R's denials, every
// fail-closed boot, OFF rollback, acknowledge-then-list, and the metrics.
// It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres CI job runs it and fails on a skip.
func TestCollectorFailureReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the collector-failure reader proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest := coreserve.CollectorFailureReadGrants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "cfr", slices.Concat(manifest, probeRows))
	seed := seedReaderLive(t, db, "rl")

	for _, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("differential/"+mode, func(t *testing.T) {
			requireReaderDifferential(t, db, reader, seed, mode)
		})
	}
	t.Run("least privilege", func(t *testing.T) {
		requireReaderLeastPrivilege(t, db, reader)
	})
	t.Run("fail closed", func(t *testing.T) {
		requireReaderFailsClosed(t, db, manifest, probeRows)
	})
	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"relayed":true}`)
		}))
		defer core.Close()
		env := readerLiveEnv(db.roleDSN(reader, "auto"))
		env[api.CollectorFailuresQueryComputeEnvVar] = ""
		env[api.CollectorAcksQueryComputeEnvVar] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.collectorFailureReader.db != nil || slices.Contains(closerNames(b), collectorFailureReadPoolCloser) {
			t.Fatal("flags off opened the reader pool")
		}
		for i, path := range []string{readerFailuresPath, readerAcksPath} {
			got := readerPost(b.handler, path, "key", readerFailuresBody("jira", seed.live, ""))
			if got.code != http.StatusOK || got.body != `{"relayed":true}` || coreHits.Load() != int64(i+1) {
				t.Fatalf("OFF %s = %+v with core hits %d, want the core forward byte for byte", path, got, coreHits.Load())
			}
		}
	})
	t.Run("acknowledge then list", func(t *testing.T) {
		requireReaderSeesNewAck(t, db, reader, seed)
	})
}

// readerLiveEnv is the ON reader environment over dsn; every other lane
// that could open a pool is off.
func readerLiveEnv(dsn string) map[string]string {
	return map[string]string{
		api.CollectorFailuresQueryComputeEnvVar: "true",
		api.CollectorAcksQueryComputeEnvVar:     "true",
		failureread.DSNEnv:                      dsn,
		failureread.MaxConnsEnv:                 "",
		ackFlag:                                 "",
		retireFlag:                              "",
		"ESHU_API_AUTH_COMPUTE":                 "",
		"ESHU_LOCAL_AUTH":                       "",
		"ESHU_API_ADMIN_READ_DSN":               "",
		"ESHU_API_AUTH_READ_DSN":                "",
	}
}

// readerAnswer is one answer as a client sees it.
type readerAnswer struct {
	code              int
	body, contentType string
}

// readerPost sends one POST with key through h and returns the raw answer.
func readerPost(h http.Handler, path, key, body string) readerAnswer {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return readerAnswer{code: rec.Code, body: rec.Body.String(), contentType: rec.Header().Get("Content-Type")}
}

// readerFailuresBody is a collector-failures request; extra is appended
// fields, already JSON.
func readerFailuresBody(kind, instance, extra string) string {
	body := fmt.Sprintf(`{"collector_kind":%q,"instance_id":%q`, kind, instance)
	if extra != "" {
		body += "," + extra
	}
	return body + "}"
}

// bootReaderLane boots the real build() over the reader DSN in mode and
// requires both lanes wired after one compatible probe.
func bootReaderLane(t *testing.T, db *retireLiveDB, r liveRole, mode string) *boot {
	t.Helper()
	core := screamingCore(t)
	t.Cleanup(core.Close)
	b, logs := bootRetireLane(t, core.URL, readerLiveEnv(db.roleDSN(r, mode)))
	for _, want := range []string{
		`"msg":"collector-failures compute lane wired"`,
		`"msg":"collector-acks compute lane wired"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed","role":"collector_failure reader"`); n != 1 {
		t.Fatalf("reader probe passed %d times, want once:\n%s", n, logs.String())
	}
	return b
}

// readerOracle is the differential oracle: the unwired mirror store
// (internal/adminread) behind the same api lanes, as role r in mode.
func readerOracle(t *testing.T, db *retireLiveDB, r liveRole, mode string) http.Handler {
	t.Helper()
	store, err := adminread.NewStore(db.ctx, adminread.Config{DSN: db.roleDSN(r, mode), MaxConns: 2})
	if err != nil {
		t.Fatalf("open the oracle store: %v", err)
	}
	t.Cleanup(store.Close)
	core := screamingCore(t)
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "key").WithTelemetry(api.NewTelemetry(slog.New(slog.DiscardHandler))).
		WithCollectorFailuresCompute(true).WithCollectorFailureStore(store).
		WithCollectorAcksCompute(true).WithCollectorAckStore(store)
	return srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
}
