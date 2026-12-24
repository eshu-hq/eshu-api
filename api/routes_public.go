// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	"github.com/eshu-hq/eshu-api/openapi"
)

// Public pre-auth documentation and OpenAPI specification route registration
// (formerly the Leaf B public carve-out in router.go and doc-UI shells in
// leafb_terminate.go).

// leafbSwaggerUIShell is the dest-served Swagger UI shell for
// GET /api/v0/docs: a line-verbatim subset port of the pinned core
// openapi/spec.go swaggerUIHTML const (the const line is dest-owned;
// the payload lines are gated byte-identical by scripts/check-parity.sh).
// Core serves this shell publicly with text/html; dest matches it.
const leafbSwaggerUIShell = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Eshu API - Swagger UI</title>
  <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = function () {
      window.ui = SwaggerUIBundle({
        url: "/api/v0/openapi.json",
        dom_id: "#swagger-ui",
        deepLinking: true
      });
    };
  </script>
</body>
</html>
`

// leafbReDocShell is the dest-served ReDoc shell for
// GET /api/v0/redoc: a line-verbatim subset port of the pinned core
// openapi/spec.go redocHTML const, same gate and headers as above.
const leafbReDocShell = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Eshu API - ReDoc</title>
</head>
<body>
  <redoc spec-url="/api/v0/openapi.json"></redoc>
  <script src="https://cdn.jsdelivr.net/npm/redoc@2/bundles/redoc.standalone.js"></script>
</body>
</html>
`

// serveLeafBDocUI writes one doc-UI shell with the core mount's headers
// (HTML with charset, 200, no CORS variation).
func serveLeafBDocUI(shell string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(shell))
	}
}

// registerPublicRoutes mounts the pre-auth documentation UI shells and the
// compiled OpenAPI specification outside any auth gate, ahead of the /api/
// catch-all fallback. /api/v0/openapi.json registers at the exact path only;
// docs and redoc also mount trailing-slash twins.
func (s *Server) registerPublicRoutes(mux *http.ServeMux) {
	for _, entry := range leafbWave {
		if entry.Serve != leafbServePublic {
			continue
		}
		var public http.Handler
		switch entry.Path {
		case "/api/v0/docs":
			public = s.instrumented(viaNative, serveLeafBDocUI(leafbSwaggerUIShell))
		case "/api/v0/redoc":
			public = s.instrumented(viaNative, serveLeafBDocUI(leafbReDocShell))
		case "/api/v0/openapi.json":
			public = s.instrumented(viaNative, http.HandlerFunc(openapi.ServeSpec))
		default:
			continue
		}
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, public)
		if entry.Path != "/api/v0/openapi.json" {
			mux.Handle(pattern+"/", public)
		}
	}
}
