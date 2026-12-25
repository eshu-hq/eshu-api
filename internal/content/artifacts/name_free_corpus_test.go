// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package artifacts

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// nameFreeCase is one recorded file set of testdata/name_free_corpus.jsonl.
type nameFreeCase struct {
	Name  string `json:"name"`
	Files []struct {
		RelativePath string `json:"relative_path"`
		Content      string `json:"content"`
	} `json:"files"`
}

func (c nameFreeCase) files() []File {
	files := make([]File, 0, len(c.Files))
	for _, f := range c.Files {
		files = append(files, File{RelativePath: f.RelativePath, Content: f.Content})
	}
	return files
}

func nameFreeLoadCorpus(t *testing.T) []nameFreeCase {
	t.Helper()
	handle, err := os.Open(filepath.Join("testdata", "name_free_corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = handle.Close() }()
	var cases []nameFreeCase
	scanner := bufio.NewScanner(handle)
	scanner.Buffer(make([]byte, 1<<20), 1<<24)
	for scanner.Scan() {
		var c nameFreeCase
		if err := json.Unmarshal(scanner.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, c)
	}
	return cases
}
