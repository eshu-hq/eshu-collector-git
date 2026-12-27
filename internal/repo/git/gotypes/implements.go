// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/codeprovenance"
)

func implementsSafe(typ types.Type, iface *types.Interface) (result bool) {
	defer func() {
		if recover() != nil {
			result = false
		}
	}()
	return types.Implements(typ, iface)
}

type implApplier struct {
	repoPath      string
	fset          *token.FileSet
	parsedByRel   map[string]map[string]any
	applied       map[string]bool
	cleanPackages map[string]bool
	count         int
}

func implKey(concretePkg string, concreteName string, ifacePkg string, ifaceName string) string {
	return concretePkg + "\x00" + concreteName + "\x00" + ifacePkg + "\x00" + ifaceName
}

func pkgPathOf(obj types.Object) string {
	if obj != nil && obj.Pkg() != nil {
		return obj.Pkg().Path()
	}
	return ""
}

func fieldTypeList(list *ast.FieldList) ([]string, bool) {
	if list == nil {
		return nil, true
	}
	var out []string
	for _, field := range list.List {
		rendered, ok := renderSigType(field.Type)
		if !ok {
			return nil, false
		}
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			out = append(out, rendered)
		}
	}
	return out, true
}

func funcSig(fn *ast.FuncType) (string, bool) {
	if fn == nil {
		return "", false
	}
	params, ok := fieldTypeList(fn.Params)
	if !ok {
		return "", false
	}
	results, ok := fieldTypeList(fn.Results)
	if !ok {
		return "", false
	}
	return "(" + strings.Join(params, ",") + ")(" + strings.Join(results, ",") + ")", true
}

func (a *implApplier) apply(concreteParsed map[string]any, concreteBucket string, concreteItem map[string]any, ifaceName string) {
	if concreteItem == nil || ifaceName == "" {
		return
	}
	_ = concreteParsed
	_ = concreteBucket
	if exactutil.AppendUnique(concreteItem, "implemented_interfaces", ifaceName) {
		a.count++
	}
	if exactutil.PayloadString(concreteItem, "implemented_interfaces_resolution_method") != codeprovenance.MethodSCIP {
		concreteItem["implemented_interfaces_resolution_method"] = codeprovenance.MethodCompilerTypeCheck
	}
}

func (a *implApplier) parsedFor(pos token.Pos) (map[string]any, int) {
	position := a.fset.Position(pos)
	rel := relativeSlash(a.repoPath, position.Filename)
	return a.parsedByRel[rel], position.Line
}

func (a *implApplier) structItem(obj types.Object) (map[string]any, map[string]any, string) {
	parsed, line := a.parsedFor(obj.Pos())
	if parsed == nil {
		return nil, nil, ""
	}
	for _, bucket := range []string{"structs", "classes", "enums"} {
		if item := exactutil.FindByNameLine(parsed, bucket, obj.Name(), line); item != nil {
			return parsed, item, bucket
		}
	}
	return parsed, nil, ""
}

func (a *implApplier) markMethods(typ types.Type, iface *types.Interface, ifacePkg *types.Package) {
	methodSet := types.NewMethodSet(typ)
	for i := 0; i < iface.NumMethods(); i++ {
		method := iface.Method(i)
		sel := methodSet.Lookup(ifacePkg, method.Name())
		if sel == nil {
			continue
		}
		fn, ok := sel.Obj().(*types.Func)
		if !ok {
			continue
		}
		parsed, line := a.parsedFor(fn.Pos())
		if parsed == nil {
			continue
		}
		if item := exactutil.FindByNameLine(parsed, "functions", fn.Name(), line); item != nil {
			exactutil.AppendUnique(item, "dead_code_root_kinds", "go.interface_method_implementation")
		}
	}
}

