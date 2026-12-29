// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
)

func runCollectWithFrameLimit(
	t *testing.T, claim collector.Claim, config map[string]any, maxFrame int64,
) ([]collector.Fact, stream.Terminal, *sdkmetric.ManualReader) {
	t.Helper()
	contract := contractFromManifest(t)
	req := collector.Request{ProtocolVersion: collector.ProtocolVersionV1Alpha4, Claim: claim, Contract: contract, Config: config}
	reqBytes, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	inst, err := telemetry.NewInstruments(mp.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}
	var stdout bytes.Buffer
	h := Handler{
		Instruments:   inst,
		MaxFrameBytes: maxFrame,
		Now:           func() time.Time { return frameLimitObservedAt },
	}
	if err := stream.Run(context.Background(), bytes.NewReader(reqBytes), &stdout, h.Handle, stream.RunOptions{
		MaxRequestBytes: stream.DefaultMaxRequestBytes,
		MaxFrameBytes:   maxFrame,
	}); err != nil {
		t.Fatalf("stream.Run(maxFrame=%d): %v", maxFrame, err)
	}
	var gotFacts []collector.Fact
	terminal, err := stream.Read(context.Background(), bytes.NewReader(stdout.Bytes()),
		stream.ReadOptions{MaxFrameBytes: maxFrame, ExpectedClaim: &claim},
		func(f collector.Fact) error { gotFacts = append(gotFacts, f); return nil }, nil)
	if err != nil {
		t.Fatalf("stream.Read: %v", err)
	}
	return gotFacts, terminal, reader
}

func TestCollectOversizedContentBodyDowngradesEndToEnd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGitFixture(t, dir, "init", "-b", "main")
	var sql strings.Builder
	sql.WriteString("CREATE TABLE orders (id INTEGER PRIMARY KEY, total NUMERIC);\n")
	for sql.Len() < 2<<20 {
		sql.WriteString("-- padding padding padding padding padding padding padding\n")
	}
	if err := os.MkdirAll(filepath.Join(dir, "db"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "db", "big.sql"), []byte(sql.String()), 0o644); err != nil {
		t.Fatalf("write big.sql: %v", err)
	}
	runGitFixture(t, dir, "add", "-A")
	runGitFixture(t, dir, "commit", "-m", "add big sql")

	config := map[string]any{"repo_path": dir, "remote_url": "https://github.com/acme/orders.git"}
	gotFacts, terminal, reader := runCollectWithFrameLimit(t, makeClaim("scope:orders", "gen-big-1"), config, 1<<20)
	if terminal.State != collector.ResultComplete {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}
	var contentFact *collector.Fact
	hasFile, hasEntity := false, false
	for i := range gotFacts {
		switch gotFacts[i].Kind {
		case "content":
			if gotFacts[i].Payload["content_path"] == "db/big.sql" {
				contentFact = &gotFacts[i]
			}
		case "file":
			if gotFacts[i].Payload["relative_path"] == "db/big.sql" {
				hasFile = true
			}
		case "content_entity":
			if gotFacts[i].Payload["relative_path"] == "db/big.sql" {
				hasEntity = true
			}
		}
	}
	if contentFact == nil {
		t.Fatal("no content fact for db/big.sql")
	}
	if body, _ := contentFact.Payload["content_body"].(string); body != "" {
		t.Fatalf("e2e content_body length = %d, want 0", len(body))
	}
	if digest, _ := contentFact.Payload["content_digest"].(string); digest == "" {
		t.Fatal("e2e content_digest must be preserved on downgrade")
	}
	if !hasFile || !hasEntity {
		t.Fatalf("file fact present=%v, content_entity present=%v, want both intact", hasFile, hasEntity)
	}
	if gotCount := withheldCount(t, reader); gotCount != 1 {
		t.Fatalf("e2e withheld counter = %d, want 1", gotCount)
	}
	if _, dropped := terminal.Metadata["stream_dropped"]; dropped {
		t.Fatal("downgrade must never set stream_dropped")
	}
	identityWithDowngrade, _ := terminal.Metadata["preparse_identity"].(string)
	if identityWithDowngrade == "" {
		t.Fatal("preparse_identity must survive a content downgrade")
	}

	_, baselineTerminal, _ := runCollectWithFrameLimit(t, makeClaim("scope:orders", "gen-big-2"), config, 16<<20)
	if got, _ := baselineTerminal.Metadata["preparse_identity"].(string); got != identityWithDowngrade {
		t.Fatalf("preparse_identity with downgrade = %q, without = %q, want identical", identityWithDowngrade, got)
	}
}

