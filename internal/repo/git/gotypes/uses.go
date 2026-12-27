// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/ast"
	"go/types"
	"sort"
)

type useRef struct {
	ident *ast.Ident
	obj   types.Object
}

// sortedUses flattens types.Info.Uses in deterministic source order so
// edge emission never depends on Go map iteration order.
func sortedUses(uses map[*ast.Ident]types.Object) []useRef {
	out := make([]useRef, 0, len(uses))
	for ident, obj := range uses {
		out = append(out, useRef{ident: ident, obj: obj})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ident.Pos() != out[j].ident.Pos() {
			return out[i].ident.Pos() < out[j].ident.Pos()
		}
		pkgI, pkgJ := "", ""
		if out[i].obj != nil && out[i].obj.Pkg() != nil {
			pkgI = out[i].obj.Pkg().Path()
		}
		if out[j].obj != nil && out[j].obj.Pkg() != nil {
			pkgJ = out[j].obj.Pkg().Path()
		}
		if pkgI != pkgJ {
			return pkgI < pkgJ
		}
		nameI, nameJ := "", ""
		if out[i].obj != nil {
			nameI = out[i].obj.Name()
		}
		if out[j].obj != nil {
			nameJ = out[j].obj.Name()
		}
		return nameI < nameJ
	})
	return out
}
