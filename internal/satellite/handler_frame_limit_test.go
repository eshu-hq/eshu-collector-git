// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
)

var frameLimitObservedAt = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func frameLimitRepo() repositoryidentity.Metadata {
	return repositoryidentity.Metadata{ID: "repository:r_frame_test", Name: "frame-test"}
}

func frameLimitRequest() collector.Request {
	return collector.Request{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		Claim:           makeClaim("scope:frame-test", "gen-frame-1"),
	}
}

func newFrameLimitHandler(t *testing.T, maxFrame int64, logs *bytes.Buffer) (Handler, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	inst, err := telemetry.NewInstruments(mp.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}
	var logger *slog.Logger
	if logs != nil {
		logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return Handler{Instruments: inst, Logger: logger, MaxFrameBytes: maxFrame}, reader
}

func contentEnvelope(path, body string) facts.Envelope {
	return facts.Envelope{
		FactKind:         "content",
		StableFactKey:    "content:repository:r_frame_test:" + path,
		SchemaVersion:    "1.0.0",
		SourceConfidence: "observed",
		ObservedAt:       frameLimitObservedAt,
		Payload: map[string]any{
			"content_path":   path,
			"content_body":   body,
			"content_digest": "sha256:frame-test-digest",
			"repo_id":        "repository:r_frame_test",
			"language":       "sql",
			"commit_sha":     "abc123",
			"artifact_type":  "sql",
		},
	}
}

func emitAndReadFacts(t *testing.T, h Handler, maxFrame int64, envs []facts.Envelope, withheld *contentWithheld) []collector.Fact {
	t.Helper()
	var wire bytes.Buffer
	emitter, err := stream.NewEmitter(&wire, maxFrame)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	req := frameLimitRequest()
	for _, env := range envs {
		if err := h.emitFact(context.Background(), emitter, env, req, frameLimitRepo(), "/tmp/repo", frameLimitObservedAt, withheld); err != nil {
			t.Fatalf("emitFact(%s): %v", env.FactKind, err)
		}
	}
	term := stream.Terminal{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		State:           collector.ResultComplete,
		Claim:           req.Claim,
		Generation:      collector.Generation{ID: req.Claim.GenerationID, ObservedAt: frameLimitObservedAt},
	}
	if err := emitter.EmitTerminal(term); err != nil {
		t.Fatalf("EmitTerminal: %v", err)
	}
	var got []collector.Fact
	terminal, err := stream.Read(context.Background(), bytes.NewReader(wire.Bytes()),
		stream.ReadOptions{MaxFrameBytes: maxFrame, ExpectedClaim: &req.Claim},
		func(f collector.Fact) error { got = append(got, f); return nil }, nil)
	if err != nil {
		t.Fatalf("stream.Read: %v", err)
	}
	if terminal.State != collector.ResultComplete {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}
	return got
}

func withheldCount(t *testing.T, reader *sdkmetric.ManualReader) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	var total int64
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "eshu_dp_collector_content_body_withheld_total" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("withheld metric data = %T, want Sum[int64]", m.Data)
			}
			for _, pt := range sum.DataPoints {
				reason, found := pt.Attributes.Value("reason")
				if !found || reason.AsString() != "frame_limit" {
					t.Fatalf("withheld metric reason = %v (found=%v), want frame_limit; attributes=%v", reason, found, pt.Attributes.ToSlice())
				}
				if pt.Attributes.Len() != 1 {
					t.Fatalf("withheld metric attributes = %v, want only reason", pt.Attributes.ToSlice())
				}
				total += pt.Value
			}
		}
	}
	return total
}

