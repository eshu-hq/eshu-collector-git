// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

// F1: go.work escapes and symlinked module files must never be read.
func TestLoaderRejectsWorkAndModuleEscapes(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "go.mod"), []byte("module evil.example/outside\n\ngo 1.26.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "go.work"), []byte("go 1.26.0\n\nuse "+outside+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		setup func(repo string) *loader
	}{
		{"relative escape", func(repo string) *loader {
			rel, err := filepath.Rel(repo, outside)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, "go.work"), []byte("go 1.26.0\n\nuse "+filepath.ToSlash(rel)+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			l := newLoader(repo, token.NewFileSet())
			l.loadWork()
			return l
		}},
		{"absolute escape", func(repo string) *loader {
			if err := os.WriteFile(filepath.Join(repo, "go.work"), []byte("go 1.26.0\n\nuse "+outside+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			l := newLoader(repo, token.NewFileSet())
			l.loadWork()
			return l
		}},
		{"symlinked go.work", func(repo string) *loader {
			if err := os.Symlink(filepath.Join(outside, "go.work"), filepath.Join(repo, "go.work")); err != nil {
				t.Fatal(err)
			}
			l := newLoader(repo, token.NewFileSet())
			l.loadWork()
			return l
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := t.TempDir()
			l := tc.setup(repo)
			defer l.close()
			if len(l.workUses) != 0 {
				t.Fatalf("workUses = %+v, want none (escape must be rejected)", l.workUses)
			}
		})
	}
	t.Run("symlinked go.mod", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		if err := os.Symlink(filepath.Join(outside, "go.mod"), filepath.Join(repo, "go.mod")); err != nil {
			t.Fatal(err)
		}
		l := newLoader(repo, token.NewFileSet())
		defer l.close()
		if mod := l.readModule(l.repoPath); mod != nil {
			t.Fatalf("readModule via symlinked go.mod = %+v, want nil", mod)
		}
		if mod := l.readModule(outside); mod != nil {
			t.Fatalf("readModule outside repo = %+v, want nil", mod)
		}
	})
	t.Run("legit module still reads", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/ok\n\ngo 1.26.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		l := newLoader(repo, token.NewFileSet())
		defer l.close()
		mod := l.readModule(l.repoPath)
		if mod == nil || mod.path != "example.com/ok" {
			t.Fatalf("readModule = %+v, want example.com/ok", mod)
		}
	})
}

// F3: a lib_test external test package must not poison importers that sort
// after it.
func TestRunExternalTestPackageDoesNotPoisonLaterImporter(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/multi\n\ngo 1.26.0\n",
		"lib/lib.go": `package lib

func Hello() string { return "hi" }
`,
		"lib/lib_test.go": `package lib_test

import "example.com/multi/lib"

func Check() string { return lib.Hello() }
`,
		"zapp/zapp.go": `package zapp

import "example.com/multi/lib"

func Run() string { return lib.Hello() }
`,
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	if hasString(result.FileBlockers["zapp/zapp.go"], BlockerTypesIncomplete) {
		t.Fatalf("zapp blockers = %v, want no go_types_incomplete", result.FileBlockers)
	}
	if !result.CoveredFiles["zapp/zapp.go"] || !result.CoveredFiles["lib/lib.go"] {
		t.Fatalf("covered = %v blockers=%v, want zapp and lib covered", result.CoveredFiles, result.FileBlockers)
	}
}

// F5: a same-named method with the wrong signature must not be stamped as
// implementing the interface, in a cleanly checked package.
func TestRunBrokenSignatureDoesNotImplement(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/clean\n\ngo 1.26.0\n",
		"a.go": `package clean

type Speaker interface {
	Speak() string
}

type Dog struct{}

func (Dog) Speak() string { return "woof" }

type Broken struct{}

func (Broken) Speak(n int) string { return "nope" }
`,
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	if !result.CoveredFiles["a.go"] {
		t.Fatalf("covered=%v blockers=%v, want clean", result.CoveredFiles, result.FileBlockers)
	}
	parsed := parsedByRel(t, repo, parsedFiles, "a.go")
	broken := exactutil.FindByNameLine(parsed, "structs", "Broken", 0)
	if broken == nil {
		t.Fatal("Broken entity missing")
	}
	if got := exactutil.StringList(broken["implemented_interfaces"]); hasString(got, "Speaker") {
		t.Fatalf("Broken implemented_interfaces = %v, want no Speaker", got)
	}
	dog := exactutil.FindByNameLine(parsed, "structs", "Dog", 0)
	if got := exactutil.StringList(dog["implemented_interfaces"]); !hasString(got, "Speaker") {
		t.Fatalf("Dog implemented_interfaces = %v, want Speaker (control)", got)
	}
}

