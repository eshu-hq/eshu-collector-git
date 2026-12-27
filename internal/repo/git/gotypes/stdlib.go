// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"runtime"
	"strings"
)

// stdlibImporter is a pure-Go, zero-exec standard-library source importer.
// It reads only $GOROOT/src through go/build (file reads only, with
// CgoEnabled disabled and an empty GOPATH) and type-checks with
// go/parser + go/types. Unlike go/importer's "source" importer it never
// shells out to `go tool cgo` or pkg-config.
type stdlibImporter struct {
	fset     *token.FileSet
	goroot   string
	cache    map[string]*types.Package
	checking map[string]bool
}

func newStdlibImporter() *stdlibImporter {
	return &stdlibImporter{
		fset:     token.NewFileSet(),
		goroot:   build.Default.GOROOT,
		cache:    map[string]*types.Package{},
		checking: map[string]bool{},
	}
}

func (s *stdlibImporter) Import(importPath string) (*types.Package, error) {
	return s.importInternal(importPath, "", false)
}

// ImportFrom resolves transitive stdlib imports (including $GOROOT/src/vendor
// packages such as golang.org/x/net/... imported by net/http) while remaining
// strictly confined to $GOROOT/src with zero os/exec calls.
func (s *stdlibImporter) ImportFrom(importPath string, srcDir string, _ types.ImportMode) (*types.Package, error) {
	return s.importInternal(importPath, srcDir, true)
}

func (s *stdlibImporter) importInternal(importPath string, srcDir string, allowVendor bool) (pkg *types.Package, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			pkg = nil
			err = fmt.Errorf("stdlib import %s: %v", importPath, recovered)
		}
	}()
	if importPath == "unsafe" {
		return types.Unsafe, nil
	}
	if importPath == "C" {
		return nil, fmt.Errorf("cgo import is not resolved in pure-Go mode")
	}
	if s.goroot == "" {
		return nil, fmt.Errorf("GOROOT is empty")
	}
	// Top-level imports only admit bare standard-library paths under
	// $GOROOT/src: a dotted first element is a third-party module path.
	// Transitive imports from inside $GOROOT/src may resolve stdlib
	// vendored packages under $GOROOT/src/vendor/.
	first, _, _ := strings.Cut(importPath, "/")
	if strings.Contains(first, ".") && !allowVendor {
		return nil, fmt.Errorf("not a standard library package: %s", importPath)
	}
	cacheKey := importPath
	if cached, ok := s.cache[cacheKey]; ok {
		return cached, nil
	}
	if s.checking[cacheKey] {
		return nil, fmt.Errorf("import cycle through %s", importPath)
	}
	ctx := build.Context{
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
		GOROOT:      s.goroot,
		GOPATH:      "",
		CgoEnabled:  false,
		Compiler:    "gc",
		BuildTags:   append([]string(nil), build.Default.BuildTags...),
		ToolTags:    append([]string(nil), build.Default.ToolTags...),
		ReleaseTags: append([]string(nil), build.Default.ReleaseTags...),
	}
	mode := build.IgnoreVendor
	lookupDir := ""
	if allowVendor && srcDir != "" {
		mode = 0
		lookupDir = srcDir
	}
	buildPkg, impErr := ctx.Import(importPath, lookupDir, mode)
	if impErr != nil {
		return nil, impErr
	}
	srcRoot := filepath.Join(s.goroot, "src")
	relDir, relErr := filepath.Rel(srcRoot, buildPkg.Dir)
	if relErr != nil || relDir == ".." || strings.HasPrefix(relDir, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("stdlib package %s resolves outside GOROOT/src", importPath)
	}
	var asts []*ast.File
	for _, name := range buildPkg.GoFiles {
		filename := filepath.Join(buildPkg.Dir, name)
		node, parseErr := parser.ParseFile(s.fset, filename, nil, parser.SkipObjectResolution)
		if parseErr != nil || node == nil {
			continue
		}
		if node.Name != nil && buildPkg.Name != "" && node.Name.Name != buildPkg.Name {
			continue
		}
		asts = append(asts, node)
	}
	if len(asts) == 0 {
		return nil, fmt.Errorf("no Go files for stdlib package %s", importPath)
	}
	s.checking[cacheKey] = true
	defer delete(s.checking, cacheKey)
	conf := types.Config{
		Importer:                 s,
		FakeImportC:              true,
		IgnoreFuncBodies:         true,
		DisableUnusedImportCheck: true,
		Error:                    func(error) {},
	}
	checked, checkErr := conf.Check(buildPkg.ImportPath, s.fset, asts, nil)
	if checked == nil {
		return nil, checkErr
	}
	s.cache[cacheKey] = checked
	return checked, nil
}