func TestContentFrameLimitDowngradesOversizedSQLBody(t *testing.T) {
	t.Parallel()
	const maxFrame = 16 << 20
	var logs bytes.Buffer
	h, reader := newFrameLimitHandler(t, maxFrame, &logs)
	body := strings.Repeat("INSERT INTO t VALUES (1);\n", (17<<20)/26+1)
	content := contentEnvelope("db/big.sql", body)
	fileEnv := facts.Envelope{
		FactKind: "file", StableFactKey: "file:repository:r_frame_test:db/big.sql",
		SchemaVersion: "1.0.0", SourceConfidence: "observed", ObservedAt: frameLimitObservedAt,
		Payload: map[string]any{"graph_id": "repository:r_frame_test:db/big.sql", "repo_id": "repository:r_frame_test", "relative_path": "db/big.sql"},
	}
	entityEnv := facts.Envelope{
		FactKind: "content_entity", StableFactKey: "content_entity:table-t",
		SchemaVersion: "1.0.0", SourceConfidence: "observed", ObservedAt: frameLimitObservedAt,
		Payload: map[string]any{"entity_id": "table-t", "repo_id": "repository:r_frame_test", "relative_path": "db/big.sql", "entity_name": "t"},
	}
	withheld := &contentWithheld{}
	got := emitAndReadFacts(t, h, maxFrame, []facts.Envelope{fileEnv, content, entityEnv}, withheld)

	var contentFact *collector.Fact
	kinds := map[string]int{}
	for i := range got {
		kinds[got[i].Kind]++
		if got[i].Kind == "content" {
			contentFact = &got[i]
		}
	}
	if kinds["file"] != 1 || kinds["content_entity"] != 1 || contentFact == nil {
		t.Fatalf("fact kinds = %v, want one file, content, and content_entity", kinds)
	}
	if body, _ := contentFact.Payload["content_body"].(string); body != "" {
		t.Fatalf("content_body length = %d, want 0 (metadata-only)", len(body))
	}
	if gotDigest := contentFact.Payload["content_digest"]; gotDigest != "sha256:frame-test-digest" {
		t.Fatalf("content_digest = %v, want preserved digest", gotDigest)
	}
	if len(contentFact.Payload) != len(content.Payload) {
		t.Fatalf("downgraded payload keys = %v, want same keys as input %v", contentFact.Payload, content.Payload)
	}
	if orig, _ := content.Payload["content_body"].(string); orig != body {
		t.Fatal("input env.Payload content_body was mutated in place")
	}
	if withheld.count != 1 {
		t.Fatalf("withheld.count = %d, want 1", withheld.count)
	}
	if gotCount := withheldCount(t, reader); gotCount != 1 {
		t.Fatalf("eshu_dp_collector_content_body_withheld_total = %d, want 1", gotCount)
	}
}

func TestContentFrameLimitDowngradesEscapedJSONBodyViaFallback(t *testing.T) {
	t.Parallel()
	const maxFrame = 16 << 20
	h, reader := newFrameLimitHandler(t, maxFrame, nil)
	// Raw body is 10 MiB (< 16 MiB fast-path threshold), but every byte
	// JSON-escapes to two bytes, so the encoded frame exceeds 16 MiB and
	// only the ErrFrameTooLarge fallback can downgrade it.
	body := strings.Repeat("\"\n", (10<<20)/2)
	if int64(len(body)) >= maxFrame {
		t.Fatalf("test body raw size %d must stay below frame limit", len(body))
	}
	env := contentEnvelope("data/big.json", body)
	env.Payload["language"] = "json"
	withheld := &contentWithheld{}
	got := emitAndReadFacts(t, h, maxFrame, []facts.Envelope{env}, withheld)
	if len(got) != 1 {
		t.Fatalf("facts = %d, want 1", len(got))
	}
	if body, _ := got[0].Payload["content_body"].(string); body != "" {
		t.Fatalf("content_body length = %d, want 0 after fallback downgrade", len(body))
	}
	if gotCount := withheldCount(t, reader); gotCount != 1 {
		t.Fatalf("withheld counter = %d, want 1", gotCount)
	}
}

func TestContentFrameLimitSmallLimitDowngrades(t *testing.T) {
	t.Parallel()
	const maxFrame = 1 << 20
	h, reader := newFrameLimitHandler(t, maxFrame, nil)
	env := contentEnvelope("db/medium.sql", strings.Repeat("x", 2<<20))
	withheld := &contentWithheld{}
	got := emitAndReadFacts(t, h, maxFrame, []facts.Envelope{env}, withheld)
	if body, _ := got[0].Payload["content_body"].(string); body != "" {
		t.Fatalf("content_body length = %d, want 0", len(body))
	}
	if gotCount := withheldCount(t, reader); gotCount != 1 {
		t.Fatalf("withheld counter = %d, want 1", gotCount)
	}
}

