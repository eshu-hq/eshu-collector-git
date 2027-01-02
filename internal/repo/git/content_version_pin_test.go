// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/epoch"
	"github.com/eshu-hq/eshu-parser"
)

// TestGenerationContentVersionAdvancesAcrossParserV050 pins that
// eshu-parser v0.5.0 changed parser.DefaultRegistry().Fingerprint() relative
// to v0.4.0 (moving Berksfile and Puppetfile from raw_text to dedicated
// structured parsers), so GenerationContentVersion() advances automatically
// across the v0.4.0 -> v0.5.0 upgrade and already-indexed repositories will
// not skip re-parsing the new structured buckets as duplicate generations.
func TestGenerationContentVersionAdvancesAcrossParserV050(t *testing.T) {
	t.Parallel()

	const v040RegistryFingerprint = "2b958d1ccf780e2545e8cd4f435e50abe5a2f0aca7c9c243baba49d1db5f2d73"
	gotFP := parser.DefaultRegistry().Fingerprint()
	if gotFP == "" {
		t.Fatal("parser.DefaultRegistry().Fingerprint() is empty")
	}
	if gotFP == v040RegistryFingerprint {
		t.Fatalf("parser.DefaultRegistry().Fingerprint() stayed at v0.4.0 value %s; advance epoch/ledger.tsv to prevent stale-generation skips", gotFP)
	}

	gotVersion := GenerationContentVersion()
	wantPrefix := gitContentVersionPrefix + epoch.Current() + ";parsers=" + gotFP + ";schema="
	if !strings.HasPrefix(gotVersion, wantPrefix) {
		t.Fatalf("GenerationContentVersion() = %q, want prefix %q", gotVersion, wantPrefix)
	}
}
