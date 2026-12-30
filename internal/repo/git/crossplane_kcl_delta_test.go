// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDeltaSyncReemitsCrossplaneCompositionWhenKCLFilesChangeOrDelete(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: delta-bucket-v1alpha1
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-delta-bucket:v1.0.0
`)
	writeFile(t, dir, "kcl/kcl.mod", "[package]\nname = \"delta-bucket\"\nversion = \"1.0.0\"\n")
	writeFile(t, dir, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "s3-bucket" }`)
	writeFile(t, dir, "values.yaml", "replicaCount: 2\n")
	writeFile(t, dir, "kcl/main_test.k", `_t = { "krm.kcl.dev/composition-resource-name" = "ignored-test" }`)
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "initial")
	baseHead := runGitCmd(t, dir, "rev-parse", "HEAD")

	snapshotter := NativeRepositorySnapshotter{
		ParseWorkers: 1,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	refs, err := LocalGitRefs(context.Background(), dir)
	if err != nil {
		t.Fatalf("LocalGitRefs: %v", err)
	}
	fullBefore, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/acme/delta-kcl.git",
		DisplayName:     "delta-kcl",
		GitRefs:         refs,
		SourceCommitSHA: baseHead,
	})
	if err != nil {
		t.Fatalf("fullBefore SnapshotRepository: %v", err)
	}
	hintBefore := snapshotFreshnessHintForVersion(fullBefore, "v1")

	// Commit 2: edit ONLY kcl/main.k (composition.yaml untouched).
	writeFile(t, dir, "kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "s3-bucket" }
_p = { "krm.kcl.dev/composition-resource-name" = "bucket-policy" }
`)
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "add policy resource in kcl/main.k")
	editHead := runGitCmd(t, dir, "rev-parse", "HEAD")

	deltaEdit, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:               dir,
		RemoteURL:              "https://github.com/acme/delta-kcl.git",
		DisplayName:            "delta-kcl",
		GitRefs:                refs,
		SourceCommitSHA:        editHead,
		Delta:                  true,
		DeltaBaselineCommitSHA: baseHead,
		FileTargets:            []string{filepath.Join(dir, "kcl", "main.k")},
	})
	if err != nil {
		t.Fatalf("deltaEdit SnapshotRepository: %v", err)
	}
	if !slices.Contains(deltaEdit.DeltaRelativePaths, "composition.yaml") {
		t.Fatalf("deltaEdit.DeltaRelativePaths = %#v, want composition.yaml included", deltaEdit.DeltaRelativePaths)
	}
	if slices.Contains(deltaEdit.DeltaRelativePaths, "values.yaml") {
		t.Fatalf("deltaEdit.DeltaRelativePaths unexpectedly expanded unrelated values.yaml: %#v", deltaEdit.DeltaRelativePaths)
	}
	assertSnapshotCompositionKCLState(t, deltaEdit, 2, "bucket-policy,s3-bucket", "in_repo_kcl")

	// A delta touching only kcl/main_test.k must NOT expand composition.yaml.
	deltaTestOnly, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:               dir,
		RemoteURL:              "https://github.com/acme/delta-kcl.git",
		DisplayName:            "delta-kcl",
		GitRefs:                refs,
		SourceCommitSHA:        editHead,
		Delta:                  true,
		DeltaBaselineCommitSHA: baseHead,
		FileTargets:            []string{filepath.Join(dir, "kcl", "main_test.k")},
	})
	if err != nil {
		t.Fatalf("deltaTestOnly SnapshotRepository: %v", err)
	}
	if slices.Contains(deltaTestOnly.DeltaRelativePaths, "composition.yaml") {
		t.Fatalf("kcl/main_test.k delta unexpectedly expanded composition.yaml: %#v", deltaTestOnly.DeltaRelativePaths)
	}

	// Full snapshot with the same head must yield a different freshness hint
	// from fullBefore even though composition.yaml bytes never changed.
	fullAfterEdit, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/acme/delta-kcl.git",
		DisplayName:     "delta-kcl",
		GitRefs:         refs,
		SourceCommitSHA: baseHead, // same commit to prove freshness hint reacts to KCL metadata directly
	})
	if err != nil {
		t.Fatalf("fullAfterEdit SnapshotRepository: %v", err)
	}
	hintAfterEdit := snapshotFreshnessHintForVersion(fullAfterEdit, "v1")
	if hintAfterEdit == hintBefore {
		t.Fatalf("snapshotFreshnessHint did not change when kcl/main.k changed (hint=%s)", hintAfterEdit)
	}

	// Commit 3: delete kcl/kcl.mod and edit an unrelated file so FileTargets is
	// non-empty while composition.yaml remains untouched.
	if err := os.Remove(filepath.Join(dir, "kcl", "kcl.mod")); err != nil {
		t.Fatalf("remove kcl.mod: %v", err)
	}
	writeFile(t, dir, "README.md", "updated\n")
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "remove kcl/kcl.mod")
	deleteHead := runGitCmd(t, dir, "rev-parse", "HEAD")

	deltaDelete, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:               dir,
		RemoteURL:              "https://github.com/acme/delta-kcl.git",
		DisplayName:            "delta-kcl",
		GitRefs:                refs,
		SourceCommitSHA:        deleteHead,
		Delta:                  true,
		DeltaBaselineCommitSHA: editHead,
		FileTargets:            []string{filepath.Join(dir, "README.md")},
		DeletedRelativePaths:   []string{"kcl/kcl.mod"},
	})
	if err != nil {
		t.Fatalf("deltaDelete SnapshotRepository: %v", err)
	}
	if !slices.Contains(deltaDelete.DeltaRelativePaths, "composition.yaml") {
		t.Fatalf("deltaDelete.DeltaRelativePaths = %#v, want composition.yaml included", deltaDelete.DeltaRelativePaths)
	}
	assertSnapshotCompositionKCLState(t, deltaDelete, 0, "", "")
}

func TestDeltaSyncScopesSubdirectoryKCLChangesToSiblingYAML(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "deploy/composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: deploy-bucket
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-deploy-bucket:v1.0.0
`)
	writeFile(t, dir, "deploy/kcl/kcl.mod", "[package]\nname = \"deploy-bucket\"\nversion = \"1.0.0\"\n")
	writeFile(t, dir, "deploy/kcl/main.k", `_b = { "krm.kcl.dev/composition-resource-name" = "deploy-res" }`)
	writeFile(t, dir, "modules/kcl/bucket/composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: nested-kcl-bucket
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-nested-bucket:v1.0.0
`)
	writeFile(t, dir, "modules/kcl/bucket/kcl/kcl.mod", "[package]\nname = \"nested-bucket\"\nversion = \"1.0.0\"\n")
	writeFile(t, dir, "modules/kcl/bucket/kcl/main.k", `_n = { "krm.kcl.dev/composition-resource-name" = "nested-res" }`)
	writeFile(t, dir, "other/unrelated.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: unrelated\n")
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "initial")
	head := runGitCmd(t, dir, "rev-parse", "HEAD")

	snapshotter := NativeRepositorySnapshotter{
		ParseWorkers: 1,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	refs, err := LocalGitRefs(context.Background(), dir)
	if err != nil {
		t.Fatalf("LocalGitRefs: %v", err)
	}
	deltaSnap, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:               dir,
		RemoteURL:              "https://github.com/acme/sub-kcl.git",
		DisplayName:            "sub-kcl",
		GitRefs:                refs,
		SourceCommitSHA:        head,
		Delta:                  true,
		DeltaBaselineCommitSHA: head,
		FileTargets:            []string{filepath.Join(dir, "deploy", "kcl", "main.k")},
	})
	if err != nil {
		t.Fatalf("deltaSnap SnapshotRepository: %v", err)
	}
	if !slices.Contains(deltaSnap.DeltaRelativePaths, "deploy/composition.yaml") {
		t.Fatalf("expected deploy/composition.yaml in DeltaRelativePaths, got %#v", deltaSnap.DeltaRelativePaths)
	}
	if slices.Contains(deltaSnap.DeltaRelativePaths, "other/unrelated.yaml") {
		t.Fatalf("unexpected other/unrelated.yaml in DeltaRelativePaths: %#v", deltaSnap.DeltaRelativePaths)
	}
	assertSnapshotCompositionKCLState(t, deltaSnap, 1, "deploy-res", "in_repo_kcl")

	// Nested ancestor directory named "kcl" (modules/kcl/bucket/kcl/main.k)
	// must still expand modules/kcl/bucket/composition.yaml.
	nestedSnap, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:               dir,
		RemoteURL:              "https://github.com/acme/sub-kcl.git",
		DisplayName:            "sub-kcl",
		GitRefs:                refs,
		SourceCommitSHA:        head,
		Delta:                  true,
		DeltaBaselineCommitSHA: head,
		FileTargets:            []string{filepath.Join(dir, "modules", "kcl", "bucket", "kcl", "main.k")},
	})
	if err != nil {
		t.Fatalf("nestedSnap SnapshotRepository: %v", err)
	}
	if !slices.Contains(nestedSnap.DeltaRelativePaths, "modules/kcl/bucket/composition.yaml") {
		t.Fatalf("expected modules/kcl/bucket/composition.yaml in DeltaRelativePaths, got %#v", nestedSnap.DeltaRelativePaths)
	}
	assertSnapshotCompositionKCLState(t, nestedSnap, 1, "nested-res", "in_repo_kcl")
}

func TestSnapshotRepositoryHonorsRepoDiscoveryConfigAndEshuIgnoreForKCL(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: governed-bucket
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-governed-bucket:v1.0.0
`)
	writeFile(t, dir, "kcl/kcl.mod", "[package]\nname = \"governed-bucket\"\nversion = \"1.0.0\"\n")
	writeFile(t, dir, "kcl/main.k", `_kept = { "krm.kcl.dev/composition-resource-name" = "kept-bucket" }`)
	writeFile(t, dir, "kcl/gen/generated.k", `_gen = { "krm.kcl.dev/composition-resource-name" = "skip-discovery-json" }`)
	writeFile(t, dir, "kcl/third_party/vendored.k", `_v = { "krm.kcl.dev/composition-resource-name" = "skip-vendor-roots" }`)
	writeFile(t, dir, "kcl/ignored_by_eshuignore.k", `_i = { "krm.kcl.dev/composition-resource-name" = "skip-eshuignore" }`)
	writeFile(t, dir, ".eshu/discovery.json", `{"ignored_path_globs":[{"path":"kcl/gen/**","reason":"generated"}]}`)
	writeFile(t, dir, ".eshu/vendor-roots.json", `{"vendor_roots":[{"path":"kcl/third_party"}]}`)
	writeFile(t, dir, ".eshuignore", "kcl/ignored_by_eshuignore.k\n")
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "add governed kcl repo")
	head := runGitCmd(t, dir, "rev-parse", "HEAD")

	snapshotter := NativeRepositorySnapshotter{
		ParseWorkers: 1,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	refs, err := LocalGitRefs(context.Background(), dir)
	if err != nil {
		t.Fatalf("LocalGitRefs: %v", err)
	}
	snap, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/acme/governed-kcl.git",
		DisplayName:     "governed-kcl",
		GitRefs:         refs,
		SourceCommitSHA: head,
	})
	if err != nil {
		t.Fatalf("SnapshotRepository: %v", err)
	}
	assertSnapshotCompositionKCLState(t, snap, 1, "kept-bucket", "in_repo_kcl")
}