// F6: repeated runs must emit edges in identical order.
func TestRunEdgeOrderDeterministic(t *testing.T) {
	t.Parallel()
	source := `package det

const A = 1

const B = 2

var V = 3

type Thing struct{}

func helper1() int { return A }

func helper2() int { return B + V }

func Caller() int {
	f1 := helper1
	f2 := helper2
	_ = Thing{}
	return f1() + f2() + A + B + V
}
`
	serialize := func() string {
		repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
			"go.mod": "module example.com/det\n\ngo 1.26.0\n",
			"a.go":   source,
		})
		Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
		parsed := parsedByRel(t, repo, parsedFiles, "a.go")
		var sb strings.Builder
		for _, edge := range exactutil.Edges(parsed) {
			fmt.Fprintf(&sb, "%s|%s|%d|%s\n",
				exactutil.PayloadString(edge, "caller_symbol"),
				exactutil.PayloadString(edge, "callee_name"),
				exactutil.PayloadInt(edge, "ref_line"),
				exactutil.PayloadString(edge, "relationship_type"))
		}
		return sb.String()
	}
	first := serialize()
	if first == "" {
		t.Fatal("no edges serialized")
	}
	for i := 0; i < 8; i++ {
		if got := serialize(); got != first {
			t.Fatalf("run %d edge order differs:\nfirst:\n%s\ngot:\n%s", i, first, got)
		}
	}
}

func parseConstraintFixture(t *testing.T, source string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, "a.go", source, parser.ParseComments)
	if err != nil || node == nil {
		t.Fatalf("parse: %v", err)
	}
	return fset, node
}

// F7: unix/gc tags, go:build precedence, doc-comment constraints.
func TestFileExcludedByConstraintsRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		source string
		want   bool
		skip   bool
	}{
		{"unix included on unix", "//go:build unix\n\npackage x\n\nfunc F() {}\n", false, !unixGOOS[runtime.GOOS]},
		{"gc included", "//go:build gc\n\npackage x\n\nfunc F() {}\n", false, false},
		{"compiler included", "//go:build " + runtime.Compiler + "\n\npackage x\n\nfunc F() {}\n", false, runtime.Compiler == ""},
		{"windows excluded off windows", "//go:build windows\n\npackage x\n\nfunc F() {}\n", true, runtime.GOOS == "windows"},
		{"nevermatch excluded", "//go:build nevermatchtag\n\npackage x\n\nfunc F() {}\n", true, false},
		{"doc without blank line ignored", "//go:build nevermatchtag\npackage x\n\nfunc F() {}\n", false, false},
		{"go:build wins over +build", "//go:build " + runtime.GOOS + "\n// +build nevermatchtag\n\npackage x\n\nfunc F() {}\n", false, false},
		{"+build alone still applies", "// +build nevermatchtag\n\npackage x\n\nfunc F() {}\n", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.skip {
				t.Skip("host does not match case")
			}
			fset, node := parseConstraintFixture(t, tc.source)
			if got := fileExcludedByConstraints(fset, "a.go", node); got != tc.want {
				t.Fatalf("excluded = %v, want %v", got, tc.want)
			}
		})
	}
	if unixGOOS[runtime.GOOS] && !buildTagSet()["unix"] {
		t.Fatal("buildTagSet must contain unix on a unix GOOS")
	}
	if !buildTagSet()["gc"] {
		t.Fatal("buildTagSet must contain gc")
	}
}

// F8: the stdlib fallback must be pure Go with zero external commands.
// Not parallel: it clears PATH.
func TestStdlibImporterPureGoNoExec(t *testing.T) {
	if build.Default.GOROOT == "" {
		t.Skip("no GOROOT")
	}
	if _, err := os.Stat(filepath.Join(build.Default.GOROOT, "src", "fmt")); err != nil {
		t.Skip("no GOROOT sources")
	}
	t.Setenv("PATH", "")
	imp := newStdlibImporter()
	for _, path := range []string{"fmt", "net/http"} {
		pkg, err := imp.Import(path)
		if err != nil || pkg == nil {
			t.Fatalf("Import(%s) = %v, %v; want pure-Go resolution", path, pkg, err)
		}
		if pkg.Path() != path {
			t.Fatalf("Import(%s).Path = %q", path, pkg.Path())
		}
	}
	if _, err := imp.Import("github.com/example/thirdparty"); err == nil {
		t.Fatal("stdlib importer must reject third-party paths")
	}

	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/std\n\ngo 1.26.0\n",
		"a.go": `package std

import (
	"fmt"
	"net/http"
)

func Use() string { return fmt.Sprint(http.MethodGet) }
`,
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	if hasString(result.FileBlockers["a.go"], BlockerTypesIncomplete) || !result.CoveredFiles["a.go"] {
		t.Fatalf("std imports with empty PATH: covered=%v blockers=%v", result.CoveredFiles, result.FileBlockers)
	}
}

