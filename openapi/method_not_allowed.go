// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const (
	methodNotAllowedResponseRef   = "#/components/responses/MethodNotAllowed"
	methodNotAllowedResponseEntry = `"405": {"$ref": "` + methodNotAllowedResponseRef + `"}`
)

// openAPIOperationMethods enumerates HTTP method keys inside an OpenAPI
// path item object (excluding path-level metadata such as parameters).
var openAPIOperationMethods = []string{
	"get", "post", "put", "patch", "delete", "head", "options", "trace",
}

func isOpenAPIOperationMethod(key string) bool {
	for _, m := range openAPIOperationMethods {
		if key == m {
			return true
		}
	}
	return false
}

type jsonSplice struct {
	offset int
	text   string
}

type jsonFrame struct {
	kind         byte
	expectKey    bool
	currentKey   string
	openPos      int
	nonEmpty     bool
	isOperation  bool
	hasResponses bool
	isResponses  bool
	has405       bool
}

// attachMethodNotAllowedResponses injects the shared 405 MethodNotAllowed
// response reference into every operation inside a concatenated OpenAPI
// paths body that does not already declare one, while preserving all
// existing fragment bytes verbatim. Every registered /api/v0 and /api/v1
// route answers 405 with an Allow header and error_code "method_not_allowed"
// on disallowed HTTP methods via the router fallback (api/dispatch.go).
func attachMethodNotAllowedResponses(rawPaths string) (string, error) {
	src := "{" + rawPaths + "}"
	if !json.Valid([]byte(src)) {
		return "", fmt.Errorf("invalid paths JSON")
	}

	var stack []jsonFrame
	var splices []jsonSplice

	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '"':
			start := i + 1
			for i++; i < len(src); i++ {
				if src[i] == '\\' {
					i++
					continue
				}
				if src[i] == '"' {
					break
				}
			}
			if len(stack) > 0 {
				top := &stack[len(stack)-1]
				if top.kind == '{' && top.expectKey {
					key := src[start:i]
					top.currentKey = key
					top.expectKey = false
					top.nonEmpty = true
					if top.isOperation && key == "responses" {
						top.hasResponses = true
					}
					if top.isResponses && key == "405" {
						top.has405 = true
					}
				}
			}
		case '{':
			frame := jsonFrame{kind: '{', expectKey: true, openPos: i + 1}
			if len(stack) == 2 && stack[1].kind == '{' && isOpenAPIOperationMethod(stack[1].currentKey) {
				frame.isOperation = true
			} else if len(stack) == 3 && stack[2].isOperation && stack[2].currentKey == "responses" {
				frame.isResponses = true
			}
			stack = append(stack, frame)
		case '[':
			stack = append(stack, jsonFrame{kind: '['})
		case ',':
			if len(stack) > 0 && stack[len(stack)-1].kind == '{' {
				stack[len(stack)-1].expectKey = true
				stack[len(stack)-1].currentKey = ""
			}
		case '}', ']':
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.isResponses && !top.has405 {
				splices = append(splices, jsonSplice{
					offset: top.openPos,
					text:   format405Insert(src, top.openPos, top.nonEmpty),
				})
			} else if top.isOperation && !top.hasResponses {
				prefix := ""
				if top.nonEmpty {
					prefix = ", "
				}
				splices = append(splices, jsonSplice{
					offset: i,
					text:   prefix + `"responses": {` + methodNotAllowedResponseEntry + `}`,
				})
			}
		}
	}

	sort.Slice(splices, func(a, b int) bool {
		return splices[a].offset < splices[b].offset
	})

	var b strings.Builder
	b.Grow(len(src) + len(splices)*len(methodNotAllowedResponseEntry))
	cursor := 0
	for _, sp := range splices {
		b.WriteString(src[cursor:sp.offset])
		b.WriteString(sp.text)
		cursor = sp.offset
	}
	b.WriteString(src[cursor:])

	out := b.String()
	// Strip the synthetic outer braces added for scanning.
	return out[1 : len(out)-1], nil
}

func format405Insert(src string, openPos int, nonEmpty bool) string {
	if !nonEmpty {
		return methodNotAllowedResponseEntry
	}
	// Preserve newline + indentation style of multiline responses objects.
	if openPos < len(src) && src[openPos] == '\n' {
		indentEnd := openPos + 1
		for indentEnd < len(src) && (src[indentEnd] == ' ' || src[indentEnd] == '\t') {
			indentEnd++
		}
		return "\n" + src[openPos+1:indentEnd] + methodNotAllowedResponseEntry + ","
	}
	return methodNotAllowedResponseEntry + ", "
}
