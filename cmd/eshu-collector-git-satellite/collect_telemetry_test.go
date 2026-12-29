// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"

	collectorgit "github.com/eshu-hq/eshu-collector-git"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
	"gopkg.in/yaml.v3"
)

const (
	testTraceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	testTraceIDHex  = "4bf92f3577b34da6a3ce929d0e0e4736"
)

// TestNewCollectRuntimeJoinsHostTraceparent proves the collect bootstrap
// extracts W3C trace context from req.TraceContext, that spans and canonical
// stderr logs join the host trace, and that registered instruments relay via
// CollectorRuntime.CollectTelemetry.
func TestNewCollectRuntimeJoinsHostTraceparent(t *testing.T) {
	var stderr bytes.Buffer
	req := collector.Request{TraceContext: &collector.TraceContext{Traceparent: testTraceparent}}
	ctx, rt, instruments, err := newCollectRuntime(context.Background(), req, &stderr)
	if err != nil {
		t.Fatalf("newCollectRuntime: %v", err)
	}
	defer func() { _ = rt.Shutdown(context.Background()) }()

	spanCtx, span := rt.Tracer("test").Start(ctx, "git.satellite.collect")
	if got := span.SpanContext().TraceID().String(); got != testTraceIDHex {
		t.Fatalf("span trace_id = %q, want host traceparent %q", got, testTraceIDHex)
	}
	rt.Logger.InfoContext(spanCtx, "collect started")
	span.End()
	if !strings.Contains(stderr.String(), `"trace_id":"`+testTraceIDHex+`"`) {
		t.Fatalf("canonical stderr log missing host trace_id: %s", stderr.String())
	}

	instruments.ReposSnapshotted.Add(spanCtx, 1)
	telemetry, err := rt.CollectTelemetry(spanCtx)
	if err != nil {
		t.Fatalf("CollectTelemetry: %v", err)
	}
	if telemetry == nil {
		t.Fatal("CollectTelemetry = nil, want eshu_dp_repos_snapshotted_total delta")
	}
	found := false
	for _, c := range telemetry.Counters {
		if c.Name == "eshu_dp_repos_snapshotted_total" && c.Value >= 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("telemetry counters = %+v, want eshu_dp_repos_snapshotted_total >= 1", telemetry.Counters)
	}
}

// TestNewCollectRuntimeEnvTraceparentFallback proves TRACEPARENT env fallback
// when the request carries no TraceContext.
func TestNewCollectRuntimeEnvTraceparentFallback(t *testing.T) {
	t.Setenv("TRACEPARENT", testTraceparent)
	t.Setenv("TRACESTATE", "")

	var stderr bytes.Buffer
	ctx, rt, _, err := newCollectRuntime(context.Background(), collector.Request{}, &stderr)
	if err != nil {
		t.Fatalf("newCollectRuntime: %v", err)
	}
	defer func() { _ = rt.Shutdown(context.Background()) }()

	sc := trace.SpanContextFromContext(ctx)
	if got := sc.TraceID().String(); got != testTraceIDHex {
		t.Fatalf("extracted trace_id = %q, want env TRACEPARENT %q", got, testTraceIDHex)
	}
	if !sc.IsRemote() {
		t.Fatal("extracted span context is not remote; want host-propagated parent")
	}
}

// TestCollectEmitsTelemetryAndPureStdout runs the real collect path over a
// local git repository, proves stdout is parseable NDJSON only, and proves
// the terminal frame carries live Result.Telemetry deltas.
func TestCollectEmitsTelemetryAndPureStdout(t *testing.T) {
	repoDir := makeTelemetryGitRepo(t)
	claim := collector.Claim{
		ComponentID:   "dev.eshu.collector.git",
		InstanceID:    "test-instance-1",
		CollectorKind: "git",
		SourceSystem:  "git",
		Scope:         collector.Scope{ID: "scope:telemetry", Kind: "repository"},
		SourceRunID:   "run-1",
		GenerationID:  "gen-1",
		WorkItemID:    "wi-1",
		FencingToken:  "fence-1",
		Attempt:       1,
		Deadline:      time.Now().Add(5 * time.Minute).UTC(),
		ConfigHandle:  "cfg-1",
	}
	req := collector.Request{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Claim:           claim,
		Contract:        telemetryContractFromManifest(t),
		Config:          map[string]any{"repo_path": repoDir},
		TraceContext:    &collector.TraceContext{Traceparent: testTraceparent},
	}
	reqBytes, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"collect"}, bytes.NewReader(reqBytes), &stdout, &stderr, func(string) string { return "" }); err != nil {
		t.Fatalf("collect failed: %v (stderr=%s)", err, stderr.String())
	}

	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if !json.Valid([]byte(line)) {
			t.Fatalf("stdout line is not JSON (stdout purity violated): %q", line)
		}
	}
	terminal, err := stream.Read(
		context.Background(),
		bytes.NewReader(stdout.Bytes()),
		stream.ReadOptions{MaxFrameBytes: 16 << 20, ExpectedClaim: &claim},
		func(collector.Fact) error { return nil },
		func(collector.Status) error { return nil },
	)
	if err != nil {
		t.Fatalf("stream.Read: %v", err)
	}
	if terminal.State != collector.ResultComplete {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}
	if terminal.Telemetry == nil {
		t.Fatal("terminal.Telemetry = nil, want live eshu_dp_* deltas")
	}
	names := map[string]bool{}
	for _, c := range terminal.Telemetry.Counters {
		names[c.Name] = true
	}
	for _, h := range terminal.Telemetry.Histograms {
		names[h.Name] = true
	}
	for _, want := range []string{"eshu_dp_repos_snapshotted_total", "eshu_dp_facts_emitted_total", "eshu_dp_repo_snapshot_duration_seconds"} {
		if !names[want] {
			t.Errorf("terminal telemetry missing %q (saw %v)", want, names)
		}
	}

	stderrText := strings.TrimSpace(stderr.String())
	if stderrText == "" {
		t.Fatal("stderr is empty, want canonical JSON log records")
	}
	sawTraceID := false
	for _, line := range strings.Split(stderrText, "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("stderr line is not canonical JSON: %q: %v", line, err)
		}
		if record["trace_id"] == testTraceIDHex {
			sawTraceID = true
		}
	}
	if !sawTraceID {
		t.Fatalf("canonical stderr logs missing host trace_id %q: %s", testTraceIDHex, stderrText)
	}
}

