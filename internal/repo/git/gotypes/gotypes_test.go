// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

// writeRepo writes files into a temp repo and returns (repo, parsedFiles,
// goFiles) with parsed entities derived from the real Go AST so line spans
// match what the tree-sitter parser would emit.
func writeRepo(t *testing.T, files map[string]string) (string, []map[string]any, []string) {
	t.Helper()
	repo := t.TempDir()
	var parsedFiles []map[string]any
	var goFiles []string
	for rel, body := range files {
		abs := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		goFiles = append(goFiles, abs)
		parsedFiles = append(parsedFiles, parsedFor(t, abs, body))
	}
	return repo, parsedFiles, goFiles
}

func parsedFor(t *testing.T, abs string, body string) map[string]any {
	t.Helper()
	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, abs, body, parser.ParseComments)
	if err != nil && node == nil {
		t.Fatalf("parse fixture %s: %v", abs, err)
	}
	parsed := map[string]any{"path": abs, "lang": "go"}
	add := func(bucket string, name string, node ast.Node) {
		start := fset.Position(node.Pos()).Line
		end := fset.Position(node.End()).Line
		items, _ := parsed[bucket].([]map[string]any)
		parsed[bucket] = append(items, map[string]any{
			"name": name, "line_number": start, "end_line": end,
		})
	}
	for _, decl := range node.Decls {
		switch typed := decl.(type) {
		case *ast.FuncDecl:
			add("functions", typed.Name.Name, typed)
		case *ast.GenDecl:
			for _, spec := range typed.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				bucket := "structs"
				if _, isIface := ts.Type.(*ast.InterfaceType); isIface {
					bucket = "interfaces"
				}
				add(bucket, ts.Name.Name, ts)
			}
		}
	}
	return parsed
}

func parsedByRel(t *testing.T, repo string, parsedFiles []map[string]any, rel string) map[string]any {
	t.Helper()
	parsed := exactutil.IndexByRelativePath(repo, parsedFiles)[rel]
	if parsed == nil {
		t.Fatalf("parsed file %s not found", rel)
	}
	return parsed
}

func hasString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

const cleanSource = `package clean

type Speaker interface {
	Speak() string
}

type Dog struct{}

func (Dog) Speak() string { return sound() }

func sound() string { return "woof" }

func Call() string {
	var s Speaker = Dog{}
	return s.Speak()
}
`

func TestRunCleanRepoExactCoverage(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/clean\n\ngo 1.26.0\n",
		"a.go":   cleanSource,
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	if !result.Ran {
		t.Fatal("Run did not run")
	}
	if !result.CoveredFiles["a.go"] {
		t.Fatalf("covered = %v, blockers = %v, want a.go covered", result.CoveredFiles, result.FileBlockers)
	}
	if len(result.ScopeBlockers) != 0 {
		t.Fatalf("scope blockers = %v, want none", result.ScopeBlockers)
	}
	parsed := parsedByRel(t, repo, parsedFiles, "a.go")
	dog := exactutil.FindByNameLine(parsed, "structs", "Dog", 0)
	if dog == nil {
		t.Fatal("Dog struct entity missing")
	}
	if got := exactutil.StringList(dog["implemented_interfaces"]); !hasString(got, "Speaker") {
		t.Fatalf("implemented_interfaces = %v, want Speaker", got)
	}
	if got := exactutil.PayloadString(dog, "implemented_interfaces_resolution_method"); got != "compiler_type_check" {
		t.Fatalf("implements method = %q, want compiler_type_check", got)
	}
	if dog["exact_resolution_covered"] != true ||
		exactutil.PayloadString(dog, "exact_resolution_source") != "go_types" {
		t.Fatalf("dog exact stamps = %v", dog)
	}
	speak := exactutil.FindByNameLine(parsed, "functions", "Speak", 0)
	if !hasString(exactutil.StringList(speak["dead_code_root_kinds"]), "go.interface_method_implementation") {
		t.Fatalf("Speak root kinds = %v", speak["dead_code_root_kinds"])
	}
	foundCall := false
	for _, edge := range exactutil.Edges(parsed) {
		if exactutil.PayloadString(edge, "resolution_method") != "compiler_type_check" {
			t.Fatalf("go/types edge resolution_method = %v, want compiler_type_check", edge)
		}
		if exactutil.PayloadString(edge, "callee_name") == "sound" &&
			exactutil.PayloadString(edge, "relationship_type") == "CALLS" {
			foundCall = true
		}
	}
	if !foundCall {
		t.Fatalf("no compiler_type_check CALLS edge to sound in %v", exactutil.Edges(parsed))
	}
}

