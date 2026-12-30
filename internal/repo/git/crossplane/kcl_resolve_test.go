// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/content/shape"
)

func writeTestFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestEnrichKCLCompositionsCancelledContextFailsClosedWithoutMutation(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	compPath := writeTestFile(t, repo, "composition.yaml", "kind: Composition\n")
	writeTestFile(t, repo, "kcl/kcl.mod", "[package]\nname = \"bucket\"\nversion = \"1.0.0\"\n")
	writeTestFile(t, repo, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "s3-bucket" }`)

	row := map[string]any{
		"name":           "bucket-v1",
		"resource_count": 0,
		"resource_names": "",
		"kcl_sources":    []string{"oci://registry.example.org/org/kcl-bucket:v1.0.0"},
	}
	parsedFiles := []map[string]any{{
		"path":                    compPath,
		"crossplane_compositions": []map[string]any{row},
	}}
	shapeFiles := []shape.File{{
		Path: "composition.yaml",
		EntityBuckets: map[string][]shape.Entity{
			"crossplane_compositions": {{
				Name: "bucket-v1",
				Metadata: map[string]any{
					"resource_count": 0,
					"resource_names": "",
				},
			}},
		},
	}}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := EnrichKCLCompositions(ctx, repo, shapeFiles, parsedFiles, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("EnrichKCLCompositions(cancelled) error = %v, want context.Canceled", err)
	}
	if got := row["resource_count"]; got != 0 {
		t.Errorf("cancelled row resource_count mutated to %#v, want 0", got)
	}
	if _, present := row["resource_source"]; present {
		t.Errorf("cancelled row unexpectedly set resource_source: %#v", row["resource_source"])
	}
	meta := shapeFiles[0].EntityBuckets["crossplane_compositions"][0].Metadata
	if got := meta["resource_count"]; got != 0 {
		t.Errorf("cancelled shape entity resource_count mutated to %#v, want 0", got)
	}
}

func TestLoadKCLModuleSummaryRejectsSymlinkEscapesAndOversizeMod(t *testing.T) {
	t.Parallel()

	t.Run("kcl.mod symlink outside repo fails closed", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		outsideMod := writeTestFile(t, outside, "kcl.mod", "[package]\nname = \"bucket\"\nversion = \"1.0.0\"\n")

		repo := t.TempDir()
		writeTestFile(t, repo, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "s3-bucket" }`)
		if err := os.Symlink(outsideMod, filepath.Join(repo, "kcl", "kcl.mod")); err != nil {
			t.Fatalf("symlink: %v", err)
		}

		cache := make(map[string]kclModuleSummary)
		summary, err := loadKCLModuleSummary(context.Background(), canonicalRepoRoot(repo), filepath.Join(repo, "kcl"), cache, nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if summary.loaded {
			t.Fatalf("expected symlinked kcl.mod escape to fail closed, got %+v", summary)
		}
	})

	t.Run(".k symlink outside repo is skipped", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		outsideK := writeTestFile(t, outside, "secret.k", `_s = { "krm.kcl.dev/composition-resource-name" = "escaped-name" }`)

		repo := t.TempDir()
		writeTestFile(t, repo, "kcl/kcl.mod", "[package]\nname = \"bucket\"\nversion = \"1.0.0\"\n")
		writeTestFile(t, repo, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "in-repo-name" }`)
		if err := os.Symlink(outsideK, filepath.Join(repo, "kcl", "escaped.k")); err != nil {
			t.Fatalf("symlink: %v", err)
		}

		cache := make(map[string]kclModuleSummary)
		summary, err := loadKCLModuleSummary(context.Background(), canonicalRepoRoot(repo), filepath.Join(repo, "kcl"), cache, nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !summary.loaded || !slices.Equal(summary.resourceNames, []string{"in-repo-name"}) {
			t.Fatalf("summary = %+v, want only [in-repo-name]", summary)
		}
	})

	t.Run("oversize kcl.mod fails closed", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		oversize := "[package]\nname = \"bucket\"\nversion = \"1.0.0\"\n# " + strings.Repeat("a", maxKCLModBytes)
		writeTestFile(t, repo, "kcl/kcl.mod", oversize)
		writeTestFile(t, repo, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "s3-bucket" }`)

		cache := make(map[string]kclModuleSummary)
		summary, err := loadKCLModuleSummary(context.Background(), canonicalRepoRoot(repo), filepath.Join(repo, "kcl"), cache, nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if summary.loaded {
			t.Fatalf("expected oversize kcl.mod to fail closed, got %+v", summary)
		}
	})
}

func TestScanKCLDirResourceNamesExcludesAllFixtureDirsAndEnforcesCaps(t *testing.T) {
	t.Parallel()

	t.Run("all excluded dirs and dot-dirs are skipped", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		writeTestFile(t, repo, "kcl/main.k", `_ok = { "krm.kcl.dev/composition-resource-name" = "kept-resource" }`)
		for _, excluded := range []string{"testdata", "tests", "test", "examples", "example", "__fixtures__", ".hidden"} {
			writeTestFile(t, repo, "kcl/"+excluded+"/skip.k", `_x = { "krm.kcl.dev/composition-resource-name" = "skip-`+excluded+`" }`)
		}

		names, err := scanKCLDirResourceNames(context.Background(), canonicalRepoRoot(repo), filepath.Join(repo, "kcl"), nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !slices.Equal(names, []string{"kept-resource"}) {
			t.Fatalf("names = %#v, want [kept-resource]", names)
		}
	})

	t.Run("file count and byte budget caps log warning and stop cleanly", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		writeTestFile(t, repo, "kcl/a.k", `_a = { "krm.kcl.dev/composition-resource-name" = "alpha" }`)
		writeTestFile(t, repo, "kcl/b.k", `_b = { "krm.kcl.dev/composition-resource-name" = "beta" }`)
		writeTestFile(t, repo, "kcl/c.k", `_c = { "krm.kcl.dev/composition-resource-name" = "gamma" }`)

		var fileLog bytes.Buffer
		fileLogger := slog.New(slog.NewTextHandler(&fileLog, &slog.HandlerOptions{Level: slog.LevelWarn}))
		names, err := scanKCLDirResourceNamesWithCaps(
			context.Background(),
			canonicalRepoRoot(repo),
			filepath.Join(repo, "kcl"),
			2,
			maxKCLModuleTotalBytes,
			fileLogger,
		)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !slices.Equal(names, []string{"alpha", "beta"}) {
			t.Fatalf("file-capped names = %#v, want [alpha beta]", names)
		}
		if !strings.Contains(fileLog.String(), "Crossplane KCL module scan hit budget cap") {
			t.Errorf("expected budget cap warning log, got %q", fileLog.String())
		}

		var byteLog bytes.Buffer
		byteLogger := slog.New(slog.NewTextHandler(&byteLog, &slog.HandlerOptions{Level: slog.LevelWarn}))
		namesByBytes, err := scanKCLDirResourceNamesWithCaps(
			context.Background(),
			canonicalRepoRoot(repo),
			filepath.Join(repo, "kcl"),
			maxKCLScanFiles,
			80, // fits only a.k (~57 bytes), not b.k
			byteLogger,
		)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !slices.Equal(namesByBytes, []string{"alpha"}) {
			t.Fatalf("byte-capped names = %#v, want [alpha]", namesByBytes)
		}
		if !strings.Contains(byteLog.String(), "Crossplane KCL module scan hit budget cap") {
			t.Errorf("expected byte cap warning log, got %q", byteLog.String())
		}
	})
}
