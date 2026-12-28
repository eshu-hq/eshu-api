// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	terraformcatalog "github.com/eshu-hq/eshu-api/internal/pgstore/terraform/catalog"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
)

const maxCursorBytes = 2048

func cursorSeenProvider(c *terraformcatalog.ProviderCursor) int {
	if c == nil {
		return 0
	}
	return c.Seen
}

func cursorSeenModule(c *terraformcatalog.ModuleCursor) int {
	if c == nil {
		return 0
	}
	return c.Seen
}

func pageReturned(rows, groups int, groupBy string) int {
	if groupBy != terraformcatalog.GroupByNone {
		return groups
	}
	return rows
}

func nextCursorSeen(hasCursor bool, prevSeen, returned int) int {
	if !hasCursor {
		return pagination.NextCursorSeen(0, returned, true)
	}
	return pagination.NextCursorSeen(prevSeen, returned, prevSeen > 0)
}

func encodeProviderCursor(c *terraformcatalog.ProviderCursor, groupBy string) (string, error) {
	if c == nil {
		return "", nil
	}
	copied := *c
	if copied.GroupBy == "" {
		copied.GroupBy = groupBy
	}
	raw, err := json.Marshal(&copied)
	if err != nil {
		return "", fmt.Errorf("encode provider cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeProviderCursor(token, expectedGroupBy string) (*terraformcatalog.ProviderCursor, error) {
	if len(token) > maxCursorBytes {
		return nil, requestError("cursor is invalid")
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, requestError("cursor is invalid")
	}
	var c terraformcatalog.ProviderCursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, requestError("cursor is invalid")
	}
	if c.GroupBy == "" || c.GroupBy != expectedGroupBy {
		return nil, requestError("cursor is invalid or does not match group_by")
	}
	if c.Page < 0 || c.Page > pagination.MaxCursorPage || c.Seen < 0 || c.Seen > pagination.MaxCursorSeen {
		return nil, requestError("cursor is invalid")
	}
	return &c, nil
}

func encodeModuleCursor(c *terraformcatalog.ModuleCursor, groupBy string) (string, error) {
	if c == nil {
		return "", nil
	}
	copied := *c
	if copied.GroupBy == "" {
		copied.GroupBy = groupBy
	}
	raw, err := json.Marshal(&copied)
	if err != nil {
		return "", fmt.Errorf("encode module cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeModuleCursor(token, expectedGroupBy string) (*terraformcatalog.ModuleCursor, error) {
	if len(token) > maxCursorBytes {
		return nil, requestError("cursor is invalid")
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, requestError("cursor is invalid")
	}
	var c terraformcatalog.ModuleCursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, requestError("cursor is invalid")
	}
	if c.GroupBy == "" || c.GroupBy != expectedGroupBy {
		return nil, requestError("cursor is invalid or does not match group_by")
	}
	if c.Page < 0 || c.Page > pagination.MaxCursorPage || c.Seen < 0 || c.Seen > pagination.MaxCursorSeen {
		return nil, requestError("cursor is invalid")
	}
	return &c, nil
}
