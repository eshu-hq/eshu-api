package main

import (
	"io"
	"log/slog"
	"testing"
)

// TestHandlerAuthStoreDSNRefusalsFailBoot covers the boot-wiring refusal
// legs: a mounted store DSN with a bad ceiling fails in LoadConfigFromEnv,
// and a mounted but unroutable DSN fails in NewStore — both fail boot
// with an error instead of serving a half-wired lane. No t.Parallel:
// process env is mutated directly.
func TestHandlerAuthStoreDSNRefusalsFailBoot(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")

	core := screamingCore(t)
	defer core.Close()

	t.Setenv("ESHU_API_AUTH_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_AUTH_READ_MAX_CONNS", "many")
	srv := newServer(core.URL, "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err == nil {
		t.Fatal("build() with bad store ceiling = nil, want a boot refusal")
	}

	t.Setenv("ESHU_API_AUTH_READ_MAX_CONNS", "")
	if _, err := testHandler(t, srv); err == nil {
		t.Fatal("build() with unroutable store DSN = nil, want a boot refusal")
	}
}