func TestRunIncompleteAndSCIPClearing(t *testing.T) {
	t.Parallel()
	source := `package inc

import (
	"reflect"

	missing "example.com/totally/missing"
)

func Use() string {
	_ = reflect.ValueOf(1).MethodByName("X")
	return missing.Foo()
}
`
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/inc\n\ngo 1.26.0\n",
		"a.go":   source,
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	blockers := result.FileBlockers["a.go"]
	if !hasString(blockers, BlockerTypesIncomplete) || !hasString(blockers, BlockerReflectionUnresolved) {
		t.Fatalf("blockers = %v, want incomplete + reflection", blockers)
	}
	if result.CoveredFiles["a.go"] {
		t.Fatal("incomplete file must not be go_types covered")
	}

	repo2, parsed2, goFiles2 := writeRepo(t, map[string]string{
		"go.mod": "module example.com/inc\n\ngo 1.26.0\n",
		"a.go":   source,
	})
	cleared := Run(Input{
		RepoPath: repo2, ParsedFiles: parsed2, GoFiles: goFiles2,
		SCIPCovered: map[string]bool{"a.go": true},
	})
	blockers = cleared.FileBlockers["a.go"]
	if hasString(blockers, BlockerTypesIncomplete) {
		t.Fatalf("SCIP coverage must clear incomplete, blockers = %v", blockers)
	}
	if !hasString(blockers, BlockerReflectionUnresolved) {
		t.Fatalf("SCIP coverage must preserve reflection blocker, blockers = %v", blockers)
	}
	if !hasString(cleared.ScopeBlockers, BlockerReflectionUnresolved) ||
		hasString(cleared.ScopeBlockers, BlockerTypesIncomplete) {
		t.Fatalf("scope blockers = %v", cleared.ScopeBlockers)
	}
	parsed := parsedByRel(t, repo2, parsed2, "a.go")
	use := exactutil.FindByNameLine(parsed, "functions", "Use", 0)
	if !hasString(exactutil.StringList(use["exactness_blockers"]), BlockerReflectionUnresolved) {
		t.Fatalf("entity exactness_blockers = %v", use["exactness_blockers"])
	}
	if !hasString(exactutil.StringList(use["scope_exactness_blockers"]), BlockerReflectionUnresolved) {
		t.Fatalf("entity scope_exactness_blockers = %v", use["scope_exactness_blockers"])
	}
}

func TestRunBlockerTaxonomy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		files map[string]string
		want  string
		rel   string
	}{
		{"unsafe", map[string]string{"a.go": "package x\n\nimport _ \"unsafe\"\n\nfunc F() {}\n"}, BlockerUnsafePointer, "a.go"},
		{"cgo", map[string]string{"a.go": "package x\n\nimport \"C\"\n\nfunc F() {}\n"}, BlockerCgoUnresolved, "a.go"},
		{"buildtag", map[string]string{"a.go": "//go:build nevermatchtag\n\npackage x\n\nfunc F() {}\n"}, BlockerBuildTagExcluded, "a.go"},
		{"plusbuild", map[string]string{"a.go": "// +build nevermatchtag\n\npackage x\n\nfunc F() {}\n"}, BlockerBuildTagExcluded, "a.go"},
		{"linkname", map[string]string{"a.go": "package x\n\nimport _ \"unsafe\"\n\n//go:linkname F other.F\nfunc F() {}\n"}, BlockerAssemblyUnresolved, "a.go"},
		{"assembly file", map[string]string{
			"a.go": "package x\n\nfunc F() {}\n", "a.s": "// asm\n",
		}, BlockerAssemblyUnresolved, "a.go"},
		{"unmodeled grpc", map[string]string{"a.go": "package x\n\nimport _ \"google.golang.org/grpc\"\n\nfunc F() {}\n"}, BlockerUnmodeledFramework, "a.go"},
		{"unmodeled mux", map[string]string{"a.go": "package x\n\nimport _ \"github.com/gorilla/mux\"\n\nfunc F() {}\n"}, BlockerUnmodeledFramework, "a.go"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"go.mod": "module example.com/x\n\ngo 1.26.0\n"}
			for key, value := range tc.files {
				files[key] = value
			}
			repo, parsedFiles, goFiles := writeRepo(t, files)
			result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
			if !hasString(result.FileBlockers[tc.rel], tc.want) {
				t.Fatalf("file blockers = %v, want %s", result.FileBlockers, tc.want)
			}
			if !hasString(result.ScopeBlockers, tc.want) {
				t.Fatalf("scope blockers = %v, want %s", result.ScopeBlockers, tc.want)
			}
		})
	}
}

func TestRunFilenameSuffixExcluded(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("windows suffix matches host GOOS")
	}
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod":         "module example.com/x\n\ngo 1.26.0\n",
		"a.go":           "package x\n\nfunc F() {}\n",
		"b_windows.go":   "package x\n\nfunc G() {}\n",
		"c_linux_arm.go": "package x\n\nfunc H() {}\n",
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	if !hasString(result.FileBlockers["b_windows.go"], BlockerBuildTagExcluded) {
		t.Fatalf("b_windows.go blockers = %v", result.FileBlockers)
	}
	if runtime.GOARCH != "arm" && !hasString(result.FileBlockers["c_linux_arm.go"], BlockerBuildTagExcluded) {
		t.Fatalf("c_linux_arm.go blockers = %v", result.FileBlockers)
	}
	if result.CoveredFiles["b_windows.go"] {
		t.Fatal("excluded file must not be covered")
	}
}

