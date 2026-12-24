// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"os"
	"strings"
)

// validateProductionQueryProfile refuses boot when ESHU_QUERY_PROFILE
// in eshu-api's environment is trimmed to anything other than "" or
// "production". Production-profile local compute lanes call this when
// their primary input (DSN or graph URI) is configured (before opening
// pools, graph handles, or telemetry) so enveloped truth.profile answers
// cannot silently diverge from a core-api running on a different query
// profile (#719).
func validateProductionQueryProfile(getenv func(string) string, lane string) error {
	if getenv == nil {
		getenv = os.Getenv
	}
	profile := getenv(g2PureQueryProfileEnv)
	if !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: %s: %s=%q in eshu-api's environment; the local lane answers as the production profile only (unset it or set production, and run core-api on production; otherwise enveloped answers diverge in truth.profile)",
			lane, g2PureQueryProfileEnv, strings.TrimSpace(profile))
	}
	return nil
}
