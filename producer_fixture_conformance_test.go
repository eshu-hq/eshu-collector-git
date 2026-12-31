// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package collectorgit_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	collectorgit "github.com/eshu-hq/eshu-collector-git"
	"github.com/eshu-hq/eshu-collector-git/internal/satellite"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
	"github.com/eshu-hq/eshu-sdk/factschema/fixturepack"
	"gopkg.in/yaml.v3"
)

const (
	producerFixtureRelPath    = "testdata/conformance/producer-fixture.json"
	producerFixturePinRelPath = "testdata/conformance/producer-fixture.pin.json"
	fixtureRemoteURL          = "https://git.example.test/org/sample-repo"
	fixtureDisplayName        = "sample-repo"
	fixtureCanarySecret       = "NPM-CANARY-SECRET-VALUE-9911"
)

var (
	fixtureFixedObservedAt = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	fixtureFixedDeadline   = time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
)

func TestProducerFixtureConformance(t *testing.T) {
	t.Parallel()

	contract, manifestKinds := loadManifestContract(t)
	repoDir := createDeterministicConformanceRepo(t)
	rewrites := map[string]string{
		repoDir: "/workspace/" + fixtureDisplayName,
	}
	if resolved, err := filepath.EvalSymlinks(repoDir); err == nil && resolved != "" && resolved != repoDir {
		rewrites[resolved] = "/workspace/" + fixtureDisplayName
	}

	claim := collector.Claim{
		ComponentID:   "dev.eshu.collector.git",
		InstanceID:    "conformance-instance-1",
		CollectorKind: "git",
		SourceSystem:  "git",
		Scope:         collector.Scope{ID: "scope:sample-repo", Kind: "repository"},
		SourceRunID:   "run-conformance-1",
		GenerationID:  "gen-conformance-1",
		WorkItemID:    "wi-conformance-1",
		FencingToken:  "fence-1",
		Attempt:       1,
		Deadline:      fixtureFixedDeadline,
		ConfigHandle:  "cfg-conformance-1",
	}

	collectFn := func() (collector.Result, error) {
		return collectSatelliteResult(claim, contract, map[string]any{
			"repo_path":     repoDir,
			"remote_url":    fixtureRemoteURL,
			"display_name":  fixtureDisplayName,
			"parse_workers": 1,
		})
	}

	// snapshotFreshnessHint hashes ImportsMap values that embed the local
	// checkout path, so generation.freshness_hint varies across fresh
	// t.TempDir() roots while remaining deterministic for a given checkout.
	// Capture the checkout's snapshot:<sha256> hint and normalize it via
	// HostRewrites; repeated Collect runs inside verifyProducerFixture still
	// fail closed if freshness_hint drifts between runs.
	probe, err := collectFn()
	if err != nil {
		t.Fatalf("probe collect failed: %v", err)
	}
	if !strings.HasPrefix(probe.Generation.FreshnessHint, "snapshot:") ||
		len(probe.Generation.FreshnessHint) != len("snapshot:")+64 {
		t.Fatalf("unexpected freshness_hint format %q", probe.Generation.FreshnessHint)
	}
	rewrites[probe.Generation.FreshnessHint] = "snapshot:canonical"

	// Only genuinely unschematized provenance-only kinds (verified absent from
	// fixturepack) are allowed without a JSON Schema entry.
	allowUnschematized := []string{
		"content",
		"content_entity",
		"shared_followup",
	}
	for _, kind := range allowUnschematized {
		if _, hasSchema := fixturepack.SchemaFor(kind); hasSchema {
			t.Fatalf("kind %q now ships a schema in fixturepack; remove it from allowUnschematized", kind)
		}
	}

	if os.Getenv("ESHU_UPDATE_PRODUCER_FIXTURE") == "1" {
		artifact, err := verifyProducerFixture(verifyProducerFixtureOptions{
			PayloadSchemas:          fixturepack.Schemas(),
			AllowUnschematizedKinds: allowUnschematized,
			Contract:                &contract,
			HostRewrites:            rewrites,
			EnforcePlaceholderHosts: true,
			Collect:                 collectFn,
		})
		if err != nil {
			t.Fatalf("verifyProducerFixture (update mode): %v", err)
		}
		writeCommittedProducerFixture(t, artifact)
	}

	committedJSON, err := os.ReadFile(producerFixtureRelPath)
	if err != nil {
		t.Fatalf("read committed fixture %s: %v", producerFixtureRelPath, err)
	}
	committedPinBytes, err := os.ReadFile(producerFixturePinRelPath)
	if err != nil {
		t.Fatalf("read committed pin %s: %v", producerFixturePinRelPath, err)
	}
	var committedPin producerFixturePin
	if err := json.Unmarshal(committedPinBytes, &committedPin); err != nil {
		t.Fatalf("unmarshal committed pin %s: %v", producerFixturePinRelPath, err)
	}

	artifact, err := verifyProducerFixture(verifyProducerFixtureOptions{
		PayloadSchemas:          fixturepack.Schemas(),
		AllowUnschematizedKinds: allowUnschematized,
		Contract:                &contract,
		HostRewrites:            rewrites,
		EnforcePlaceholderHosts: true,
		Collect:                 collectFn,
		CommittedJSON:           committedJSON,
		CommittedSHA256:         committedPin.SHA256,
	})
	if err != nil {
		t.Fatalf("verifyProducerFixture failed: %v", err)
	}

	if bytes.Contains(artifact.CanonicalJSON, []byte(fixtureCanarySecret)) {
		t.Fatal("canonical producer fixture leaked .npmrc canary secret")
	}
	if bytes.Contains(artifact.CanonicalJSON, []byte(repoDir)) || bytes.Contains(artifact.CanonicalJSON, []byte("/tmp/")) {
		t.Fatal("canonical producer fixture leaked local temporary directory path")
	}

	wantPin := artifact.pin(producerFixtureRelPath)
	if committedPin.SchemaVersion != producerFixturePinSchemaVersion {
		t.Fatalf("pin schema_version = %q, want %q", committedPin.SchemaVersion, producerFixturePinSchemaVersion)
	}
	if committedPin.FixturePath != wantPin.FixturePath {
		t.Fatalf("pin fixture_path = %q, want %q", committedPin.FixturePath, wantPin.FixturePath)
	}
	if committedPin.FactCount != wantPin.FactCount {
		t.Fatalf("pin fact_count = %d, want %d", committedPin.FactCount, wantPin.FactCount)
	}
	if !slices.Equal(committedPin.FactKinds, wantPin.FactKinds) {
		t.Fatalf("pin fact_kinds = %v, want %v", committedPin.FactKinds, wantPin.FactKinds)
	}

	for _, kind := range artifact.FactKinds {
		if _, declared := manifestKinds[kind]; !declared {
			t.Errorf("emitted fact kind %q is not declared in manifest.yaml", kind)
		}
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
		"documentation_source",
		"documentation_document",
		"documentation_section",
	} {
		if !slices.Contains(artifact.FactKinds, wantKind) {
			t.Errorf("missing expected emitted fact kind %q (emitted: %v)", wantKind, artifact.FactKinds)
		}
	}
}

