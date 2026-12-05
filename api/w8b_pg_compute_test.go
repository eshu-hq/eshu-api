// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestWorkItemAndServiceCatalog_WiredMethodSubpathConfinement(t *testing.T) {
	t.Parallel()

	const apiKey = "w8b-pg-confinement-key"
	routes := []struct {
		name  string
		path  string
		setup func(*Server, http.Handler)
	}{
		{
			name: "work-items/evidence",
			path: workItemEvidencePath,
			setup: func(s *Server, h http.Handler) {
				s.WithWorkItemEvidenceCompute(true).
					WithWorkItemEvidenceDBReady(true).
					WithWorkItemEvidenceHandler(h)
			},
		},
		{
			name: "service-catalog/correlations",
			path: serviceCatalogCorrelationsPath,
			setup: func(s *Server, h http.Handler) {
				s.WithServiceCatalogCompute(true).
					WithServiceCatalogDBReady(true).
					WithServiceCatalogHandler(h)
			},
		},
	}

	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			t.Parallel()

			var coreHits, libHits atomic.Int32
			core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				coreHits.Add(1)
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"relayed":true}`)
			}))
			defer core.Close()

			srv := NewServer(core.URL, apiKey)
			rt.setup(srv, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				libHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			handler := srv.Handler("")

			// Non-GET/non-HEAD (POST) falls through to the generic /api/ core relay (identical to flag-OFF).
			postReq := httptest.NewRequest(http.MethodPost, rt.path, nil)
			postReq.Header.Set("Authorization", "Bearer "+apiKey)
			postRec := httptest.NewRecorder()
			handler.ServeHTTP(postRec, postReq)
			if postRec.Code != http.StatusAccepted || coreHits.Load() != 1 || libHits.Load() != 0 {
				t.Fatalf("wired POST: code=%d coreHits=%d libHits=%d, want 202/1/0",
					postRec.Code, coreHits.Load(), libHits.Load())
			}

			// HEAD with shared key matches Go's GET pattern on w8bNarrowWave and serves through the library like core.
			headReq := httptest.NewRequest(http.MethodHead, rt.path, nil)
			headReq.Header.Set("Authorization", "Bearer "+apiKey)
			headRec := httptest.NewRecorder()
			handler.ServeHTTP(headRec, headReq)
			if headRec.Code != http.StatusOK || coreHits.Load() != 1 || libHits.Load() != 1 {
				t.Fatalf("wired HEAD exact: code=%d coreHits=%d libHits=%d, want 200/1/1",
					headRec.Code, coreHits.Load(), libHits.Load())
			}

			// HEAD on a subpath beyond / with shared key is confined locally as 404 with zero library/core contact.
			headExtraReq := httptest.NewRequest(http.MethodHead, rt.path+"/extra", nil)
			headExtraReq.Header.Set("Authorization", "Bearer "+apiKey)
			headExtraRec := httptest.NewRecorder()
			handler.ServeHTTP(headExtraRec, headExtraReq)
			if headExtraRec.Code != http.StatusNotFound || coreHits.Load() != 1 || libHits.Load() != 1 {
				t.Fatalf("wired HEAD /extra: code=%d coreHits=%d libHits=%d, want 404/1/1",
					headExtraRec.Code, coreHits.Load(), libHits.Load())
			}

			// Foreign credentials on GET .../extra relay to core at w8bNarrowReadGate with zero library contact.
			for _, tc := range []struct {
				name   string
				header string
				value  string
			}{
				{"foreign bearer /extra", "Authorization", "Bearer eshu_scoped_foreign_tok"},
				{"session cookie /extra", "Cookie", "eshu_session=sess_123"},
			} {
				before := coreHits.Load()
				beforeLib := libHits.Load()
				extraReq := httptest.NewRequest(http.MethodGet, rt.path+"/extra", nil)
				extraReq.Header.Set(tc.header, tc.value)
				extraRec := httptest.NewRecorder()
				handler.ServeHTTP(extraRec, extraReq)
				if extraRec.Code != http.StatusAccepted || coreHits.Load() != before+1 || libHits.Load() != beforeLib {
					t.Fatalf("%s: code=%d coreHits=%d->%d libHits=%d->%d, want 202/+1/+0",
						tc.name, extraRec.Code, before, coreHits.Load(), beforeLib, libHits.Load())
				}
			}
		})
	}
}

func TestWorkItemAndServiceCatalog_TrailingSlash404ParityWithCoreServeMux(t *testing.T) {
	t.Parallel()

	db := sql.OpenDB(noopDriverConn{})
	defer func() { _ = db.Close() }()

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Logger:                    slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Profile:                   coreserve.QueryProfile("production"),
		Getenv:                    func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}

	core := httptest.NewServer(mux)
	defer core.Close()

	fwd := NewServer(core.URL, skeletonTestKey).
		WithWorkItemEvidenceCompute(false).
		WithServiceCatalogCompute(false)
	local := NewServer("http://core.invalid", skeletonTestKey).
		WithWorkItemEvidenceCompute(true).
		WithWorkItemEvidenceDBReady(true).
		WithWorkItemEvidenceHandler(mux).
		WithServiceCatalogCompute(true).
		WithServiceCatalogDBReady(true).
		WithServiceCatalogHandler(mux)
	counter := InstallCoreCallCounter(local)

	fwdH := fwd.Handler(DefaultV0Sunset)
	localH := local.Handler(DefaultV0Sunset)

	for _, path := range []string{
		workItemEvidencePath + "/",
		serviceCatalogCorrelationsPath + "/",
	} {
		for _, accept := range []string{"application/json", EnvelopeMIME} {
			reqRef := httptest.NewRequest(http.MethodGet, path, nil)
			reqRef.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			reqRef.Header.Set("Accept", accept)
			recRef := httptest.NewRecorder()
			mux.ServeHTTP(recRef, reqRef)

			reqFwd := httptest.NewRequest(http.MethodGet, path, nil)
			reqFwd.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			reqFwd.Header.Set("Accept", accept)
			recFwd := httptest.NewRecorder()
			fwdH.ServeHTTP(recFwd, reqFwd)

			reqLoc := httptest.NewRequest(http.MethodGet, path, nil)
			reqLoc.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			reqLoc.Header.Set("Accept", accept)
			recLoc := httptest.NewRecorder()
			localH.ServeHTTP(recLoc, reqLoc)

			if recLoc.Code != http.StatusNotFound || recRef.Code != http.StatusNotFound || recFwd.Code != http.StatusNotFound {
				t.Fatalf("path=%s accept=%s status local=%d ref=%d fwd=%d, want 404/404/404",
					path, accept, recLoc.Code, recRef.Code, recFwd.Code)
			}
			if !bytes.Equal(recLoc.Body.Bytes(), recRef.Body.Bytes()) {
				t.Fatalf("path=%s accept=%s local vs ref body mismatch:\nlocal: %q\nref:   %q",
					path, accept, recLoc.Body.String(), recRef.Body.String())
			}
			if !bytes.Equal(recLoc.Body.Bytes(), recFwd.Body.Bytes()) {
				t.Fatalf("path=%s accept=%s local vs fwd body mismatch:\nlocal: %q\nfwd:   %q",
					path, accept, recLoc.Body.String(), recFwd.Body.String())
			}
			if got, want := recLoc.Header().Get("Content-Type"), recRef.Header().Get("Content-Type"); got != want {
				t.Fatalf("path=%s accept=%s Content-Type local=%q ref=%q", path, accept, got, want)
			}
		}
	}
	// HEAD parity on exact paths (both with valid selector and missing required limit) matches coreserve.NewCoreServeMux.
	for _, target := range []string{
		workItemEvidencePath + "?scope_id=s1&limit=20",
		workItemEvidencePath,
		serviceCatalogCorrelationsPath + "?limit=20",
		serviceCatalogCorrelationsPath,
	} {
		reqRef := httptest.NewRequest(http.MethodHead, target, nil)
		reqRef.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		recRef := httptest.NewRecorder()
		mux.ServeHTTP(recRef, reqRef)

		reqFwd := httptest.NewRequest(http.MethodHead, target, nil)
		reqFwd.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		recFwd := httptest.NewRecorder()
		fwdH.ServeHTTP(recFwd, reqFwd)

		reqLoc := httptest.NewRequest(http.MethodHead, target, nil)
		reqLoc.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		recLoc := httptest.NewRecorder()
		localH.ServeHTTP(recLoc, reqLoc)

		if recLoc.Code != recRef.Code || recLoc.Code != recFwd.Code {
			t.Fatalf("HEAD %s status local=%d ref=%d fwd=%d, want parity", target, recLoc.Code, recRef.Code, recFwd.Code)
		}
		if got, want := recLoc.Header().Get("Content-Type"), recRef.Header().Get("Content-Type"); got != want {
			t.Fatalf("HEAD %s Content-Type local=%q ref=%q", target, got, want)
		}
	}
	counter.AssertZero(t, "trailing-slash and HEAD parity")
}

func TestW8bNarrowPGCompute_FlagReadsProcessEnvWhenGetenvNil(t *testing.T) {
	t.Setenv(WorkItemEvidenceComputeEnvVar, " TRUE ")
	t.Setenv(ServiceCatalogComputeEnvVar, "0")
	if !WorkItemEvidenceComputeEnabled(nil) {
		t.Fatal("WorkItemEvidenceComputeEnabled(nil) = false, want true")
	}
	if ServiceCatalogComputeEnabled(nil) {
		t.Fatal("ServiceCatalogComputeEnabled(nil) = true, want false")
	}

	t.Setenv(WorkItemEvidenceComputeEnvVar, "")
	t.Setenv(ServiceCatalogComputeEnvVar, "1")
	if WorkItemEvidenceComputeEnabled(nil) {
		t.Fatal("WorkItemEvidenceComputeEnabled(nil) = true, want false")
	}
	if !ServiceCatalogComputeEnabled(nil) {
		t.Fatal("ServiceCatalogComputeEnabled(nil) = false, want true")
	}
}

func TestW8bNarrowPGCompute_DefaultBudgetAppliedWhenNonPositive(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	var sawDeadline bool
	var remaining time.Duration
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var deadline time.Time
		deadline, sawDeadline = r.Context().Deadline()
		if sawDeadline {
			remaining = time.Until(deadline)
		}
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, workItemEvidencePath, nil)
	rec := httptest.NewRecorder()
	srv.serveW8bPGHandler(rec, req, handler, 0)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !sawDeadline {
		t.Fatal("handler context had no deadline when budget <= 0")
	}
	if remaining <= 25*time.Second || remaining > 31*time.Second {
		t.Fatalf("default budget remaining = %v, want ~(25s, 31s]", remaining)
	}
}
