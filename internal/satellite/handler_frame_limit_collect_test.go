// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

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