// emitTypeImplements applies structural types.Implements results across
// checked in-repo concrete types and interfaces, then an AST method-set
// fallback for pairs the type checker could not prove.
func emitTypeImplements(
	repoPath string,
	fset *token.FileSet,
	groups []*pkgGroup,
	files []*fileData,
	parsedByRel map[string]map[string]any,
	imp *repoImporter,
) int {
	cleanPackages := map[string]bool{}
	if imp != nil {
		for importPath, group := range imp.groupsByImport {
			cleanPackages[importPath] = group != nil && !group.incomplete(imp)
		}
	}
	applier := &implApplier{
		repoPath: canonicalDir(repoPath), fset: fset, parsedByRel: parsedByRel,
		applied: map[string]bool{}, cleanPackages: cleanPackages,
	}
	type namedRef struct {
		obj   *types.TypeName
		named *types.Named
	}
	var concretes []namedRef
	var ifaces []namedRef
	for _, group := range groups {
		if group.checked == nil {
			continue
		}
		scope := group.checked.Scope()
		for _, name := range scope.Names() {
			typeName, ok := scope.Lookup(name).(*types.TypeName)
			if !ok {
				continue
			}
			named, ok := typeName.Type().(*types.Named)
			if !ok {
				continue
			}
			if iface, ok := named.Underlying().(*types.Interface); ok {
				if iface.NumMethods() > 0 {
					ifaces = append(ifaces, namedRef{obj: typeName, named: named})
				}
				continue
			}
			concretes = append(concretes, namedRef{obj: typeName, named: named})
		}
	}
	sort.Slice(concretes, func(i, j int) bool { return concretes[i].obj.Name() < concretes[j].obj.Name() })
	sort.Slice(ifaces, func(i, j int) bool { return ifaces[i].obj.Name() < ifaces[j].obj.Name() })
	for _, concrete := range concretes {
		parsed, item, bucket := applier.structItem(concrete.obj)
		if item == nil {
			continue
		}
		pointer := types.NewPointer(concrete.named)
		for _, ifaceRef := range ifaces {
			if concrete.obj == ifaceRef.obj {
				continue
			}
			iface, _ := ifaceRef.named.Underlying().(*types.Interface)
			if iface == nil {
				continue
			}
			implType := types.Type(concrete.named)
			satisfied := implementsSafe(implType, iface)
			if !satisfied && implementsSafe(pointer, iface) {
				satisfied = true
				implType = pointer
			}
			if !satisfied {
				continue
			}
			key := implKey(pkgPathOf(concrete.obj), concrete.obj.Name(), pkgPathOf(ifaceRef.obj), ifaceRef.obj.Name())
			applier.applied[key] = true
			applier.apply(parsed, bucket, item, ifaceRef.obj.Name())
			applier.markMethods(implType, iface, ifaceRef.obj.Pkg())
		}
	}
	emitASTImplementsFallback(fset, files, applier)
	return applier.count
}

func receiverBaseName(expr ast.Expr) string {
	switch typed := expr.(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.StarExpr:
		return receiverBaseName(typed.X)
	case *ast.IndexExpr:
		return receiverBaseName(typed.X)
	case *ast.IndexListExpr:
		return receiverBaseName(typed.X)
	default:
		return ""
	}
}

