// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gitcontent

import (
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-parser"
)

// TestRedactMarkerQuotedContinuationFailsClosed is the P0 regression: a quoted
// scalar opened on the line after a bare listed key and closed at an indent at
// or below the key's indent leaves its tail where the redactor's continuation
// does not reach, so the body must fail closed. It covers the flat,
// single-quoted, nested-key, and URL-userinfo variants, which all leaked the
// same way before the quote bytes joined the YAML-indirection trigger set.
func TestRedactMarkerQuotedContinuationFailsClosed(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"flat double-quoted": "npmAuthToken:\n  \"abc\ndef\"\n",
		"flat single-quoted": "npmAuthToken:\n  'abc\ndef'\n",
		"nested":             "npmScopes:\n  acme:\n    npmAuthToken:\n      \"abc\ndef\"\n",
		"url userinfo":       "npmRegistryServer:\n  \"https://user:abc\ndef@registry.example.com/\"\n",
	} {
		_, _, err := redactMarkerWithURLKeys(body, yarnrcCredentialKeys, []string{"npmRegistryServer", "httpsProxy"})
		if !errors.Is(err, errYAMLIndirection) {
			t.Errorf("%s: err = %v, want errYAMLIndirection", name, err)
		}
		if got := failureReason(err); got != FailureYAMLIndirection {
			t.Errorf("%s: failure reason = %q, want %q", name, got, FailureYAMLIndirection)
		}
	}
}

// TestRedactMarkerDocumentEndQuotedContinuationFailsClosed is the #8833 P1
// regression: a "..."-prefixed body whose quoted scalar opens on the line
// after a bare listed key and closes at the key's indent. yaml.v3 rejects the
// bare document after "...", so the parsed walk sees nothing and only the
// lexical fallback can cover it; js-yaml 4.1.1 (Yarn's parser) decodes the
// token under the listed key. Before the "..."-and-quotes arm joined the
// fallback trigger, both shapes were stored with the tail in the clear.
func TestRedactMarkerDocumentEndQuotedContinuationFailsClosed(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"document-end double-quoted": "...\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"document-end single-quoted": "...\nnpmAuthToken:\n  'abc\ndef'\n",
	} {
		_, _, err := redactMarkerWithURLKeys(body, yarnrcCredentialKeys, []string{"npmRegistryServer", "httpsProxy"})
		if !errors.Is(err, errYAMLIndirection) {
			t.Errorf("%s: err = %v, want errYAMLIndirection", name, err)
		}
		if got := failureReason(err); got != FailureYAMLIndirection {
			t.Errorf("%s: failure reason = %q, want %q", name, got, FailureYAMLIndirection)
		}
	}
}

// TestRedactMarkerVersionDirectiveQuotedContinuationFailsClosed is the #8833
// residual-P1 regression: a "%YAML 1.2"-prefixed body whose quoted scalar opens
// on the line after a bare listed key and closes at the key's indent. yaml.v3
// rejects the 1.2+ version (found incompatible YAML document), so the parsed
// walk sees nothing and only the lexical fallback can cover it; js-yaml 4.1.1
// and PyYAML 6.0.3 decode the token under the listed key. Before the directive
// arm joined the fallback trigger, both shapes were stored with the tail in
// the clear.
func TestRedactMarkerVersionDirectiveQuotedContinuationFailsClosed(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"version-directive double-quoted": "%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"version-directive single-quoted": "%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
	} {
		_, _, err := redactMarkerWithURLKeys(body, yarnrcCredentialKeys, []string{"npmRegistryServer", "httpsProxy"})
		if !errors.Is(err, errYAMLIndirection) {
			t.Errorf("%s: err = %v, want errYAMLIndirection", name, err)
		}
		if got := failureReason(err); got != FailureYAMLIndirection {
			t.Errorf("%s: failure reason = %q, want %q", name, got, FailureYAMLIndirection)
		}
	}
}

