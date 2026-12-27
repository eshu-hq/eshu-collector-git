// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/codeprovenance"
)

type pkgGroup struct {
	key        string
	dir        string
	importPath string
	pkgName    string
	files      []*fileData
	checked    *types.Package
	info       *types.Info
	errs       []error
	done       bool
	checking   bool
}

func (g *pkgGroup) incomplete(imp *repoImporter) bool {
	if g.checked == nil || len(g.errs) > 0 {
		return true
	}
	for _, fd := range g.files {
		if fd.parseErr {
			return true
		}
		for _, impInfo := range fd.imports {
			if imp != nil && imp.stubbed[impInfo.path] {
				return true
			}
		}
	}
	return false
}

func buildGroups(files []*fileData) []*pkgGroup {
	byKey := map[string]*pkgGroup{}
	var groups []*pkgGroup
	for _, fd := range files {
		if fd.excluded || fd.ast == nil || fd.pkgName == "" {
			continue
		}
		key := fd.dir + "\x00" + fd.pkgName
		group := byKey[key]
		if group == nil {
			group = &pkgGroup{key: key, dir: fd.dir, importPath: fd.importPath, pkgName: fd.pkgName}
			byKey[key] = group
			groups = append(groups, group)
		}
		group.files = append(group.files, fd)
		fd.group = group
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].key < groups[j].key })
	return groups
}

type repoImporter struct {
	fset           *token.FileSet
	groupsByImport map[string]*pkgGroup
	checked        map[string]*types.Package
	stubbed        map[string]bool
	srcImporter    types.Importer
	checkGroup     func(group *pkgGroup)
}

func newRepoImporter(fset *token.FileSet, groups []*pkgGroup) *repoImporter {
	imp := &repoImporter{
		fset:           fset,
		groupsByImport: map[string]*pkgGroup{},
		checked:        map[string]*types.Package{},
		stubbed:        map[string]bool{},
	}
	for _, group := range groups {
		// An external test package (pkg_test) shares the directory import
		// path; the non-test package must win import resolution.
		existing, ok := imp.groupsByImport[group.importPath]
		if !ok || strings.HasSuffix(existing.pkgName, "_test") {
			imp.groupsByImport[group.importPath] = group
		}
	}
	return imp
}

// Import resolves intra-repo packages from source, then tries the pure-Go
// standard-library source importer ($GOROOT/src only, zero os/exec), then
// falls back to an empty stub package (recorded so the importing group is
// marked incomplete). It never panics when GOROOT is absent.
func (imp *repoImporter) Import(importPath string) (pkg *types.Package, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			pkg = imp.stub(importPath)
			err = nil
		}
	}()
	if existing, ok := imp.checked[importPath]; ok {
		return existing, nil
	}
	if group, ok := imp.groupsByImport[importPath]; ok {
		if group.checking {
			return nil, fmt.Errorf("import cycle through %s", importPath)
		}
		if imp.checkGroup != nil {
			imp.checkGroup(group)
		}
		if group.checked != nil {
			if imp.groupsByImport[group.importPath] == group {
				imp.checked[importPath] = group.checked
			}
			return group.checked, nil
		}
		return imp.stub(importPath), nil
	}
	if imp.srcImporter == nil {
		// Pure-Go stdlib-only source loader (zero os/exec): unlike
		// importer.Default() or importer.ForCompiler(..., "source", ...),
		// it never shells out to `go`, `go tool cgo`, or `gcc`.
		imp.srcImporter = newStdlibImporter()
	}
	if imp.srcImporter != nil {
		if resolved, impErr := imp.srcImporter.Import(importPath); impErr == nil && resolved != nil {
			imp.checked[importPath] = resolved
			return resolved, nil
		}
	}
	return imp.stub(importPath), nil
}

func (imp *repoImporter) stub(importPath string) *types.Package {
	if existing, ok := imp.checked[importPath]; ok {
		return existing
	}
	name := path.Base(importPath)
	// Major-version suffixes are not valid identifiers; the checker only
	// needs a usable package name for the stub.
	name = strings.ReplaceAll(name, "-", "_")
	if name == "" || name == "." || name == "/" {
		name = "stub"
	}
	pkg := types.NewPackage(importPath, name)
	pkg.MarkComplete()
	imp.checked[importPath] = pkg
	imp.stubbed[importPath] = true
	return pkg
}