// F12: declaredFuncs skips methods and excluded files.
func TestDeclaredFuncsSkipsMethodsAndExcluded(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/x\n\ngo 1.26.0\n",
		"a.go": `package x

type T struct{}

func (T) Method() {}

func Plain() {}
`,
		"b.go": "//go:build nevermatchtag\n\npackage x\n\nfunc ExcludedFn() {}\n",
	})
	parsedByRelMap := exactutil.IndexByRelativePath(repo, parsedFiles)
	fset := token.NewFileSet()
	files := loadFiles(repo, goFiles, parsedByRelMap, fset)
	declared := declaredFuncs(fset, files)
	bucket := declared["example.com/x"]
	if bucket == nil {
		// Root module import path.
		for key, value := range declared {
			_ = key
			bucket = value
		}
	}
	if _, ok := bucket["Plain"]; !ok {
		t.Fatalf("declared = %v, want Plain", declared)
	}
	if _, ok := bucket["Method"]; ok {
		t.Fatalf("declared must skip methods: %v", bucket)
	}
	if _, ok := bucket["ExcludedFn"]; ok {
		t.Fatalf("declared must skip excluded files: %v", bucket)
	}
}

// F12: qualified route args resolve only in the named package; a
// same-named local function must not be marked.
func TestFrameworkRootsQualifiedArgOnlyNamedPackage(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/web\n\ngo 1.26.0\n",
		"handlers/handlers.go": `package handlers

import "github.com/gin-gonic/gin"

func Handler(c *gin.Context) {}
`,
		"web.go": `package web

import (
	"example.com/web/handlers"

	"github.com/gin-gonic/gin"
)

func Handler() {}

func Register(r *gin.Engine) { r.GET("/x", handlers.Handler) }
`,
	})
	Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	local := parsedByRel(t, repo, parsedFiles, "web.go")
	item := exactutil.FindByNameLine(local, "functions", "Handler", 0)
	if item == nil {
		t.Fatal("local Handler missing")
	}
	if got := exactutil.StringList(item["dead_code_root_kinds"]); len(got) != 0 {
		t.Fatalf("local Handler root kinds = %v, want none (qualified arg is handlers.Handler)", got)
	}
	remote := parsedByRel(t, repo, parsedFiles, "handlers/handlers.go")
	remoteItem := exactutil.FindByNameLine(remote, "functions", "Handler", 0)
	if got := exactutil.StringList(remoteItem["dead_code_root_kinds"]); !hasString(got, "go.gin_handler") {
		t.Fatalf("handlers.Handler root kinds = %v, want go.gin_handler", got)
	}
}

// F12: Testfoo is not a test and a test with results is not a root.
func TestTestRootsNamingAndResultsRules(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/web\n\ngo 1.26.0\n",
		"a_test.go": `package web

import "testing"

func Testfoo(t *testing.T) {}

func TestReturns(t *testing.T) string { return "" }

func TestGood(t *testing.T) {}

func Benchmarkbad(b *testing.B) {}

func BenchmarkGood(b *testing.B) {}
`,
	})
	Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	parsed := parsedByRel(t, repo, parsedFiles, "a_test.go")
	for _, name := range []string{"Testfoo", "TestReturns", "Benchmarkbad"} {
		item := exactutil.FindByNameLine(parsed, "functions", name, 0)
		if got := exactutil.StringList(item["dead_code_root_kinds"]); len(got) != 0 {
			t.Fatalf("%s root kinds = %v, want none", name, got)
		}
	}
	for name, kind := range map[string]string{"TestGood": "go.test_function", "BenchmarkGood": "go.benchmark_function"} {
		item := exactutil.FindByNameLine(parsed, "functions", name, 0)
		if got := exactutil.StringList(item["dead_code_root_kinds"]); !hasString(got, kind) {
			t.Fatalf("%s root kinds = %v, want %s", name, got, kind)
		}
	}
}

// F12: mentioning go:linkname in prose is not the directive.
func TestLinknameProseIsNotBlocker(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/x\n\ngo 1.26.0\n",
		"a.go":   "package x\n\n// This package never uses go:linkname tricks.\nfunc F() {}\n",
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	if hasString(result.FileBlockers["a.go"], BlockerAssemblyUnresolved) {
		t.Fatalf("blockers = %v, want no assembly blocker for prose", result.FileBlockers)
	}
}
