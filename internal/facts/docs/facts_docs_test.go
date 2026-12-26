// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package docs

import (
	"testing"
)

func TestACLStatesAndEncoders(t *testing.T) {
	t.Parallel()

	for _, state := range []string{
		SourceACLStateAllowed,
		SourceACLStateDenied,
		SourceACLStatePartial,
		SourceACLStateMissing,
		SourceACLStateStale,
	} {
		if !ValidSourceACLState(state) {
			t.Errorf("ValidSourceACLState(%q) = false, want true", state)
		}
		if got := BoundedSourceACLState(&ACLSummary{SourceACLState: state}); got != state {
			t.Errorf("BoundedSourceACLState(%q) = %q", state, got)
		}
	}
	if ValidSourceACLState("bogus") || BoundedSourceACLState(nil) != "" || BoundedSourceACLState(&ACLSummary{SourceACLState: "bogus"}) != "" {
		t.Fatal("invalid/nil ACL state was not rejected")
	}

	src := SourcePayload{
		SourceSystem: "git", SourceID: "src:1", ExternalID: "ext:1", DisplayName: "Repo",
		ACLSummary: &ACLSummary{Visibility: "private", SourceACLState: SourceACLStateAllowed},
	}
	if _, err := EncodeSource(src); err != nil {
		t.Fatalf("EncodeSource: %v", err)
	}
	doc := DocumentPayload{
		DocumentID: "doc:1", SourceID: "src:1", ExternalID: "ext:doc", Title: "README", RevisionID: "r1",
		ACLSummary: &ACLSummary{Visibility: "private", SourceACLState: SourceACLStateAllowed},
	}
	if _, err := EncodeDocument(doc); err != nil {
		t.Fatalf("EncodeDocument: %v", err)
	}
	sec := SectionPayload{
		SectionID: "sec:1", DocumentID: "doc:1", RevisionID: "r1",
		HeadingText: "Intro", Content: "hello", TextHash: "h1",
	}
	if _, err := EncodeSection(sec); err != nil {
		t.Fatalf("EncodeSection: %v", err)
	}
	lnk := LinkPayload{
		LinkID: "lnk:1", DocumentID: "doc:1", RevisionID: "r1", SectionID: "sec:1",
		TargetURI: "https://example.com", TargetKind: "external",
	}
	if _, err := EncodeLink(lnk); err != nil {
		t.Fatalf("EncodeLink: %v", err)
	}
	mention := EntityMentionPayload{
		MentionID: "m:1", DocumentID: "doc:1", SectionID: "sec:1",
		MentionText: "orders", MentionKind: "service", ResolutionStatus: MentionResolutionExact,
	}
	if _, err := EncodeEntityMention(mention); err != nil {
		t.Fatalf("EncodeEntityMention: %v", err)
	}
	claim := ClaimCandidatePayload{
		ClaimID: "c:1", DocumentID: "doc:1", SectionID: "sec:1",
		ClaimType: "service_deployment", ClaimText: "orders", ClaimHash: "ch1",
		Authority: ClaimAuthorityDocumentEvidence,
	}
	if _, err := EncodeClaimCandidate(claim); err != nil {
		t.Fatalf("EncodeClaimCandidate: %v", err)
	}
	if _, err := EncodeFinding(map[string]any{
		"finding_id": "f:1", "finding_version": "1", "document_id": "doc:1",
		"claim_id": "c:1", "status": "verified", "severity": "info", "summary": "ok",
	}); err != nil {
		t.Fatalf("EncodeFinding: %v", err)
	}
	if _, err := EncodeEvidencePacket(map[string]any{
		"packet_id": "p:1", "packet_version": "1", "finding_id": "f:1",
	}); err != nil {
		t.Fatalf("EncodeEvidencePacket: %v", err)
	}
	if SourceStableID(src) == "" || DocumentStableID(doc) == "" || SectionStableID(sec) == "" ||
		LinkStableID(lnk) == "" || EntityMentionStableID(mention) == "" ||
		ClaimCandidateStableID(claim) == "" || FindingStableID("f:1", "1") == "" || EvidencePacketStableID("p:1", "1") == "" {
		t.Fatal("stable ID helper returned empty string")
	}
}