func assertSnapshotCompositionKCLState(
	t *testing.T,
	snap RepositorySnapshot,
	wantCount int,
	wantNames string,
	wantSource string,
) {
	t.Helper()

	var foundEntity bool
	for _, e := range snap.ContentEntities {
		if e.EntityType != "CrossplaneComposition" {
			continue
		}
		foundEntity = true
		if got, ok := e.Metadata["resource_count"].(int); !ok || got != wantCount {
			t.Errorf("content_entity resource_count = %#v, want %d", e.Metadata["resource_count"], wantCount)
		}
		if got, _ := e.Metadata["resource_names"].(string); got != wantNames {
			t.Errorf("content_entity resource_names = %q, want %q", got, wantNames)
		}
		if got, _ := e.Metadata["resource_source"].(string); got != wantSource {
			t.Errorf("content_entity resource_source = %q, want %q", got, wantSource)
		}
	}
	if !foundEntity {
		t.Fatal("expected CrossplaneComposition in snapshot.ContentEntities")
	}

	var foundFileRow bool
	for _, parsed := range snap.FileData {
		rows, _ := parsed["crossplane_compositions"].([]map[string]any)
		for _, r := range rows {
			foundFileRow = true
			if got, ok := r["resource_count"].(int); !ok || got != wantCount {
				t.Errorf("file row resource_count = %#v, want %d", r["resource_count"], wantCount)
			}
			if got, _ := r["resource_names"].(string); got != wantNames {
				t.Errorf("file row resource_names = %q, want %q", got, wantNames)
			}
			if got, _ := r["resource_source"].(string); got != wantSource {
				t.Errorf("file row resource_source = %q, want %q", got, wantSource)
			}
		}
	}
	if !foundFileRow {
		t.Fatal("expected crossplane_compositions row in snapshot.FileData")
	}
}
