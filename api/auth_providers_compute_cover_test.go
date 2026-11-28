package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestProvidersCompute_NilCoreFailsClosed covers the s.core == nil leg of
// serveProvidersLocal: with no core origin configured the flag-ON lane
// answers the permanent local 503 without touching the store or the core.
func TestProvidersCompute_NilCoreFailsClosed(t *testing.T) {
	t.Parallel()

	srv := &Server{authCompute: true}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
	recorder := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(recorder, req)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil-core flag-ON providers = %d, want 503", recorder.Code)
	}
}

// TestCaptureResponseWriter_WriteAfterWriteHeader covers the status-kept
// leg: an explicit WriteHeader wins and a later Write keeps it.
func TestCaptureResponseWriter_WriteAfterWriteHeader(t *testing.T) {
	t.Parallel()

	c := &captureResponseWriter{header: http.Header{}}
	c.WriteHeader(http.StatusTeapot)
	if n, err := c.Write([]byte("x")); n != 1 || err != nil {
		t.Fatalf("Write = %d, %v, want 1, nil", n, err)
	}
	if c.status != http.StatusTeapot {
		t.Fatalf("status = %d, want %d (first WriteHeader wins)", c.status, http.StatusTeapot)
	}
}

// TestAuthComputeEnabled_NilGetenv covers the nil-getenv default leg.
// No t.Parallel: it mutates process env directly.
func TestAuthComputeEnabled_NilGetenv(t *testing.T) {
	t.Setenv(AuthComputeEnvVar, "")
	if AuthComputeEnabled(nil) {
		t.Fatal("AuthComputeEnabled(nil) with empty env = true, want false")
	}
}
