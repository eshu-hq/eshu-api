// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "net/http"

// contentEntitiesReadCorpus is the entities read corpus (#401): hits,
// a miss, a failed read (500 on a NUL byte PostgreSQL refuses), an
// unknown field, malformed and empty bodies, a wrong type,
// and the trailing-slash twin. The route takes no repository selector.
var contentEntitiesReadCorpus = contentOpCorpus{
	route: "/api/v0/content/entities/read",
	cases: []contentDifferentialCase{
		{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main"}`, http.StatusOK},
		{"/api/v0/content/entities/read", `{"entity_id":"content-entity-pkg"}`, http.StatusOK},
		{"/api/v0/content/entities/read", `{"entity_id":"content-entity-pkg","extra":true}`, http.StatusBadRequest},
		{"/api/v0/content/entities/read", `{"entity_id":"content-entity-missing"}`, http.StatusNotFound},
		{"/api/v0/content/entities/read", `{"entity_id":" content-entity-main "}`, http.StatusNotFound},
		{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main\u0000"}`, http.StatusInternalServerError},
		{"/api/v0/content/entities/read", `{"entity_id":""}`, http.StatusBadRequest},
		{"/api/v0/content/entities/read", `{}`, http.StatusBadRequest},
		{"/api/v0/content/entities/read", `{"entity_id":5}`, http.StatusBadRequest},
		{"/api/v0/content/entities/read", `{"entity_id":`, http.StatusBadRequest},
		{"/api/v0/content/entities/read", ``, http.StatusBadRequest},
		{"/api/v0/content/entities/read/", `{"entity_id":"content-entity-main"}`, http.StatusNotFound},
	},
	canary: []string{`{"entity_id":"entity-canary-c4d2"}`, `{"entity_id":"entity-canary-c4d2\u0000"}`},
}
