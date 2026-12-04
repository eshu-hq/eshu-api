// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Shared hermetic harness for the content local-compute leaves (epic
// #69 content section). A leaf builds a fixture with its own flag on,
// drives the production handler, and reads the stub core's hit count
// (zero-core-call proof) and the stub library's record (which requests
// reached the library, with what context).

// contentLibraryRecorder is a stub content library. It records every
// request that reaches it and answers status and body, or runs serve
// when set.
type contentLibraryRecorder struct {
	mu     sync.Mutex
	seen   []contentLibraryHit
	status int
	body   string
	serve  func(http.ResponseWriter, *http.Request)
}

// contentLibraryHit is one request the stub library saw.
type contentLibraryHit struct {
	method, path string
	// sharedAuth reports whether the request carried core's shared
	// principal.
	sharedAuth bool
	// deadline reports whether the request carried a deadline, and
	// budget how far away it was on arrival.
	deadline bool
	budget   time.Duration
}

// ServeHTTP records the request and answers.
func (l *contentLibraryRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hit := contentLibraryHit{method: r.Method, path: r.URL.Path}
	if auth, ok := coreserve.AuthContextFromContext(r.Context()); ok && auth.AllScopes {
		hit.sharedAuth = true
	}
	if dl, ok := r.Context().Deadline(); ok {
		hit.deadline, hit.budget = true, time.Until(dl)
	}
	l.mu.Lock()
	l.seen = append(l.seen, hit)
	serve := l.serve
	l.mu.Unlock()
	if serve != nil {
		serve(w, r)
		return
	}
	status := l.status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(l.body))
}

// hits returns a copy of the recorded requests.
func (l *contentLibraryRecorder) hits() []contentLibraryHit {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]contentLibraryHit(nil), l.seen...)
}

// contentComputeFixture is one production server wired the way the
// boot wires the content lane, over a stub core and a stub library.
type contentComputeFixture struct {
	srv     *Server
	handler http.Handler
	core    *stubCore
	library *contentLibraryRecorder
	tel     *Telemetry
	logs    *bytes.Buffer
}

// contentFixtureOptions tunes newContentComputeFixture.
type contentFixtureOptions struct {
	// flags is the environment the content flags read from.
	flags map[string]string
	// noLibrary leaves the lane unconfigured (nil library).
	noLibrary bool
	// coreUnreachable points the core origin at a closed listener:
	// any forward fails, so a green local answer proves zero core
	// contact.
	coreUnreachable bool
	// providerProfiles marks governed provider profiles present.
	providerProfiles bool
	// budget shortens the local request budget when positive.
	budget time.Duration
}

// newContentComputeFixture builds the fixture. The stub core answers
// 200 with a marker body the library never writes, so a test can tell
// a forward from a local answer by bytes as well as by hit counts.
func newContentComputeFixture(t *testing.T, opts contentFixtureOptions) *contentComputeFixture {
	t.Helper()
	core := &stubCore{t: t, status: http.StatusOK, body: `{"from":"core"}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	coreURL := upstream.URL
	if opts.coreUnreachable {
		upstream.Close()
	} else {
		t.Cleanup(upstream.Close)
	}
	var logs bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
	srv := NewServer(coreURL, skeletonTestKey).WithTelemetry(tel)
	srv.WithContentComputeFlags(contentEnvOf(opts.flags)).WithContentProviderProfiles(opts.providerProfiles)
	srv.contentCompute.budget = opts.budget
	library := &contentLibraryRecorder{body: `{"from":"library"}`}
	if !opts.noLibrary {
		srv.WithContentLibrary(library)
	}
	return &contentComputeFixture{
		srv: srv, handler: srv.Handler(DefaultV0Sunset),
		core: core, library: library, tel: tel, logs: &logs,
	}
}

// allContentFlagsOn returns an environment with every content flag on.
func allContentFlagsOn() map[string]string {
	env := map[string]string{}
	for _, v := range ContentComputeEnvVars() {
		env[v] = "1"
	}
	return env
}

// post serves one shared-key POST through the production handler.
func (f *contentComputeFixture) post(path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, contentAuthedPost(path, body, "application/json"))
	return rec
}
