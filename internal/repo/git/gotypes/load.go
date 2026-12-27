// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
)

type importInfo struct {
	path  string
	alias string
}

type fileData struct {
	abs        string
	rel        string
	dir        string
	ast        *ast.File
	pkgName    string
	importPath string
	excluded   bool
	parseErr   bool
	imports    []importInfo
	parsed     map[string]any
	group      *pkgGroup
}

// importAlias returns the local name imports of path use in this file.
func (f *fileData) importAlias(path string) (string, bool) {
	for _, imp := range f.imports {
		if imp.path == path {
			return imp.alias, true
		}
	}
	return "", false
}

func (f *fileData) importPathForAlias(alias string) (string, bool) {
	for _, imp := range f.imports {
		if imp.alias == alias {
			return imp.path, true
		}
	}
	return "", false
}

type moduleInfo struct {
	root string
	path string
}

type loader struct {
	repoPath string // canonicalized repository root
	root     *os.Root
	fset     *token.FileSet
	modules  map[string]*moduleInfo
	workUses []moduleInfo
}

// canonicalDir returns the absolute, symlink-resolved form of dir.
func canonicalDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = filepath.Clean(dir)
	}
	if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

func newLoader(repoPath string, fset *token.FileSet) *loader {
	canonicalRepo := canonicalDir(repoPath)
	l := &loader{repoPath: canonicalRepo, fset: fset, modules: map[string]*moduleInfo{}}
	if root, err := os.OpenRoot(canonicalRepo); err == nil {
		l.root = root
	}
	return l
}

func (l *loader) close() {
	if l.root != nil {
		_ = l.root.Close()
		l.root = nil
	}
}

// readRepoFile reads dir/name strictly inside the canonical repo root via
// os.Root, which rejects ../ traversal and symlink escapes at OS level.
func (l *loader) readRepoFile(dir string, name string) ([]byte, error) {
	if l.root == nil {
		return nil, os.ErrNotExist
	}
	relDir, err := filepath.Rel(l.repoPath, canonicalDir(dir))
	if err != nil || relDir == ".." || strings.HasPrefix(relDir, ".."+string(filepath.Separator)) || filepath.IsAbs(relDir) {
		return nil, os.ErrNotExist
	}
	rel := name
	if relDir != "." {
		rel = filepath.Join(relDir, name)
	}
	return l.root.ReadFile(filepath.ToSlash(rel))
}

func loadFiles(
	repoPath string,
	goFiles []string,
	parsedByRel map[string]map[string]any,
	fset *token.FileSet,
) []*fileData {
	l := newLoader(repoPath, fset)
	defer l.close()
	l.loadWork()
	sorted := append([]string(nil), goFiles...)
	sort.Strings(sorted)
	var out []*fileData
	seen := map[string]bool{}
	for _, abs := range sorted {
		if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
			abs = resolved
		}
		abs = filepath.Clean(abs)
		if seen[abs] || !strings.HasSuffix(strings.ToLower(abs), ".go") {
			continue
		}
		seen[abs] = true
		fd := l.loadOne(abs, parsedByRel)
		if fd != nil {
			out = append(out, fd)
		}
	}
	return out
}

func (l *loader) loadOne(abs string, parsedByRel map[string]map[string]any) *fileData {
	rel, err := filepath.Rel(l.repoPath, abs)
	if err != nil {
		return nil
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	node, parseErr := parser.ParseFile(l.fset, abs, nil, parser.ParseComments)
	fd := &fileData{
		abs: abs, rel: rel, dir: filepath.Dir(abs),
		ast: node, parseErr: parseErr != nil,
		parsed: parsedByRel[rel],
	}
	if node != nil && node.Name != nil {
		fd.pkgName = node.Name.Name
	}
	fd.importPath = l.importPathFor(fd.dir)
	fd.imports = collectImports(node)
	fd.excluded = fileExcludedByConstraints(l.fset, abs, node)
	return fd
}

func collectImports(node *ast.File) []importInfo {
	if node == nil {
		return nil
	}
	var out []importInfo
	for _, imp := range node.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := ""
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if alias == "" {
			alias = defaultImportName(path)
		}
		out = append(out, importInfo{path: path, alias: alias})
	}
	return out
}

func defaultImportName(path string) string {
	parts := strings.Split(path, "/")
	base := parts[len(parts)-1]
	// A major-version element ("/v4") is not the package name in module
	// mode: github.com/labstack/echo/v4 declares package echo.
	if isMajorVersionElement(base) && len(parts) >= 2 {
		base = parts[len(parts)-2]
	}
	return base
}