func checkGroups(fset *token.FileSet, groups []*pkgGroup, imp *repoImporter) {
	check := func(group *pkgGroup) {
		if group.done || group.checking {
			return
		}
		group.checking = true
		defer func() {
			group.checking = false
			group.done = true
			_ = recover()
		}()
		asts := make([]*ast.File, 0, len(group.files))
		for _, fd := range group.files {
			if fd.ast != nil {
				asts = append(asts, fd.ast)
			}
		}
		info := &types.Info{
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Types:      map[ast.Expr]types.TypeAndValue{},
		}
		group.info = info
		conf := types.Config{
			Importer:    imp,
			FakeImportC: true,
			Error: func(err error) {
				group.errs = append(group.errs, err)
			},
		}
		pkg, err := conf.Check(group.importPath, fset, asts, info)
		group.checked = pkg
		if err != nil && len(group.errs) == 0 {
			group.errs = append(group.errs, err)
		}
		// Only the canonical (non-test) group may claim the import path:
		// a `package foo_test` group must never overwrite `foo`.
		if pkg != nil && imp.groupsByImport[group.importPath] == group {
			imp.checked[group.importPath] = pkg
		}
	}
	imp.checkGroup = check
	// Checking in group order while the importer recursively checks
	// intra-repo dependencies yields a topological (cycle-safe) order.
	for _, group := range groups {
		check(group)
	}
}

// declaredFuncIndex maps package-group keys and function/method names to
// declaration sites for the AST fallback edge extractor.
type funcSite struct {
	file *fileData
	line int
	name string
}

func declaredFuncs(fset *token.FileSet, files []*fileData) map[string]map[string]funcSite {
	// key: importPath -> name -> site
	out := map[string]map[string]funcSite{}
	for _, fd := range files {
		if fd.ast == nil || fd.excluded {
			continue
		}
		for _, decl := range fd.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name == nil || fn.Recv != nil {
				continue
			}
			bucket := out[fd.importPath]
			if bucket == nil {
				bucket = map[string]funcSite{}
				out[fd.importPath] = bucket
			}
			name := fn.Name.Name
			if _, exists := bucket[name]; !exists {
				bucket[name] = funcSite{file: fd, line: lineOf(fset, fn.Pos()), name: name}
			}
		}
	}
	return out
}

func qualifiedSymbol(pkgPath string, name string) string {
	if pkgPath == "" {
		return name
	}
	return pkgPath + "." + name
}

// emitTypeEdges emits go/types-proven CALLS/REFERENCES edges plus AST
// fallback calls, counting newly appended edges by relationship.
func emitTypeEdges(
	repoPath string,
	fset *token.FileSet,
	groups []*pkgGroup,
	files []*fileData,
	groupsByImport map[string]*pkgGroup,
	edgesByKind map[string]int,
) {
	declared := declaredFuncs(fset, files)
	filePathByAbs := map[string]string{}
	for _, fd := range files {
		if fd.abs == "" {
			continue
		}
		if fd.parsed != nil {
			filePathByAbs[fd.abs] = exactutil.AbsolutePath(repoPath, fd.parsed)
		} else {
			filePathByAbs[fd.abs] = filepath.Join(repoPath, filepath.FromSlash(fd.rel))
		}
	}
	inRepo := func(obj types.Object) bool {
		return obj != nil && obj.Pkg() != nil && groupsByImport[obj.Pkg().Path()] != nil
	}
	for _, group := range groups {
		for _, fd := range group.files {
			if fd.parsed == nil || fd.ast == nil {
				continue
			}
			emitFileEdges(repoPath, fset, group, fd, declared, filePathByAbs, inRepo, groupsByImport, edgesByKind)
		}
	}
}

