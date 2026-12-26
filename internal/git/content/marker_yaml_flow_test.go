// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gitcontent

import (
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-parser"
)

// flowSeedToken is a value the detector does not flag, so a body that keeps it
// leaked it through the YAML structure, not through a detector line.
const flowSeedToken = "Zq19FlowSeedAAAAAAAA"

// flowHostileSeeds are hostile .yarnrc.yml-shaped bodies where a listed key's
// value starts or continues on a line the redactor's more-indented continuation
// does not cover: the independent #8833 review (P1) found them stored verbatim
// with outcome clean. Parser coverage differs by shape. The "..."-prefixed
// fallback bodies decode the token under a listed key only in js-yaml 4.1.1;
// yaml.v3 and PyYAML 6.0.3 reject the bare document after "...". The
// "%YAML 1.2"-prefixed fallback bodies decode it in js-yaml 4.1.1 and PyYAML
// 6.0.3; yaml.v3 rejects the 1.2+ version (found incompatible YAML document).
// The BOM-prefixed, tab-indented, and unspaced ("%YAML1.2") directive
// variants decode it in js-yaml 4.1.1 only (PyYAML reads the BOM-prefixed
// one too); yaml.v3 rejects each, so only the lexical fallback covers them.
// The CR-prefixed ("%YAML 1.2" after "\r") seed covers the CR member of the
// break-prefixed class; the NEL-, LS-, and PS-split seeds and the late NEL-,
// LS-, and PS-separated seeds below cover those members: a "\n"-only split
// misses each while a downstream parser still decodes the token and yaml.v3
// rejects each, so the same fallback covers them (CR-prefixed reads as a
// directive line in both
// downstream parsers; leading NEL/LS/PS leaves js-yaml with a scalar first
// document, directive not consumed, that still decodes the token, while
// PyYAML reads each as a directive; late shapes read in PyYAML while js-yaml
// rejects them). The leading NEL-, LS-, and PS-prefixed shapes and the late
// CR-separated shape live only in
// TestRedactMarkerVersionDirectiveVariantQuotedContinuationFailsClosed, not in
// this table: they exercise the same arms through the variant regression. The
// split-directive seeds ("%" joined to its name across NEL, LS, or PS on the
// same "\n"-line) are the narrower hole js-yaml reads while yaml.v3 rejects:
// only the separator-aware arm of the gate covers them. The residual
// split-neighbor seeds (a space or tab between the break and the name, a
// trailing break with no name on the line, and multi-break runs) cover the
// widened lone-"%" arm: js-yaml 4.1.1 decodes each while yaml.v3 and PyYAML
// 6.0.3 reject each.
// The letter-suffixed ("%YAMLx", "%YAMLé", "%YAMLL") and reserved ("%FOO",
// "%YAM", "%ABC", "%x", "%%YAML") directive variants decode it in js-yaml
// 4.1.1 (PyYAML reads a subset) while yaml.v3 rejects each, so the same
// fallback covers them through the any-directive arm.
// The anchor-with-quoted-value-on-the-next-line bodies decode it in all
// three; yaml.v3 reports the scalar at the anchor, so only the forward
// placement covers a "#" tail. The anchor-on-the-value and tag-on-the-value
// bodies decode in yaml.v3 and PyYAML but error in js-yaml. The
// tab-after-dash bodies likewise decode only in js-yaml, and the
// tab-indented flow value errors only in PyYAML. The
// comment-looking line in a quoted key errors in all three (a multi-line
// quoted simple key): it is an invalid-in-all-parsers fail-closed shape, not a
// decoded-token shape. {T} is replaced with flowSeedToken.
var flowHostileSeeds = map[string]string{
	"flow map value on the next line":                            "{\nnpmAuthToken:\n{T}\n}\n",
	"flow map plain scalar second half":                          "{\nnpmAuthToken: abcd\n{T}\n}\n",
	"scope flow map, value less indented":                        "npmScopes:\n  acme: {npmAuthToken:\n {T}}\n",
	"scope flow map opened above the key":                        "npmScopes: {acme: {\nnpmAuthToken:\n{T}}}\n",
	"pretty-printed JSON":                                        "{\n  \"npmAuthToken\":\n  \"{T}\"\n}\n",
	"flow map in a block mapping":                                "npmScopes:\n  acme:\n    {npmAuthIdent:\n    {T}}\n",
	"compact JSON, value on the next line":                       "{\"npmScopes\": {\"acme\": {\"npmAuthToken\":\n\"{T}\"}}}\n",
	"flow map in a sequence":                                     "- {npmAuthToken:\n{T}}\n",
	"flow sequence of maps":                                      "[{npmAuthToken:\n{T}}]\n",
	"explicit document start":                                    "---\n{\nnpmAuthToken:\n{T}\n}\n",
	"second document":                                            "a: 1\n---\n{npmAuthToken:\n{T}}\n",
	"anchor on the key's value":                                  "{\nnpmAuthToken: &a\n{T}\n}\n",
	"anchor then a plain scalar":                                 "{npmAuthToken: &a abcd\n{T}}\n",
	"tag on the key's value":                                     "{\nnpmAuthToken: !!str\n{T}\n}\n",
	"value tail shares a line with the next key":                 "{\nnpmAuthToken: abcd\n{T}, other: 1\n}\n",
	"flow sequence value, tail with a sibling":                   "{npmAuthToken: [a,\n{T}], other: 1}\n",
	"tail before a URL key the redactor touched":                 "{npmAuthToken: abcd\n{T}, httpsProxy: http://user:pw@h/, z: 1}\n",
	"tail before a detector match":                               "{npmAuthToken: abcd\n{T}, note: " + "AKIA" + "ABCDEFGHIJKLMNOP" + ", z: 1}\n",
	"marker text beside a live tail":                             "{npmAuthToken: abcd\n{T} REDACTED_api_token, b: 1}\n",
	"marker text glued to a live value":                          "{\nnpmAuthToken:\n{T}-REDACTED_api_token\n}\n",
	"marker text before a live value":                            "{\nnpmAuthToken:\nREDACTED_api_token {T}\n}\n",
	"value nested deeper than 64 levels":                         "{npmAuthToken: " + strings.Repeat("[", 70) + "\n{T}" + strings.Repeat("]", 70) + "}\n",
	"comment-looking line in a double-quoted scalar":             "{npmAuthToken: [\"abcd\n#{T}\"]}\n",
	"comment-looking line in a single-quoted scalar":             "{npmAuthToken: ['abcd\n#{T}']}\n",
	"comment-looking line in a quoted flow map value":            "{npmAuthToken: {a: \"abcd\n#{T}\"}}\n",
	"tab then # in a quoted scalar":                              "{npmAuthToken: [\"abcd\n\t#{T}\"]}\n",
	"comment-looking line in a quoted key":                       "{npmAuthToken: {\"abcd\n#{T}\": 1}}\n",
	"comment-looking line after a tag":                           "{npmAuthToken: [!!str \"abcd\n#{T}\"]}\n",
	"hash line in a block scalar in a sequence":                  "npmAuthToken:\n  - |\n    #{T}\n",
	"comma-led line in an unparsable body":                       "...\n{npmAuthToken: [a\n, {T}]}\n",
	"closers then text in an unparsable body":                    "...\n{npmAuthToken: [[a,\n],{T}\n]}\n",
	"entry-like line in an unparsable body":                      "...\n{npmAuthToken: {\na: {T}\n}}\n",
	"quoted comment-like line in an unparsable body":             "...\n{npmAuthToken: [\"abcd\n#{T}\"]}\n",
	"plain quote earlier, then a quoted scalar (fallback)":       "...\n{npmAuthToken: [a\"b, \"abcd\n#{T}\"]}\n",
	"mid-scalar colon quote, then a quoted scalar (fallback)":    "...\n{npmAuthToken: [ab:\"x\", \"abcd\n#{T}\"]}\n",
	"mid-scalar colon quote, parsed twin":                        "{npmAuthToken: [ab:\"x\", \"abcd\n#{T}\"]}\n",
	"mid-scalar colon single quote, then a quoted scalar":        "...\n{npmAuthToken: [ab:'x', 'abcd\n#{T}']}\n",
	"apostrophe earlier, then a quoted scalar (fallback)":        "...\n{npmAuthToken: [it's, 'abcd\n#{T}']}\n",
	"closed quote, plain quote, then a quoted scalar (fallback)": "...\n{npmAuthToken: [\"x\", b\"c, \"abcd\n#{T}\"]}\n",
	"plain quote earlier, parsed twin":                           "{npmAuthToken: [a\"b, \"abcd\n#{T}\"]}\n",
	"apostrophe earlier, parsed twin":                            "{npmAuthToken: [it's, 'abcd\n#{T}']}\n",
	"quoted scalar after a tag (fallback)":                       "...\n{npmAuthToken: [it's, !!str \"abcd\n#{T}\"]}\n",
	"tagged quoted scalar in a flow sequence (fallback)":         "...\n{npmAuthToken: [!!str \"abcd\n#{T}\"]}\n",
	"anchored quoted scalar after a comma (fallback)":            "...\n{npmAuthToken: [a, &x 'abcd\n#{T}']}\n",
	"bracket opened on its own line (fallback)":                  "...\n{npmAuthToken:\n[\n{T}]}\n",
	"brace opened on its own line (fallback)":                    "...\n{npmAuthToken:\n{\na: {T}}}\n",
	"mapping value opened with an entry on its line (fallback)":  "...\n{npmAuthToken:\n{a: {T}}}\n",
	"CRLF":                                                                   "{\r\nnpmAuthToken:\r\n{T}\r\n}\r\n",
	"CRLF plain scalar second half":                                          "{\r\nnpmAuthToken: abcd\r\n{T}\r\n}\r\n",
	"comment between the key and the value":                                  "{\nnpmAuthToken: # c\n{T}\n}\n",
	"blank lines between the key and the value":                              "{\nnpmAuthToken:\n\n\n{T}\n}\n",
	"value is a flow sequence":                                               "{\nnpmAuthToken: [\n{T}\n]\n}\n",
	"value is a flow map":                                                    "{\nnpmAuthToken: {\na: {T}\n}\n}\n",
	"value is a flow map at the key's line":                                  "npmAuthToken: {\na: {T}\n}\n",
	"value is a flow sequence at the key's line":                             "npmAuthToken: [\n{T}\n]\n",
	"URL key, value on the next line":                                        "{\nnpmRegistryServer:\nhttps://user:{T}@registry.example.com/\n}\n",
	"URL key, plain scalar second half":                                      "{\nhttpsProxy: http://registry.example.com\nuser:{T}@proxy.example.com\n}\n",
	"comment line closes a block continuation":                               "npmAuthToken:\n# c\n  {T}\n",
	"comment and blank lines before the value":                               "npmScopes:\n  acme:\n    npmAuthToken:\n# c\n\n      {T}\n",
	"tab after the sequence dash":                                            "npmAuthToken:\n-\t{T}\n",
	"tab after the dash, nested":                                             "npmScopes:\n  acme:\n    npmAuthToken:\n    -\t{T}\n",
	"tab-indented flow value":                                                "{\n\t\tnpmAuthToken:\n\t{T}\n}\n",
	"double quoted, closes on a later line":                                  "{\nnpmAuthToken: \"abcd\n{T}\"\n}\n",
	"single quoted, closes on a later line":                                  "{\nnpmAuthToken: 'abcd\n{T}'\n}\n",
	"document-end-prefixed double-quoted continuation, closed low":           "...\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"document-end-prefixed single-quoted continuation, closed low":           "...\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"version-directive-prefixed double-quoted continuation, closed low":      "%YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"version-directive-prefixed single-quoted continuation, closed low":      "%YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"BOM-prefixed directive double-quoted continuation, closed low":          "\uFEFF%YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"BOM-prefixed directive single-quoted continuation, closed low":          "\uFEFF%YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"tab-indented directive double-quoted continuation, closed low":          "\t%YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"tab-indented directive single-quoted continuation, closed low":          "\t%YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"unspaced directive double-quoted continuation, closed low":              "%YAML1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"unspaced directive single-quoted continuation, closed low":              "%YAML1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"CR-prefixed directive double-quoted continuation, closed low":           "\r%YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"CR-prefixed directive single-quoted continuation, closed low":           "\r%YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"NEL-split directive double-quoted continuation, closed low":             "%\u0085YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"NEL-split directive single-quoted continuation, closed low":             "%\u0085YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"LS-split directive double-quoted continuation, closed low":              "%\u2028YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"LS-split directive single-quoted continuation, closed low":              "%\u2028YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"PS-split directive double-quoted continuation, closed low":              "%\u2029YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"PS-split directive single-quoted continuation, closed low":              "%\u2029YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"NEL-split-space directive double-quoted continuation, closed low":       "%\u0085 YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"NEL-split-space directive single-quoted continuation, closed low":       "%\u0085 YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"NEL-split-tab directive double-quoted continuation, closed low":         "%\u0085\tYAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"NEL-split-tab directive single-quoted continuation, closed low":         "%\u0085\tYAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"LS-split-space directive double-quoted continuation, closed low":        "%\u2028 YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"LS-split-space directive single-quoted continuation, closed low":        "%\u2028 YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"LS-split-tab directive double-quoted continuation, closed low":          "%\u2028\tYAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"LS-split-tab directive single-quoted continuation, closed low":          "%\u2028\tYAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"PS-split-space directive double-quoted continuation, closed low":        "%\u2029 YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"PS-split-space directive single-quoted continuation, closed low":        "%\u2029 YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"PS-split-tab directive double-quoted continuation, closed low":          "%\u2029\tYAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"PS-split-tab directive single-quoted continuation, closed low":          "%\u2029\tYAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"NEL-trailing directive double-quoted continuation, closed low":          "%\u0085\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"NEL-trailing directive single-quoted continuation, closed low":          "%\u0085\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"LS-trailing directive double-quoted continuation, closed low":           "%\u2028\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"LS-trailing directive single-quoted continuation, closed low":           "%\u2028\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"PS-trailing directive double-quoted continuation, closed low":           "%\u2029\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"PS-trailing directive single-quoted continuation, closed low":           "%\u2029\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"NEL-NEL-split directive double-quoted continuation, closed low":         "%\u0085\u0085YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"NEL-NEL-split directive single-quoted continuation, closed low":         "%\u0085\u0085YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"NEL-LS-split directive double-quoted continuation, closed low":          "%\u0085\u2028YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"NEL-LS-split directive single-quoted continuation, closed low":          "%\u0085\u2028YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"late NEL directive double-quoted continuation, closed low":              "a: b\n\u0085%YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"late NEL directive single-quoted continuation, closed low":              "a: b\n\u0085%YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"late LS directive double-quoted continuation, closed low":               "a: b\n\u2028%YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"late LS directive single-quoted continuation, closed low":               "a: b\n\u2028%YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"late PS directive double-quoted continuation, closed low":               "a: b\n\u2029%YAML 1.2\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"late PS directive single-quoted continuation, closed low":               "a: b\n\u2029%YAML 1.2\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"letter-suffixed directive double-quoted continuation, closed low":       "%YAMLx\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"letter-suffixed directive single-quoted continuation, closed low":       "%YAMLx\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"reserved directive double-quoted continuation, closed low":              "%FOO\n---\nnpmAuthToken:\n  \"abcd\n{T}\"\n",
	"reserved directive single-quoted continuation, closed low":              "%FOO\n---\nnpmAuthToken:\n  'abcd\n{T}'\n",
	"JSON key, quoted value folded":                                          "{\n  \"npmAuthToken\": \"ab\n{T}\"\n}\n",
	"quoted scalar opened on the next line, closed at the key indent":        "npmAuthToken:\n  \"abcd\n{T}\"\n",
	"single-quoted scalar opened on the next line, closed at the key indent": "npmAuthToken:\n  'abcd\n{T}'\n",
	"nested quoted scalar opened on the next line, closed low":               "npmScopes:\n  acme:\n    npmAuthToken:\n      \"abcd\n{T}\"\n",
	"URL key quoted scalar opened on the next line, closed low":              "npmRegistryServer:\n  \"https://user:abcd\n{T}@registry.example.com/\"\n",
	"anchor with double-quoted value on the next line, hash tail":            "npmAuthToken: &a\n  \"abcd\n#{T}\"\n",
	"anchor with single-quoted value on the next line, hash tail":            "npmAuthToken: &a\n  'abcd\n#{T}'\n",
}

