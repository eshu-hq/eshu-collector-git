// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package scipprebuilt

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

// Edge-kind labels recorded on the edges-emitted telemetry counter.
const (
	EdgeKindCalls      = "calls"
	EdgeKindReferences = "references"
	EdgeKindImplements = "implements"
)

// Result summarizes one Ingest run for telemetry and freshness folding.
type Result struct {
	CoveredFiles     map[string]bool
	Digests          []string
	Skips            []Skip
	IngestedBySource map[string]int
	EdgesByKind      map[string]int
}

// Ingest decodes each artifact and, for validated artifacts, enriches the
// parsed files in place. lineCounts maps repo-relative slash paths to file
// line counts used for definition-span validation; files absent from the
// map skip the upper-bound check.
func Ingest(
	repoPath string,
	artifacts []Artifact,
	parsedFiles []map[string]any,
	lineCounts map[string]int,
) Result {
	return ingest(repoPath, artifacts, parsedFiles, lineCounts, nil)
}

// IngestWithRepoFiles is Ingest plus the full discovered repository file
// list (repo-relative slash paths) for delta syncs: definitions in
// known-but-unparsed (unchanged) files are validated against their disk
// line bounds and enter the symbol table and CoveredFiles, so edges from
// parsed files can resolve to unchanged callees, while only parsed files
// are mutated.
func IngestWithRepoFiles(
	repoPath string,
	artifacts []Artifact,
	parsedFiles []map[string]any,
	lineCounts map[string]int,
	repoFiles []string,
) Result {
	return ingest(repoPath, artifacts, parsedFiles, lineCounts, repoFiles)
}

func ingest(
	repoPath string,
	artifacts []Artifact,
	parsedFiles []map[string]any,
	lineCounts map[string]int,
	repoFiles []string,
) Result {
	result := Result{
		CoveredFiles:     map[string]bool{},
		IngestedBySource: map[string]int{},
		EdgesByKind:      map[string]int{},
	}
	if len(artifacts) == 0 {
		result.Digests = []string{}
		return result
	}
	parsedByRel := exactutil.IndexByRelativePath(repoPath, parsedFiles)
	known := knownFiles(repoPath, parsedByRel, lineCounts, repoFiles)
	for _, artifact := range artifacts {
		ingestOne(repoPath, artifact, parsedByRel, known, &result)
	}
	sort.Strings(result.Digests)
	sort.Slice(result.Skips, func(i, j int) bool {
		if result.Skips[i].Path != result.Skips[j].Path {
			return result.Skips[i].Path < result.Skips[j].Path
		}
		return result.Skips[i].Reason < result.Skips[j].Reason
	})
	return result
}

type defInfo struct {
	symbol     string
	rel        string
	absFile    string
	line       int
	entityLine int // entity start line when entity-matched, else line
	kind       scippb.SymbolInformation_Kind
	bucket     string
	name       string
	item       map[string]any
}

func ingestOne(
	repoPath string,
	artifact Artifact,
	parsedByRel map[string]map[string]any,
	lineCounts map[string]int,
	result *Result,
) {
	skip := func(reason string) {
		result.Skips = append(result.Skips, Skip{Path: artifact.Path, Reason: reason})
	}
	info, err := os.Stat(artifact.Path)
	if err != nil {
		result.Digests = append(result.Digests, missingDigest(artifact.Path))
		skip(ReasonReadError)
		return
	}
	if !info.Mode().IsRegular() {
		result.Digests = append(result.Digests, unreadableDigest(artifact.Path, info.Size()))
		skip(ReasonReadError)
		return
	}
	if info.Size() > MaxSCIPArtifactBytes {
		result.Digests = append(result.Digests, oversizeDigest(artifact.Path, info.Size()))
		skip(ReasonOversize)
		return
	}
	f, err := os.Open(artifact.Path) // #nosec G304 -- discovered artifact under the scanned repository
	if err != nil {
		result.Digests = append(result.Digests, unreadableDigest(artifact.Path, info.Size()))
		skip(ReasonReadError)
		return
	}
	body, readErr := io.ReadAll(io.LimitReader(f, MaxSCIPArtifactBytes+1))
	_ = f.Close()
	if readErr != nil {
		result.Digests = append(result.Digests, unreadableDigest(artifact.Path, info.Size()))
		skip(ReasonReadError)
		return
	}
	if int64(len(body)) > MaxSCIPArtifactBytes {
		result.Digests = append(result.Digests, oversizeDigest(artifact.Path, int64(len(body))))
		skip(ReasonOversize)
		return
	}
	// Single digest computed from the one capped read above.
	result.Digests = append(result.Digests, fmt.Sprintf("%x", sha256.Sum256(body)))
	var index scippb.Index
	if err := proto.Unmarshal(body, &index); err != nil {
		skip(ReasonCorruptProtobuf)
		return
	}
	if len(index.GetDocuments()) == 0 {
		skip(ReasonEmptyIndex)
		return
	}

	kinds, displayNames := symbolCatalog(&index)
	defs, matched := bindDefinitions(&index, repoPath, parsedByRel, lineCounts, kinds, displayNames)
	if len(defs) == 0 || len(matched) == 0 {
		skip(ReasonNoMatchingFiles)
		return
	}
	// Exact-start-line definitions claim the entity's scip_symbol first;
	// interior definitions (struct fields, locals) only fill an entity
	// that no exact-line definition claimed.
	for _, def := range defs {
		if def.item != nil && def.line == def.entityLine {
			def.item["scip_symbol"] = def.symbol
		}
	}
	for _, def := range defs {
		if def.item != nil && def.line != def.entityLine {
			if existing, _ := def.item["scip_symbol"].(string); existing == "" {
				def.item["scip_symbol"] = def.symbol
			}
		}
	}
	bySymbol := make(map[string]*defInfo, len(defs))
	for i := range defs {
		bySymbol[defs[i].symbol] = &defs[i]
	}
	emitOccurrenceEdges(&index, repoPath, parsedByRel, bySymbol, kinds, displayNames, result)
	emitImplementations(&index, bySymbol, displayNames, result)
	for rel := range matched {
		result.CoveredFiles[rel] = true
		if parsed := parsedByRel[rel]; parsed != nil {
			exactutil.StampCovered(parsed, "scip")
		}
	}
	result.IngestedBySource[artifact.Source]++
}

