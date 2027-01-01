// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-parser"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/seed"

	collectorgit "github.com/eshu-hq/eshu-collector-git"
)

const wantPolicyDigest = "2c34bb0246f9a5885c163c3d049e55939e6ba684ba66a7417f7bda8348aef009"

func TestVersionSubcommandJSON(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"version", "--json"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("version --json failed: %v (stderr=%s)", err, stderr.String())
	}
	var got versionOutput
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal version JSON: %v (raw=%s)", err, stdout.String())
	}
	if got.Version != "0.3.6" {
		t.Fatalf("version = %q, want 0.3.6", got.Version)
	}
	if got.ParserVersion != "v0.4.0" {
		t.Fatalf("parser_version = %q, want v0.4.0", got.ParserVersion)
	}
	if got.ProtocolVersion != collector.ProtocolVersionV1Alpha4 {
		t.Fatalf("protocol_version = %q, want %q", got.ProtocolVersion, collector.ProtocolVersionV1Alpha4)
	}
	if got.ContentPolicyPattern == "" {
		t.Fatal("content_policy_pattern is empty")
	}
	if got.ContentPolicyDigest != wantPolicyDigest {
		t.Fatalf("content_policy_digest = %q, want %q", got.ContentPolicyDigest, wantPolicyDigest)
	}

	// Plain text mode.
	stdout.Reset()
	if err := run(context.Background(), []string{"version"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("version plain failed: %v", err)
	}
	if !strings.Contains(stdout.String(), wantPolicyDigest) {
		t.Fatalf("version plain output missing digest: %s", stdout.String())
	}
}

