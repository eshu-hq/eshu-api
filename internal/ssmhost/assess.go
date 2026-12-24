// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ssmhost

import (
	"sort"
	"time"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
)

// HostStreamAssessment holds the typed decoded observations and stream
// freshness/coherence verdicts for one EC2 managed node without building
// Cypher graph write rows. Both ProjectHosts and downstream read/impact
// consumers share this assessment.
type HostStreamAssessment struct {
	Host                      factmeta.SSMHostTuple
	Apps                      []ApplicationObservation
	Platforms                 []PlatformObservation
	AppVerdict                factmeta.SSMHostStreamAssessment
	PlatformVerdicts          map[string]factmeta.SSMHostStreamAssessment
	ConflictedPlatformSources []string
	PairedPlatformSources     map[string]bool
	Skipped                   map[string]int
}

// AssessHosts validates bounds, groups decoded observations by HostKey
// (skipping tombstones), and evaluates application/platform stream coherence,
// freshness, and cross-type skew deterministically in HostKey order.
func AssessHosts(
	apps []ApplicationObservation,
	platforms []PlatformObservation,
	bounds Bounds,
	now time.Time,
) ([]HostStreamAssessment, error) {
	if err := bounds.Validate(); err != nil {
		return nil, err
	}
	byHost, keys, _ := groupHostWork(apps, platforms)
	out := make([]HostStreamAssessment, 0, len(keys))
	for _, key := range keys {
		assessed, _, _ := assessOneHost(byHost[key], bounds, now)
		out = append(out, assessed)
	}
	return out, nil
}

func groupHostWork(
	apps []ApplicationObservation,
	platforms []PlatformObservation,
) (map[string]*hostWork, []string, map[string]int) {
	skipped := map[string]int{}
	byHost := map[string]*hostWork{}
	for _, app := range apps {
		work := workFor(byHost, app.HostTuple())
		if app.Tombstone {
			work.skipped[skipTombstone]++
			skipped[skipTombstone]++
			continue
		}
		work.apps = append(work.apps, app)
	}
	for _, platform := range platforms {
		work := workFor(byHost, platform.HostTuple())
		if platform.Tombstone {
			work.skipped[skipTombstone]++
			skipped[skipTombstone]++
			continue
		}
		work.platforms = append(work.platforms, platform)
	}
	keys := make([]string, 0, len(byHost))
	for key := range byHost {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return byHost, keys, skipped
}

func assessOneHost(
	work *hostWork,
	bounds Bounds,
	now time.Time,
) (HostStreamAssessment, map[string][]PlatformObservation, []string) {
	assessed := HostStreamAssessment{
		Host:                  work.host,
		Apps:                  work.apps,
		Platforms:             work.platforms,
		PlatformVerdicts:      map[string]factmeta.SSMHostStreamAssessment{},
		PairedPlatformSources: map[string]bool{},
		Skipped:               work.skipped,
	}
	assessed.AppVerdict = factmeta.AssessSSMHostApplicationStream(applicationViewRows(work.apps), now, bounds.MaxCaptureAge)
	platformBySource := groupPlatformsBySource(work.platforms)
	sources := make([]string, 0, len(platformBySource))
	for source := range platformBySource {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	for _, source := range sources {
		if platformContentConflict(platformBySource[source]) {
			assessed.ConflictedPlatformSources = append(assessed.ConflictedPlatformSources, source)
			assessed.PlatformVerdicts[source] = factmeta.SSMHostStreamAssessment{Reason: "conflicting platform observations stay unresolved"}
			continue
		}
		verdict := assessPlatformSource(platformBySource[source], now, bounds)
		assessed.PlatformVerdicts[source] = verdict
		if !verdict.Complete || !assessed.AppVerdict.Complete {
			continue
		}
		if factmeta.SSMSkewPairs(assessed.AppVerdict.CaptureTime, verdict.CaptureTime, bounds.MaxCrossTypeSkew) {
			assessed.PairedPlatformSources[source] = true
		}
	}
	return assessed, platformBySource, sources
}
