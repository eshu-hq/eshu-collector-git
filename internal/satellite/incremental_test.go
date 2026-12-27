// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/prescancache"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
)

func runSatelliteHandle(
	t *testing.T,
	handler Handler,
	scopeID, genID string,
	cfg map[string]any,
) ([]collector.Fact, stream.Terminal) {
	t.Helper()
	var buf bytes.Buffer
	emitter, err := stream.NewEmitter(&buf, 16<<20)
	if err != nil {
		t.Fatalf("NewEmitter() error = %v", err)
	}
	req := collector.Request{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Claim:           makeClaim(scopeID, genID),
		Contract:        contractFromManifest(t),
		Config:          cfg,
	}
	term, err := handler.Handle(context.Background(), req, emitter)
	if err != nil {
		t.Fatalf("Handle(%s) error = %v", genID, err)
	}
	var facts []collector.Fact
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var frame struct {
			Type string         `json:"type"`
			Fact collector.Fact `json:"fact"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("unmarshal frame: %v", err)
		}
		if frame.Type == "fact" {
			facts = append(facts, frame.Fact)
		}
	}
	return facts, term
}

func findRepositoryFactPayload(t *testing.T, facts []collector.Fact) map[string]any {
	t.Helper()
	for _, f := range facts {
		if f.Kind == "repository" {
			return f.Payload
		}
	}
	t.Fatal("missing repository fact")
	return nil
}

func TestDecodeRequestConfigDeltaIncremental(t *testing.T) {
	t.Parallel()

	cfgDefault, err := DecodeRequestConfig(map[string]any{"repo_path": "/tmp/r"})
	if err != nil || cfgDefault.DeltaIncremental {
		t.Fatalf("default DecodeRequestConfig = (%+v, %v), want DeltaIncremental=false", cfgDefault, err)
	}
	cfgTrue, err := DecodeRequestConfig(map[string]any{"repo_path": "/tmp/r", "delta_incremental": true})
	if err != nil || !cfgTrue.DeltaIncremental {
		t.Fatalf("true DecodeRequestConfig = (%+v, %v), want DeltaIncremental=true", cfgTrue, err)
	}
}

func TestHandlerIncrementalDeltaEmitsFlagAndReusesPreScanCache(t *testing.T) {
	t.Parallel()

	repoDir, baseSHA := createMultiLangGitRepo(t)
	reposDir := t.TempDir()
	var logs bytes.Buffer
	handler := Handler{
		Logger: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
		Now:    func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) },
	}

	// Step 1: Full snapshot warms .eshu-prescan-cache under reposDir.
	fullFacts, fullTerm := runSatelliteHandle(t, handler, "scope-inc", "gen-full", map[string]any{
		"repo_path":         repoDir,
		"repos_dir":         reposDir,
		"source_commit_sha": baseSHA,
	})
	if fullTerm.State != collector.ResultComplete {
		t.Fatalf("full state = %s, want complete", fullTerm.State)
	}
	fullRepoPayload := findRepositoryFactPayload(t, fullFacts)
	if _, present := fullRepoPayload["delta_incremental"]; present {
		t.Fatalf("full snapshot unexpectedly carried delta_incremental: %#v", fullRepoPayload["delta_incremental"])
	}
	cacheFile := prescancache.CachePath(filepath.Join(reposDir, prescancache.CacheDirName), repoDir)
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("expected warmed prescan cache at %q: %v", cacheFile, err)
	}

	// Step 2: Modify only service.py (non-Go) and run delta_incremental=true.
	pyPath := filepath.Join(repoDir, "service.py")
	if err := os.WriteFile(pyPath, []byte("def handle_order_v2(order_id: str) -> str:\n    return f'v2:{order_id}'\n"), 0o600); err != nil {
		t.Fatalf("update service.py: %v", err)
	}
	runGitFixture(t, repoDir, "add", "service.py")
	runGitFixture(t, repoDir, "commit", "-m", "update service.py")
	d1SHA := runGitFixture(t, repoDir, "rev-parse", "HEAD")

	logs.Reset()
	incFacts, incTerm := runSatelliteHandle(t, handler, "scope-inc", "gen-d1", map[string]any{
		"repo_path":                   repoDir,
		"repos_dir":                   reposDir,
		"file_targets":                []any{pyPath},
		"delta_baseline_commit_sha":   baseSHA,
		"delta_union_base_commit_sha": baseSHA,
		"delta_incremental":           true,
		"source_commit_sha":           d1SHA,
	})
	if incTerm.State != collector.ResultComplete {
		t.Fatalf("incremental delta state = %s, want complete", incTerm.State)
	}
	incRepoPayload := findRepositoryFactPayload(t, incFacts)
	if incRepoPayload["delta_generation"] != true || incRepoPayload["delta_incremental"] != true {
		t.Fatalf("incremental repo payload flags = (delta=%v, incremental=%v), want (true, true)",
			incRepoPayload["delta_generation"], incRepoPayload["delta_incremental"])
	}
	logStr := logs.String()
	if !strings.Contains(logStr, `"prescan_cache_hit":true`) || !strings.Contains(logStr, `"scanned_file_count":1`) {
		t.Fatalf("expected prescan cache hit with 1 scanned file in logs:\n%s", logStr)
	}

	// Step 2b: Verify cached incremental delta produces the exact same imports
	// map as a fresh full snapshot on the same commit.
	freshFacts, freshTerm := runSatelliteHandle(t, handler, "scope-inc-fresh", "gen-fresh", map[string]any{
		"repo_path":         repoDir,
		"repos_dir":         t.TempDir(),
		"source_commit_sha": d1SHA,
	})
	if freshTerm.State != collector.ResultComplete {
		t.Fatalf("fresh full state = %s, want complete", freshTerm.State)
	}
	incImports, _ := json.Marshal(incRepoPayload["imports_map"])
	freshImports, _ := json.Marshal(findRepositoryFactPayload(t, freshFacts)["imports_map"])
	if string(incImports) != string(freshImports) {
		t.Fatalf("cached incremental imports_map != fresh full imports_map:\ninc:   %s\nfresh: %s", incImports, freshImports)
	}

	// Step 3: Legacy cumulative delta (delta_incremental omitted) must NOT stamp delta_incremental.
	legacyFacts, _ := runSatelliteHandle(t, handler, "scope-inc", "gen-legacy", map[string]any{
		"repo_path":                   repoDir,
		"repos_dir":                   reposDir,
		"file_targets":                []any{pyPath},
		"delta_baseline_commit_sha":   baseSHA,
		"delta_union_base_commit_sha": baseSHA,
		"source_commit_sha":           d1SHA,
	})
	legacyRepoPayload := findRepositoryFactPayload(t, legacyFacts)
	if legacyRepoPayload["delta_generation"] != true {
		t.Fatalf("legacy delta_generation = %v, want true", legacyRepoPayload["delta_generation"])
	}
	if _, present := legacyRepoPayload["delta_incremental"]; present {
		t.Fatalf("legacy cumulative delta unexpectedly stamped delta_incremental: %#v", legacyRepoPayload["delta_incremental"])
	}
}
