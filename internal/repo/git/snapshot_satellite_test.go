// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

func runGitCmd(t *testing.T, dir string, args ...string) string {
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

func collectorStringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return runGitCmd(t, dir, args...)
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestNativeSnapshotterAndStreamFactsRichMultiLanguageRepo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	files := map[string]string{
		"go.mod":                    "module example.com/orders\n\ngo 1.26.0\n",
		"cmd/orders/main.go":        "package main\n\nimport \"net/http\"\n\nfunc Handle(w http.ResponseWriter, r *http.Request) {\n\tq := r.URL.Query().Get(\"id\")\n\t_, _ = w.Write([]byte(q))\n}\n",
		"api/service.py":            "import os\ndef run(cmd: str):\n    return os.popen(cmd).read()\n",
		"web/package.json":          "{\"name\":\"orders-web\",\"engines\":{\"node\":\">=20.0.0\"},\"dependencies\":{\"react\":\"^18.2.0\"}}\n",
		"web/app.ts":                "export function greet(u: string): string { return 'hi ' + u; }\n",
		"infra/main.tf":             "terraform {\n  required_version = \">= 1.8.0\"\n  backend \"s3\" {\n    bucket = var.state_bucket\n    key    = \"orders/terraform.tfstate\"\n  }\n}\nresource \"aws_s3_bucket\" \"orders\" {\n  bucket = \"orders-prod\"\n}\n",
		"infra/terraform.tfstate":   "{\"version\": 4}\n",
		"Dockerfile":                "FROM alpine:3.21\nRUN apk add --no-cache curl jq\n",
		".github/workflows/ci.yml":  "name: ci\non: [push]\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: docker build -t ghcr.io/acme/orders:2.0.0 .\n",
		"CODEOWNERS":                "* @acme/platform\ninfra/ @acme/infra\n",
		".gitmodules":               "[submodule \"libs/common\"]\n\tpath = libs/common\n\turl = https://github.com/acme/common.git\n",
		".npmrc":                    "//registry.npmjs.org/:_authToken=SECRET-NPM-TOKEN-DO-NOT-STORE\n",
		".python-version":           "3.12.4\n",
		"README.md":                 "# Orders Service\n\nDeploys to EKS.\n",
		"catalog-info.yaml":         "apiVersion: backstage.io/v1alpha1\nkind: Component\nmetadata:\n  name: orders-api\nspec:\n  type: service\n  lifecycle: production\n  owner: team-orders\n",
		"monitoring/dashboard.yaml": "apiVersion: grafana.integreatly.org/v1beta1\nkind: GrafanaDashboard\nmetadata:\n  name: orders-latency\nspec:\n  json: '{\"title\":\"Orders Latency\"}'\n",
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
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "initial commit")
	head := runGitCmd(t, dir, "rev-parse", "HEAD")

	mp := sdkmetric.NewMeterProvider()
	inst, err := telemetry.NewInstruments(mp.Meter("git-test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	snapshotter := NativeRepositorySnapshotter{
		ParseWorkers: 2,
		EmitDataflow: true,
		Instruments:  inst,
		Logger:       logger,
	}
	refs, err := LocalGitRefs(context.Background(), dir)
	if err != nil {
		t.Fatalf("LocalGitRefs: %v", err)
	}
	if RepositoryDefaultBranch(refs) != "main" {
		t.Fatalf("RepositoryDefaultBranch = %q, want main", RepositoryDefaultBranch(refs))
	}

	snapCtx, deg := WithSnapshotDegradation(context.Background())
	snap, err := snapshotter.SnapshotRepository(snapCtx, SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/acme/orders.git",
		DisplayName:     "orders",
		GitRefs:         refs,
		SourceCommitSHA: head,
	})
	if err != nil {
		t.Fatalf("SnapshotRepository failed: %v", err)
	}
	if reason, degraded := deg.Degraded(); degraded {
		t.Fatalf("unexpected snapshot degradation: %q", reason)
	}
	if snap.HeadCommitSHA != head {
		t.Fatalf("HeadCommitSHA = %q, want %q", snap.HeadCommitSHA, head)
	}
	if snap.DiscoveryAdvisory == nil || snap.DiscoveryAdvisory.Summary.ParsedFiles == 0 {
		t.Fatalf("expected populated discovery advisory, got %+v", snap.DiscoveryAdvisory)
	}

	hint1 := SnapshotFreshnessHint(snap)
	hint2 := SnapshotFreshnessHint(snap)
	if hint1 == "" || hint1 != hint2 {
		t.Fatalf("freshness hint not deterministic: %q vs %q", hint1, hint2)
	}

	repoMeta, err := repositoryidentity.MetadataFor("orders", dir, "https://github.com/acme/orders.git")
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}
	var emitted []facts.Envelope
	summary, err := StreamFacts(
		context.Background(),
		dir,
		repoMeta,
		"run-1",
		"scope:orders",
		"gen-1",
		time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
		snap,
		false,
		"",
		&StreamRecorder{Instruments: inst, Logger: logger},
		func(env facts.Envelope) error {
			emitted = append(emitted, env)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamFacts failed: %v", err)
	}
	if summary.FactCount != int64(len(emitted)) || len(emitted) < 20 {
		t.Fatalf("emitted %d facts (summary %d), want >= 20", len(emitted), summary.FactCount)
	}

	kinds := map[string]int{}
	for _, env := range emitted {
		kinds[env.FactKind]++
		if env.FactKind == "content" && env.Payload["content_path"] == ".npmrc" {
			if body, _ := env.Payload["content_body"].(string); body != "" {
				t.Fatalf(".npmrc content body was not withheld under metadata policy: %q", body)
			}
		}
	}
	for _, want := range []string{
		"repository", "file", "content", "content_entity", "shared_followup",
		"code_dataflow_scanned", "codeowners.ownership", "submodule.pin",
		"runtime_declaration.version", "ci.workflow_image_evidence",
		"terraform_state_candidate", "service_catalog.entity", "documentation_document",
	} {
		if kinds[want] == 0 {
			t.Errorf("missing expected fact kind %q (kinds=%v)", want, kinds)
		}
	}

	// Verify PreparseConfigFor stability and remote ref parsing.
	pCfg := PreparseConfigFor(snapshotter, PreparseSyncOptions{GitlabHost: "gitlab.acme.test"}, nil, nil)
	if !pCfg.EmitDataflow || pCfg.GitlabHost != "gitlab.acme.test" {
		t.Fatalf("PreparseConfigFor = %+v", pCfg)
	}
	parsedRefs, err := ParseRemoteGitRefs("ref: refs/heads/main\tHEAD\n" + head + "\trefs/heads/main\n" + head + "\trefs/tags/v1.0.0\n")
	if err != nil || len(parsedRefs) != 2 || RepositoryDefaultBranch(parsedRefs) != "main" {
		t.Fatalf("ParseRemoteGitRefs = (%+v, %v)", parsedRefs, err)
	}
}