func emitASTImplementsFallback(fset *token.FileSet, files []*fileData, applier *implApplier) {
	type ifaceDecl struct {
		name       string
		importPath string
		methods    map[string]string // method name -> rendered signature
	}
	type typeDecl struct {
		name string
		file *fileData
		line int
	}
	var ifaceDecls []ifaceDecl
	var typeDecls []typeDecl
	methodSets := map[string]map[string][]*ast.FuncDecl{} // importPath|type -> method -> decls
	methodFiles := map[*ast.FuncDecl]*fileData{}
	for _, fd := range files {
		if fd.ast == nil || fd.excluded {
			continue
		}
		for _, decl := range fd.ast.Decls {
			switch typed := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range typed.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || ts.Name == nil {
						continue
					}
					if ifaceType, ok := ts.Type.(*ast.InterfaceType); ok {
						methods := map[string]string{}
						embedded := false
						unrenderable := false
						if ifaceType.Methods != nil {
							for _, field := range ifaceType.Methods.List {
								if len(field.Names) == 0 {
									embedded = true
									continue
								}
								if fnType, isFunc := field.Type.(*ast.FuncType); isFunc {
									sig, sigOK := funcSig(fnType)
									if !sigOK {
										unrenderable = true
										continue
									}
									for _, name := range field.Names {
										methods[name.Name] = sig
									}
								}
							}
						}
						// Embedded or unrenderable interfaces cannot be resolved
						// safely in the AST fallback; fail closed instead of guessing.
						if len(methods) > 0 && !embedded && !unrenderable {
							ifaceDecls = append(ifaceDecls, ifaceDecl{name: ts.Name.Name, importPath: fd.importPath, methods: methods})
						}
						continue
					}
					typeDecls = append(typeDecls, typeDecl{name: ts.Name.Name, file: fd, line: lineOf(fset, ts.Pos())})
				}
			case *ast.FuncDecl:
				if typed.Recv == nil || len(typed.Recv.List) == 0 || typed.Name == nil {
					continue
				}
				base := receiverBaseName(typed.Recv.List[0].Type)
				if base == "" {
					continue
				}
				key := fd.importPath + "|" + base
				if methodSets[key] == nil {
					methodSets[key] = map[string][]*ast.FuncDecl{}
				}
				methodSets[key][typed.Name.Name] = append(methodSets[key][typed.Name.Name], typed)
				methodFiles[typed] = fd
			}
		}
	}
	for _, typeDecl := range typeDecls {
		methods := methodSets[typeDecl.file.importPath+"|"+typeDecl.name]
		if len(methods) == 0 {
			continue
		}
		for _, iface := range ifaceDecls {
			key := implKey(typeDecl.file.importPath, typeDecl.name, iface.importPath, iface.name)
			if applier.applied[key] || typeDecl.name == iface.name {
				continue
			}
			// When go/types proved both packages, its verdict is final:
			// the name-based fallback must never override a clean check.
			if applier.cleanPackages[typeDecl.file.importPath] && applier.cleanPackages[iface.importPath] {
				continue
			}
			// Unexported interface methods can only be satisfied inside
			// the interface's own package.
			if iface.importPath != typeDecl.file.importPath {
				hasUnexported := false
				for method := range iface.methods {
					if !ast.IsExported(method) {
						hasUnexported = true
						break
					}
				}
				if hasUnexported {
					continue
				}
			}
			satisfied := true
			for method, wantSig := range iface.methods {
				matched := false
				for _, fn := range methods[method] {
					if gotSig, sigOK := funcSig(fn.Type); sigOK && gotSig == wantSig {
						matched = true
						break
					}
				}
				if !matched {
					satisfied = false
					break
				}
			}
			if !satisfied {
				continue
			}
			if typeDecl.file.parsed == nil {
				continue
			}
			item := exactutil.FindByNameLine(typeDecl.file.parsed, "structs", typeDecl.name, typeDecl.line)
			bucket := "structs"
			if item == nil {
				item = exactutil.FindByNameLine(typeDecl.file.parsed, "classes", typeDecl.name, typeDecl.line)
				bucket = "classes"
			}
			if item == nil {
				continue
			}
			applier.applied[key] = true
			applier.apply(typeDecl.file.parsed, bucket, item, iface.name)
			for method := range iface.methods {
				for _, fn := range methods[method] {
					mfd := methodFiles[fn]
					if mfd == nil || mfd.parsed == nil {
						continue
					}
					if fnItem := exactutil.FindByNameLine(mfd.parsed, "functions", fn.Name.Name, lineOf(fset, fn.Pos())); fnItem != nil {
						exactutil.AppendUnique(fnItem, "dead_code_root_kinds", "go.interface_method_implementation")
					}
				}
			}
		}
	}
}

func relativeSlash(repoPath string, abs string) string {
	rel, err := filepath.Rel(repoPath, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(filepath.Clean(rel))
}
