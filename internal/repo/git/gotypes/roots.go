// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

var routeMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "DELETE": true,
	"PATCH": true, "HEAD": true, "OPTIONS": true, "Any": true,
	"Handle": true, "Use": true,
}

// frameworkOfImportPath maps an import path to a modeled Go web framework.
func frameworkOfImportPath(importPath string) string {
	switch {
	case strings.Contains(importPath, "gin-gonic/gin"):
		return "gin"
	case strings.Contains(importPath, "labstack/echo"):
		return "echo"
	case strings.Contains(importPath, "gofiber/fiber"):
		return "fiber"
	default:
		return ""
	}
}

func frameRootKind(framework string) string {
	switch framework {
	case "gin":
		return "go.gin_handler"
	case "echo":
		return "go.echo_handler"
	case "fiber":
		return "go.fiber_handler"
	default:
		return ""
	}
}

// fileFrameworks maps import aliases in a file to modeled frameworks.
func fileFrameworks(fd *fileData) map[string]string {
	out := map[string]string{}
	for _, imp := range fd.imports {
		if framework := frameworkOfImportPath(imp.path); framework != "" {
			out[imp.alias] = framework
		}
	}
	return out
}

func renderType(expr ast.Expr) string {
	switch typed := expr.(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.StarExpr:
		return "*" + renderType(typed.X)
	case *ast.SelectorExpr:
		return renderType(typed.X) + "." + typed.Sel.Name
	case *ast.IndexExpr:
		return renderType(typed.X)
	case *ast.IndexListExpr:
		return renderType(typed.X)
	default:
		return ""
	}
}

func paramTypes(fn *ast.FuncType) []string {
	if fn == nil || fn.Params == nil {
		return nil
	}
	var out []string
	for _, field := range fn.Params.List {
		rendered := renderType(field.Type)
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			out = append(out, rendered)
		}
	}
	return out
}

// handlerFramework returns the modeled framework whose handler signature
// the function type carries, using aliases visible in the file.
func handlerFramework(fd *fileData, fnType *ast.FuncType) string {
	frameworks := fileFrameworks(fd)
	params := paramTypes(fnType)
	for alias, framework := range frameworks {
		want := ""
		switch framework {
		case "gin":
			want = "*" + alias + ".Context"
		case "echo":
			want = alias + ".Context"
		case "fiber":
			want = "*" + alias + ".Ctx"
		}
		for _, param := range params {
			if param == want {
				return framework
			}
		}
	}
	return ""
}

func markFunctionRoot(fset *token.FileSet, fd *fileData, fn *ast.FuncDecl, kind string, framework string) {
	if fd.parsed == nil || fn == nil || fn.Name == nil || kind == "" {
		return
	}
	item := exactutil.FindByNameLine(fd.parsed, "functions", fn.Name.Name, lineOf(fset, fn.Pos()))
	if item == nil {
		return
	}
	exactutil.AppendUnique(item, "dead_code_root_kinds", kind)
	if framework != "" && exactutil.PayloadString(item, "framework") == "" {
		item["framework"] = framework
	}
}

