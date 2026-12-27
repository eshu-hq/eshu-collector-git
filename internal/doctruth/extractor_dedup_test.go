// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package doctruth_test

import (
	"context"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/doctruth"
	"github.com/eshu-hq/eshu-collector-git/internal/facts/docs"
)

func TestExtractorDeduplicatesRepeatedClaimCandidatesAcrossLines(t *testing.T) {
	t.Parallel()

	extractor := doctruth.NewExtractor([]doctruth.Entity{
		{
			Kind:    "repository",
			ID:      "repository:r_demo",
			Aliases: []string{"demo-repo"},
		},
	}, doctruth.Options{})

	body := "" +
		"Line 1 intro.\n" +
		"Set ESHU_API_URL before starting demo-repo.\n" +
		"Another line.\n" +
		"Set ESHU_API_URL again in troubleshooting.\n"
	hints := doctruth.MarkdownClaimHints("demo-repo", "repository", body)
	if len(hints) < 2 {
		t.Fatalf("expected repeated MarkdownClaimHints across lines, got %d", len(hints))
	}

	section := baseSectionInput(body)
	section.MentionHints = []doctruth.MentionHint{{
		Text: "demo-repo",
		Kind: "repository",
		From: doctruth.MentionHintStructuredSection,
	}}
	section.ClaimHints = hints

	result, err := extractor.Extract(context.Background(), section)
	if err != nil {
		t.Fatalf("Extract() error = %v, want nil", err)
	}

	if got := countKind(result.Envelopes, docs.ClaimCandidateFactKind); got != 1 {
		t.Fatalf("documentation_claim_candidate envelopes = %d, want 1 (deduplicated)", got)
	}
	if result.Report.ClaimCandidates != 1 {
		t.Fatalf("Report.ClaimCandidates = %d, want 1", result.Report.ClaimCandidates)
	}

	claim := onlyPayload[docs.ClaimCandidatePayload](t, result.Envelopes, docs.ClaimCandidateFactKind)
	if got := claim.SourceMetadata["claim_line"]; got != "2" {
		t.Fatalf("retained claim_line = %q, want first occurrence \"2\"", got)
	}
}
