// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
)

// v1AliasKey marks requests that arrived on /api/v1/* and were rewritten
// to /api/v0/* so downstream relays know not to forward core's v0
// Deprecation/Sunset headers (#715).
type v1AliasKey struct{}

// isV1Alias reports whether r arrived as /api/v1/* before v1PrefixAliasMiddleware
// rewrote its path to /api/v0/*.
func isV1Alias(r *http.Request) bool {
	v, _ := r.Context().Value(v1AliasKey{}).(bool)
	return v
}

// v1HeaderStripWriter wraps an http.ResponseWriter for /api/v1/* requests
// and ensures Deprecation and Sunset headers are never emitted, whether
// stamped by a relayed core response or a local handler (#715).
type v1HeaderStripWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *v1HeaderStripWriter) strip() {
	w.Header().Del("Deprecation")
	w.Header().Del("Sunset")
}

func (w *v1HeaderStripWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.strip()
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *v1HeaderStripWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *v1HeaderStripWriter) Flush() {
	if fw, ok := w.ResponseWriter.(http.Flusher); ok {
		fw.Flush()
	}
}

func (w *v1HeaderStripWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := w.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, errors.New("api: underlying writer does not support hijacking")
}

func (w *v1HeaderStripWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// v1PrefixAliasMiddleware rewrites /api/v1/* request paths to /api/v0/*
// before passing to next. It is applied ahead of the auth gate so scoped
// downstream classification sees the rewritten v0 path, not the raw v1
// path. The request is cloned; method, headers, query parameters, and body
// are preserved. Any Deprecation or Sunset header set downstream (for
// example by a relayed core-api /api/v0/* response) is stripped so /api/v1/*
// callers never receive v0 deprecation headers (#715).
func v1PrefixAliasMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			r2 := r.Clone(context.WithValue(r.Context(), v1AliasKey{}, true))
			u := *r.URL
			u.Path = "/api/v0/" + r.URL.Path[len("/api/v1/"):]
			// Mirror the rewrite onto the escaped form when one is
			// present. A stale RawPath would split the request's
			// identity: Path says v0 while EscapedPath still says v1,
			// and downstream classification must never see that split.
			if strings.HasPrefix(u.RawPath, "/api/v1/") {
				u.RawPath = "/api/v0/" + u.RawPath[len("/api/v1/"):]
			}
			r2.URL = &u
			sw := &v1HeaderStripWriter{ResponseWriter: w}
			defer func() {
				if !sw.wroteHeader {
					sw.strip()
				}
			}()
			next.ServeHTTP(sw, r2)
			return
		}
		next.ServeHTTP(w, r)
	})
}
