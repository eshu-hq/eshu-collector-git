// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/token"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

// F5 (AST fallback in incomplete packages): only true signature matches
// are stamped; embedded interfaces and cross-package unexported methods
// are rejected. Exercised directly against the fallback so the
// type-checker path cannot mask its verdicts.
func TestASTFallbackRulesDirect(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/fb\n\ngo 1.26.0\n",
		"lib/lib.go": `package lib

type Whisperer interface {
	whisper() string
}
`,
		"a.go": `package fb

type Speaker interface {
	Speak() string
}

type Embedded interface {
	Speaker
	Extra()
}

type Dog struct{}

func (*Dog) Speak() string { return "woof" }

type Broken struct{}

func (Broken) Speak(n int) string { return "nope" }

type Cat struct{}

func (Cat) Speak() string { return "meow" }

func (Cat) Extra() {}

type Outsider struct{}

func (Outsider) whisper() string { return "psst" }
`,
	})
	parsedByRelMap := exactutil.IndexByRelativePath(repo, parsedFiles)
	fset := token.NewFileSet()
	files := loadFiles(repo, goFiles, parsedByRelMap, fset)
	applier := &implApplier{
		repoPath: repo, fset: fset, parsedByRel: parsedByRelMap,
		applied: map[string]bool{}, cleanPackages: map[string]bool{},
	}
	emitASTImplementsFallback(fset, files, applier)

	parsed := parsedByRel(t, repo, parsedFiles, "a.go")
	dog := exactutil.FindByNameLine(parsed, "structs", "Dog", 0)
	if got := exactutil.StringList(dog["implemented_interfaces"]); !hasString(got, "Speaker") {
		t.Fatalf("Dog implemented = %v, want Speaker via fallback", got)
	}
	broken := exactutil.FindByNameLine(parsed, "structs", "Broken", 0)
	if got := exactutil.StringList(broken["implemented_interfaces"]); hasString(got, "Speaker") {
		t.Fatalf("Broken implemented = %v, signature mismatch must be rejected", got)
	}
	cat := exactutil.FindByNameLine(parsed, "structs", "Cat", 0)
	if got := exactutil.StringList(cat["implemented_interfaces"]); hasString(got, "Embedded") {
		t.Fatalf("Cat implemented = %v, embedded interface must be rejected in fallback", got)
	}
	if got := exactutil.StringList(cat["implemented_interfaces"]); !hasString(got, "Speaker") {
		t.Fatalf("Cat implemented = %v, want Speaker (plain interface still matches)", got)
	}
	outsider := exactutil.FindByNameLine(parsed, "structs", "Outsider", 0)
	if got := exactutil.StringList(outsider["implemented_interfaces"]); hasString(got, "Whisperer") {
		t.Fatalf("Outsider implemented = %v, cross-package unexported method must be rejected", got)
	}
	// Clean packages: the fallback must stay silent entirely.
	repo2, parsed2, goFiles2 := writeRepo(t, map[string]string{
		"go.mod": "module example.com/fb\n\ngo 1.26.0\n",
		"a.go": `package fb

type Speaker interface {
	Speak() string
}

type Dog struct{}

func (Dog) Speak() string { return "woof" }
`,
	})
	parsedByRel2 := exactutil.IndexByRelativePath(repo2, parsed2)
	fset2 := token.NewFileSet()
	files2 := loadFiles(repo2, goFiles2, parsedByRel2, fset2)
	applier2 := &implApplier{
		repoPath: repo2, fset: fset2, parsedByRel: parsedByRel2,
		applied:       map[string]bool{},
		cleanPackages: map[string]bool{"example.com/fb": true},
	}
	emitASTImplementsFallback(fset2, files2, applier2)
	parsedClean := parsedByRel(t, repo2, parsed2, "a.go")
	dog2 := exactutil.FindByNameLine(parsedClean, "structs", "Dog", 0)
	if got := exactutil.StringList(dog2["implemented_interfaces"]); len(got) != 0 {
		t.Fatalf("clean-package fallback stamped %v, want silence", got)
	}
}
