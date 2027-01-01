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

	if got := Version(); got != "0.3.6" {
		t.Fatalf("Version() = %q, want 0.3.6", got)
	}

	cfgDefault, err := DecodeRequestConfig(map[string]any{"repo_path": "/tmp/r"})
	if err != nil || cfgDefault.DeltaIncremental {
		t.Fatalf("default DecodeRequestConfig = (%+v, %v), want DeltaIncremental=false", cfgDefault, err)
	}
	cfgTrue, err := DecodeRequestConfig(map[string]any{"repo_path": "/tmp/r", "delta_incremental": true})
	if err != nil || !cfgTrue.DeltaIncremental {
		t.Fatalf("true DecodeRequestConfig = (%+v, %v), want DeltaIncremental=true", cfgTrue, err)
	}
}

func TestHandlerIncrementalDeltaGitResolvedChainAndParity(t *testing.T) {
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

	// Step 2 (D1): Modify both non-derived service.py AND derive-eligible web/app.ts,
	// with NO file_targets so Handler routes through workspace.ResolveIncrementalDelta.
	pyPath := filepath.Join(repoDir, "service.py")
	tsPath := filepath.Join(repoDir, "web", "app.ts")
	if err := os.WriteFile(pyPath, []byte("def handle_order_v2(order_id: str) -> str:\n    return f'v2:{order_id}'\n"), 0o600); err != nil {
		t.Fatalf("update service.py: %v", err)
	}
	if err := os.WriteFile(tsPath, []byte("export function formatPriceV2(cents: number): string { return `${cents}`; }\n"), 0o600); err != nil {
		t.Fatalf("update web/app.ts: %v", err)
	}
	runGitFixture(t, repoDir, "add", "service.py", "web/app.ts")
	runGitFixture(t, repoDir, "commit", "-m", "d1: update py and ts")
	d1SHA := runGitFixture(t, repoDir, "rev-parse", "HEAD")

	logs.Reset()
	d1Facts, d1Term := runSatelliteHandle(t, handler, "scope-inc", "gen-d1", map[string]any{
		"repo_path":                   repoDir,
		"repos_dir":                   reposDir,
		"delta_baseline_commit_sha":   baseSHA,
		"delta_union_base_commit_sha": baseSHA,
		"delta_incremental":           true,
	})
	if d1Term.State != collector.ResultComplete {
		t.Fatalf("d1 state = %s, want complete", d1Term.State)
	}
	d1Payload := findRepositoryFactPayload(t, d1Facts)
	if d1Payload["delta_generation"] != true || d1Payload["delta_incremental"] != true {
		t.Fatalf("d1 flags = (delta=%v, incremental=%v), want (true, true)",
			d1Payload["delta_generation"], d1Payload["delta_incremental"])
	}
	d1LogStr := logs.String()
	if !strings.Contains(d1LogStr, `"prescan_cache_hit":true`) || !strings.Contains(d1LogStr, `"scanned_file_count":2`) {
		t.Fatalf("expected prescan cache hit with 2 scanned files (py+ts) in D1 logs:\n%s", d1LogStr)
	}

	// Verify D1 imports_map matches fresh full snapshot byte-for-byte (including derive-eligible TS).
	freshD1Facts, _ := runSatelliteHandle(t, handler, "scope-inc-fresh-d1", "gen-fresh-d1", map[string]any{
		"repo_path":         repoDir,
		"repos_dir":         t.TempDir(),
		"source_commit_sha": d1SHA,
	})
	d1Imports, _ := json.Marshal(d1Payload["imports_map"])
	freshD1Imports, _ := json.Marshal(findRepositoryFactPayload(t, freshD1Facts)["imports_map"])
	if string(d1Imports) != string(freshD1Imports) {
		t.Fatalf("D1 cached imports_map != fresh full imports_map:\nd1:    %s\nfresh: %s", d1Imports, freshD1Imports)
	}

	// Verify freshness hint differs between incremental delta and legacy cumulative delta on the same commit.
	legacyD1Facts, legacyD1Term := runSatelliteHandle(t, handler, "scope-inc", "gen-d1-legacy", map[string]any{
		"repo_path":                   repoDir,
		"repos_dir":                   t.TempDir(),
		"delta_baseline_commit_sha":   baseSHA,
		"delta_union_base_commit_sha": baseSHA,
	})
	legacyD1Payload := findRepositoryFactPayload(t, legacyD1Facts)
	if legacyD1Payload["delta_generation"] != true {
		t.Fatalf("legacy delta_generation = %v, want true", legacyD1Payload["delta_generation"])
	}
	if _, present := legacyD1Payload["delta_incremental"]; present {
		t.Fatalf("legacy cumulative delta unexpectedly stamped delta_incremental: %#v", legacyD1Payload["delta_incremental"])
	}
	if d1Term.Generation.FreshnessHint == legacyD1Term.Generation.FreshnessHint {
		t.Fatalf("incremental and legacy deltas produced identical freshness hint %q", d1Term.Generation.FreshnessHint)
	}

	// Step 3 (D2): Modify only service.py; ResolveIncrementalDelta diffs D1..D2 (1 file, not D1's web/app.ts).
	if err := os.WriteFile(pyPath, []byte("def handle_order_v3(order_id: str) -> str:\n    return f'v3:{order_id}'\n"), 0o600); err != nil {
		t.Fatalf("update service.py v3: %v", err)
	}
	runGitFixture(t, repoDir, "add", "service.py")
	runGitFixture(t, repoDir, "commit", "-m", "d2: update py only")
	d2SHA := runGitFixture(t, repoDir, "rev-parse", "HEAD")

	logs.Reset()
	d2Facts, d2Term := runSatelliteHandle(t, handler, "scope-inc", "gen-d2", map[string]any{
		"repo_path":                   repoDir,
		"repos_dir":                   reposDir,
		"delta_baseline_commit_sha":   d1SHA,
		"delta_union_base_commit_sha": baseSHA,
		"delta_incremental":           true,
	})
	if d2Term.State != collector.ResultComplete {
		t.Fatalf("d2 state = %s, want complete", d2Term.State)
	}
	d2Payload := findRepositoryFactPayload(t, d2Facts)
	if d2Payload["delta_generation"] != true || d2Payload["delta_incremental"] != true {
		t.Fatalf("d2 flags = (delta=%v, incremental=%v), want (true, true)",
			d2Payload["delta_generation"], d2Payload["delta_incremental"])
	}
	d2LogStr := logs.String()
	if !strings.Contains(d2LogStr, `"prescan_cache_hit":true`) || !strings.Contains(d2LogStr, `"scanned_file_count":1`) {
		t.Fatalf("expected prescan cache hit with 1 scanned file in D2 logs:\n%s", d2LogStr)
	}

	// Verify D2 imports_map matches fresh full snapshot on D2.
	freshD2Facts, _ := runSatelliteHandle(t, handler, "scope-inc-fresh-d2", "gen-fresh-d2", map[string]any{
		"repo_path":         repoDir,
		"repos_dir":         t.TempDir(),
		"source_commit_sha": d2SHA,
	})
	d2Imports, _ := json.Marshal(d2Payload["imports_map"])
	freshD2Imports, _ := json.Marshal(findRepositoryFactPayload(t, freshD2Facts)["imports_map"])
	if string(d2Imports) != string(freshD2Imports) {
		t.Fatalf("D2 cached imports_map != fresh full imports_map:\nd2:    %s\nfresh: %s", d2Imports, freshD2Imports)
	}
}