func TestContentFrameLimitFitsUnchanged(t *testing.T) {
	t.Parallel()
	const maxFrame = 16 << 20
	h, reader := newFrameLimitHandler(t, maxFrame, nil)
	env := contentEnvelope("db/small.sql", "SELECT 1;\n")
	withheld := &contentWithheld{}
	got := emitAndReadFacts(t, h, maxFrame, []facts.Envelope{env}, withheld)
	if body, _ := got[0].Payload["content_body"].(string); body != "SELECT 1;\n" {
		t.Fatalf("content_body = %q, want unchanged body", body)
	}
	if withheld.count != 0 || withheldCount(t, reader) != 0 {
		t.Fatalf("withheld = %d, want 0 for a body that fits", withheld.count)
	}
}

func TestContentFrameLimitTombstoneAndEmptyUntouched(t *testing.T) {
	t.Parallel()
	const maxFrame = 1 << 20
	h, reader := newFrameLimitHandler(t, maxFrame, nil)
	req := frameLimitRequest()

	empty := contentEnvelope("db/empty.sql", "")
	tombstone := contentEnvelope("db/gone.sql", "")
	tombstone.IsTombstone = true
	withheld := &contentWithheld{}
	got := emitAndReadFacts(t, h, maxFrame, []facts.Envelope{empty, tombstone}, withheld)
	if len(got) != 2 || !got[1].Tombstone {
		t.Fatalf("facts = %+v, want empty + tombstone content facts", got)
	}
	if withheld.count != 0 || withheldCount(t, reader) != 0 {
		t.Fatal("empty/tombstone content must never count as withheld")
	}

	// An oversized tombstone body is never downgraded: the frame error
	// propagates untouched instead of emitting a metadata-only copy.
	bigTombstone := contentEnvelope("db/gone-big.sql", strings.Repeat("x", 2<<20))
	bigTombstone.IsTombstone = true
	var wire bytes.Buffer
	emitter, err := stream.NewEmitter(&wire, maxFrame)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	if err := h.emitFact(context.Background(), emitter, bigTombstone, req, frameLimitRepo(), "/tmp/repo", frameLimitObservedAt, withheld); !errors.Is(err, stream.ErrFrameTooLarge) {
		t.Fatalf("oversized tombstone emit = %v, want ErrFrameTooLarge untouched", err)
	}
	if withheld.count != 0 {
		t.Fatal("tombstone must not be downgraded")
	}
}

func TestStreamFactsFailureNonContentFrameTooLargeReturnsTerminal(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	h, _ := newFrameLimitHandler(t, 16<<20, &logs)
	req := frameLimitRequest()
	var wire bytes.Buffer
	emitter, err := stream.NewEmitter(&wire, 16<<20)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	term, err := h.streamFactsFailure(context.Background(), req, emitter,
		fmt.Errorf("emit file fact: %w", stream.ErrFrameTooLarge), "file", frameLimitObservedAt)
	if err != nil {
		t.Fatalf("streamFactsFailure: %v", err)
	}
	if term.State != collector.ResultTerminal {
		t.Fatalf("terminal.State = %q, want terminal", term.State)
	}
	if got := term.Metadata["failure_class"]; got != "frame_too_large" {
		t.Fatalf("failure_class = %v, want frame_too_large", got)
	}
	if err := emitter.EmitTerminal(term); err != nil {
		t.Fatalf("EmitTerminal: %v", err)
	}
	var statuses []collector.Status
	terminal, err := stream.Read(context.Background(), bytes.NewReader(wire.Bytes()),
		stream.ReadOptions{MaxFrameBytes: 16 << 20, ExpectedClaim: &req.Claim}, nil,
		func(s collector.Status) error { statuses = append(statuses, s); return nil })
	if err != nil {
		t.Fatalf("stream.Read (must not be missing-terminal EOF): %v", err)
	}
	if terminal.State != collector.ResultTerminal || len(statuses) != 1 || statuses[0].FailureClass != "frame_too_large" {
		t.Fatalf("terminal=%+v statuses=%+v, want terminal frame with frame_too_large failure status", terminal, statuses)
	}
}

