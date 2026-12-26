// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/urlredact"
)

const defaultSchemaVersion = "1.0.0"

// ConvertFact maps one internal Git collector facts.Envelope onto the public
// collector.Fact wire shape for collector-sdk/v1alpha4 streaming.
//
// Invariants enforced:
//   - Kind, StableKey, Payload, Tombstone, and ObservedAt preserve exact
//     Git collector semantics.
//   - SchemaVersion defaults to "1.0.0" when an internal envelope leaves it
//     empty (legacy core graph/content facts).
//   - SourceRef binds strictly to claim.SourceSystem, claim.Scope.ID, and
//     claim.GenerationID, and normalizes host-local file paths to a share-safe
//     repository URI with zero credentials so collector.NewStreamValidator
//     accepts every emitted frame.
func ConvertFact(
	env facts.Envelope,
	claim collector.Claim,
	repo repositoryidentity.Metadata,
	repoPath string,
	fallbackObservedAt time.Time,
) collector.Fact {
	schemaVersion := strings.TrimSpace(env.SchemaVersion)
	if schemaVersion == "" {
		schemaVersion = defaultSchemaVersion
	}
	confidence := collector.SourceConfidence(strings.TrimSpace(env.SourceConfidence))
	switch confidence {
	case collector.SourceConfidenceObserved,
		collector.SourceConfidenceReported,
		collector.SourceConfidenceInferred,
		collector.SourceConfidenceDerived:
	default:
		confidence = collector.SourceConfidenceObserved
	}
	observedAt := env.ObservedAt
	if observedAt.IsZero() {
		observedAt = fallbackObservedAt
	}
	recordID := strings.TrimSpace(env.SourceRef.SourceRecordID)
	if recordID == "" {
		recordID = env.StableFactKey
	}
	payload := env.Payload
	if len(payload) == 0 {
		payload = map[string]any{"repo_id": repo.ID}
	}
	payload, redactions := sanitizeShareSafePayload(payload)

	return collector.Fact{
		Kind:             env.FactKind,
		SchemaVersion:    schemaVersion,
		StableKey:        env.StableFactKey,
		SourceConfidence: confidence,
		ObservedAt:       observedAt.UTC(),
		Tombstone:        env.IsTombstone,
		SourceRef: collector.SourceRef{
			SourceSystem: claim.SourceSystem,
			ScopeID:      claim.Scope.ID,
			GenerationID: claim.GenerationID,
			FactKey:      env.StableFactKey,
			URI:          shareSafeSourceURI(env.SourceRef.SourceURI, repo, repoPath),
			RecordID:     recordID,
		},
		Payload:    payload,
		Redactions: redactions,
	}
}

// sanitizeShareSafePayload recursively removes any object key rejected by
// collector.IsSensitiveKeyName and records each removal in Redactions so every
// streamed fact passes collector.NewStreamValidator without silently dropping
// metadata. It copies only branches that contain a redacted key.
func sanitizeShareSafePayload(payload map[string]any) (map[string]any, []collector.Redaction) {
	var redactions []collector.Redaction
	cleaned, changed := sanitizeValue("", payload, &redactions)
	if !changed {
		return payload, nil
	}
	if m, ok := cleaned.(map[string]any); ok {
		return m, redactions
	}
	return payload, redactions
}

