// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// repositoriesClockWindow bounds how far from "now" a value may
// sit and still count as a per-request clock stamp.
const repositoriesClockWindow = 2 * time.Minute

// repositoriesClockPattern matches the two field names the
// freshness serve stamps with the serving instant.
var repositoriesClockPattern = regexp.MustCompile(`"(as_of|observed_at)":"([^"]*)"`)

// repositoriesClockNormalize rewrites live clock stamps before
// the byte compare. The freshness data as_of carries the serving
// instant at second precision, so two legs can straddle a second.
func repositoriesClockNormalize(body string) string {
	return repositoriesClockNormalizeAt(body, time.Now())
}

// repositoriesClockNormalizeAt replaces an as_of or observed_at
// value only when it parses as RFC3339 within
// repositoriesClockWindow of now. Everything else, including the
// data observed_at (the seeded generation time, an hour back),
// stays verbatim and compares exactly at any time of day.
func repositoriesClockNormalizeAt(body string, now time.Time) string {
	return repositoriesClockPattern.ReplaceAllStringFunc(body, func(field string) string {
		parts := repositoriesClockPattern.FindStringSubmatch(field)
		stamp, err := time.Parse(time.RFC3339, parts[2])
		if err != nil || stamp.Sub(now).Abs() > repositoriesClockWindow {
			return field
		}
		return `"` + parts[1] + `":"NORMALIZED"`
	})
}

// TestRepositoriesL1FreshnessClockIsLive proves the clock
// fields are live on the local leg, not canned parity
// constants: data as_of stamps the serving instant, while data
// observed_at and truth freshness observed_at carry the
// generation observed time read from PG per request. The canned
// seed holds that one an hour back, so it sits outside the
// request window by construction, and the follow case below
// tells a live PG read from a frozen value that both parity
// legs would share.
func TestRepositoriesL1FreshnessClockIsLive(t *testing.T) {
	t.Parallel()
	before := time.Now().UTC().Truncate(time.Second)
	rec := serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories/repo-current/freshness", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("freshness = %d %q, want 200", rec.Code, rec.Body.String())
	}
	asOf := repositoriesParseClockField(t, rec.Body.String(), "as_of")
	if asOf.Before(before.Add(-repositoriesClockWindow)) || asOf.After(time.Now().UTC().Add(repositoriesClockWindow)) {
		t.Errorf("as_of %v is not the request instant (test started %v)", asOf, before)
	}
	// The truth block rides the envelope shape only (#941).
	// Its observed_at carries the generation observation instant
	// read from PG (matching data.observed_at), while data.as_of
	// carries the serving instant.
	envRec := serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories/repo-current/freshness", EnvelopeMIME)
	if envRec.Code != http.StatusOK {
		t.Fatalf("envelope freshness = %d %q, want 200", envRec.Code, envRec.Body.String())
	}
	truthObs := repositoriesTruthObservedAt(t, envRec.Body.Bytes())
	envAsOf := repositoriesParseClockField(t, envRec.Body.String(), "as_of")
	if envAsOf.Before(before) {
		t.Errorf("envelope as_of = %v, want serving instant >= %v", envAsOf, before)
	}
	// The first observed_at in each body is the data one. Compare
	// truthObs against envRec's own data.observed_at so two
	// separate handler builds cannot straddle a second boundary.
	obs := repositoriesParseClockField(t, rec.Body.String(), "observed_at")
	if obs.After(time.Now().UTC().Add(repositoriesClockWindow)) {
		t.Errorf("observed_at %v is in the future (test started %v)", obs, before)
	}
	envObs := repositoriesParseClockField(t, envRec.Body.String(), "observed_at")
	if !truthObs.Equal(envObs) {
		t.Errorf("truth freshness observed_at = %v, want generation observed_at %v", truthObs, envObs)
	}

	// The follow case: move the PG generation observed_at and
	// both data.observed_at and truth.freshness.observed_at must
	// move with it per request. A frozen local-leg value fails
	// here, even one both parity legs would share.
	wantObs := before.Add(-42 * time.Minute).Truncate(time.Second)
	followSeed := repositoriesL1Seed()
	gen := followSeed.generation["scope-1"]
	gen[6] = wantObs
	followSeed.generation["scope-1"] = gen
	_, followHandler, _ := repositoriesL1Server(t, repositoriesSeededMux(t, followSeed), true)
	followRec := serveRepositoriesIdentical(followHandler, "/api/v0/repositories/repo-current/freshness", EnvelopeMIME)
	if followRec.Code != http.StatusOK {
		t.Fatalf("follow freshness = %d %q, want 200", followRec.Code, followRec.Body.String())
	}
	if gotObs := repositoriesParseClockField(t, followRec.Body.String(), "observed_at"); !gotObs.Equal(wantObs) {
		t.Errorf("follow observed_at = %v, want the moved PG generation time %v", gotObs, wantObs)
	}
	if gotTruthObs := repositoriesTruthObservedAt(t, followRec.Body.Bytes()); !gotTruthObs.Equal(wantObs) {
		t.Errorf("follow truth observed_at = %v, want the moved PG generation time %v", gotTruthObs, wantObs)
	}
}

// repositoriesParseClockField extracts one `"name":"value"`
// clock field from a freshness body and parses it as RFC3339.
func repositoriesParseClockField(t *testing.T, body, name string) time.Time {
	t.Helper()
	key := `"` + name + `":"`
	start := strings.Index(body, key)
	if start < 0 {
		t.Fatalf("freshness body lacks %s: %.200q", name, body)
	}
	rest := body[start+len(key):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatalf("freshness %s unterminated: %.200q", name, body)
	}
	parsed, err := time.Parse(time.RFC3339, rest[:end])
	if err != nil {
		t.Fatalf("%s %q does not parse as RFC3339: %v", name, rest[:end], err)
	}
	return parsed
}

// repositoriesTruthObservedAt decodes the envelope's
// truth.freshness.observed_at.
func repositoriesTruthObservedAt(t *testing.T, body []byte) time.Time {
	t.Helper()
	var envelope struct {
		Truth struct {
			Freshness struct {
				ObservedAt time.Time `json:"observed_at"`
			} `json:"freshness"`
		} `json:"truth"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode truth freshness: %v: %.200q", err, body)
	}
	return envelope.Truth.Freshness.ObservedAt
}