// TestRedactMarkerVersionDirectiveVariantQuotedContinuationFailsClosed is the
// #8833 follow-up regression: three "%YAML"-directive spellings outside the
// original column-zero matcher are rejected by yaml.v3 (the parsed walk is
// silent) yet read by js-yaml 4.1.1 — a BOM-prefixed directive (PyYAML 6.0.3
// reads it too), a tab-indented directive, and "%YAML1.2" with no space — so a
// quoted scalar opened after a bare listed key and closed at the key's indent
// stored its tail in the clear until the directive arm widened to them. The
// residual P1 adds eight "%"-directive spellings yaml.v3 rejects (unknown
// directive name / expected directive name) yet js-yaml 4.1.1 reads while
// PyYAML 6.0.3 reads a subset: a letter-suffixed "%YAML" ("%YAMLx", "%YAMLé",
// "%YAMLL"), a truncated or generic name ("%YAM", "%FOO", "%ABC", "%x"), and a
// doubled percent ("%%YAML"). The break-prefixed follow-up adds directives a
// "\n"-only split misses yet a downstream parser still decodes while yaml.v3
// rejects each: CR-, NEL-, LS-, and PS-prefixed ("%YAML 1.2" after "\r",
// U+0085, U+2028, U+2029) plus late break-separated directives
// ("a: b\n"+break+"%YAML 1.2"). A CR-prefixed directive reads as a directive
// line in both downstream parsers; a leading NEL, LS, or PS leaves js-yaml
// with a scalar first document, directive not consumed, that still decodes
// the token, while PyYAML reads each as a directive; late shapes read in
// PyYAML while js-yaml rejects them. The split-directive follow-up adds "%"
// joined to its name across NEL, LS, or PS on one "\n"-line, which js-yaml
// reads (its directive scanner does not honor those breaks as a name
// terminator) while yaml.v3 rejects it. The residual split-neighbor follow-up
// adds the shapes around it that js-yaml 4.1.1 likewise decodes while yaml.v3
// and PyYAML 6.0.3 reject: a space or tab between the break and the name,
// a trailing break with no name on the line, and multi-break runs
// ("%"+NEL+NEL+"YAML 1.2", "%"+NEL+LS+"YAML 1.2"). Each of all shapes must
// fail closed in both quote styles.
func TestRedactMarkerVersionDirectiveVariantQuotedContinuationFailsClosed(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"BOM-prefixed double-quoted":          "\uFEFF%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"BOM-prefixed single-quoted":          "\uFEFF%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"tab-indented double-quoted":          "\t%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"tab-indented single-quoted":          "\t%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"unspaced double-quoted":              "%YAML1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"unspaced single-quoted":              "%YAML1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"letter-suffixed YAMLx double-quoted": "%YAMLx\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"letter-suffixed YAMLx single-quoted": "%YAMLx\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"letter-suffixed YAMLé double-quoted": "%YAMLé\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"letter-suffixed YAMLé single-quoted": "%YAMLé\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"reserved FOO double-quoted":          "%FOO\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"reserved FOO single-quoted":          "%FOO\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"truncated YAM double-quoted":         "%YAM\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"truncated YAM single-quoted":         "%YAM\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"long YAMLL double-quoted":            "%YAMLL\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"long YAMLL single-quoted":            "%YAMLL\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"doubled percent double-quoted":       "%%YAML\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"doubled percent single-quoted":       "%%YAML\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"reserved ABC double-quoted":          "%ABC\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"reserved ABC single-quoted":          "%ABC\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"single-letter x double-quoted":       "%x\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"single-letter x single-quoted":       "%x\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"CR-prefixed double-quoted":           "\r%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"CR-prefixed single-quoted":           "\r%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"NEL-prefixed double-quoted":          "\u0085%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"NEL-prefixed single-quoted":          "\u0085%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"LS-prefixed double-quoted":           "\u2028%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"LS-prefixed single-quoted":           "\u2028%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"PS-prefixed double-quoted":           "\u2029%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"PS-prefixed single-quoted":           "\u2029%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"late CR directive double-quoted":     "a: b\n\r%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"late CR directive single-quoted":     "a: b\n\r%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"NEL-split double-quoted":             "%\u0085YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"NEL-split single-quoted":             "%\u0085YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"LS-split double-quoted":              "%\u2028YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"LS-split single-quoted":              "%\u2028YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"PS-split double-quoted":              "%\u2029YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"PS-split single-quoted":              "%\u2029YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"NEL-split-space double-quoted":       "%\u0085 YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"NEL-split-space single-quoted":       "%\u0085 YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"NEL-split-tab double-quoted":         "%\u0085\tYAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"NEL-split-tab single-quoted":         "%\u0085\tYAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"LS-split-space double-quoted":        "%\u2028 YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"LS-split-space single-quoted":        "%\u2028 YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"LS-split-tab double-quoted":          "%\u2028\tYAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"LS-split-tab single-quoted":          "%\u2028\tYAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"PS-split-space double-quoted":        "%\u2029 YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"PS-split-space single-quoted":        "%\u2029 YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"PS-split-tab double-quoted":          "%\u2029\tYAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"PS-split-tab single-quoted":          "%\u2029\tYAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"NEL-trailing double-quoted":          "%\u0085\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"NEL-trailing single-quoted":          "%\u0085\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"LS-trailing double-quoted":           "%\u2028\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"LS-trailing single-quoted":           "%\u2028\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"PS-trailing double-quoted":           "%\u2029\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"PS-trailing single-quoted":           "%\u2029\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"NEL-NEL-split double-quoted":         "%\u0085\u0085YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"NEL-NEL-split single-quoted":         "%\u0085\u0085YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"NEL-LS-split double-quoted":          "%\u0085\u2028YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"NEL-LS-split single-quoted":          "%\u0085\u2028YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"late NEL directive double-quoted":    "a: b\n\u0085%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"late NEL directive single-quoted":    "a: b\n\u0085%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"late LS directive double-quoted":     "a: b\n\u2028%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"late LS directive single-quoted":     "a: b\n\u2028%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
		"late PS directive double-quoted":     "a: b\n\u2029%YAML 1.2\n---\nnpmAuthToken:\n  \"abc\ndef\"\n",
		"late PS directive single-quoted":     "a: b\n\u2029%YAML 1.2\n---\nnpmAuthToken:\n  'abc\ndef'\n",
	} {
		_, _, err := redactMarkerWithURLKeys(body, yarnrcCredentialKeys, []string{"npmRegistryServer", "httpsProxy"})
		if !errors.Is(err, errYAMLIndirection) {
			t.Errorf("%s: err = %v, want errYAMLIndirection", name, err)
		}
		if got := failureReason(err); got != FailureYAMLIndirection {
			t.Errorf("%s: failure reason = %q, want %q", name, got, FailureYAMLIndirection)
		}
	}
}