func flowSeedBody(template string) string {
	return strings.ReplaceAll(template, "{T}", flowSeedToken)
}

// TestRedactMarkerFlowValueOffTheKeyLineNeverLeaks pins the #8833 P1: a valid
// .yarnrc.yml whose listed key's value sits on a later line that the redactor's
// continuation does not cover must not be stored with the value in it. Each
// body either fails closed (errYAMLIndirection, a metadata row) or comes back
// without the token. None may be a verbatim clean result.
func TestRedactMarkerFlowValueOffTheKeyLineNeverLeaks(t *testing.T) {
	t.Parallel()

	registry := parser.DefaultRegistry()
	store := registry.ContentStoreForPath(".yarnrc.yml")
	if store.Policy != parser.ContentStoreRedact {
		t.Fatalf(".yarnrc.yml binds %q, want redact", store.Policy)
	}
	for name, template := range flowHostileSeeds {
		body := flowSeedBody(template)
		result := ApplyContentStore(store, body)
		if strings.Contains(result.Body, flowSeedToken) {
			t.Errorf("%s: the token was stored (outcome %s):\n%s", name, result.Outcome, result.Body)
		}
		if result.Outcome != StoreOutcomeRedactorFailed && result.Outcome != StoreOutcomeRedacted {
			t.Errorf("%s: outcome = %s, want redactor_failed or redacted", name, result.Outcome)
		}
		if result.Outcome == StoreOutcomeRedactorFailed && result.Body != "" {
			t.Errorf("%s: a failed result carries a body: %q", name, result.Body)
		}
	}
}