func TestCollectOversizedJSONFileAndContentDowngradeEndToEnd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGitFixture(t, dir, "init", "-b", "main")
	var doc strings.Builder
	doc.WriteString("{\"items\":[\n")
	for i := 0; doc.Len() < 2<<20; i++ {
		if i > 0 {
			doc.WriteString(",\n")
		}
		doc.WriteString(`  {"name":"entry","value":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	}
	doc.WriteString("\n]}\n")
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "big.json"), []byte(doc.String()), 0o644); err != nil {
		t.Fatalf("write big.json: %v", err)
	}
	runGitFixture(t, dir, "add", "-A")
	runGitFixture(t, dir, "commit", "-m", "add big json")

	config := map[string]any{"repo_path": dir, "remote_url": "https://github.com/acme/inventory.git"}
	gotFacts, terminal, reader := runCollectWithFrameLimit(t, makeClaim("scope:inventory", "gen-json-1"), config, 1<<20)
	if terminal.State != collector.ResultComplete {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}
	var fileFact, contentFact *collector.Fact
	for i := range gotFacts {
		switch gotFacts[i].Kind {
		case "file":
			if gotFacts[i].Payload["relative_path"] == "data/big.json" {
				fileFact = &gotFacts[i]
			}
		case "content":
			if gotFacts[i].Payload["content_path"] == "data/big.json" {
				contentFact = &gotFacts[i]
			}
		}
	}
	if fileFact == nil || contentFact == nil {
		t.Fatalf("fileFact=%v contentFact=%v, want both emitted", fileFact != nil, contentFact != nil)
	}
	pfd, ok := fileFact.Payload["parsed_file_data"].(map[string]any)
	if !ok {
		t.Fatalf("parsed_file_data type = %T, want map[string]any", fileFact.Payload["parsed_file_data"])
	}
	if src, _ := pfd["source"].(string); src != "" {
		t.Fatalf("downgraded file parsed_file_data.source length = %d, want 0", len(src))
	}
	if lang, _ := fileFact.Payload["language"].(string); lang != "json" {
		t.Fatalf("file payload language = %q, want json", lang)
	}
	if lang, _ := pfd["lang"].(string); lang != "json" {
		t.Fatalf("parsed_file_data.lang = %q, want json", lang)
	}
	if body, _ := contentFact.Payload["content_body"].(string); body != "" {
		t.Fatalf("downgraded content_body length = %d, want 0", len(body))
	}
	if digest, _ := contentFact.Payload["content_digest"].(string); digest == "" {
		t.Fatal("content_digest must be preserved")
	}
	if gotCount := withheldCount(t, reader); gotCount != 2 {
		t.Fatalf("e2e withheld counter = %d, want 2 (file source + content body)", gotCount)
	}
	if _, dropped := terminal.Metadata["stream_dropped"]; dropped {
		t.Fatal("downgrade must never set stream_dropped")
	}
	identityWithDowngrade, _ := terminal.Metadata["preparse_identity"].(string)
	_, baselineTerminal, _ := runCollectWithFrameLimit(t, makeClaim("scope:inventory", "gen-json-2"), config, 16<<20)
	if got, _ := baselineTerminal.Metadata["preparse_identity"].(string); got != identityWithDowngrade {
		t.Fatalf("preparse_identity with downgrade = %q, without = %q, want identical", identityWithDowngrade, got)
	}
}

func TestFileParsedSourceFrameLimitDowngradesWithoutMutatingInput(t *testing.T) {
	t.Parallel()
	const maxFrame = 1 << 20
	var logs bytes.Buffer
	h, reader := newFrameLimitHandler(t, maxFrame, &logs)
	req := frameLimitRequest()

	cases := []struct {
		name   string
		path   string
		source string
	}{
		{name: "raw_over_limit", path: "data/huge.json", source: strings.Repeat("a", 2<<20)},
		{name: "escaped_over_limit", path: "data/escaped.json", source: strings.Repeat(`"`, 600<<10)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pfd := map[string]any{
				"language": "json",
				"path":     "/tmp/repo/" + tc.path,
				"source":   tc.source,
			}
			env := facts.Envelope{
				FactKind:         "file",
				StableFactKey:    "file:repo-1:" + tc.path,
				SchemaVersion:    "1.0.0",
				SourceConfidence: "observed",
				ObservedAt:       frameLimitObservedAt,
				Payload: map[string]any{
					"relative_path":    tc.path,
					"language":         "json",
					"parsed_file_data": pfd,
				},
			}
			var wire bytes.Buffer
			emitter, err := stream.NewEmitter(&wire, maxFrame)
			if err != nil {
				t.Fatalf("NewEmitter: %v", err)
			}
			withheld := &contentWithheld{}
			if err := h.emitFact(context.Background(), emitter, env, req, frameLimitRepo(), "/tmp/repo", frameLimitObservedAt, withheld); err != nil {
				t.Fatalf("emitFact: %v", err)
			}
			if err := emitter.EmitStatus(collector.Status{Class: collector.StatusComplete}); err != nil {
				t.Fatalf("EmitStatus: %v", err)
			}
			if err := emitter.EmitTerminal(stream.Terminal{
				ProtocolVersion: collector.ProtocolVersionV1Alpha4,
				State:           collector.ResultComplete,
				Claim:           req.Claim,
				Generation:      collector.Generation{ID: req.Claim.GenerationID, ObservedAt: frameLimitObservedAt},
			}); err != nil {
				t.Fatalf("EmitTerminal: %v", err)
			}
			if got := pfd["source"].(string); len(got) != len(tc.source) {
				t.Fatalf("input parsed_file_data.source was mutated: got len %d, want %d", len(got), len(tc.source))
			}
			var gotFacts []collector.Fact
			if _, err := stream.Read(context.Background(), bytes.NewReader(wire.Bytes()),
				stream.ReadOptions{MaxFrameBytes: maxFrame, ExpectedClaim: &req.Claim},
				func(f collector.Fact) error { gotFacts = append(gotFacts, f); return nil }, nil); err != nil {
				t.Fatalf("stream.Read: %v", err)
			}
			if len(gotFacts) != 1 {
				t.Fatalf("emitted facts = %d, want 1", len(gotFacts))
			}
			gotPFD, ok := gotFacts[0].Payload["parsed_file_data"].(map[string]any)
			if !ok {
				t.Fatalf("parsed_file_data type = %T, want map[string]any", gotFacts[0].Payload["parsed_file_data"])
			}
			if src, _ := gotPFD["source"].(string); src != "" {
				t.Fatalf("emitted parsed_file_data.source length = %d, want 0", len(src))
			}
			if lang, _ := gotPFD["language"].(string); lang != "json" {
				t.Fatalf("emitted parsed_file_data.language = %q, want json", lang)
			}
			if withheld.count != 1 {
				t.Fatalf("withheld.count = %d, want 1", withheld.count)
			}
		})
	}
	if got := withheldCount(t, reader); got != 2 {
		t.Fatalf("withheld counter = %d, want 2", got)
	}
}

