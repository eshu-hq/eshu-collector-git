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
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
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

func TestEnrichKCLCompositionsMidCallCancellationLeavesEarlierRowsUnmutated(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	comp1Path := writeTestFile(t, repo, "a/composition.yaml", "kind: Composition\n")
	writeTestFile(t, repo, "a/kcl/kcl.mod", "[package]\nname = \"alpha\"\nversion = \"1.0.0\"\n")
	writeTestFile(t, repo, "a/kcl/main.k", `_a = { "krm.kcl.dev/composition-resource-name" = "alpha-bucket" }`)

	comp2Path := writeTestFile(t, repo, "b/composition.yaml", "kind: Composition\n")
	writeTestFile(t, repo, "b/kcl/kcl.mod", "[package]\nname = \"beta\"\nversion = \"1.0.0\"\n")
	writeTestFile(t, repo, "b/kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "beta-bucket" }`)

	row1 := map[string]any{
		"name":           "alpha-v1",
		"resource_count": 0,
		"resource_names": "",
		"kcl_sources":    []string{"oci://registry.example.org/org/kcl-alpha:v1.0.0"},
	}
	row2 := map[string]any{
		"name":           "beta-v1",
		"resource_count": 0,
		"resource_names": "",
		"kcl_sources":    []string{"oci://registry.example.org/org/kcl-beta:v1.0.0"},
	}
	parsedFiles := []map[string]any{
		{"path": comp1Path, "crossplane_compositions": []map[string]any{row1}},
		{"path": comp2Path, "crossplane_compositions": []map[string]any{row2}},
	}
	shapeFiles := []shape.File{
		{
			Path: "a/composition.yaml",
			EntityBuckets: map[string][]shape.Entity{
				"crossplane_compositions": {{
					Name:     "alpha-v1",
					Metadata: map[string]any{"resource_count": 0, "resource_names": ""},
				}},
			},
		},
		{
			Path: "b/composition.yaml",
			EntityBuckets: map[string][]shape.Entity{
				"crossplane_compositions": {{
					Name:     "beta-v1",
					Metadata: map[string]any{"resource_count": 0, "resource_names": ""},
				}},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	scanCount := 0
	opts := defaultKCLEnrichOptions(discovery.PathRules{}, false)
	opts.onBeforeScan = func(string) {
		scanCount++
		if scanCount == 2 {
			// Cancel mid-call right after composition 1 resolved and as
			// composition 2 enters its scan.
			cancel()
		}
	}

	err := enrichKCLCompositionsWithOptions(ctx, repo, shapeFiles, parsedFiles, nil, opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("enrichKCLCompositionsWithOptions error = %v, want context.Canceled", err)
	}
	if scanCount != 2 {
		t.Fatalf("scanCount = %d, want 2 (must enter loop and resolve first module before cancelling)", scanCount)
	}
	for idx, row := range []map[string]any{row1, row2} {
		if got := row["resource_count"]; got != 0 {
			t.Errorf("row[%d] resource_count mutated to %#v after mid-call cancellation, want 0", idx, got)
		}
		if _, present := row["resource_source"]; present {
			t.Errorf("row[%d] unexpectedly set resource_source after cancellation", idx)
		}
		meta := shapeFiles[idx].EntityBuckets["crossplane_compositions"][0].Metadata
		if got := meta["resource_count"]; got != 0 {
			t.Errorf("shapeFiles[%d] resource_count mutated to %#v after cancellation, want 0", idx, got)
		}
	}
}

func TestMismatchedPackageSkipsKCLFileScanAndEmitsNoCapWarning(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	compPath := writeTestFile(t, repo, "composition.yaml", "kind: Composition\n")
	writeTestFile(t, repo, "kcl/kcl.mod", "[package]\nname = \"unrelated\"\nversion = \"1.0.0\"\n")
	writeTestFile(t, repo, "kcl/a.k", `_a = { "krm.kcl.dev/composition-resource-name" = "a" }`)
	writeTestFile(t, repo, "kcl/b.k", `_b = { "krm.kcl.dev/composition-resource-name" = "b" }`)

	row := map[string]any{
		"name":           "wanted-v1",
		"resource_count": 0,
		"resource_names": "",
		"kcl_sources":    []string{"oci://registry.example.org/org/kcl-wanted:v1.0.0"},
	}
	parsedFiles := []map[string]any{{
		"path":                    compPath,
		"crossplane_compositions": []map[string]any{row},
	}}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	scanned := false
	opts := kclEnrichOptions{
		maxFiles:      1,
		maxTotalBytes: maxKCLModuleTotalBytes,
		onBeforeScan:  func(string) { scanned = true },
	}
	if err := enrichKCLCompositionsWithOptions(context.Background(), repo, nil, parsedFiles, logger, opts); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if scanned {
		t.Fatal("mismatched kcl.mod package unexpectedly scanned .k files")
	}
	if logBuf.Len() != 0 {
		t.Fatalf("mismatched kcl.mod unexpectedly emitted warning log: %q", logBuf.String())
	}
}

func TestLoadKCLModuleRejectsSymlinkEscapesAndOversizeMod(t *testing.T) {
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

		cache := make(map[string]*kclModuleCacheEntry)
		entry, err := loadKCLModuleHeader(context.Background(), canonicalRepoRoot(repo), filepath.Join(repo, "kcl"), cache)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if entry.valid {
			t.Fatalf("expected symlinked kcl.mod escape to fail closed, got %+v", entry)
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

		cache := make(map[string]*kclModuleCacheEntry)
		root := canonicalRepoRoot(repo)
		entry, err := loadKCLModuleHeader(context.Background(), root, filepath.Join(repo, "kcl"), cache)
		if err != nil || !entry.valid {
			t.Fatalf("loadKCLModuleHeader() = (%+v, %v), want valid", entry, err)
		}
		names, err := ensureKCLModuleScanned(context.Background(), root, entry, nil, defaultKCLEnrichOptions(discovery.PathRules{}, false))
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !slices.Equal(names, []string{"in-repo-name"}) {
			t.Fatalf("names = %#v, want only [in-repo-name]", names)
		}
	})

	t.Run("repo root symlinked as kcl/ fails closed", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		writeTestFile(t, repo, "kcl.mod", "[package]\nname = \"bucket\"\nversion = \"1.0.0\"\n")
		writeTestFile(t, repo, "root.k", `_b = { "krm.kcl.dev/composition-resource-name" = "root-bucket" }`)
		if err := os.Symlink(repo, filepath.Join(repo, "kcl")); err != nil {
			t.Fatalf("symlink: %v", err)
		}

		cache := make(map[string]*kclModuleCacheEntry)
		entry, err := loadKCLModuleHeader(context.Background(), canonicalRepoRoot(repo), filepath.Join(repo, "kcl"), cache)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if entry.valid {
			t.Fatalf("expected kcl -> repo root symlink to fail closed, got %+v", entry)
		}
	})

	t.Run("oversize kcl.mod fails closed", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		oversize := "[package]\nname = \"bucket\"\nversion = \"1.0.0\"\n# " + strings.Repeat("a", maxKCLModBytes)
		writeTestFile(t, repo, "kcl/kcl.mod", oversize)
		writeTestFile(t, repo, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "s3-bucket" }`)

		cache := make(map[string]*kclModuleCacheEntry)
		entry, err := loadKCLModuleHeader(context.Background(), canonicalRepoRoot(repo), filepath.Join(repo, "kcl"), cache)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if entry.valid {
			t.Fatalf("expected oversize kcl.mod to fail closed, got %+v", entry)
		}
	})
}

func TestScanKCLDirResourceNamesExcludesAllFixtureDirsAndEnforcesCaps(t *testing.T) {
	t.Parallel()

	t.Run("all excluded dirs, vendor/build dirs, dot-dirs, and PathRules globs are skipped", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		writeTestFile(t, repo, "kcl/main.k", `_ok = { "krm.kcl.dev/composition-resource-name" = "kept-resource" }`)
		writeTestFile(t, repo, "kcl/generated/skip_glob.k", `_g = { "krm.kcl.dev/composition-resource-name" = "skip-glob" }`)
		for _, excluded := range []string{"testdata", "tests", "test", "examples", "example", "__fixtures__", "vendor", "node_modules", "build", "dist", "target", ".hidden"} {
			writeTestFile(t, repo, "kcl/"+excluded+"/skip.k", `_x = { "krm.kcl.dev/composition-resource-name" = "skip-`+excluded+`" }`)
		}

		rules := discovery.NewPathRules(discovery.Options{
			IgnoredPathGlobs: []discovery.PathGlobRule{{Pattern: "kcl/generated/**", Reason: "generated"}},
		})
		names, err := scanKCLDirResourceNamesWithCaps(
			context.Background(),
			canonicalRepoRoot(repo),
			filepath.Join(repo, "kcl"),
			rules,
			nil,
			maxKCLScanFiles,
			maxKCLModuleTotalBytes,
			nil,
		)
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
			discovery.PathRules{},
			nil,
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
			discovery.PathRules{},
			nil,
			maxKCLScanFiles,
			80,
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