func TestHandlerIncrementalFileTargetsValidationAndUnsetReposDir(t *testing.T) {
	t.Parallel()

	repoDir, baseSHA := createMultiLangGitRepo(t)
	handler := Handler{
		Now: func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) },
	}

	// 1. Unset repos_dir must NOT create .eshu-prescan-cache beside repo_path.
	_, term := runSatelliteHandle(t, handler, "scope-nocache", "gen-1", map[string]any{
		"repo_path":         repoDir,
		"source_commit_sha": baseSHA,
	})
	if term.State != collector.ResultComplete {
		t.Fatalf("no-repos-dir state = %s, want complete", term.State)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(repoDir), prescancache.CacheDirName)); !os.IsNotExist(err) {
		t.Fatalf("unexpected prescan cache created outside repos_dir: err=%v", err)
	}

	// 2. Arbitrary file_targets on a clean git checkout without baseline must NOT stamp delta_incremental.
	pyPath := filepath.Join(repoDir, "service.py")
	noBaseFacts, _ := runSatelliteHandle(t, handler, "scope-guard", "gen-nobase", map[string]any{
		"repo_path":         repoDir,
		"file_targets":      []any{pyPath},
		"delta_incremental": true,
	})
	if _, present := findRepositoryFactPayload(t, noBaseFacts)["delta_incremental"]; present {
		t.Fatal("arbitrary file_targets on clean git checkout without baseline must not stamp delta_incremental")
	}

	// 3. Host-supplied file_targets with unreachable baseline commit must fail closed to full snapshot.
	badBaseFacts, badBaseTerm := runSatelliteHandle(t, handler, "scope-guard", "gen-badbase", map[string]any{
		"repo_path":                   repoDir,
		"file_targets":                []any{pyPath},
		"delta_baseline_commit_sha":   "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		"delta_union_base_commit_sha": baseSHA,
		"delta_incremental":           true,
	})
	if got, _ := badBaseTerm.Metadata["delta"].(bool); got {
		t.Fatal("expected fallback to full snapshot when file_targets baseline commit is unreachable")
	}
	if _, present := findRepositoryFactPayload(t, badBaseFacts)["delta_incremental"]; present {
		t.Fatal("full fallback must not stamp delta_incremental")
	}
}