func symbolCatalog(index *scippb.Index) (map[string]scippb.SymbolInformation_Kind, map[string]string) {
	kinds := map[string]scippb.SymbolInformation_Kind{}
	names := map[string]string{}
	add := func(symbol *scippb.SymbolInformation) {
		kinds[symbol.GetSymbol()] = symbol.GetKind()
		if name := strings.TrimSpace(symbol.GetDisplayName()); name != "" {
			names[symbol.GetSymbol()] = name
		}
	}
	for _, document := range index.GetDocuments() {
		for _, symbol := range document.GetSymbols() {
			add(symbol)
		}
	}
	for _, symbol := range index.GetExternalSymbols() {
		add(symbol)
	}
	return kinds, names
}

func bindDefinitions(
	index *scippb.Index,
	repoPath string,
	parsedByRel map[string]map[string]any,
	lineCounts map[string]int,
	kinds map[string]scippb.SymbolInformation_Kind,
	displayNames map[string]string,
) ([]defInfo, map[string]bool) {
	var defs []defInfo
	matched := map[string]bool{}
	for _, document := range index.GetDocuments() {
		rel := normalizeDocPath(document.GetRelativePath())
		parsed, isParsed := parsedByRel[rel]
		lineCount, isKnown := lineCounts[rel]
		if !isParsed && !isKnown {
			continue
		}
		for _, occurrence := range document.GetOccurrences() {
			if occurrence.GetSymbolRoles()&int32(scippb.SymbolRole_Definition) == 0 {
				continue
			}
			symbol := occurrence.GetSymbol()
			if symbol == "" || strings.HasPrefix(symbol, "local ") {
				continue
			}
			line := occurrenceLine(occurrence)
			if line < 1 || (lineCount > 0 && line > lineCount) {
				continue
			}
			name := displayNames[symbol]
			if isParsed {
				bucket, item := exactutil.FindEnclosing(parsed, line, nil)
				if item == nil {
					continue
				}
				if name == "" {
					name = exactutil.PayloadString(item, "name")
				}
				if name == "" {
					name = NameFromSymbol(symbol)
				}
				entityLine, _ := exactutil.EntitySpan(item)
				if entityLine <= 0 {
					entityLine = line
				}
				defs = append(defs, defInfo{
					symbol: symbol, rel: rel, line: line, entityLine: entityLine,
					absFile: exactutil.AbsolutePath(repoPath, parsed),
					kind:    kinds[symbol], bucket: bucket, name: name, item: item,
				})
			} else {
				// Unchanged (unparsed) file on a delta sync: validate by
				// line bounds only; never mutate anything for it.
				if name == "" {
					name = NameFromSymbol(symbol)
				}
				defs = append(defs, defInfo{
					symbol: symbol, rel: rel, line: line, entityLine: line,
					absFile: filepath.Join(repoPath, filepath.FromSlash(rel)),
					kind:    kinds[symbol], name: name,
				})
			}
			matched[rel] = true
		}
	}
	return defs, matched
}

