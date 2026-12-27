// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/ast"
	"strings"
)

// renderSigType renders a Go AST type expression for AST-fallback interface
// signature matching. It returns ok=false on any unrecognized or complex
// inline type so the fallback fails closed instead of collapsing distinct
// types to an empty string.
func renderSigType(expr ast.Expr) (string, bool) {
	switch typed := expr.(type) {
	case *ast.Ident:
		if typed.Name == "" {
			return "", false
		}
		if typed.Name == "any" {
			return "interface{}", true
		}
		return typed.Name, true
	case *ast.SelectorExpr:
		x, ok := renderSigType(typed.X)
		if !ok || typed.Sel == nil || typed.Sel.Name == "" {
			return "", false
		}
		return x + "." + typed.Sel.Name, true
	case *ast.StarExpr:
		elem, ok := renderSigType(typed.X)
		if !ok {
			return "", false
		}
		return "*" + elem, true
	case *ast.ArrayType:
		elem, ok := renderSigType(typed.Elt)
		if !ok {
			return "", false
		}
		if typed.Len == nil {
			return "[]" + elem, true
		}
		if lit, isLit := typed.Len.(*ast.BasicLit); isLit {
			return "[" + lit.Value + "]" + elem, true
		}
		if _, isEllipsis := typed.Len.(*ast.Ellipsis); isEllipsis {
			return "[...]" + elem, true
		}
		return "", false
	case *ast.MapType:
		k, ok := renderSigType(typed.Key)
		if !ok {
			return "", false
		}
		v, ok := renderSigType(typed.Value)
		if !ok {
			return "", false
		}
		return "map[" + k + "]" + v, true
	case *ast.ChanType:
		v, ok := renderSigType(typed.Value)
		if !ok {
			return "", false
		}
		switch typed.Dir {
		case ast.SEND:
			return "chan<- " + v, true
		case ast.RECV:
			return "<-chan " + v, true
		default:
			return "chan " + v, true
		}
	case *ast.Ellipsis:
		elem, ok := renderSigType(typed.Elt)
		if !ok {
			return "", false
		}
		return "..." + elem, true
	case *ast.FuncType:
		sig, ok := funcSig(typed)
		if !ok {
			return "", false
		}
		return "func" + sig, true
	case *ast.InterfaceType:
		if typed.Methods == nil || len(typed.Methods.List) == 0 {
			return "interface{}", true
		}
		return "", false
	case *ast.StructType:
		if typed.Fields == nil || len(typed.Fields.List) == 0 {
			return "struct{}", true
		}
		return "", false
	case *ast.ParenExpr:
		return renderSigType(typed.X)
	case *ast.IndexExpr:
		x, ok := renderSigType(typed.X)
		if !ok {
			return "", false
		}
		idx, ok := renderSigType(typed.Index)
		if !ok {
			return "", false
		}
		return x + "[" + idx + "]", true
	case *ast.IndexListExpr:
		x, ok := renderSigType(typed.X)
		if !ok {
			return "", false
		}
		args := make([]string, 0, len(typed.Indices))
		for _, idx := range typed.Indices {
			r, ok := renderSigType(idx)
			if !ok {
				return "", false
			}
			args = append(args, r)
		}
		return x + "[" + strings.Join(args, ",") + "]", true
	default:
		return "", false
	}
}
