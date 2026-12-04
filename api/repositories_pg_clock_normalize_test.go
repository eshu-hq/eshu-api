// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Deterministic proofs for repositoriesClockNormalizeAt: every
// case pins its own "now", so none depends on the wall clock.

import (
	"fmt"
	"testing"
	"time"
)

// repositoriesClockBody mirrors the freshness envelope's three
// clock fields: data observed_at (seeded), data as_of and truth
// observed_at (both the serving instant).
func repositoriesClockBody(observed, serving time.Time) string {
	return fmt.Sprintf(`{"data":{"as_of":%q,"observed_at":%q},"truth":{"freshness":{"observed_at":%q}}}`,
		serving.Format(time.RFC3339), observed.Format(time.RFC3339), serving.Format(time.RFC3339))
}

func TestRepositoriesClockNormalizeLiveValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		first time.Time
	}{
		{"straddles a second", time.Date(2026, 12, 4, 16, 58, 42, 0, time.UTC)},
		{"straddles midnight", time.Date(2026, 12, 4, 23, 59, 59, 0, time.UTC)},
		{"hour-back value is yesterday", time.Date(2026, 12, 4, 0, 30, 0, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			second := tc.first.Add(time.Second)
			seeded := tc.first.Add(-time.Hour)
			got := repositoriesClockNormalizeAt(repositoriesClockBody(seeded, tc.first), second)
			other := repositoriesClockNormalizeAt(repositoriesClockBody(seeded, second), second)
			if got != other {
				t.Errorf("serving instants one second apart differ\nfirst  %s\nsecond %s", got, other)
			}
			want := fmt.Sprintf(`{"data":{"as_of":"NORMALIZED","observed_at":%q},"truth":{"freshness":{"observed_at":"NORMALIZED"}}}`,
				seeded.Format(time.RFC3339))
			if got != want {
				t.Errorf("normalized body\ngot  %s\nwant %s", got, want)
			}
		})
	}
}

func TestRepositoriesClockNormalizeKeepsFixedValues(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 4, 16, 58, 42, 0, time.UTC)
	for name, value := range map[string]string{
		"old fixed":          "2020-01-02T03:04:05Z",
		"same day, old":      "2026-12-04T01:00:00Z",
		"just past window":   now.Add(-repositoriesClockWindow - time.Second).Format(time.RFC3339),
		"ahead of window":    now.Add(repositoriesClockWindow + time.Second).Format(time.RFC3339),
		"not a timestamp":    "2026-12-04",
		"empty string value": "",
	} {
		for _, field := range []string{"as_of", "observed_at"} {
			body := fmt.Sprintf(`{%q:%q}`, field, value)
			if got := repositoriesClockNormalizeAt(body, now); got != body {
				t.Errorf("%s: %s was masked: %s", name, body, got)
			}
		}
	}
}