func collectSatelliteResult(
	claim collector.Claim,
	contract collector.Contract,
	config map[string]any,
) (collector.Result, error) {
	req := collector.Request{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Claim:           claim,
		Contract:        contract,
		Config:          config,
	}
	reqBytes, err := json.Marshal(req)
	if err != nil {
		return collector.Result{}, err
	}

	var stdout bytes.Buffer
	h := satellite.Handler{
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Now:    func() time.Time { return fixtureFixedObservedAt },
	}
	if err := stream.Run(context.Background(), bytes.NewReader(reqBytes), &stdout, h.Handle, stream.RunOptions{
		MaxRequestBytes: stream.DefaultMaxRequestBytes,
		MaxFrameBytes:   16 << 20,
	}); err != nil {
		return collector.Result{}, err
	}

	sv, err := collector.NewValidator(contract).NewStreamValidator(claim)
	if err != nil {
		return collector.Result{}, err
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
		return collector.Result{}, err
	}
	if _, err := sv.Finalize(terminal.State, terminal.Generation); err != nil {
		return collector.Result{}, err
	}
	return collector.Result{
		ProtocolVersion: terminal.ProtocolVersion,
		State:           terminal.State,
		Claim:           terminal.Claim,
		Generation:      terminal.Generation,
		Facts:           facts,
		Statuses:        statuses,
		Telemetry:       terminal.Telemetry,
	}, nil
}

