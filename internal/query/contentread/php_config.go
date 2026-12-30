// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/phpconfig"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/tracing"
)

const (
	phpConfigDefaultLimit = 50
	phpConfigMaxLimit     = 200
)

type phpConfigPageSearcher interface {
	SearchPHPConfigEntities(context.Context, []string, string, *querycontract.PHPConfigCursor, int) ([]querycontract.EntityContent, error)
}

// presentString distinguishes an omitted JSON key from a present key
// and refuses JSON null on decode so {"directive":null,"mode":"php-fpm"}
// cannot slip past the presence-based OpenAPI oneOf.
type presentString struct {
	present bool
	value   string
}

func (s *presentString) UnmarshalJSON(data []byte) error {
	s.present = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return &phpConfigInputError{"selector must be a string, not null"}
	}
	return json.Unmarshal(data, &s.value)
}

// Directive and Mode use presentString so presence is distinguishable
// from omission and JSON null is refused on decode: the OpenAPI oneOf
// is presence-based, so {"directive":"","mode":"php-fpm"} and
// {"directive":null,"mode":"php-fpm"} both answer 400.
type phpConfigSearchRequest struct {
	RepoID    string        `json:"repo_id"`
	Directive presentString `json:"directive"`
	Mode      presentString `json:"mode"`
	Limit     int           `json:"limit"`
	Cursor    string        `json:"cursor"`
}

// searchPHPConfig answers authored PHP declarations from indexed entities.
// The query cursor traverses the whole grant in stable entity order.
func (h *ContentHandler) searchPHPConfig(w http.ResponseWriter, r *http.Request) {
	var req phpConfigSearchRequest
	if err := querycontract.ReadJSON(r, &req); err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Directive.present == req.Mode.present {
		querycontract.WriteError(w, http.StatusBadRequest, "provide exactly one of directive or mode")
		return
	}
	if req.Directive.present && strings.TrimSpace(req.Directive.value) == "" {
		querycontract.WriteError(w, http.StatusBadRequest, "directive must not be empty")
		return
	}
	if req.Mode.present && req.Mode.value == "" {
		querycontract.WriteError(w, http.StatusBadRequest, "mode must not be empty")
		return
	}
	if req.Limit == 0 {
		req.Limit = phpConfigDefaultLimit
	}
	if req.Limit < 1 || req.Limit > phpConfigMaxLimit {
		querycontract.WriteError(w, http.StatusBadRequest, "limit must be between 1 and 200")
		return
	}
	name := ""
	if req.Directive.present {
		if !phpConfigNameAllowed(req.Directive.value) || phpconfig.CredentialKey(req.Directive.value) {
			querycontract.WriteError(w, http.StatusBadRequest, "invalid directive")
			return
		}
		name = "php_directive:" + strings.ToLower(req.Directive.value)
	} else {
		if req.Mode.value != "mod_php" && req.Mode.value != "php-fpm" {
			querycontract.WriteError(w, http.StatusBadRequest, "mode must be mod_php or php-fpm")
			return
		}
		name = "php_server_mode:" + req.Mode.value
	}
	searcher, ok := h.Content.(phpConfigPageSearcher)
	if !ok {
		querycontract.WriteError(w, http.StatusNotImplemented, "PHP configuration search unavailable")
		return
	}
	hasCursor := strings.TrimSpace(req.Cursor) != ""
	access := querycontract.RepositoryAccessFilterFromContext(r.Context()).WithCanonicalScopeRepositories()
	if access.Empty() {
		h.writePHPConfigSearch(w, r, []querycontract.EntityContent{}, req.Limit, hasCursor, false, name, req.RepoID)
		return
	}
	if req.RepoID != "" {
		repoID, err := h.resolveRepositorySelectorForAccess(r.Context(), req.RepoID, access)
		if err != nil {
			writeContentSelectorError(w, r, err, "code_search.content_search")
			return
		}
		req.RepoID = repoID
	}
	cursor, err := decodePHPConfigCursor(req.Cursor, name, req.RepoID)
	if err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	var repoIDs []string
	if req.RepoID != "" {
		repoIDs = []string{req.RepoID}
	} else if access.Scoped() {
		repoIDs = access.RepositorySearchIDs()
	}
	results, err := searcher.SearchPHPConfigEntities(r.Context(), repoIDs, name, cursor, req.Limit+1)
	if err != nil {
		if querycontract.WriteGraphReadError(w, r, err, "code_search.content_search") {
			return
		}
		tracing.WriteServerFailure(w, r, err, http.StatusInternalServerError, contentEntitySearchFailedMessage)
		return
	}
	truncated := len(results) > req.Limit
	if truncated {
		results = results[:req.Limit]
	}
	for i := range results {
		results[i].SourceCache = ""
	}
	h.writePHPConfigSearch(w, r, results, req.Limit, hasCursor, truncated, name, req.RepoID)
}

func (h *ContentHandler) writePHPConfigSearch(w http.ResponseWriter, r *http.Request, results []querycontract.EntityContent, limit int, hasCursor, truncated bool, name, repoID string) {
	response := map[string]any{"results": results, "count": len(results), "limit": limit, "truncated": truncated}
	var nextArgs map[string]any
	if truncated {
		last := results[len(results)-1]
		position := querycontract.PHPConfigCursor{Name: name, FilterRepoID: repoID, RepoID: last.RepoID, RelativePath: last.RelativePath, StartLine: last.StartLine, EntityID: last.EntityID}
		encoded, _ := json.Marshal(position)
		token := base64.RawURLEncoding.EncodeToString(encoded)
		response["next_cursor"] = token
		nextArgs = map[string]any{"cursor": token}
	}
	response["pagination"] = pagination.CursorLowerBound(len(results), limit, hasCursor, truncated, nextArgs, "")
	querycontract.WriteSuccess(w, r, http.StatusOK, response, querycontract.BuildTruthEnvelope(h.profile(), "code_search.content_search", querycontract.TruthBasisContentIndex, "resolved from guarded PHP configuration entities"))
}

func decodePHPConfigCursor(encoded, name, repoID string) (*querycontract.PHPConfigCursor, error) {
	if encoded == "" {
		return nil, nil
	}
	if len(encoded) > 2048 {
		return nil, &phpConfigInputError{"cursor too long"}
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, &phpConfigInputError{"invalid cursor"}
	}
	var cursor querycontract.PHPConfigCursor
	if err := json.Unmarshal(raw, &cursor); err != nil || cursor.RepoID == "" || cursor.RelativePath == "" || cursor.EntityID == "" || cursor.StartLine < 0 || cursor.StartLine > math.MaxInt32 {
		return nil, &phpConfigInputError{"invalid cursor"}
	}
	if cursor.Name != name || cursor.FilterRepoID != repoID {
		return nil, &phpConfigInputError{"cursor does not match query"}
	}
	if repoID != "" && cursor.RepoID != repoID {
		return nil, &phpConfigInputError{"cursor outside repository"}
	}
	return &cursor, nil
}

type phpConfigInputError struct{ message string }

func (e *phpConfigInputError) Error() string { return e.message }

func phpConfigNameAllowed(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, ch := range name {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '_', ch == '.', ch == '-':
		default:
			return false
		}
	}
	return true
}
