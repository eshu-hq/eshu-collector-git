// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package parserfixture

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordTreePortableAndRehydrate(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tree := filepath.Join(root, "sample")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tree, "main.go"), []byte("package sample\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tree, "main.tf"), []byte("resource \"aws_s3_bucket\" \"b\" {\n  bucket = \"test\"\n}\n"), 0o644); err != nil {
		t.Fatalf("write main.tf: %v", err)
	}

	emitter, err := NewEmitter(EmitterOptions{
		ScopeID:  "scope:sample",
		RepoID:   "repository:r_abcdef01",
		TreePath: tree,
	})
	if err != nil {
		t.Fatalf("NewEmitter failed: %v", err)
	}

	outPath := filepath.Join(root, "sample.fixture.json")
	if err := Record(context.Background(), emitter, outPath, root); err != nil {
		t.Fatalf("Record failed: %v", err)
	}
	loaded, err := LoadFile(outPath)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	if loaded.SourceSHA256 == "" || len(loaded.Scope.Facts) != 2 {
		t.Fatalf("loaded fixture = sha:%q facts:%d, want non-empty sha and 2 facts", loaded.SourceSHA256, len(loaded.Scope.Facts))
	}
	rehydrated, err := LoadFileRehydrated(outPath, root)
	if err != nil {
		t.Fatalf("LoadFileRehydrated failed: %v", err)
	}
	if !strings.HasPrefix(rehydrated.Scope.Facts[0].SourceURI, root) {
		t.Fatalf("rehydrated SourceURI = %q, want prefix %q", rehydrated.Scope.Facts[0].SourceURI, root)
	}

	// Single-file mode determinism & portability.
	b1, err := RecordSingleFileBytes(filepath.Join(tree, "main.tf"), root)
	if err != nil {
		t.Fatalf("RecordSingleFileBytes #1 failed: %v", err)
	}
	b2, err := RecordSingleFileBytes(filepath.Join(tree, "main.tf"), root)
	if err != nil {
		t.Fatalf("RecordSingleFileBytes #2 failed: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatal("RecordSingleFileBytes is not deterministic")
	}
}
