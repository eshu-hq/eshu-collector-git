// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package collectorgit_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/conformance"
)

// Local producer-fixture canonicalization, determinism, and share-safety
// verifier matching the upcoming eshu-sdk/collector/conformance
// VerifyProducerFixture contract byte-for-byte. Once that helper ships in a GA
// eshu-sdk/collector release (so TestGAEshuPins stays green), this helper swaps
// 1:1 to conformance.VerifyProducerFixture with zero fixture drift.

const (
	canonicalObservedAt             = "2000-01-01T00:00:00Z"
	canonicalGenerationIDPrefix     = "canonical-generation"
	canonicalDerivedHashLen         = 16
	canonicalIndent                 = "  "
	canonicalPayloadKey             = "payload"
	producerFixturePinSchemaVersion = "eshu.collector.producer_fixture_pin.v1"
)

type producerFixtureArtifact struct {
	CanonicalJSON []byte
	SHA256        string
	FactCount     int
	FactKinds     []string
}

type producerFixturePin struct {
	SchemaVersion string   `json:"schema_version"`
	FixturePath   string   `json:"fixture_path,omitempty"`
	SHA256        string   `json:"sha256"`
	FactCount     int      `json:"fact_count"`
	FactKinds     []string `json:"fact_kinds"`
}

func (a producerFixtureArtifact) pin(fixturePath string) producerFixturePin {
	kinds := make([]string, len(a.FactKinds))
	copy(kinds, a.FactKinds)
	return producerFixturePin{
		SchemaVersion: producerFixturePinSchemaVersion,
		FixturePath:   strings.TrimSpace(fixturePath),
		SHA256:        a.SHA256,
		FactCount:     a.FactCount,
		FactKinds:     kinds,
	}
}

type verifyProducerFixtureOptions struct {
	PayloadSchemas          map[string]json.RawMessage
	AllowUnschematizedKinds []string
	Contract                *collector.Contract
	HostRewrites            map[string]string
	EnforcePlaceholderHosts bool
	Collect                 func() (collector.Result, error)
	CommittedJSON           []byte
	CommittedSHA256         string
}

func verifyProducerFixture(opts verifyProducerFixtureOptions) (producerFixtureArtifact, error) {
	if opts.Collect == nil {
		return producerFixtureArtifact{}, errors.New("verify producer fixture: Collect is required")
	}
	firstResult, err := opts.Collect()
	if err != nil {
		return producerFixtureArtifact{}, fmt.Errorf("verify producer fixture: collect run 1: %w", err)
	}
	firstArtifact, err := recordProducerFixture(firstResult, opts)
	if err != nil {
		return producerFixtureArtifact{}, fmt.Errorf("verify producer fixture: run 1: %w", err)
	}

	secondResult, err := opts.Collect()
	if err != nil {
		return producerFixtureArtifact{}, fmt.Errorf("verify producer fixture: collect run 2: %w", err)
	}
	secondArtifact, err := recordProducerFixture(secondResult, opts)
	if err != nil {
		return producerFixtureArtifact{}, fmt.Errorf("verify producer fixture: run 2: %w", err)
	}
	if !bytes.Equal(firstArtifact.CanonicalJSON, secondArtifact.CanonicalJSON) {
		return producerFixtureArtifact{}, fmt.Errorf(
			"verify producer fixture: non-deterministic output across repeated Collect runs (%s)",
			firstLineDiff(firstArtifact.CanonicalJSON, secondArtifact.CanonicalJSON),
		)
	}
	if opts.CommittedJSON != nil && !bytes.Equal(firstArtifact.CanonicalJSON, opts.CommittedJSON) {
		return producerFixtureArtifact{}, fmt.Errorf(
			"verify producer fixture: recorded fixture differs from committed JSON (%s)",
			firstLineDiff(opts.CommittedJSON, firstArtifact.CanonicalJSON),
		)
	}
	if wantSHA := strings.TrimSpace(opts.CommittedSHA256); wantSHA != "" && firstArtifact.SHA256 != wantSHA {
		return producerFixtureArtifact{}, fmt.Errorf(
			"verify producer fixture: sha256 mismatch: got %s, want %s",
			firstArtifact.SHA256,
			wantSHA,
		)
	}
	return firstArtifact, nil
}