// TestRedactMarkerFlowFailClosedIsNotAFalsePositive pins the bodies the new rule
// must leave alone: ordinary block files, a flow map whose listed values sit on
// the key line, pretty-printed flow with closer-only lines, comments, block
// and quoted scalars at greater indent, and a value on the next line that the
// continuation covers.
func TestRedactMarkerFlowFailClosedIsNotAFalsePositive(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"typical block file": "nodeLinker: node-modules\nnpmRegistryServer: \"https://registry.example.com/\"\n" +
			"npmAuthToken: abcdef0123456789\nenableTelemetry: false\n",
		"scopes block": "npmScopes:\n  acme:\n    npmAuthToken: " + flowSeedToken + "\n    npmRegistryServer: \"https://r.example.com/\"\n" +
			"  other:\n    npmAuthIdent: " + flowSeedToken + "\n",
		"registries block": "npmRegistries:\n  \"//registry.example.com\":\n    npmAuthToken: " + flowSeedToken + "\n    npmAlwaysAuth: true\n",
		"comments between keys": "# header\nnpmScopes:\n  # scope\n  acme:\n    # token\n    npmAuthToken: " + flowSeedToken +
			"\n\n    # tail\n  other: {}\n",
		"folded scalar":                            "npmAuthToken: >\n  " + flowSeedToken + "\n  more\nnext: ok\n",
		"literal scalar":                           "npmAuthToken: |\n  " + flowSeedToken + "\nnext: ok\n",
		"quoted value":                             "npmAuthToken: \"" + flowSeedToken + "\"\nnext: ok\n",
		"quoted multi-line at greater":             "npmAuthToken: \"abcd\n  " + flowSeedToken + "\"\nnext: ok\n",
		"value on the next line":                   "npmAuthToken:\n  " + flowSeedToken + "\nnext: ok\n",
		"same-indent sequence":                     "npmAuthToken:\n- " + flowSeedToken + "\nnext: ok\n",
		"env reference on the next":                "npmAuthToken:\n  ${NPM_TOKEN}\n",
		"flow on one line":                         "npmScopes: {acme: {npmAuthToken: " + flowSeedToken + "}}\n",
		"JSON on one line":                         "{\"npmScopes\": {\"acme\": {\"npmAuthToken\": \"" + flowSeedToken + "\"}}}\n",
		"pretty JSON, values inline":               "{\n  \"npmAuthToken\": \"" + flowSeedToken + "\",\n  \"nodeLinker\": \"node-modules\"\n}\n",
		"pretty flow with closers":                 "npmScopes: {\n  acme: {\n    npmAuthToken: " + flowSeedToken + "\n  }\n}\n",
		"pretty flow, trailing comma":              "npmScopes: {\n  acme: {npmAuthToken: " + flowSeedToken + "},\n  other: {}\n}\n",
		"flow sequence unrelated":                  "supportedArchitectures:\n  os: [linux, darwin]\n  cpu: [x64, arm64]\nnpmAuthToken: " + flowSeedToken + "\n",
		"multi-line flow sequence":                 "packageExtensions:\n  a@1:\n    peerDependencies: {\n      b: \"*\",\n    }\nnpmAuthToken: " + flowSeedToken + "\n",
		"flow value then block sibling":            "plugins: [a, b]\nnpmAuthToken: " + flowSeedToken + "\nlast: [1,\n  2]\n",
		"document markers":                         "---\nnpmAuthToken: " + flowSeedToken + "\n...\n",
		"flow key on the key line":                 "{npmAuthToken: " + flowSeedToken + ",\nnodeLinker: pnp}\n",
		"CRLF block file":                          "npmScopes:\r\n  acme:\r\n    npmAuthToken: " + flowSeedToken + "\r\n",
		"non-YAML text with braces":                "npmAuthToken: " + flowSeedToken + "\n  bad: [\n",
		"flow value with a mid-scalar colon quote": "...\n{npmAuthToken: [ab:\"x\", " + flowSeedToken + "]\n# comment\n}\n",
	} {
		out, _, err := redactMarkerWithURLKeys(body, yarnrcCredentialKeys, []string{"npmRegistryServer", "httpsProxy"})
		if err != nil {
			t.Errorf("%s: err = %v, want the body redacted", name, err)
			continue
		}
		if strings.Contains(out, flowSeedToken) {
			t.Errorf("%s: the token survived:\n%s", name, out)
		}
	}
}

