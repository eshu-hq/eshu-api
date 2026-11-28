// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// testConfig returns a valid Config built through the real loader.
func testConfig(t *testing.T) Config {
	t.Helper()
	cfg, enabled, err := LoadConfig(envMap(validEnv()), "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig: (%v, %v)", enabled, err)
	}
	return cfg
}

// withRecorder attaches an in-memory span recorder to ctx.
func withRecorder(ctx context.Context) (context.Context, *storespans.RecordingStoreSpans) {
	rec := &storespans.RecordingStoreSpans{}
	return storespans.WithStoreSpanRecorder(ctx, rec), rec
}

// fakeFactory is a SessionFactory test double that counts driver contact.
type fakeFactory struct {
	mu       sync.Mutex
	opened   int
	closed   int
	runs     int
	timeouts []time.Duration
	rows     []map[string]any
	runErr   error
	// runErrs, when non-empty, is consumed one entry per Run attempt
	// before runErr applies; a nil entry is a successful attempt.
	runErrs []error
	// ctxDoneErr, when non-nil, is returned instead of ctx.Err() when a
	// blocked Run is released by its context, modelling a driver whose
	// error does not unwrap to the context error.
	ctxDoneErr error
	// block, when non-nil, holds every Run until it is closed; entered
	// receives one value per Run that has started.
	block   chan struct{}
	entered chan struct{}
	nilSess bool
	closeFn error
}

func (f *fakeFactory) NewReadSession(context.Context) Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened++
	if f.nilSess {
		return nil
	}
	return &fakeSession{f: f}
}

func (f *fakeFactory) Close(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed++
	return f.closeFn
}

func (f *fakeFactory) sessionsOpened() int { f.mu.Lock(); defer f.mu.Unlock(); return f.opened }
func (f *fakeFactory) runCalls() int       { f.mu.Lock(); defer f.mu.Unlock(); return f.runs }

type fakeSession struct {
	f      *fakeFactory
	closed bool
}

func (s *fakeSession) Run(ctx context.Context, _ string, _ map[string]any, txTimeout time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.runs++
	s.f.timeouts = append(s.f.timeouts, txTimeout)
	block, entered := s.f.block, s.f.entered
	runErr := s.f.runErr
	if len(s.f.runErrs) > 0 {
		runErr = s.f.runErrs[0]
		s.f.runErrs = s.f.runErrs[1:]
	}
	ctxDoneErr := s.f.ctxDoneErr
	s.f.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			if ctxDoneErr != nil {
				return nil, ctxDoneErr
			}
			return nil, ctx.Err()
		}
	}
	return s.f.rows, runErr
}

func (s *fakeSession) Close(context.Context) error {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.closed++
	s.closed = true
	return nil
}
