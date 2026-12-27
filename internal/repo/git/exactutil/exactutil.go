// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package exactutil

import (
	"path/filepath"
	"sort"
	"strings"
)

// EntityBuckets lists the parser entity buckets stamped by exact passes. It
// mirrors the snapshot entity bucket table in the parent git package.
var EntityBuckets = []string{
	"functions", "classes", "modules", "variables", "type_annotations",
	"traits", "interfaces", "macros", "structs", "enums", "protocols",
	"unions", "typedefs", "type_aliases", "annotations", "records",
	"properties", "components", "k8s_resources", "argocd_applications",
	"argocd_applicationsets", "crossplane_xrds", "crossplane_compositions",
	"crossplane_claims", "kustomize_overlays", "helm_charts", "helm_values",
	"terraform_resources", "terraform_variables", "terraform_outputs",
	"terraform_modules", "terraform_data_sources", "terraform_providers",
	"terraform_locals", "terraform_backends", "terraform_imports",
	"terraform_moved_blocks", "terraform_removed_blocks", "terraform_checks",
	"terraform_lock_providers", "terragrunt_configs", "terragrunt_dependencies",
	"terragrunt_locals", "terragrunt_inputs", "cloudformation_resources",
	"cloudformation_parameters", "cloudformation_outputs", "atlantis_projects",
	"atlantis_workflows", "gitlab_pipelines", "gitlab_jobs", "sql_tables",
	"sql_columns", "sql_views", "sql_functions", "sql_triggers", "sql_indexes",
	"analytics_models", "data_assets", "data_columns", "query_executions",
	"dashboard_assets", "data_quality_checks", "data_owners", "data_contracts",
	"impl_blocks", "pagerduty_declarations", "helm_value_definitions",
	"helm_template_value_usages", "sql_migrations", "flux_kustomizations",
	"flux_git_repositories", "flux_oci_repositories", "flux_buckets",
	"flux_helm_releases", "flux_helm_repositories", "terraform_blocks",
	"protocol_implementations", "cloudformation_conditions",
	"cloudformation_cross_stack_imports", "cloudformation_cross_stack_exports",
	"dockerfile_installs",
}

// EntityRef is one entity bucket item in a parsed file.
type EntityRef struct {
	Bucket string
	Item   map[string]any
}

// RelativePath returns the repo-relative slash path of a parsed file.
func RelativePath(repoPath string, parsed map[string]any) string {
	if rel := PayloadString(parsed, "relative_path"); rel != "" {
		return filepath.ToSlash(filepath.Clean(rel))
	}
	abs := PayloadString(parsed, "path")
	if abs == "" {
		return ""
	}
	rel, err := filepath.Rel(repoPath, abs)
	if err != nil {
		return filepath.ToSlash(filepath.Clean(abs))
	}
	return filepath.ToSlash(filepath.Clean(rel))
}

// AbsolutePath returns the absolute path recorded in a parsed file.
func AbsolutePath(repoPath string, parsed map[string]any) string {
	if abs := PayloadString(parsed, "path"); abs != "" {
		return abs
	}
	if rel := RelativePath(repoPath, parsed); rel != "" {
		return filepath.Join(repoPath, filepath.FromSlash(rel))
	}
	return ""
}

// IndexByRelativePath maps each parsed file by repo-relative slash path.
func IndexByRelativePath(repoPath string, parsedFiles []map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(parsedFiles))
	for _, parsed := range parsedFiles {
		if rel := RelativePath(repoPath, parsed); rel != "" {
			out[rel] = parsed
		}
	}
	return out
}

// Entities returns every entity bucket item in a parsed file.
func Entities(parsed map[string]any) []EntityRef {
	var out []EntityRef
	for _, bucket := range EntityBuckets {
		items, _ := parsed[bucket].([]map[string]any)
		for _, item := range items {
			out = append(out, EntityRef{Bucket: bucket, Item: item})
		}
	}
	return out
}

// BucketItems returns the items of one bucket (nil when absent).
func BucketItems(parsed map[string]any, bucket string) []map[string]any {
	items, _ := parsed[bucket].([]map[string]any)
	return items
}