// cancelOnCompleteWriter cancels the collect context as soon as the handler
// emits its complete status frame, simulating a claim whose context is
// canceled (or whose deadline expires) after collection finished but before
// metric snapshotting and span flushing run.
type cancelOnCompleteWriter struct {
	buf    bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelOnCompleteWriter) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if bytes.Contains(p, []byte(`"status":{"class":"complete"`)) {
		w.cancel()
	}
	return n, err
}

// TestBootstrappedCollectHandlerCanceledContextStillExportsTelemetry proves
// a context canceled after the handler completes does not lose the terminal
// metric deltas or the span flush: CollectTelemetry and Shutdown must run
// under context.WithoutCancel within the bounded shutdown timeout.
func TestBootstrappedCollectHandlerCanceledContextStillExportsTelemetry(t *testing.T) {
	repoDir := makeTelemetryGitRepo(t)
	claim := collector.Claim{
		ComponentID:   "dev.eshu.collector.git",
		InstanceID:    "test-instance-1",
		CollectorKind: "git",
		SourceSystem:  "git",
		Scope:         collector.Scope{ID: "scope:telemetry-cancel", Kind: "repository"},
		SourceRunID:   "run-1",
		GenerationID:  "gen-1",
		WorkItemID:    "wi-1",
		FencingToken:  "fence-1",
		Attempt:       1,
		Deadline:      time.Now().Add(5 * time.Minute).UTC(),
		ConfigHandle:  "cfg-1",
	}
	req := collector.Request{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Claim:           claim,
		Contract:        telemetryContractFromManifest(t),
		Config:          map[string]any{"repo_path": repoDir},
		TraceContext:    &collector.TraceContext{Traceparent: testTraceparent},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &cancelOnCompleteWriter{cancel: cancel}
	emitter, err := stream.NewEmitter(out, 16<<20)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	var stderr bytes.Buffer
	terminal, err := bootstrappedCollectHandler(&stderr, 16<<20)(ctx, req, emitter)
	if err != nil {
		t.Fatalf("bootstrappedCollectHandler: %v (stderr=%s)", err, stderr.String())
	}
	if ctx.Err() == nil {
		t.Fatal("collect context was not canceled; test setup did not exercise the canceled path")
	}
	if terminal.State != collector.ResultComplete {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}
	if terminal.Telemetry == nil {
		t.Fatalf("terminal.Telemetry = nil under canceled context, want live eshu_dp_* deltas (stderr=%s)", stderr.String())
	}
	found := false
	for _, c := range terminal.Telemetry.Counters {
		if c.Name == "eshu_dp_repos_snapshotted_total" && c.Value >= 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("telemetry counters = %+v, want eshu_dp_repos_snapshotted_total >= 1", terminal.Telemetry.Counters)
	}
	if strings.Contains(stderr.String(), "telemetry snapshot failed") {
		t.Fatalf("metric snapshot failed under canceled context: %s", stderr.String())
	}
	if strings.Contains(stderr.String(), "telemetry shutdown") {
		t.Fatalf("span flush incomplete under canceled context: %s", stderr.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(out.buf.String()), "\n") {
		if line != "" && !json.Valid([]byte(line)) {
			t.Fatalf("stdout line is not JSON (stdout purity violated): %q", line)
		}
	}
}

func telemetryContractFromManifest(t *testing.T) collector.Contract {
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
	return collector.Contract{ProtocolVersion: collector.ProtocolVersionV1Alpha4, Facts: facts}
}

func makeTelemetryGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc Hello() string { return \"hi\" }\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	git("add", "-A")
	git("commit", "-m", "initial commit")
	return dir
}