func loadManifestContract(t *testing.T) (collector.Contract, map[string]struct{}) {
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
		t.Fatalf("unmarshal manifest.yaml: %v", err)
	}
	decls := make([]collector.FactDeclaration, 0, len(doc.Spec.EmittedFacts))
	declared := make(map[string]struct{}, len(doc.Spec.EmittedFacts))
	for _, f := range doc.Spec.EmittedFacts {
		decls = append(decls, collector.FactDeclaration{
			Kind:             f.Kind,
			SchemaVersions:   f.SchemaVersions,
			SourceConfidence: f.SourceConfidence,
			TombstoneAllowed: f.TombstoneAllowed,
		})
		declared[f.Kind] = struct{}{}
	}
	return collector.Contract{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Facts:           decls,
	}, declared
}

func createDeterministicConformanceRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runDeterministicGit(t, dir, "init", "-b", "main")
	files := map[string]string{
		"go.mod":                   "module git.example.test/org/sample-repo\n\ngo 1.26\n",
		"main.go":                  "package main\n\nimport \"fmt\"\n\nfunc Greet(name string) string { return fmt.Sprintf(\"hello %s\", name) }\n",
		"service.py":               "def handle_order(order_id: str) -> str:\n    return f'ok:{order_id}'\n",
		"infra/main.tf":            "resource \"aws_s3_bucket\" \"orders\" {\n  bucket = \"sample-orders-bucket\"\n}\n",
		"Dockerfile":               "FROM alpine:3.21\nRUN apk add --no-cache curl\n",
		".github/workflows/ci.yml": "name: ci\non: [push]\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: docker build -t registry.example.test/org/sample-service:1.0.0 .\n",
		"CODEOWNERS":               "* @org/platform\ninfra/ @org/infra\n",
		".npmrc":                   "//registry.example.test/:_authToken=" + fixtureCanarySecret + "\n",
		"README.md":                "# Sample Service\n\nHandles sample orders.\n",
		"catalog-info.yaml":        "apiVersion: backstage.io/v1alpha1\nkind: Component\nmetadata:\n  name: sample-service\nspec:\n  type: service\n  lifecycle: production\n  owner: team-sample\n",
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
	runDeterministicGit(t, dir, "add", "-A")
	runDeterministicGit(t, dir, "commit", "-m", "initial deterministic fixture commit")
	return dir
}

func runDeterministicGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Fixture Author",
		"GIT_AUTHOR_EMAIL=fixture@example.test",
		"GIT_AUTHOR_DATE=2026-01-15T12:00:00Z",
		"GIT_COMMITTER_NAME=Fixture Committer",
		"GIT_COMMITTER_EMAIL=fixture@example.test",
		"GIT_COMMITTER_DATE=2026-01-15T12:00:00Z",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func writeCommittedProducerFixture(t *testing.T, artifact producerFixtureArtifact) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(producerFixtureRelPath), 0o755); err != nil {
		t.Fatalf("mkdir fixture dir: %v", err)
	}
	if err := os.WriteFile(producerFixtureRelPath, artifact.CanonicalJSON, 0o644); err != nil {
		t.Fatalf("write %s: %v", producerFixtureRelPath, err)
	}
	pinBytes, err := marshalCanonicalIndent(artifact.pin(producerFixtureRelPath))
	if err != nil {
		t.Fatalf("marshal pin: %v", err)
	}
	pinBytes = append(pinBytes, '\n')
	if err := os.WriteFile(producerFixturePinRelPath, pinBytes, 0o644); err != nil {
		t.Fatalf("write %s: %v", producerFixturePinRelPath, err)
	}
}