// emitFrameworkRoots marks gin/echo/fiber handlers by signature and by
// route-registration call arguments.
func emitFrameworkRoots(fset *token.FileSet, files []*fileData) {
	// Index named functions for route-argument resolution.
	type fnRef struct {
		file *fileData
		fn   *ast.FuncDecl
	}
	byName := map[string][]fnRef{}
	for _, fd := range files {
		if fd.ast == nil || fd.excluded {
			continue
		}
		for _, decl := range fd.ast.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name != nil {
				byName[fn.Name.Name] = append(byName[fn.Name.Name], fnRef{file: fd, fn: fn})
			}
		}
	}
	resolve := func(from *fileData, name string, importPath string) []fnRef {
		candidates := byName[name]
		var out []fnRef
		for _, candidate := range candidates {
			if candidate.file.excluded {
				continue
			}
			// An explicitly qualified reference (otherPkg.Handler) may
			// only resolve inside that package, never same-package.
			if importPath != "" {
				if candidate.file.importPath == importPath {
					out = append(out, candidate)
				}
				continue
			}
			if candidate.file == from || candidate.file.importPath == from.importPath {
				out = append(out, candidate)
			}
		}
		if len(out) == 0 && importPath == "" {
			// Same-package resolution failed; do not guess across packages.
			return nil
		}
		return out
	}

	for _, fd := range files {
		if fd.ast == nil || fd.excluded {
			continue
		}
		frameworks := fileFrameworks(fd)
		if len(frameworks) == 0 {
			continue
		}
		var frameworkList []string
		seen := map[string]bool{}
		for _, framework := range frameworks {
			if !seen[framework] {
				seen[framework] = true
				frameworkList = append(frameworkList, framework)
			}
		}
		sort.Strings(frameworkList)

		for _, decl := range fd.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if framework := handlerFramework(fd, fn.Type); framework != "" {
				markFunctionRoot(fset, fd, fn, frameRootKind(framework), framework)
			}
		}
		ast.Inspect(fd.ast, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !routeMethods[sel.Sel.Name] {
				return true
			}
			for _, arg := range call.Args {
				var refs []fnRef
				switch typed := arg.(type) {
				case *ast.Ident:
					refs = resolve(fd, typed.Name, "")
				case *ast.SelectorExpr:
					importPath := ""
					if ident, ok := typed.X.(*ast.Ident); ok {
						importPath, _ = fd.importPathForAlias(ident.Name)
					}
					refs = resolve(fd, typed.Sel.Name, importPath)
				default:
					continue
				}
				for _, ref := range refs {
					framework := handlerFramework(ref.file, ref.fn.Type)
					if framework == "" {
						if len(frameworkList) == 1 {
							framework = frameworkList[0]
						} else {
							continue
						}
					}
					if !seen[framework] {
						continue
					}
					markFunctionRoot(fset, ref.file, ref.fn, frameRootKind(framework), framework)
				}
			}
			return true
		})
	}
}

// hasTestNamePrefix applies Go's test-naming rule: the rune after the
// prefix must not be lower-case (Testfoo is not a test).
func hasTestNamePrefix(name string, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	rest := name[len(prefix):]
	if rest == "" {
		return true
	}
	for _, r := range rest {
		return !unicode.IsLower(r)
	}
	return true
}

// emitTestRoots marks Go test, benchmark, fuzz, example, and TestMain
// functions in *_test.go files as dead-code roots.
func emitTestRoots(fset *token.FileSet, files []*fileData) {
	for _, fd := range files {
		if fd.ast == nil || fd.excluded || !strings.HasSuffix(filepath.Base(fd.abs), "_test.go") {
			continue
		}
		testingAlias := "testing"
		if alias, ok := fd.importAlias("testing"); ok && alias != "." && alias != "_" {
			testingAlias = alias
		}
		for _, decl := range fd.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name == nil {
				continue
			}
			if fn.Type != nil && fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
				continue
			}
			name := fn.Name.Name
			params := paramTypes(fn.Type)
			single := func(want string) bool {
				return len(params) == 1 && params[0] == want
			}
			kind := ""
			switch {
			case name == "TestMain" && single("*"+testingAlias+".M"):
				kind = "go.test_main_function"
			case hasTestNamePrefix(name, "Test") && single("*"+testingAlias+".T"):
				kind = "go.test_function"
			case hasTestNamePrefix(name, "Benchmark") && single("*"+testingAlias+".B"):
				kind = "go.benchmark_function"
			case hasTestNamePrefix(name, "Fuzz") && single("*"+testingAlias+".F"):
				kind = "go.fuzz_function"
			case hasTestNamePrefix(name, "Example") && len(params) == 0:
				kind = "go.example_function"
			}
			if kind != "" {
				markFunctionRoot(fset, fd, fn, kind, "")
			}
		}
	}
}