func emitFileEdges(
	repoPath string,
	fset *token.FileSet,
	group *pkgGroup,
	fd *fileData,
	declared map[string]map[string]funcSite,
	filePathByAbs map[string]string,
	inRepo func(types.Object) bool,
	groupsByImport map[string]*pkgGroup,
	edgesByKind map[string]int,
) {
	info := group.info
	edgeSet := exactutil.NewEdgeSet(fd.parsed)
	callFuncs := map[*ast.Ident]bool{}
	var nodeStack []ast.Node
	current := func() *ast.FuncDecl {
		for i := len(nodeStack) - 1; i >= 0; i-- {
			if fn, ok := nodeStack[i].(*ast.FuncDecl); ok {
				return fn
			}
		}
		return nil
	}
	appendEdge := func(caller *ast.FuncDecl, calleeFile string, calleeLine int, calleeName string, calleeSymbol string, refLine int, relationship string) {
		if caller == nil || calleeName == "" {
			return
		}
		if mapped, ok := filePathByAbs[calleeFile]; ok && mapped != "" {
			calleeFile = mapped
		}
		edge := map[string]any{
			"caller_symbol":     qualifiedSymbol(group.importPath, caller.Name.Name),
			"caller_file":       exactutil.AbsolutePath(repoPath, fd.parsed),
			"caller_line":       lineOf(fset, caller.Pos()),
			"callee_symbol":     calleeSymbol,
			"callee_file":       calleeFile,
			"callee_line":       calleeLine,
			"callee_name":       calleeName,
			"ref_line":          refLine,
			"relationship_type": relationship,
			"resolution_method": codeprovenance.MethodCompilerTypeCheck,
		}
		if edgeSet.Add(edge) {
			if relationship == "CALLS" {
				edgesByKind["calls"]++
			} else {
				edgesByKind["references"]++
			}
		}
	}
	var calleeObject func(expr ast.Expr) types.Object
	calleeObject = func(expr ast.Expr) types.Object {
		if info == nil {
			return nil
		}
		switch typed := expr.(type) {
		case *ast.Ident:
			return info.Uses[typed]
		case *ast.SelectorExpr:
			if sel, ok := info.Selections[typed]; ok && sel != nil && sel.Obj() != nil {
				return sel.Obj()
			}
			return info.Uses[typed.Sel]
		case *ast.IndexExpr:
			return calleeObject(typed.X)
		case *ast.IndexListExpr:
			return calleeObject(typed.X)
		default:
			return nil
		}
	}
	var markCallFunc func(expr ast.Expr)
	markCallFunc = func(expr ast.Expr) {
		switch typed := expr.(type) {
		case *ast.Ident:
			callFuncs[typed] = true
		case *ast.SelectorExpr:
			callFuncs[typed.Sel] = true
		case *ast.IndexExpr:
			markCallFunc(typed.X)
		case *ast.IndexListExpr:
			markCallFunc(typed.X)
		}
	}
	ast.Inspect(fd.ast, func(node ast.Node) bool {
		if node == nil {
			if len(nodeStack) > 0 {
				nodeStack = nodeStack[:len(nodeStack)-1]
			}
			return true
		}
		nodeStack = append(nodeStack, node)
		if call, ok := node.(*ast.CallExpr); ok {
			markCallFunc(call.Fun)
			caller := current()
			obj := calleeObject(call.Fun)
			emitted := false
			if fn, ok := obj.(*types.Func); ok && inRepo(fn) && caller != nil {
				pos := fset.Position(fn.Pos())
				appendEdge(caller, pos.Filename, pos.Line, fn.Name(),
					qualifiedSymbol(fn.Pkg().Path(), fn.Name()), lineOf(fset, call.Pos()), "CALLS")
				emitted = true
			}
			if !emitted && caller != nil && obj == nil {
				emitASTFallbackCall(call, fd, group, declared, groupsByImport, fset, caller, appendEdge)
			}
		}
		return true
	})
	callerOf := buildCallerMap(fd.ast)
	if info == nil {
		return
	}
	uses := sortedUses(info.Uses)
	for _, use := range uses {
		ident, obj := use.ident, use.obj
		if callFuncs[ident] || obj == nil || !inRepo(obj) {
			continue
		}
		switch obj.(type) {
		case *types.Func, *types.TypeName, *types.Const:
		case *types.Var:
			if obj.Parent() == nil || obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope() {
				continue
			}
		default:
			continue
		}
		// Skip uses in a different file (Uses is per-package).
		if fileOf(fset, ident.Pos()) != fd.abs {
			continue
		}
		caller := callerOf[ident]
		if caller == nil {
			continue
		}
		pos := fset.Position(obj.Pos())
		appendEdge(caller, pos.Filename, pos.Line, obj.Name(),
			qualifiedSymbol(obj.Pkg().Path(), obj.Name()), lineOf(fset, ident.Pos()), "REFERENCES")
	}
}

func emitASTFallbackCall(
	call *ast.CallExpr,
	fd *fileData,
	group *pkgGroup,
	declared map[string]map[string]funcSite,
	groupsByImport map[string]*pkgGroup,
	fset *token.FileSet,
	caller *ast.FuncDecl,
	appendEdge func(caller *ast.FuncDecl, calleeFile string, calleeLine int, calleeName string, calleeSymbol string, refLine int, relationship string),
) {
	var site funcSite
	var calleeImport string
	found := false
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		if bucket := declared[group.importPath]; bucket != nil {
			site, found = bucket[fun.Name]
			calleeImport = group.importPath
		}
	case *ast.SelectorExpr:
		if ident, ok := fun.X.(*ast.Ident); ok {
			if importPath, ok := fd.importPathForAlias(ident.Name); ok && groupsByImport[importPath] != nil {
				if bucket := declared[importPath]; bucket != nil {
					site, found = bucket[fun.Sel.Name]
					calleeImport = importPath
				}
			}
		}
	}
	if !found {
		return
	}
	appendEdge(caller, site.file.abs, site.line, site.name,
		qualifiedSymbol(calleeImport, site.name), lineOf(fset, call.Pos()), "CALLS")
}

// buildCallerMap maps every identifier to its enclosing FuncDecl via an
// explicit stack walk over declarations (deterministic, no nil callbacks).
func buildCallerMap(file *ast.File) map[*ast.Ident]*ast.FuncDecl {
	out := map[*ast.Ident]*ast.FuncDecl{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok {
				out[ident] = fn
			}
			return true
		})
	}
	return out
}