func emitOccurrenceEdges(
	index *scippb.Index,
	repoPath string,
	parsedByRel map[string]map[string]any,
	bySymbol map[string]*defInfo,
	kinds map[string]scippb.SymbolInformation_Kind,
	displayNames map[string]string,
	result *Result,
) {
	for _, document := range index.GetDocuments() {
		rel := normalizeDocPath(document.GetRelativePath())
		parsed, ok := parsedByRel[rel]
		if !ok {
			continue
		}
		edgeSet := exactutil.NewEdgeSet(parsed)
		var docDefs []*scippb.Occurrence
		for _, occurrence := range document.GetOccurrences() {
			if occurrence.GetSymbolRoles()&int32(scippb.SymbolRole_Definition) == 0 {
				continue
			}
			symbol := occurrence.GetSymbol()
			if symbol == "" || strings.HasPrefix(symbol, "local ") {
				continue
			}
			// Only entity-matched definitions may bind a caller, so
			// caller_line always names an entity start line.
			def, ok := bySymbol[symbol]
			if !ok || def.rel != rel || def.item == nil || occurrenceLine(occurrence) != def.line {
				continue
			}
			docDefs = append(docDefs, occurrence)
		}
		for _, occurrence := range document.GetOccurrences() {
			symbol := occurrence.GetSymbol()
			if symbol == "" || strings.HasPrefix(symbol, "local ") {
				continue
			}
			if occurrence.GetSymbolRoles()&int32(scippb.SymbolRole_Definition) != 0 {
				continue
			}
			callee, ok := bySymbol[symbol]
			if !ok {
				continue
			}
			refLine := occurrenceLine(occurrence)
			callerSymbol, callerLine := enclosingDefinition(refLine, docDefs)
			if callerSymbol == "" {
				continue
			}
			if callerDef, ok := bySymbol[callerSymbol]; ok && callerDef.entityLine > 0 {
				callerLine = callerDef.entityLine
			}
			relationship := "REFERENCES"
			kind := kinds[symbol]
			if kind == scippb.SymbolInformation_Function || kind == scippb.SymbolInformation_Method ||
				kind == scippb.SymbolInformation_Constructor || callee.bucket == "functions" ||
				strings.HasSuffix(symbol, "().") {
				relationship = "CALLS"
			}
			calleeName := displayNames[symbol]
			if calleeName == "" {
				calleeName = callee.name
			}
			edge := map[string]any{
				"caller_symbol":     callerSymbol,
				"caller_file":       exactutil.AbsolutePath(repoPath, parsed),
				"caller_line":       callerLine,
				"callee_symbol":     symbol,
				"callee_file":       callee.absFile,
				"callee_line":       callee.line,
				"callee_name":       calleeName,
				"ref_line":          refLine,
				"relationship_type": relationship,
				"resolution_method": "scip",
			}
			if edgeSet.Add(edge) {
				if relationship == "CALLS" {
					result.EdgesByKind[EdgeKindCalls]++
				} else {
					result.EdgesByKind[EdgeKindReferences]++
				}
			}
		}
	}
}

func emitImplementations(
	index *scippb.Index,
	bySymbol map[string]*defInfo,
	displayNames map[string]string,
	result *Result,
) {
	for _, document := range index.GetDocuments() {
		for _, symbol := range document.GetSymbols() {
			def, ok := bySymbol[symbol.GetSymbol()]
			if !ok || def.item == nil {
				continue
			}
			switch def.bucket {
			case "structs", "classes", "enums":
			default:
				continue
			}
			for _, relationship := range symbol.GetRelationships() {
				if !relationship.GetIsImplementation() {
					continue
				}
				iface := displayNames[relationship.GetSymbol()]
				if iface == "" {
					if target, ok := bySymbol[relationship.GetSymbol()]; ok && target.name != "" {
						iface = target.name
					}
				}
				if iface == "" {
					iface = NameFromSymbol(relationship.GetSymbol())
				}
				if iface == "" {
					continue
				}
				if exactutil.AppendUnique(def.item, "implemented_interfaces", iface) {
					result.EdgesByKind[EdgeKindImplements]++
				}
				def.item["implemented_interfaces_resolution_method"] = "scip"
			}
		}
	}
}

func enclosingDefinition(line int, definitions []*scippb.Occurrence) (string, int) {
	bestSymbol := ""
	bestLine := -1
	bestSpan := -1
	for _, occurrence := range definitions {
		defLine := occurrenceLine(occurrence)
		if enc, ok := occurrence.EnclosingSourceRange(); ok {
			start := int(enc.Start.Line) + 1
			end := int(enc.End.Line) + 1
			if line >= start && line <= end {
				span := end - start
				if bestSpan == -1 || span < bestSpan {
					bestSpan = span
					bestSymbol = occurrence.GetSymbol()
					bestLine = defLine
				}
				continue
			}
		}
		if bestSpan == -1 && defLine <= line && defLine > bestLine {
			bestLine = defLine
			bestSymbol = occurrence.GetSymbol()
		}
	}
	return bestSymbol, bestLine
}

func occurrenceLine(occurrence *scippb.Occurrence) int {
	if occurrence == nil {
		return 0
	}
	r, ok := occurrence.SourceRange()
	if !ok {
		return 0
	}
	return int(r.Start.Line) + 1
}

func normalizeDocPath(rel string) string {
	rel = strings.TrimSpace(rel)
	rel = strings.TrimPrefix(rel, "./")
	return filepath.ToSlash(filepath.Clean("/" + rel))[1:]
}

// NameFromSymbol extracts the trailing display name from a SCIP symbol.
func NameFromSymbol(symbol string) string {
	stripped := strings.TrimRight(symbol, ".#")
	stripped = strings.TrimSuffix(stripped, "()")
	stripped = strings.TrimRight(stripped, ".#")
	parts := strings.FieldsFunc(stripped, func(r rune) bool { return r == '/' || r == '#' })
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return symbol
	}
	return parts[len(parts)-1]
}