func TestRunFrameworkAndTestRoots(t *testing.T) {
	t.Parallel()
	handlers := `package web

import (
	"github.com/gin-gonic/gin"
	"github.com/labstack/echo/v4"
	"github.com/gofiber/fiber/v2"
)

func GinHandler(c *gin.Context) {}

func EchoHandler(c echo.Context) error { return nil }

func FiberHandler(c *fiber.Ctx) error { return nil }

func RegisterGin(r *gin.Engine) { r.GET("/g", GinHandler) }

func RegisterEcho(e *echo.Echo) { e.POST("/e", EchoHandler) }

func RegisterFiber(a *fiber.App) { a.Use(FiberHandler) }
`
	tests := `package web

import "testing"

func TestThing(t *testing.T) {}

func BenchmarkThing(b *testing.B) {}

func FuzzThing(f *testing.F) {}

func ExampleThing() {}

func TestMain(m *testing.M) {}
`
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod":           "module example.com/web\n\ngo 1.26.0\n",
		"handlers.go":      handlers,
		"handlers_test.go": tests,
	})
	Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})

	parsed := parsedByRel(t, repo, parsedFiles, "handlers.go")
	checkRoot := func(name string, kind string, framework string) {
		t.Helper()
		item := exactutil.FindByNameLine(parsed, "functions", name, 0)
		if item == nil {
			t.Fatalf("function %s missing", name)
		}
		if !hasString(exactutil.StringList(item["dead_code_root_kinds"]), kind) {
			t.Fatalf("%s root kinds = %v, want %s", name, item["dead_code_root_kinds"], kind)
		}
		if got := exactutil.PayloadString(item, "framework"); got != framework {
			t.Fatalf("%s framework = %q, want %q", name, got, framework)
		}
	}
	checkRoot("GinHandler", "go.gin_handler", "gin")
	checkRoot("EchoHandler", "go.echo_handler", "echo")
	checkRoot("FiberHandler", "go.fiber_handler", "fiber")

	testParsed := parsedByRel(t, repo, parsedFiles, "handlers_test.go")
	wantKinds := map[string]string{
		"TestThing":      "go.test_function",
		"BenchmarkThing": "go.benchmark_function",
		"FuzzThing":      "go.fuzz_function",
		"ExampleThing":   "go.example_function",
		"TestMain":       "go.test_main_function",
	}
	for name, kind := range wantKinds {
		item := exactutil.FindByNameLine(testParsed, "functions", name, 0)
		if item == nil {
			t.Fatalf("test function %s missing", name)
		}
		if !hasString(exactutil.StringList(item["dead_code_root_kinds"]), kind) {
			t.Fatalf("%s root kinds = %v, want %s", name, item["dead_code_root_kinds"], kind)
		}
	}
}

func TestRunCrossPackageEdgesAndExternalTestPackage(t *testing.T) {
	t.Parallel()
	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/multi\n\ngo 1.26.0\n",
		"lib/lib.go": `package lib

func Hello() string { return "hi" }
`,
		"app/app.go": `package app

import "example.com/multi/lib"

func Run() string { return lib.Hello() }
`,
		"lib/lib_test.go": `package lib_test

import "example.com/multi/lib"

func Check() string { return lib.Hello() }
`,
	})
	result := Run(Input{RepoPath: repo, ParsedFiles: parsedFiles, GoFiles: goFiles})
	if !result.CoveredFiles["app/app.go"] || !result.CoveredFiles["lib/lib.go"] {
		t.Fatalf("covered = %v, blockers = %v", result.CoveredFiles, result.FileBlockers)
	}
	app := parsedByRel(t, repo, parsedFiles, "app/app.go")
	found := false
	for _, edge := range exactutil.Edges(app) {
		if exactutil.PayloadString(edge, "callee_name") == "Hello" &&
			exactutil.PayloadString(edge, "relationship_type") == "CALLS" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cross-package CALLS edge missing: %v", exactutil.Edges(app))
	}
}

func TestEnabledFlagTriState(t *testing.T) {
	t.Parallel()
	if !EnabledFlag(nil) {
		t.Fatal("nil must mean enabled")
	}
	tru, fals := true, false
	if !EnabledFlag(&tru) || EnabledFlag(&fals) {
		t.Fatal("explicit values must win")
	}
}

func TestRunNoGoFiles(t *testing.T) {
	t.Parallel()
	result := Run(Input{RepoPath: t.TempDir()})
	if result.Ran {
		t.Fatal("pass must not run without Go files")
	}
}