func sanitizeValue(prefix string, value any, redactions *[]collector.Redaction) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		var out map[string]any
		for k, v := range typed {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			if collector.IsSensitiveKeyName(k) {
				if out == nil {
					out = cloneMapExcept(typed, k)
				} else {
					delete(out, k)
				}
				*redactions = append(*redactions, collector.Redaction{
					Field:  path,
					Reason: "sensitive_key_policy",
				})
				continue
			}
			child, changed := sanitizeValue(path, v, redactions)
			if changed {
				if out == nil {
					out = cloneMapAll(typed)
				}
				out[k] = child
			}
		}
		if out != nil {
			return out, true
		}
		return typed, false
	case map[string]string:
		var out map[string]string
		for k := range typed {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			if collector.IsSensitiveKeyName(k) {
				if out == nil {
					out = make(map[string]string, len(typed)-1)
					for k2, v2 := range typed {
						if k2 != k {
							out[k2] = v2
						}
					}
				} else {
					delete(out, k)
				}
				*redactions = append(*redactions, collector.Redaction{
					Field:  path,
					Reason: "sensitive_key_policy",
				})
			}
		}
		if out != nil {
			return out, true
		}
		return typed, false
	case []any:
		var out []any
		for i, elem := range typed {
			child, changed := sanitizeValue(prefix, elem, redactions)
			if changed {
				if out == nil {
					out = make([]any, len(typed))
					copy(out, typed)
				}
				out[i] = child
			}
		}
		if out != nil {
			return out, true
		}
		return typed, false
	case []map[string]any:
		var out []map[string]any
		for i, elem := range typed {
			child, changed := sanitizeValue(prefix, elem, redactions)
			if changed {
				if out == nil {
					out = make([]map[string]any, len(typed))
					copy(out, typed)
				}
				if m, ok := child.(map[string]any); ok {
					out[i] = m
				}
			}
		}
		if out != nil {
			return out, true
		}
		return typed, false
	default:
		return value, false
	}
}

func cloneMapAll(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneMapExcept(src map[string]any, skip string) map[string]any {
	dst := make(map[string]any, len(src)-1)
	for k, v := range src {
		if k != skip {
			dst[k] = v
		}
	}
	return dst
}

// shareSafeSourceURI converts a fact's raw source URI into a share-safe URI
// acceptable to collector.Validator: never starting with "/" or "file:", never
// carrying userinfo credentials, and preserving repository-relative provenance.
func shareSafeSourceURI(rawURI string, repo repositoryidentity.Metadata, repoPath string) string {
	trimmed := strings.TrimSpace(rawURI)
	base := repoBaseURI(repo)

	if trimmed == "" {
		return base
	}
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(lower, "file:") && strings.Contains(trimmed, "://") {
		if !urlredact.CarriesUserinfo(trimmed) {
			return trimmed
		}
		if parsed, _, err := urlredact.Authority(trimmed); err == nil && parsed != nil {
			parsed.User = nil
			parsed.RawQuery = urlredact.Query(parsed.RawQuery, "REDACTED")
			return parsed.String()
		}
		return base
	}

	// Host-local absolute path or relative path -> anchor under repo base URI.
	rel := trimmed
	if strings.HasPrefix(lower, "file://") {
		rel = strings.TrimPrefix(trimmed, "file://")
	} else if strings.HasPrefix(lower, "file:") {
		rel = strings.TrimPrefix(trimmed, "file:")
	}
	if filepath.IsAbs(rel) && strings.TrimSpace(repoPath) != "" {
		if relPath := model.RepositoryRelativePath(repoPath, rel); relPath != "" && relPath != "." {
			return base + "/" + strings.TrimLeft(relPath, "/")
		}
		return base
	}
	clean := filepath.ToSlash(filepath.Clean(rel))
	if clean == "." || clean == "" || strings.HasPrefix(clean, "../") || clean == ".." {
		return base
	}
	return base + "/" + strings.TrimLeft(clean, "/")
}

func repoBaseURI(repo repositoryidentity.Metadata) string {
	remote := strings.TrimSpace(repo.RemoteURL)
	lower := strings.ToLower(remote)
	if remote != "" &&
		!strings.HasPrefix(remote, "/") &&
		!strings.HasPrefix(lower, "file:") &&
		strings.Contains(remote, "://") &&
		!urlredact.CarriesUserinfo(remote) {
		return strings.TrimRight(remote, "/")
	}
	id := strings.TrimSpace(repo.ID)
	if id == "" {
		id = "repository"
	}
	// Replace ":" so "git://repository-r_..." is always a valid RFC 3986 host.
	safeHost := strings.ReplaceAll(id, ":", "-")
	return "git://" + safeHost
}
