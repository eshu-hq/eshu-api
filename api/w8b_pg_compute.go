// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type w8bPGLanes struct {
	workItemEvidenceCompute bool
	workItemEvidenceHandler http.Handler
	workItemEvidenceDBReady bool
	workItemEvidenceBudget  time.Duration
	serviceCatalogCompute   bool
	serviceCatalogHandler   http.Handler
	serviceCatalogDBReady   bool
	serviceCatalogBudget    time.Duration
}

type w8bPGConfig struct {
	routePath      string
	method         string
	handler        http.Handler
	dbReady        bool
	budget         time.Duration
	unreadyMessage string
}

func parseW8bComputeFlag(getenv func(string) string, envVar string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	v := strings.ToLower(strings.TrimSpace(getenv(envVar)))
	return v == "1" || v == "true"
}

func (s *Server) serveW8bPGLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, cfg w8bPGConfig) {
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeBackendUnavailable(w, r, "upstream core is unconfigured", reasonUnconfigured)
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeW8bNarrowSharedKey(allScopes) {
		if s.telemetry != nil {
			s.telemetry.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden), w8bNarrowFamilyDenyMessage)
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeAuthorizer(family, decisionAllow)
	}
	if r.Method != cfg.method || (r.URL.Path != cfg.routePath && r.URL.Path != cfg.routePath+"/") {
		sw := supplyChainStatusWriter{ResponseWriter: w}
		start := time.Now()
		http.NotFound(&sw, r)
		s.fileSupplyChainOutcome(r, &sw, time.Since(start))
		return
	}
	if !cfg.dbReady || cfg.handler == nil {
		sw := supplyChainStatusWriter{ResponseWriter: w}
		start := time.Now()
		writeBackendUnavailable(&sw, r, cfg.unreadyMessage, reasonUnconfigured)
		s.fileSupplyChainOutcome(r, &sw, time.Since(start))
		return
	}
	s.serveW8bPGHandler(w, r, cfg.handler, cfg.budget)
}

func (s *Server) serveW8bPGHandler(w http.ResponseWriter, r *http.Request, handler http.Handler, budget time.Duration) {
	sw := supplyChainStatusWriter{ResponseWriter: w}
	start := time.Now()
	if budget <= 0 {
		budget = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()

	tw := newW8bTimeoutWriter()
	done := make(chan struct{})
	var recovered any
	go func() {
		defer func() {
			if p := recover(); p != nil {
				recovered = p
			}
			tw.markFinished()
			close(done)
		}()
		handler.ServeHTTP(tw, r.WithContext(ctx))
	}()

	select {
	case <-done:
		if recovered != nil {
			panic(recovered)
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && tw.isUnwrittenOrServerError() {
			sw.Header().Set("Retry-After", "1")
			writeBackendUnavailable(&sw, r, "request exceeded compute budget", reasonTimeout)
			s.fileSupplyChainOutcome(r, &sw, time.Since(start))
			return
		}
		tw.writeTo(&sw)
		s.fileSupplyChainOutcome(r, &sw, time.Since(start))
	case <-ctx.Done():
		if tw.abortOnTimeout() {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				sw.Header().Set("Retry-After", "1")
				writeBackendUnavailable(&sw, r, "request exceeded compute budget", reasonTimeout)
			} else {
				writeBackendUnavailable(&sw, r, "request canceled", reasonOther)
			}
			s.fileSupplyChainOutcome(r, &sw, time.Since(start))
			return
		}
		<-done
		if recovered != nil {
			panic(recovered)
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && tw.isUnwrittenOrServerError() {
			sw.Header().Set("Retry-After", "1")
			writeBackendUnavailable(&sw, r, "request exceeded compute budget", reasonTimeout)
			s.fileSupplyChainOutcome(r, &sw, time.Since(start))
			return
		}
		tw.writeTo(&sw)
		s.fileSupplyChainOutcome(r, &sw, time.Since(start))
	}
}

type w8bTimeoutWriter struct {
	mu          sync.Mutex
	header      http.Header
	status      int
	wroteHeader bool
	buf         bytes.Buffer
	aborted     bool
	finished    bool
}

func newW8bTimeoutWriter() *w8bTimeoutWriter {
	return &w8bTimeoutWriter{header: make(http.Header)}
}

func (tw *w8bTimeoutWriter) Header() http.Header {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.aborted {
		return make(http.Header)
	}
	return tw.header
}

func (tw *w8bTimeoutWriter) WriteHeader(code int) {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.aborted || tw.wroteHeader {
		return
	}
	tw.status = code
	tw.wroteHeader = true
}

func (tw *w8bTimeoutWriter) Write(p []byte) (int, error) {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.aborted {
		return len(p), nil
	}
	if !tw.wroteHeader {
		tw.status = http.StatusOK
		tw.wroteHeader = true
	}
	return tw.buf.Write(p)
}

func (tw *w8bTimeoutWriter) markFinished() {
	tw.mu.Lock()
	tw.finished = true
	tw.mu.Unlock()
}

func (tw *w8bTimeoutWriter) abortOnTimeout() bool {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.finished {
		return false
	}
	tw.aborted = true
	return true
}

func (tw *w8bTimeoutWriter) isUnwrittenOrServerError() bool {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	return !tw.wroteHeader || tw.status >= http.StatusInternalServerError
}

func (tw *w8bTimeoutWriter) writeTo(dst http.ResponseWriter) {
	tw.mu.Lock()
	hdr := tw.header.Clone()
	status := tw.status
	body := slices.Clone(tw.buf.Bytes())
	wroteHeader := tw.wroteHeader
	tw.mu.Unlock()

	outHdr := dst.Header()
	for k, vals := range hdr {
		outHdr[k] = slices.Clone(vals)
	}
	if wroteHeader {
		dst.WriteHeader(status)
	}
	if len(body) > 0 {
		_, _ = dst.Write(body)
	}
}
