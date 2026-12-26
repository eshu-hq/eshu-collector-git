// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	collectorgit "github.com/eshu-hq/eshu-collector-git"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/preparse"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/workspace"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
	"gopkg.in/yaml.v3"
)

const wantContentPolicyDigest = "2c34bb0246f9a5885c163c3d049e55939e6ba684ba66a7417f7bda8348aef009"

func contractFromManifest(t *testing.T) collector.Contract {
	t.Helper()
	var doc struct {
		Spec struct {
			EmittedFacts []struct {
				Kind             string                       `yaml:"kind"`
				SchemaVersions   []string                     `yaml:"schemaVersions"`
				SourceConfidence []collector.SourceConfidence `yaml:"sourceConfidence"`
				TombstoneAllowed bool                         `yaml:"tombstoneAllowed"`
			} `yaml:"emittedFacts"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(collectorgit.ManifestYAML, &doc); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	facts := make([]collector.FactDeclaration, 0, len(doc.Spec.EmittedFacts))
	for _, f := range doc.Spec.EmittedFacts {
		facts = append(facts, collector.FactDeclaration{
			Kind:             f.Kind,
			SchemaVersions:   f.SchemaVersions,
			SourceConfidence: f.SourceConfidence,
			TombstoneAllowed: f.TombstoneAllowed,
		})
	}
	return collector.Contract{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Facts:           facts,
	}
}

func makeClaim(scopeID, genID string) collector.Claim {
	return collector.Claim{
		ComponentID:   "dev.eshu.collector.git",
		InstanceID:    "test-instance-1",
		CollectorKind: "git",
		SourceSystem:  "git",
		Scope:         collector.Scope{ID: scopeID, Kind: "repository"},
		SourceRunID:   "run-1",
		GenerationID:  genID,
		WorkItemID:    "wi-1",
		FencingToken:  "fence-1",
		Attempt:       1,
		Deadline:      time.Now().Add(5 * time.Minute).UTC(),
		ConfigHandle:  "cfg-1",
	}
}

func runGitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func createMultiLangGitRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	runGitFixture(t, dir, "init", "-b", "main")
	files := map[string]string{
		"main.go":                  "package main\n\nimport \"fmt\"\n\nfunc Hello(name string) string { return fmt.Sprintf(\"hi %s\", name) }\n",
		"service.py":               "def handle_order(order_id: str) -> str:\n    return f'ok:{order_id}'\n",
		"infra/main.tf":            "resource \"aws_s3_bucket\" \"orders\" {\n  bucket = \"eshu-orders-bucket\"\n}\n",
		"Dockerfile":               "FROM alpine:3.21\nRUN apk add --no-cache curl\n",
		".github/workflows/ci.yml": "name: ci\non: [push]\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: docker build -t ghcr.io/acme/orders:1.0.0 .\n",
		"CODEOWNERS":               "* @acme/platform\ninfra/ @acme/infra\n",
		".npmrc":                   "//registry.npmjs.org/:_authToken=NPM-CANARY-SECRET-VALUE-9911\n",
		"README.md":                "# Orders Service\n\nHandles order processing.\n",
		"catalog-info.yaml":        "apiVersion: backstage.io/v1alpha1\nkind: Component\nmetadata:\n  name: orders-api\nspec:\n  type: service\n  lifecycle: production\n  owner: team-orders\n",
		"web/app.ts":               "export function formatPrice(cents: number): string { return `$${(cents / 100).toFixed(2)}`; }\n",
	}
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	runGitFixture(t, dir, "add", "-A")
	runGitFixture(t, dir, "commit", "-m", "initial commit")
	head := runGitFixture(t, dir, "rev-parse", "HEAD")
	return dir, head
}

func runStreamCollect(
	t *testing.T,
	claim collector.Claim,
	contract collector.Contract,
	config map[string]any,
) ([]collector.Fact, []collector.Status, stream.Terminal, collector.ValidationReport, string) {
	t.Helper()
	facts, statuses, terminal, report, wire, _ := runStreamCollectWithLogs(t, claim, contract, config)
	return facts, statuses, terminal, report, wire
}

func runStreamCollectWithLogs(
	t *testing.T,
	claim collector.Claim,
	contract collector.Contract,
	config map[string]any,
) ([]collector.Fact, []collector.Status, stream.Terminal, collector.ValidationReport, string, string) {
	t.Helper()
	req := collector.Request{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Claim:           claim,
		Contract:        contract,
		Config:          config,
	}
	reqBytes, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	var stdout, logs bytes.Buffer
	h := Handler{
		Logger: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:    func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) },
	}
	if err := stream.Run(context.Background(), bytes.NewReader(reqBytes), &stdout, h.Handle, stream.RunOptions{
		MaxRequestBytes: stream.DefaultMaxRequestBytes,
		MaxFrameBytes:   16 << 20,
	}); err != nil {
		t.Fatalf("stream.Run failed: %v", err)
	}

	sv, err := collector.NewValidator(contract).NewStreamValidator(claim)
	if err != nil {
		t.Fatalf("NewStreamValidator failed: %v", err)
	}
	var facts []collector.Fact
	var statuses []collector.Status
	terminal, err := stream.Read(
		context.Background(),
		bytes.NewReader(stdout.Bytes()),
		stream.ReadOptions{MaxFrameBytes: 16 << 20, ExpectedClaim: &claim},
		func(f collector.Fact) error {
			if err := sv.ValidateFact(f); err != nil {
				return err
			}
			facts = append(facts, f)
			return nil
		},
		func(s collector.Status) error {
			if err := sv.ValidateStatus(s); err != nil {
				return err
			}
			statuses = append(statuses, s)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("stream.Read + StreamValidator failed: %v", err)
	}
	report, err := sv.Finalize(terminal.State, terminal.Generation)
	if err != nil {
		t.Fatalf("StreamValidator.Finalize failed: %v", err)
	}
	return facts, statuses, terminal, report, stdout.String(), logs.String()
}

func TestCollectEndToEndStreamingNDJSONAndRedaction(t *testing.T) {
	t.Parallel()

	repoDir, head := createMultiLangGitRepo(t)
	contract := contractFromManifest(t)
	claim := makeClaim("scope:orders", "gen-1")

	facts, statuses, terminal, report, wire := runStreamCollect(t, claim, contract, map[string]any{
		"repo_path":  repoDir,
		"remote_url": "https://github.com/acme/orders.git",
	})

	if terminal.State != collector.ResultComplete {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}
	if report.FactCount == 0 || len(facts) < 15 {
		t.Fatalf("fact count = %d, want >= 15", len(facts))
	}
	if len(statuses) < 2 {
		t.Fatalf("status count = %d, want >= 2 (progress + complete)", len(statuses))
	}
	if strings.Contains(wire, "NPM-CANARY-SECRET-VALUE-9911") {
		t.Fatal("wire NDJSON leaked .npmrc secret token; content-store metadata policy failed")
	}
	if got := terminal.Metadata["source_commit_sha"]; got != head {
		t.Fatalf("source_commit_sha = %v, want %q", got, head)
	}
	if got := terminal.Metadata["content_policy_digest"]; got != wantContentPolicyDigest {
		t.Fatalf("content_policy_digest = %v, want %q", got, wantContentPolicyDigest)
	}
	if got, _ := terminal.Metadata["preparse_identity"].(string); !strings.HasPrefix(got, preparse.IdentityPrefix) {
		t.Fatalf("preparse_identity = %q, want prefix %q", got, preparse.IdentityPrefix)
	}
	if got, _ := terminal.Metadata["delta"].(bool); got {
		t.Fatalf("delta = true, want false")
	}

	kinds := map[string]int{}
	for _, f := range facts {
		kinds[f.Kind]++
	}
	for _, wantKind := range []string{
		"repository",
		"file",
		"content",
		"content_entity",
		"shared_followup",
		"codeowners.ownership",
		"ci.workflow_image_evidence",
		"service_catalog.entity",
		"documentation_document",
	} {
		if kinds[wantKind] == 0 {
			t.Errorf("missing expected fact kind %q (saw kinds: %v)", wantKind, kinds)
		}
	}
}

func TestCollectPreparseSkipReturnsUnchanged(t *testing.T) {
	t.Parallel()

	repoDir, head := createMultiLangGitRepo(t)
	contract := contractFromManifest(t)

	// First full collect to obtain the exact preparse_identity.
	_, _, firstTerm, _, _ := runStreamCollect(t, makeClaim("scope:orders", "gen-1"), contract, map[string]any{
		"repo_path":  repoDir,
		"remote_url": "https://github.com/acme/orders.git",
	})
	preparseID, _ := firstTerm.Metadata["preparse_identity"].(string)
	if preparseID == "" {
		t.Fatal("first collect produced empty preparse_identity")
	}

	// Second reconcile collect with matching active generation -> must skip parse.
	facts, _, secondTerm, _, _ := runStreamCollect(t, makeClaim("scope:orders", "gen-2"), contract, map[string]any{
		"repo_path":        repoDir,
		"remote_url":       "https://github.com/acme/orders.git",
		"reconcile":        true,
		"reconcile_reason": preparse.ReasonIntervalElapsed,
		"max_skips":        7,
		"active_generation": map[string]any{
			"present":       true,
			"generation_id": "gen-1",
			"commit_sha":    head,
			"identity":      preparseID,
			"is_delta":      false,
			"skips":         0,
		},
	})
	if secondTerm.State != collector.ResultUnchanged {
		t.Fatalf("second terminal.State = %q, want unchanged", secondTerm.State)
	}
	if len(facts) != 0 {
		t.Fatalf("skipped reconcile emitted %d facts, want 0", len(facts))
	}
	if got := secondTerm.Metadata["preparse_decision"]; got != string(preparse.OutcomeSkipped) {
		t.Fatalf("preparse_decision = %v, want %q", got, preparse.OutcomeSkipped)
	}
}

func TestCollectDeltaAndTombstonesAndGrowthValve(t *testing.T) {
	t.Parallel()

	repoDir, baseCommit := createMultiLangGitRepo(t)
	contract := contractFromManifest(t)

	// Commit 2: modify 1 file and delete 1 file (< 50% of repo -> delta).
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n\nfunc Hello(name string) string { return name }\n"), 0o644); err != nil {
		t.Fatalf("modify main.go: %v", err)
	}
	if err := os.Remove(filepath.Join(repoDir, "web", "app.ts")); err != nil {
		t.Fatalf("remove web/app.ts: %v", err)
	}
	runGitFixture(t, repoDir, "add", "-A")
	runGitFixture(t, repoDir, "commit", "-m", "delta commit")
	head2 := runGitFixture(t, repoDir, "rev-parse", "HEAD")

	facts, _, term, report, _ := runStreamCollect(t, makeClaim("scope:orders", "gen-delta"), contract, map[string]any{
		"repo_path":                   repoDir,
		"remote_url":                  "https://github.com/acme/orders.git",
		"delta_baseline_commit_sha":   baseCommit,
		"delta_union_base_commit_sha": baseCommit,
	})
	if term.State != collector.ResultComplete {
		t.Fatalf("delta terminal.State = %q, want complete", term.State)
	}
	if got, _ := term.Metadata["delta"].(bool); !got {
		t.Fatalf("terminal metadata delta = false, want true (fallback=%v)", term.Metadata["delta_fallback_reason"])
	}
	if got := term.Metadata["source_commit_sha"]; got != head2 {
		t.Fatalf("source_commit_sha = %v, want %q", got, head2)
	}
	if report.TombstoneCount < 2 {
		t.Fatalf("tombstone count = %d, want >= 2 (file + content tombstone for web/app.ts)", report.TombstoneCount)
	}
	foundDeleted := false
	for _, f := range facts {
		if f.Tombstone && strings.Contains(f.StableKey, "web/app.ts") {
			foundDeleted = true
		}
	}
	if !foundDeleted {
		t.Fatal("expected tombstone for deleted web/app.ts")
	}

	// Missing baseline commit -> must fall back cleanly to full snapshot with reason.
	_, _, fallbackTerm, _, _ := runStreamCollect(t, makeClaim("scope:orders", "gen-fallback"), contract, map[string]any{
		"repo_path":                 repoDir,
		"remote_url":                "https://github.com/acme/orders.git",
		"delta_baseline_commit_sha": "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
	})
	if got, _ := fallbackTerm.Metadata["delta"].(bool); got {
		t.Fatal("expected fallback to full snapshot when baseline commit is missing")
	}
	if got := fallbackTerm.Metadata["delta_fallback_reason"]; got != workspace.DeltaFallbackBaselineMissing {
		t.Fatalf("delta_fallback_reason = %v, want %q", got, workspace.DeltaFallbackBaselineMissing)
	}
}

func TestCollectManagedCopyAndCloneWithCredentialCanary(t *testing.T) {
	repoDir, head := createMultiLangGitRepo(t)
	contract := contractFromManifest(t)

	// 1. Managed filesystem copy mode (with explicit managed_copy_dir containing
	// a sibling file that must remain untouched).
	managedParent := t.TempDir()
	siblingFile := filepath.Join(managedParent, "keep-me.txt")
	if err := os.WriteFile(siblingFile, []byte("preserve\n"), 0o644); err != nil {
		t.Fatalf("write sibling file: %v", err)
	}
	_, _, copyTerm, _, _ := runStreamCollect(t, makeClaim("scope:orders-copy", "gen-copy"), contract, map[string]any{
		"filesystem_root":  repoDir,
		"managed_copy_dir": managedParent,
		"remote_url":       "https://github.com/acme/orders.git",
	})
	if copyTerm.State != collector.ResultComplete {
		t.Fatalf("managed copy state = %q, want complete", copyTerm.State)
	}
	if got := copyTerm.Metadata["source_commit_sha"]; got != head {
		t.Fatalf("managed copy source_commit_sha = %v, want %q", got, head)
	}
	if _, err := os.Stat(siblingFile); err != nil {
		t.Fatalf("sibling file in managed_copy_dir was removed: %v", err)
	}

	// 2. HTTPS clone from a local TLS server serving a dumb-HTTP bare repo with
	// a canary token in stdin config. Verify Authorization header is sent over
	// HTTPS and the canary token never leaks into wire NDJSON, slog output, or
	// the checkout's .git/config.
	serveRoot := t.TempDir()
	bareDir := filepath.Join(serveRoot, "orders.git")
	runGitFixture(t, repoDir, "clone", "--bare", repoDir, bareDir)
	runGitFixture(t, bareDir, "update-server-info")

	const canaryToken = "ghp_CANARY_TOKEN_NEVER_ECHO_7731"
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+canaryToken))
	var authObserved atomic.Bool
	fileServer := http.FileServer(http.Dir(serveRoot))
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == wantAuth {
			authObserved.Store(true)
		}
		fileServer.ServeHTTP(w, r)
	}))
	defer tlsServer.Close()

	caPath := filepath.Join(t.TempDir(), "test-ca.pem")
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw})
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		t.Fatalf("write test CA cert: %v", err)
	}
	t.Setenv("GIT_SSL_CAINFO", caPath)

	reposDir := t.TempDir()
	_, _, cloneTerm, _, wire, logOut := runStreamCollectWithLogs(t, makeClaim("scope:orders-clone", "gen-clone"), contract, map[string]any{
		"remote_url": tlsServer.URL + "/orders.git",
		"repos_dir":  reposDir,
		"credentials": map[string]any{
			"username": "x-access-token",
			"token":    canaryToken,
		},
	})
	if cloneTerm.State != collector.ResultComplete {
		t.Fatalf("clone state = %q, want complete (logs=%s)", cloneTerm.State, logOut)
	}
	if !authObserved.Load() {
		t.Fatal("expected HTTPS clone to send Authorization header via http.extraHeader")
	}
	if strings.Contains(wire, canaryToken) {
		t.Fatal("canary token leaked onto wire NDJSON output")
	}
	if strings.Contains(logOut, canaryToken) {
		t.Fatal("canary token leaked into slog output")
	}

	// Inspect every .git/config under reposDir to guarantee the token was never persisted.
	gitConfigsChecked := 0
	if walkErr := filepath.WalkDir(reposDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && entry.Name() == "config" && filepath.Base(filepath.Dir(path)) == ".git" {
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			gitConfigsChecked++
			if strings.Contains(string(raw), canaryToken) {
				t.Fatalf("canary token persisted in %s", path)
			}
		}
		return nil
	}); walkErr != nil {
		t.Fatalf("walk reposDir: %v", walkErr)
	}
	if gitConfigsChecked == 0 {
		t.Fatal("expected at least one .git/config inside repos_dir checkout")
	}

	// 3. Invalid config produces terminal failure without leaking credentials in
	// wire output or structured logs.
	_, _, failTerm, _, failWire, failLogs := runStreamCollectWithLogs(t, makeClaim("scope:bad", "gen-bad"), contract, map[string]any{
		"token": canaryToken,
	})
	if failTerm.State != collector.ResultTerminal {
		t.Fatalf("invalid config state = %q, want terminal", failTerm.State)
	}
	if strings.Contains(failWire, canaryToken) {
		t.Fatal("canary token leaked on terminal failure wire output")
	}
	if strings.Contains(failLogs, canaryToken) {
		t.Fatal("canary token leaked on terminal failure slog output")
	}
}