func TestContentPolicySubcommand(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"content-policy", "--json"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("content-policy --json failed: %v", err)
	}
	var got contentPolicyOutput
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal content-policy JSON: %v", err)
	}
	if got.ContentPolicyDigest != wantPolicyDigest {
		t.Fatalf("content_policy_digest = %q, want %q", got.ContentPolicyDigest, wantPolicyDigest)
	}

	stdout.Reset()
	if err := run(context.Background(), []string{"content-policy"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("content-policy plain failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "sha256="+wantPolicyDigest) {
		t.Fatalf("content-policy plain missing sha256 line: %s", stdout.String())
	}
}

func TestAdmissionTableSubcommandAndCheckFile(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"admission-table"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("admission-table failed: %v", err)
	}
	markdown := stdout.String()
	if !strings.Contains(markdown, "|") || len(markdown) < 200 {
		t.Fatalf("admission-table output unexpectedly short (%d bytes)", len(markdown))
	}

	target := filepath.Join(t.TempDir(), "admitted-files.md")
	if err := os.WriteFile(target, []byte(markdown), 0o644); err != nil {
		t.Fatalf("write target: %v", err)
	}
	if err := run(context.Background(), []string{"admission-table", "--check-file", target}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("admission-table --check-file failed on matching file: %v", err)
	}

	if err := os.WriteFile(target, []byte(markdown+"\ndrift\n"), 0o644); err != nil {
		t.Fatalf("write drifted target: %v", err)
	}
	if err := run(context.Background(), []string{"admission-table", "--check-file", target}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err == nil {
		t.Fatal("admission-table --check-file succeeded on drifted file, want error")
	}

	// Marker-wrapped doc parity check (docs/public/languages/admitted-files.md).
	wrapped, err := parser.ReplaceAdmissionTable("# Admitted Files\n\n"+parser.AdmissionTableBegin+"\nstale\n"+parser.AdmissionTableEnd+"\n", markdown)
	if err != nil {
		t.Fatalf("ReplaceAdmissionTable: %v", err)
	}
	wrappedPath := filepath.Join(t.TempDir(), "admitted-wrapped.md")
	if err := os.WriteFile(wrappedPath, []byte(wrapped), 0o644); err != nil {
		t.Fatalf("write wrapped target: %v", err)
	}
	if err := run(context.Background(), []string{"admission-table", "--check-file", wrappedPath}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("admission-table --check-file failed on marker-wrapped doc: %v", err)
	}
}

func TestCollectSubcommandDispatchAndUnknownCommand(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"unknown-cmd"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err == nil {
		t.Fatal("expected error for unknown subcommand")
	}
	// Empty stdin to collect / --sdk-stdio fails cleanly with ErrInvalidRequest.
	if err := run(context.Background(), []string{"collect"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err == nil {
		t.Fatal("expected error for empty stdin to collect")
	}
	if err := run(context.Background(), []string{"--sdk-stdio"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err == nil {
		t.Fatal("expected error for empty stdin to --sdk-stdio")
	}
}

func TestRecordSubcommandTreeAndSingleFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tree := filepath.Join(root, "tree")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("mkdir tree: %v", err)
	}
	tfPath := filepath.Join(tree, "pagerduty.tf")
	tfBody := `resource "pagerduty_service" "payments" {
  name              = "payments-api"
  escalation_policy = pagerduty_escalation_policy.payments.id
}

resource "pagerduty_escalation_policy" "payments" {
  name = "payments-oncall"
}
`
	if err := os.WriteFile(tfPath, []byte(tfBody), 0o644); err != nil {
		t.Fatalf("write pagerduty.tf: %v", err)
	}

	// Single-file mode: deterministic lockstep fixture with source_sha256.
	var out1, out2, stderr bytes.Buffer
	if err := run(context.Background(), []string{"record", "--file", tfPath, "--repo-root", root}, strings.NewReader(""), &out1, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("record --file #1 failed: %v", err)
	}
	if err := run(context.Background(), []string{"record", "--file", tfPath, "--repo-root", root}, strings.NewReader(""), &out2, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("record --file #2 failed: %v", err)
	}
	if !bytes.Equal(out1.Bytes(), out2.Bytes()) {
		t.Fatal("record --file is not deterministic across runs")
	}
	if !strings.Contains(out1.String(), `"source_sha256"`) || !strings.Contains(out1.String(), "pagerduty_declarations") {
		t.Fatalf("single-file fixture missing source_sha256 or pagerduty_declarations: %s", out1.String())
	}
	if strings.Contains(out1.String(), root) {
		t.Fatalf("portable single-file fixture leaked checkout root %q", root)
	}

	// Tree mode writing to --out.
	outFile := filepath.Join(root, "tree.fixture.json")
	if err := run(context.Background(), []string{"record", "--tree", tree, "--scope-id", "scope:test", "--repo-id", "repository:r_12345678", "--repo-root", root, "--out", outFile}, strings.NewReader(""), &out1, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("record --tree failed: %v", err)
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read tree fixture: %v", err)
	}
	if !strings.Contains(string(raw), `"source_sha256"`) || !strings.Contains(string(raw), "{{REPO_ROOT}}") {
		t.Fatalf("tree fixture missing source_sha256 or portable sentinel: %s", string(raw))
	}
}

func TestSeedSubcommand(t *testing.T) {
	t.Parallel()

	const ref = "ghcr.io/eshu-hq/eshu-collector-git@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	// The manifest pins one image per platform, so stamping a single
	// --image-ref would rewrite only some platforms; it must fail closed.
	var stdout, stderr bytes.Buffer
	stampDest := t.TempDir()
	err := run(context.Background(), []string{"seed", "--dest", stampDest, "--image-ref", ref}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" })
	if !errors.Is(err, seed.ErrManifestImage) {
		t.Fatalf("seed --image-ref error = %v, want seed.ErrManifestImage", err)
	}

	dest := t.TempDir()
	stdout.Reset()
	if err := run(context.Background(), []string{"seed", "--dest", dest}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "changed=true") {
		t.Fatalf("first seed output = %q, want changed=true", stdout.String())
	}
	manifestBytes, err := os.ReadFile(filepath.Join(dest, "manifest.yaml"))
	if err != nil {
		t.Fatalf("read seeded manifest: %v", err)
	}
	if !bytes.Equal(manifestBytes, collectorgit.ManifestYAML) {
		t.Fatal("seeded manifest differs from the embedded manifest")
	}

	// Idempotent second run.
	stdout.Reset()
	if err := run(context.Background(), []string{"seed", "--dest", dest}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("second seed failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "changed=false") {
		t.Fatalf("second seed output = %q, want changed=false", stdout.String())
	}
}