// TestRedactMarkerFlowShapesFailClosed pins the exact answer for the shapes the
// review named: the redactor cannot reach the value, so the body becomes a
// metadata row with reason yaml_indirection.
func TestRedactMarkerFlowShapesFailClosed(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"flow map value on the next line",
		"flow map plain scalar second half",
		"scope flow map, value less indented",
		"scope flow map opened above the key",
		"pretty-printed JSON",
		"flow map in a block mapping",
		"compact JSON, value on the next line",
		"flow sequence of maps",
		"explicit document start",
		"second document",
		"CRLF",
		"value is a flow sequence",
		"value is a flow map",
		"quoted scalar opened on the next line, closed at the key indent",
		"single-quoted scalar opened on the next line, closed at the key indent",
		"document-end-prefixed double-quoted continuation, closed low",
		"document-end-prefixed single-quoted continuation, closed low",
		"version-directive-prefixed double-quoted continuation, closed low",
		"version-directive-prefixed single-quoted continuation, closed low",
		"BOM-prefixed directive double-quoted continuation, closed low",
		"BOM-prefixed directive single-quoted continuation, closed low",
		"tab-indented directive double-quoted continuation, closed low",
		"tab-indented directive single-quoted continuation, closed low",
		"unspaced directive double-quoted continuation, closed low",
		"unspaced directive single-quoted continuation, closed low",
		"CR-prefixed directive double-quoted continuation, closed low",
		"CR-prefixed directive single-quoted continuation, closed low",
		"NEL-split directive double-quoted continuation, closed low",
		"NEL-split directive single-quoted continuation, closed low",
		"LS-split directive double-quoted continuation, closed low",
		"LS-split directive single-quoted continuation, closed low",
		"PS-split directive double-quoted continuation, closed low",
		"PS-split directive single-quoted continuation, closed low",
		"NEL-split-space directive double-quoted continuation, closed low",
		"NEL-split-space directive single-quoted continuation, closed low",
		"NEL-split-tab directive double-quoted continuation, closed low",
		"NEL-split-tab directive single-quoted continuation, closed low",
		"LS-split-space directive double-quoted continuation, closed low",
		"LS-split-space directive single-quoted continuation, closed low",
		"LS-split-tab directive double-quoted continuation, closed low",
		"LS-split-tab directive single-quoted continuation, closed low",
		"PS-split-space directive double-quoted continuation, closed low",
		"PS-split-space directive single-quoted continuation, closed low",
		"PS-split-tab directive double-quoted continuation, closed low",
		"PS-split-tab directive single-quoted continuation, closed low",
		"NEL-trailing directive double-quoted continuation, closed low",
		"NEL-trailing directive single-quoted continuation, closed low",
		"LS-trailing directive double-quoted continuation, closed low",
		"LS-trailing directive single-quoted continuation, closed low",
		"PS-trailing directive double-quoted continuation, closed low",
		"PS-trailing directive single-quoted continuation, closed low",
		"NEL-NEL-split directive double-quoted continuation, closed low",
		"NEL-NEL-split directive single-quoted continuation, closed low",
		"NEL-LS-split directive double-quoted continuation, closed low",
		"NEL-LS-split directive single-quoted continuation, closed low",
		"late NEL directive double-quoted continuation, closed low",
		"late NEL directive single-quoted continuation, closed low",
		"late LS directive double-quoted continuation, closed low",
		"late LS directive single-quoted continuation, closed low",
		"late PS directive double-quoted continuation, closed low",
		"late PS directive single-quoted continuation, closed low",
		"letter-suffixed directive double-quoted continuation, closed low",
		"letter-suffixed directive single-quoted continuation, closed low",
		"reserved directive double-quoted continuation, closed low",
		"reserved directive single-quoted continuation, closed low",
		"nested quoted scalar opened on the next line, closed low",
		"URL key quoted scalar opened on the next line, closed low",
		"anchor with double-quoted value on the next line, hash tail",
		"anchor with single-quoted value on the next line, hash tail",
	} {
		body := flowSeedBody(flowHostileSeeds[name])
		_, _, err := redactMarkerWithURLKeys(body, yarnrcCredentialKeys, []string{"npmRegistryServer", "httpsProxy"})
		if !errors.Is(err, errYAMLIndirection) {
			t.Errorf("%s: err = %v, want errYAMLIndirection", name, err)
		}
		if got := failureReason(err); got != FailureYAMLIndirection {
			t.Errorf("%s: failure reason = %q, want %q", name, got, FailureYAMLIndirection)
		}
	}
}