func recordProducerFixture(result collector.Result, opts verifyProducerFixtureOptions) (producerFixtureArtifact, error) {
	if len(result.Facts) == 0 {
		return producerFixtureArtifact{}, errors.New("producer fixture must emit at least one fact")
	}
	if opts.Contract != nil {
		if _, err := collector.NewValidator(*opts.Contract).ValidateResult(result); err != nil {
			return producerFixtureArtifact{}, fmt.Errorf("producer fixture contract validation failed: %w", err)
		}
	}
	if opts.PayloadSchemas != nil {
		if err := requireSchematizedFactKinds(result, opts.PayloadSchemas, opts.AllowUnschematizedKinds); err != nil {
			return producerFixtureArtifact{}, err
		}
		if err := conformance.ValidatePayloadSchemas(opts.PayloadSchemas, result); err != nil {
			return producerFixtureArtifact{}, fmt.Errorf("producer fixture payload schema validation failed: %w", err)
		}
	}
	decoded, canonicalJSON, err := canonicalizeProducerResult(result, opts.HostRewrites)
	if err != nil {
		return producerFixtureArtifact{}, err
	}
	if err := validateProducerFixtureShareSafety(decoded, opts.EnforcePlaceholderHosts); err != nil {
		return producerFixtureArtifact{}, err
	}
	sum := sha256.Sum256(canonicalJSON)
	return producerFixtureArtifact{
		CanonicalJSON: canonicalJSON,
		SHA256:        hex.EncodeToString(sum[:]),
		FactCount:     len(result.Facts),
		FactKinds:     sortedUniqueFactKinds(result.Facts),
	}, nil
}

func requireSchematizedFactKinds(result collector.Result, schemas map[string]json.RawMessage, allowUnschematized []string) error {
	allowed := make(map[string]struct{}, len(allowUnschematized))
	for _, kind := range allowUnschematized {
		if trimmed := strings.TrimSpace(kind); trimmed != "" {
			allowed[trimmed] = struct{}{}
		}
	}
	for _, fact := range result.Facts {
		if _, ok := schemas[fact.Kind]; ok {
			continue
		}
		if _, ok := allowed[fact.Kind]; ok {
			continue
		}
		return fmt.Errorf(
			"producer fixture emitted fact kind %q with no entry in PayloadSchemas and not listed in AllowUnschematizedKinds",
			fact.Kind,
		)
	}
	return nil
}