func TestFileWithoutParsedSourceFrameTooLargeIsNotDowngraded(t *testing.T) {
	t.Parallel()
	const maxFrame = 1 << 20
	h, _ := newFrameLimitHandler(t, maxFrame, nil)
	req := frameLimitRequest()
	env := facts.Envelope{
		FactKind:         "file",
		StableFactKey:    "file:repo-1:huge-ast.go",
		SchemaVersion:    "1.0.0",
		SourceConfidence: "observed",
		ObservedAt:       frameLimitObservedAt,
		Payload: map[string]any{
			"relative_path":    "huge-ast.go",
			"parsed_file_data": map[string]any{"language": "go", "huge_bucket": strings.Repeat("z", 2<<20)},
		},
	}
	var wire bytes.Buffer
	emitter, err := stream.NewEmitter(&wire, maxFrame)
	if err != nil {
		t.Fatalf("NewEmitter: %v", err)
	}
	withheld := &contentWithheld{}
	if err := h.emitFact(context.Background(), emitter, env, req, frameLimitRepo(), "/tmp/repo", frameLimitObservedAt, withheld); !errors.Is(err, stream.ErrFrameTooLarge) {
		t.Fatalf("emitFact = %v, want ErrFrameTooLarge", err)
	}
	if withheld.count != 0 {
		t.Fatalf("withheld.count = %d, want 0", withheld.count)
	}
}
