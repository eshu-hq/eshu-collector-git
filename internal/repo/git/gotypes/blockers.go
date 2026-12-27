// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/ast"
	"strings"
)

// Closed Go exactness blocker taxonomy.
const (
	BlockerReflectionUnresolved = "go_reflection_unresolved"
	BlockerUnsafePointer        = "go_unsafe_pointer"
	BlockerBuildTagExcluded     = "go_build_tag_excluded"
	BlockerCgoUnresolved        = "go_cgo_unresolved"
	BlockerAssemblyUnresolved   = "go_assembly_unresolved"
	BlockerUnmodeledFramework   = "go_unmodeled_framework"
	BlockerTypesIncomplete      = "go_types_incomplete"
)

var unmodeledFrameworkImports = []string{
	"google.golang.org/grpc",
	"go.uber.org/fx",
	"github.com/google/wire",
	"github.com/gorilla/mux",
	"github.com/urfave/cli",
	"github.com/beego/beego",
	"github.com/kataras/iris",
}

var reflectionSelectors = map[string]bool{
	"MethodByName": true,
	"Call":         true,
	"CallSlice":    true,
	"FieldByName":  true,
	"MakeFunc":     true,
}

// scanBlockers returns the AST-derived blockers for one file (excluding
// go_types_incomplete and assembly-file presence, handled by Run).
func scanBlockers(fd *fileData) []string {
	var out []string
	seen := map[string]bool{}
	add := func(code string) {
		if !seen[code] {
			seen[code] = true
			out = append(out, code)
		}
	}
	if fd.excluded {
		add(BlockerBuildTagExcluded)
	}
	importsReflect := false
	pluginAlias := ""
	for _, imp := range fd.imports {
		switch imp.path {
		case "unsafe":
			add(BlockerUnsafePointer)
		case "C":
			add(BlockerCgoUnresolved)
		case "reflect":
			importsReflect = true
		case "plugin":
			pluginAlias = imp.alias
		}
		for _, framework := range unmodeledFrameworkImports {
			if imp.path == framework || strings.HasPrefix(imp.path, framework+"/") {
				add(BlockerUnmodeledFramework)
			}
		}
	}
	if fd.ast == nil {
		return out
	}
	for _, group := range fd.ast.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:linkname ") {
				add(BlockerAssemblyUnresolved)
			}
		}
	}
	if importsReflect || pluginAlias != "" {
		ast.Inspect(fd.ast, func(node ast.Node) bool {
			sel, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if importsReflect && reflectionSelectors[sel.Sel.Name] {
				add(BlockerReflectionUnresolved)
				return true
			}
			if pluginAlias != "" && sel.Sel.Name == "Open" {
				if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == pluginAlias {
					add(BlockerReflectionUnresolved)
				}
			}
			return true
		})
	}
	return out
}
