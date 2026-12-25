// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package audit_test

import (
	"strconv"
	"sync"

	"github.com/eshu-hq/eshu-api/internal/query/store/audit"
)

type classifyCache struct {
	mu         sync.Mutex
	mismatches []string
}

var classifyMemo = &classifyCache{}

func classifyCacheKey(statement audit.Statement) string {
	return strconv.Itoa(len(statement.SQL)) + ":" + statement.SQL + audit.ClassifierArgsView(statement.SQL, statement.Args)
}

func (c *classifyCache) mismatch(problem string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mismatches = append(c.mismatches, problem)
}

func (c *classifyCache) problems() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.mismatches...)
}
