// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

//go:build unix

package crossplane

import (
	"context"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
)

func TestKCLReadAndScanSkipFIFOsWithoutBlocking(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeTestFile(t, repo, "kcl/kcl.mod", "[package]\nname = \"bucket\"\nversion = \"1.0.0\"\n")
	writeTestFile(t, repo, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "s3-bucket" }`)

	fifoK := filepath.Join(repo, "kcl", "pipe.k")
	if err := syscall.Mkfifo(fifoK, 0o600); err != nil {
		t.Fatalf("Mkfifo(%s): %v", fifoK, err)
	}
	if _, ok := readBoundedFile(fifoK, maxKCLModBytes); ok {
		t.Fatal("readBoundedFile(fifo) returned ok=true, want false")
	}

	names, err := scanKCLDirResourceNamesWithCaps(
		context.Background(),
		canonicalRepoRoot(repo),
		filepath.Join(repo, "kcl"),
		discovery.PathRules{},
		nil,
		maxKCLScanFiles,
		maxKCLModuleTotalBytes,
		nil,
	)
	if err != nil {
		t.Fatalf("scanKCLDirResourceNamesWithCaps error: %v", err)
	}
	if !slices.Equal(names, []string{"s3-bucket"}) {
		t.Fatalf("names = %#v, want [s3-bucket]", names)
	}
}