func isMajorVersionElement(element string) bool {
	if len(element) < 2 || element[0] != 'v' {
		return false
	}
	for _, r := range element[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (l *loader) loadWork() {
	body, err := l.readRepoFile(l.repoPath, "go.work")
	if err != nil {
		return
	}
	workPath := filepath.Join(l.repoPath, "go.work")
	work, err := modfile.ParseWork(workPath, body, nil)
	if err != nil {
		return
	}
	for _, use := range work.Use {
		if use.Path == "" {
			continue
		}
		var dir string
		if filepath.IsAbs(use.Path) {
			dir = canonicalDir(use.Path)
		} else {
			dir = canonicalDir(filepath.Join(l.repoPath, use.Path))
		}
		// A use directive must stay inside the canonical repo root.
		rel, relErr := filepath.Rel(l.repoPath, dir)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		if mod := l.readModule(dir); mod != nil {
			l.workUses = append(l.workUses, *mod)
		}
	}
}

func (l *loader) readModule(dir string) *moduleInfo {
	if l.modules == nil {
		l.modules = map[string]*moduleInfo{}
	}
	if mod, ok := l.modules[dir]; ok {
		return mod
	}
	modPath := filepath.Join(dir, "go.mod")
	body, err := l.readRepoFile(dir, "go.mod")
	if err != nil {
		l.modules[dir] = nil
		return nil
	}
	parsed, err := modfile.Parse(modPath, body, nil)
	if err != nil || parsed.Module == nil {
		l.modules[dir] = nil
		return nil
	}
	mod := &moduleInfo{root: dir, path: parsed.Module.Mod.Path}
	l.modules[dir] = mod
	return mod
}

func (l *loader) moduleFor(dir string) *moduleInfo {
	for current := dir; ; {
		if mod := l.readModule(current); mod != nil {
			return mod
		}
		if current == l.repoPath {
			break
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	for i := range l.workUses {
		use := &l.workUses[i]
		if dir == use.root || strings.HasPrefix(dir, use.root+string(filepath.Separator)) {
			return use
		}
	}
	return nil
}

func (l *loader) importPathFor(dir string) string {
	if mod := l.moduleFor(dir); mod != nil {
		rel, err := filepath.Rel(mod.root, dir)
		if err == nil {
			rel = filepath.ToSlash(filepath.Clean(rel))
			if rel == "." {
				return mod.path
			}
			return mod.path + "/" + rel
		}
	}
	rel, err := filepath.Rel(l.repoPath, dir)
	if err != nil {
		return "local"
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	if rel == "." {
		return "local"
	}
	return "local/" + rel
}

var knownGOOS = map[string]bool{
	"aix": true, "android": true, "darwin": true, "dragonfly": true,
	"freebsd": true, "hurd": true, "illumos": true, "ios": true,
	"js": true, "linux": true, "nacl": true, "netbsd": true,
	"openbsd": true, "plan9": true, "solaris": true, "wasip1": true,
	"windows": true, "zos": true,
}

var knownGOARCH = map[string]bool{
	"386": true, "amd64": true, "arm": true, "arm64": true,
	"loong64": true, "mips": true, "mipsle": true, "mips64": true,
	"mips64le": true, "ppc64": true, "ppc64le": true, "riscv64": true,
	"s390x": true, "wasm": true,
}

var unixGOOS = map[string]bool{
	"linux": true, "darwin": true, "freebsd": true, "netbsd": true,
	"openbsd": true, "dragonfly": true, "solaris": true, "aix": true,
	"illumos": true, "android": true, "ios": true,
}

func buildTagSet() map[string]bool {
	tags := map[string]bool{}
	for _, tag := range build.Default.BuildTags {
		tags[tag] = true
	}
	for _, tag := range build.Default.ReleaseTags {
		tags[tag] = true
	}
	for _, tag := range build.Default.ToolTags {
		tags[tag] = true
	}
	tags[runtime.GOOS] = true
	tags[runtime.GOARCH] = true
	if unixGOOS[runtime.GOOS] {
		tags["unix"] = true
	}
	if runtime.Compiler != "" {
		tags[runtime.Compiler] = true
	}
	tags["gc"] = true
	if build.Default.CgoEnabled {
		tags["cgo"] = true
	}
	return tags
}

// fileExcludedByConstraints reports whether build constraints or filename
// GOOS/GOARCH suffixes exclude the file from a default build.
func fileExcludedByConstraints(fset *token.FileSet, abs string, node *ast.File) bool {
	if filenameExcluded(filepath.Base(abs)) {
		return true
	}
	if node == nil {
		return false
	}
	tags := buildTagSet()
	eval := func(tag string) bool { return tags[tag] }
	packageLine := 0
	if fset != nil && node.Package != token.NoPos {
		packageLine = fset.Position(node.Package).Line
	}
	var plusLines []string
	hasGoBuild := false
	for _, group := range node.Comments {
		if group.Pos() >= node.Package {
			continue
		}
		// A comment group directly abutting the package clause (no blank
		// line) is the package doc comment, not a build constraint.
		if fset != nil && packageLine > 0 {
			if endLine := fset.Position(group.End()).Line; endLine+1 >= packageLine {
				continue
			}
		} else if node.Doc != nil && group == node.Doc {
			continue
		}
		for _, comment := range group.List {
			text := comment.Text
			switch {
			case constraint.IsGoBuild(text):
				hasGoBuild = true
				if expr, err := constraint.Parse(text); err == nil && !expr.Eval(eval) {
					return true
				}
			case constraint.IsPlusBuild(text):
				plusLines = append(plusLines, text)
			}
		}
	}
	// //go:build wins over legacy // +build lines.
	if hasGoBuild {
		return false
	}
	for _, line := range plusLines {
		if expr, err := constraint.Parse(line); err == nil && !expr.Eval(eval) {
			return true
		}
	}
	return false
}

func filenameExcluded(base string) bool {
	name := strings.TrimSuffix(base, ".go")
	name = strings.TrimSuffix(name, "_test")
	parts := strings.Split(name, "_")
	if len(parts) < 2 {
		return false
	}
	last := parts[len(parts)-1]
	if knownGOARCH[last] {
		if last != runtime.GOARCH {
			return true
		}
		if len(parts) >= 3 {
			if goos := parts[len(parts)-2]; knownGOOS[goos] && goos != runtime.GOOS {
				return true
			}
		}
		return false
	}
	if knownGOOS[last] && last != runtime.GOOS {
		return true
	}
	return false
}

func lineOf(fset *token.FileSet, pos token.Pos) int {
	if pos == token.NoPos {
		return 0
	}
	return fset.Position(pos).Line
}

func fileOf(fset *token.FileSet, pos token.Pos) string {
	if pos == token.NoPos {
		return ""
	}
	return fset.Position(pos).Filename
}
