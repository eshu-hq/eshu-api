// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
)

// TestZeroCore_ServerHasNoCoreClientOrTransportFields verifies structurally at
// compile/type level that api.Server retains zero *http.Client,
// *url.URL, or http.RoundTripper fields in P8 zero-relay mode.
func TestZeroCore_ServerHasNoCoreClientOrTransportFields(t *testing.T) {
	t.Parallel()

	forbidden := map[reflect.Type]string{
		reflect.TypeOf((*http.Client)(nil)):              "*http.Client",
		reflect.TypeOf((*url.URL)(nil)):                  "*url.URL",
		reflect.TypeOf((*http.RoundTripper)(nil)).Elem(): "http.RoundTripper",
	}
	visited := map[reflect.Type]bool{}
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
			if msg, ok := forbidden[rt]; ok {
				t.Errorf("Server field %s has forbidden relay type %s", path, msg)
			}
			rt = rt.Elem()
		}
		if msg, ok := forbidden[rt]; ok {
			t.Errorf("Server field %s has forbidden relay type %s", path, msg)
		}
		if rt.Kind() != reflect.Struct || visited[rt] {
			return
		}
		visited[rt] = true
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			walk(f.Type, path+"."+f.Name)
		}
	}
	walk(reflect.TypeOf(Server{}), "Server")
}

// recordingRoundTripper counts any accidental outbound HTTP attempt
// through http.DefaultTransport during zero-relay smoke requests.
type recordingRoundTripper struct {
	calls atomic.Int64
}

func (r *recordingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	r.calls.Add(1)
	return nil, fmt.Errorf("zero-relay guard: unexpected outbound HTTP request")
}

// TestZeroCore_NoOutboundHTTPOnDefaultTransport asserts that serving
// /health, /readyz, and local fail-closed /api/* responses makes zero
// outbound HTTP calls through http.DefaultTransport.
func TestZeroCore_NoOutboundHTTPOnDefaultTransport(t *testing.T) {
	prev := http.DefaultTransport
	guard := &recordingRoundTripper{}
	http.DefaultTransport = guard
	t.Cleanup(func() { http.DefaultTransport = prev })

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		method string
		path   string
		authed bool
		want   int
	}{
		{http.MethodGet, "/health", false, http.StatusOK},
		{http.MethodGet, "/readyz", false, http.StatusOK},
		{http.MethodGet, "/api/v0/repositories", false, http.StatusUnauthorized},
		{http.MethodGet, "/api/v0/repositories", true, http.StatusServiceUnavailable},
		{http.MethodGet, "/api/v0/unclaimed-route", true, http.StatusServiceUnavailable},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.authed {
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s (authed=%v): status = %d, want %d", tc.method, tc.path, tc.authed, rec.Code, tc.want)
		}
	}
	if got := guard.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
}