func sortedUniqueFactKinds(facts []collector.Fact) []string {
	seen := make(map[string]struct{}, len(facts))
	for _, fact := range facts {
		seen[fact.Kind] = struct{}{}
	}
	kinds := make([]string, 0, len(seen))
	for kind := range seen {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return kinds
}

func canonicalizeProducerResult(result collector.Result, hostRewrites map[string]string) (any, []byte, error) {
	replacer, err := buildHostReplacer(hostRewrites)
	if err != nil {
		return nil, nil, err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal producer fixture result: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, nil, fmt.Errorf("decode producer fixture JSON: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("decode producer fixture JSON: unexpected trailing content")
	}
	defaultScopeID := extractRootScopeID(decoded, replacer)
	transformed := transformCanonicalValue(decoded, defaultScopeID, replacer, false, false)
	encoded, err := marshalCanonicalIndent(transformed)
	if err != nil {
		return nil, nil, err
	}
	return transformed, append(encoded, '\n'), nil
}

func buildHostReplacer(rewrites map[string]string) (*strings.Replacer, error) {
	if len(rewrites) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(rewrites))
	for k := range rewrites {
		if k == "" {
			return nil, errors.New("producer fixture HostRewrites must not contain an empty key")
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	pairs := make([]string, 0, len(keys)*2)
	for _, k := range keys {
		pairs = append(pairs, k, rewrites[k])
	}
	return strings.NewReplacer(pairs...), nil
}

func extractRootScopeID(root any, replacer *strings.Replacer) string {
	doc, ok := root.(map[string]any)
	if !ok {
		return ""
	}
	claim, ok := doc["claim"].(map[string]any)
	if !ok {
		return ""
	}
	scope, ok := claim["scope"].(map[string]any)
	if !ok {
		return ""
	}
	id, _ := scope["id"].(string)
	if replacer != nil && id != "" {
		return replacer.Replace(id)
	}
	return id
}

func scopeIDForObject(obj map[string]any, defaultScopeID string, replacer *strings.Replacer) string {
	if id, ok := obj["scope_id"].(string); ok && id != "" {
		if replacer != nil {
			return replacer.Replace(id)
		}
		return id
	}
	if scope, ok := obj["scope"].(map[string]any); ok {
		if id, ok := scope["id"].(string); ok && id != "" {
			if replacer != nil {
				return replacer.Replace(id)
			}
			return id
		}
	}
	return defaultScopeID
}

func derivedGenerationID(scopeID string) string {
	if scopeID == "" {
		return canonicalGenerationIDPrefix
	}
	sum := sha256.Sum256([]byte(scopeID))
	return canonicalGenerationIDPrefix + "-" + hex.EncodeToString(sum[:])[:canonicalDerivedHashLen]
}

func transformCanonicalValue(value any, defaultScopeID string, replacer *strings.Replacer, inPayload, inGeneration bool) any {
	switch typed := value.(type) {
	case string:
		if replacer != nil {
			return replacer.Replace(typed)
		}
		return typed
	case map[string]any:
		out := make(map[string]any, len(typed))
		effectiveScopeID := defaultScopeID
		if !inPayload {
			effectiveScopeID = scopeIDForObject(typed, defaultScopeID, replacer)
		}
		for key, child := range typed {
			if !inPayload {
				switch {
				case key == "observed_at":
					out[key] = canonicalObservedAt
					continue
				case key == "generation_id":
					out[key] = derivedGenerationID(effectiveScopeID)
					continue
				case inGeneration && key == "id":
					out[key] = derivedGenerationID(effectiveScopeID)
					continue
				}
			}
			childInPayload := inPayload || key == canonicalPayloadKey
			childInGeneration := !childInPayload && key == "generation"
			transformed := transformCanonicalValue(child, defaultScopeID, replacer, childInPayload, childInGeneration)
			if !inPayload {
				if array, isArray := transformed.([]any); isArray {
					sortEnvelopeArray(key, array)
				}
			}
			out[key] = transformed
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = transformCanonicalValue(elem, defaultScopeID, replacer, inPayload, false)
		}
		return out
	default:
		return typed
	}
}

func sortEnvelopeArray(key string, array []any) {
	switch key {
	case "facts", "tombstones":
		sortArrayByFields(array, "kind", "stable_key")
	case "statuses":
		sortArrayByFields(array, "class", "failure_class")
	case "scopes":
		sortArrayByFields(array, "scope_id")
	}
}

func sortArrayByFields(array []any, fields ...string) {
	if len(array) < 2 {
		return
	}
	keys := make([][]string, len(array))
	for i, element := range array {
		row := make([]string, len(fields))
		if obj, ok := element.(map[string]any); ok {
			for f, field := range fields {
				row[f], _ = obj[field].(string)
			}
		}
		keys[i] = row
	}
	tiebreak := make([]string, len(array))
	tiebreakReady := make([]bool, len(array))
	tiebreakFor := func(i int) string {
		if !tiebreakReady[i] {
			if encoded, err := marshalCanonicalIndent(array[i]); err == nil {
				tiebreak[i] = string(encoded)
			}
			tiebreakReady[i] = true
		}
		return tiebreak[i]
	}
	order := make([]int, len(array))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		for f := range fields {
			if keys[ia][f] != keys[ib][f] {
				return keys[ia][f] < keys[ib][f]
			}
		}
		return tiebreakFor(ia) < tiebreakFor(ib)
	})
	sorted := make([]any, len(array))
	for i, j := range order {
		sorted[i] = array[j]
	}
	copy(array, sorted)
}

func marshalCanonicalIndent(value any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", canonicalIndent)
	if err := encoder.Encode(value); err != nil {
		return nil, fmt.Errorf("marshal canonical producer fixture: %w", err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func firstLineDiff(want, got []byte) string {
	wantLines := strings.Split(string(want), "\n")
	gotLines := strings.Split(string(got), "\n")
	for i := 0; i < len(wantLines) && i < len(gotLines); i++ {
		if wantLines[i] != gotLines[i] {
			return fmt.Sprintf("line %d:\n  want: %s\n  got:  %s", i+1, strings.TrimSpace(wantLines[i]), strings.TrimSpace(gotLines[i]))
		}
	}
	return fmt.Sprintf("lengths differ: want %d lines, got %d lines", len(wantLines), len(gotLines))
}