// PayloadString reads the first non-empty string value for keys.
func PayloadString(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if text, ok := payload[key].(string); ok {
			if trimmed := strings.TrimSpace(text); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// PayloadInt reads an integer payload value across numeric shapes.
func PayloadInt(payload map[string]any, key string) int {
	switch typed := payload[key].(type) {
	case int:
		return typed
	case int32:
		return int(typed)
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	default:
		return 0
	}
}

// StringList normalizes []string, []any, or a bare string into []string.
func StringList(value any) []string {
	switch typed := value.(type) {
	case []string:
		return append([]string(nil), typed...)
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		return []string{typed}
	default:
		return nil
	}
}

// SortedUnique returns the sorted deduplicated non-empty values.
func SortedUnique(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// SetStringList stores values as a sorted unique []string, or removes the
// key when the result is empty.
func SetStringList(item map[string]any, key string, values []string) {
	unique := SortedUnique(values)
	if len(unique) == 0 {
		delete(item, key)
		return
	}
	item[key] = unique
}

// AppendUnique appends values to a list key, keeping sorted-unique []string.
// It reports whether the stored list grew.
func AppendUnique(item map[string]any, key string, values ...string) bool {
	before := StringList(item[key])
	after := SortedUnique(append(append([]string(nil), before...), values...))
	SetStringList(item, key, after)
	return len(after) > len(SortedUnique(before))
}

// RemoveString removes one value from a list key.
func RemoveString(item map[string]any, key string, value string) {
	current := StringList(item[key])
	out := current[:0]
	for _, existing := range current {
		if existing != value {
			out = append(out, existing)
		}
	}
	SetStringList(item, key, out)
}

// EntitySpan returns the 1-based [start, end] line span of an entity item.
func EntitySpan(item map[string]any) (int, int) {
	start := PayloadInt(item, "line_number")
	end := PayloadInt(item, "end_line")
	if end < start {
		end = start
	}
	return start, end
}

// FindEnclosing returns the smallest-span entity whose line span encloses
// line (1-based). When buckets is empty every entity bucket is considered.
// Exact start-line matches win over merely enclosing entities.
func FindEnclosing(parsed map[string]any, line int, buckets []string) (string, map[string]any) {
	if len(buckets) == 0 {
		buckets = EntityBuckets
	}
	var best map[string]any
	bestBucket := ""
	bestSpan := -1
	bestExact := false
	for _, bucket := range buckets {
		for _, item := range BucketItems(parsed, bucket) {
			start, end := EntitySpan(item)
			if start <= 0 || line < start || line > end {
				continue
			}
			span := end - start
			exact := start == line
			if best == nil || (exact && !bestExact) || (exact == bestExact && span < bestSpan) {
				best, bestBucket, bestSpan, bestExact = item, bucket, span, exact
			}
		}
	}
	return bestBucket, best
}

// FindByNameLine returns the entity in a bucket with the given name whose
// span starts at or encloses line (line <= 0 matches any line).
func FindByNameLine(parsed map[string]any, bucket string, name string, line int) map[string]any {
	var fallback map[string]any
	for _, item := range BucketItems(parsed, bucket) {
		if PayloadString(item, "name") != name {
			continue
		}
		if fallback == nil {
			fallback = item
		}
		start, end := EntitySpan(item)
		if line <= 0 || start == line || (line >= start && line <= end) {
			return item
		}
	}
	return fallback
}

// Edges returns the function_calls_scip edges of a parsed file.
func Edges(parsed map[string]any) []map[string]any {
	edges, _ := parsed["function_calls_scip"].([]map[string]any)
	return edges
}

func edgeKey(edge map[string]any) string {
	return strings.Join([]string{
		PayloadString(edge, "caller_file"),
		itoa(PayloadInt(edge, "caller_line")),
		PayloadString(edge, "callee_file"),
		itoa(PayloadInt(edge, "callee_line")),
		PayloadString(edge, "callee_name"),
		itoa(PayloadInt(edge, "ref_line")),
		PayloadString(edge, "relationship_type"),
	}, "|")
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// EdgeSet is a per-file O(1) edge deduplicator seeded once from the
// file's existing edges. Hot passes (prebuilt SCIP, go/types) build one
// EdgeSet per parsed file instead of rescanning every edge per append.
type EdgeSet struct {
	parsed map[string]any
	seen   map[string]struct{}
}

// NewEdgeSet seeds an EdgeSet from the parsed file's existing edges.
func NewEdgeSet(parsed map[string]any) *EdgeSet {
	edges := Edges(parsed)
	set := &EdgeSet{parsed: parsed, seen: make(map[string]struct{}, len(edges))}
	for _, existing := range edges {
		set.seen[edgeKey(existing)] = struct{}{}
	}
	return set
}

// Add appends edge unless an edge with the same caller, callee,
// reference line, and relationship already exists.
func (s *EdgeSet) Add(edge map[string]any) bool {
	if s == nil || s.parsed == nil {
		return false
	}
	key := edgeKey(edge)
	if _, ok := s.seen[key]; ok {
		return false
	}
	s.seen[key] = struct{}{}
	s.parsed["function_calls_scip"] = append(Edges(s.parsed), edge)
	return true
}

// AppendEdge appends an exact edge unless an edge with the same caller,
// callee, reference line, and relationship already exists. Resolution
// method and symbols are excluded from the key so the first writer (the
// prebuilt SCIP pass) wins over the go/types pass for the same edge.
// Callers appending many edges to one file should use EdgeSet instead.
func AppendEdge(parsed map[string]any, edge map[string]any) bool {
	return NewEdgeSet(parsed).Add(edge)
}

// MergeSource merges an exact-resolution source stamp ("scip" or
// "go_types") with any existing stamp.
func MergeSource(existing string, next string) string {
	existing = strings.TrimSpace(existing)
	next = strings.TrimSpace(next)
	switch {
	case existing == "":
		return next
	case next == "" || existing == next || existing == "scip+go_types":
		return existing
	case (existing == "scip" && next == "go_types") || (existing == "go_types" && next == "scip"):
		return "scip+go_types"
	default:
		return existing
	}
}

// StampCovered marks every entity in a parsed file as exact-resolution
// covered from source, merging with any existing source stamp.
func StampCovered(parsed map[string]any, source string) {
	for _, ref := range Entities(parsed) {
		ref.Item["exact_resolution_covered"] = true
		ref.Item["exact_resolution_source"] = MergeSource(PayloadString(ref.Item, "exact_resolution_source"), source)
	}
}

// LineCount counts lines in a file body the way content shaping does.
func LineCount(body string) int {
	if body == "" {
		return 0
	}
	normalized := strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if strings.HasSuffix(normalized, "\n") && len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return len(lines)
}