type failingWriter struct{ writes int }

func (w *failingWriter) Write(p []byte) (int, error) {
	w.writes++
	return 0, errors.New("broken pipe")
}

func TestStreamFactsFailureWriteFailedAndCanceledPropagate(t *testing.T) {
	t.Parallel()
	h, _ := newFrameLimitHandler(t, 16<<20, nil)
	req := frameLimitRequest()

	fw := &failingWriter{}
	emitter, err := stream.NewEmitter(fw, 16<<20)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	withheld := &contentWithheld{}
	emitErr := h.emitFact(context.Background(), emitter, contentEnvelope("a.sql", "SELECT 1;"),
		req, frameLimitRepo(), "/tmp/repo", frameLimitObservedAt, withheld)
	if !errors.Is(emitErr, stream.ErrWriteFailed) {
		t.Fatalf("emitFact on broken writer = %v, want ErrWriteFailed", emitErr)
	}
	writesAfterEmit := fw.writes
	term, err := h.streamFactsFailure(context.Background(), req, emitter, emitErr, "content", frameLimitObservedAt)
	if !errors.Is(err, stream.ErrWriteFailed) {
		t.Fatalf("streamFactsFailure(ErrWriteFailed) = %v, want ErrWriteFailed without terminal attempt", err)
	}
	if term.State != "" || fw.writes != writesAfterEmit {
		t.Fatalf("write-failed path attempted a terminal frame: term=%+v writes %d -> %d", term, writesAfterEmit, fw.writes)
	}

	var wire bytes.Buffer
	emitter2, err := stream.NewEmitter(&wire, 16<<20)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	if _, err := h.streamFactsFailure(context.Background(), req, emitter2, context.Canceled, "content", frameLimitObservedAt); !errors.Is(err, context.Canceled) {
		t.Fatalf("streamFactsFailure(context.Canceled) = %v, want context.Canceled", err)
	}
	if wire.Len() != 0 {
		t.Fatal("canceled path must not emit any frame")
	}
}

func TestContentFrameLimitWarningLogCap(t *testing.T) {
	t.Parallel()
	const maxFrame = 1 << 20
	var logs bytes.Buffer
	h, _ := newFrameLimitHandler(t, maxFrame, &logs)
	req := frameLimitRequest()
	var wire bytes.Buffer
	emitter, err := stream.NewEmitter(&wire, maxFrame)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	withheld := &contentWithheld{}
	for i := range 12 {
		env := contentEnvelope(fmt.Sprintf("db/big-%02d.sql", i), strings.Repeat("x", 2<<20))
		if err := h.emitFact(context.Background(), emitter, env, req, frameLimitRepo(), "/tmp/repo", frameLimitObservedAt, withheld); err != nil {
			t.Fatalf("emitFact %d: %v", i, err)
		}
	}
	h.logContentWithheldSummary(context.Background(), req, frameLimitRepo(), withheld)

	pathWarnings, summaries := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("unmarshal log line %q: %v", line, err)
		}
		if _, ok := entry["content_path"]; ok {
			pathWarnings++
			for _, key := range []string{"repository_id", "scope_id", "generation_id", "body_bytes", "frame_limit"} {
				if _, ok := entry[key]; !ok {
					t.Fatalf("path warning missing %q: %v", key, entry)
				}
			}
		}
		if count, ok := entry["withheld_count"]; ok {
			summaries++
			if count != float64(12) {
				t.Fatalf("summary withheld_count = %v, want 12", count)
			}
		}
	}
	if pathWarnings != 10 {
		t.Fatalf("path warnings = %d, want capped at 10", pathWarnings)
	}
	if summaries != 1 {
		t.Fatalf("summary warnings = %d, want exactly 1", summaries)
	}
	if strings.Contains(logs.String(), strings.Repeat("x", 100)) {
		t.Fatal("log output must never contain the withheld body")
	}
}