// realisticYarnrcFiles are ordinary .yarnrc.yml files in the shapes the Yarn
// documentation and public repositories use: block mappings and sequences,
// flow collections for short lists and maps, comments, quoted values, folded
// and literal scalars, CRLF endings, and a document start. None may fail
// closed: that is the false-positive floor of the flow rule.
var realisticYarnrcFiles = map[string]string{
	"minimal": "nodeLinker: node-modules\n",
	"registry and scope": "nodeLinker: node-modules\nnpmRegistryServer: \"https://registry.example.com/\"\n" +
		"npmScopes:\n  acme:\n    npmRegistryServer: \"https://npm.acme.example/\"\n    npmAlwaysAuth: true\n    npmAuthToken: ${ACME_NPM_TOKEN}\n",
	"registries by host": "npmRegistries:\n  //registry.example.com:\n    npmAlwaysAuth: true\n    npmAuthIdent: ${NPM_IDENT:-}\n" +
		"  \"//npm.pkg.github.com/\":\n    npmAuthToken: " + flowSeedToken + "\n",
	"plugins and log filters": "plugins:\n  - path: .yarn/plugins/@yarnpkg/plugin-workspace-tools.cjs\n    spec: \"@yarnpkg/plugin-workspace-tools\"\n" +
		"logFilters:\n  - code: YN0013\n    level: discard\n  - pattern: \"*@types/*\"\n    level: warning\n",
	"flow lists and maps": "supportedArchitectures:\n  os: [linux, darwin]\n  cpu: [x64, arm64]\n  libc: [glibc]\n" +
		"packageExtensions:\n  \"debug@*\":\n    peerDependenciesMeta: {supports-color: {optional: true}}\n" +
		"npmScopes: {acme: {npmAuthToken: " + flowSeedToken + ", npmAlwaysAuth: true}}\n",
	"multi-line flow with closers": "packageExtensions:\n  react-dom@*: {\n    peerDependencies: {\n      react: \"*\",\n    },\n  }\n" +
		"npmScopes:\n  acme: {\n    npmAuthToken: " + flowSeedToken + ",\n    npmRegistryServer: \"https://npm.acme.example/\"\n  }\n",
	"pretty JSON": "{\n  \"nodeLinker\": \"node-modules\",\n  \"npmScopes\": {\n    \"acme\": {\n      \"npmAuthToken\": \"" + flowSeedToken + "\",\n" +
		"      \"npmRegistryServer\": \"https://npm.acme.example/\"\n    }\n  },\n  \"enableTelemetry\": false\n}\n",
	"tab-indented JSON": "{\n\t\"nodeLinker\": \"node-modules\",\n\t\"npmAuthToken\": \"" + flowSeedToken + "\",\n\t\"enableTelemetry\": false\n}\n",
	"comments everywhere": "# Yarn config\n\nnpmScopes: # scopes\n  # acme\n  acme:\n    # the token\n    npmAuthToken: " + flowSeedToken +
		" # rotate yearly\n\n    # end\n  other: {} # none\n",
	"folded and literal":     "npmAuthToken: >-\n  " + flowSeedToken + "\n\nenableMessageNames: |\n  yes\nchecksumBehavior: update\n",
	"quoted multi-line":      "npmScopes:\n  acme:\n    npmAuthToken: \"" + flowSeedToken + "\n      more\"\n    npmAlwaysAuth: true\n",
	"document start":         "---\nnodeLinker: pnp\nnpmAuthToken: " + flowSeedToken + "\n",
	"CRLF":                   "nodeLinker: pnp\r\nnpmScopes:\r\n  acme: {npmAuthToken: " + flowSeedToken + "}\r\npackageExtensions: {}\r\n",
	"empty credential keys":  "npmScopes:\n  acme:\n    npmAuthToken:\n    npmAuthIdent: \"\"\n  other:\n    npmAuthToken: ${TOKEN}\n",
	"key last with comments": "npmAuthToken: " + flowSeedToken + "\n# trailing\n\n",
	"list of flow maps":      "logFilters:\n  - {code: YN0013, level: discard}\n  - {pattern: \"x\", level: info}\nnpmAuthToken: " + flowSeedToken + "\n",
}

// TestRedactMarkerRealisticYarnrcFilesDoNotFailClosed pins the false-positive
// floor: an ordinary file is redacted, never turned into a metadata row, and
// keeps no token.
func TestRedactMarkerRealisticYarnrcFilesDoNotFailClosed(t *testing.T) {
	t.Parallel()

	store := parser.DefaultRegistry().ContentStoreForPath(".yarnrc.yml")
	for name, body := range realisticYarnrcFiles {
		result := ApplyContentStore(store, body)
		if result.Outcome == StoreOutcomeRedactorFailed {
			t.Errorf("%s: failed closed (%s)", name, result.Reason)
			continue
		}
		if strings.Contains(result.Body, flowSeedToken) {
			t.Errorf("%s: the token survived:\n%s", name, result.Body)
		}
		if strings.Count(result.Body, "\n") != strings.Count(body, "\n") {
			t.Errorf("%s: line count changed", name)
		}
	}
}
