// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/runtime/declaration"
	"github.com/eshu-hq/eshu-parser/pythondep"
	rubyparser "github.com/eshu-hq/eshu-parser/ruby"
	"github.com/eshu-hq/eshu-parser/shared"
)

// collectDartRuntimeSnapshot removes private parser evidence before facts persist.
func collectDartRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.DartRuntimeExpected = true
	snapshot.DartRuntime = make(map[string]dartRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["dart_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "dart_runtime_evidence")
		evidence, ok := private.(shared.RuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.DartRuntime[relativePath] = dartRuntimeSnapshot{Extraction: declaration.ExtractDartEvidence(evidence), Digest: evidence.Digest}
	}
}

// collectDotNetRuntimeSnapshot removes private parser evidence before facts persist.
func collectDotNetRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.DotNetRuntimeExpected = true
	snapshot.DotNetRuntime = make(map[string]dotNetRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["dotnet_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "dotnet_runtime_evidence")
		evidence, ok := private.(shared.DotNetRuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.DotNetRuntime[relativePath] = dotNetRuntimeSnapshot{Extraction: declaration.ExtractDotNetEvidence(evidence), Digest: evidence.Digest}
	}
}

// collectElixirRuntimeSnapshot removes private mix.exs parser evidence before
// file facts persist. It keeps the guarded extraction bound to the exact
// source bytes the native Elixir parse read.
func collectElixirRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.ElixirRuntimeExpected = true
	snapshot.ElixirRuntime = make(map[string]elixirRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["elixir_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "elixir_runtime_evidence")
		evidence, ok := private.(shared.RuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.ElixirRuntime[relativePath] = elixirRuntimeSnapshot{Extraction: declaration.ExtractElixirEvidence(evidence), Digest: evidence.Digest}
	}
}

// collectHaskellRuntimeSnapshot removes parser-only evidence and binds its
// extraction to the exact source bytes accepted by the native parser.
func collectHaskellRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.HaskellRuntimeExpected = true
	snapshot.HaskellRuntime = make(map[string]haskellRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["haskell_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "haskell_runtime_evidence")
		evidence, ok := private.(shared.RuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.HaskellRuntime[relativePath] = haskellRuntimeSnapshot{Extraction: declaration.ExtractHaskellEvidence(evidence), Digest: evidence.Digest}
	}
}

// collectIACRuntimeSnapshot removes parser-only evidence and binds its
// extraction to the exact source bytes accepted by the native parser.
func collectIACRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.IACRuntimeExpected = true
	snapshot.IACRuntime = make(map[string]iacRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["iac_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "iac_runtime_evidence")
		evidence, ok := private.(shared.RuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.IACRuntime[relativePath] = iacRuntimeSnapshot{Extraction: declaration.ExtractIACEvidence(evidence), Digest: evidence.Digest}
	}
}

// collectJVMRuntimeSnapshot removes parser-only version evidence before file
// payloads reach durable facts and binds each extraction to the source digest.
func collectJVMRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.JVMRuntimeExpected = true
	snapshot.JVMRuntime = make(map[string]jvmRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["jvm_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "jvm_runtime_evidence")
		evidence, ok := private.(shared.RuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.JVMRuntime[relativePath] = jvmRuntimeSnapshot{Extraction: declaration.ExtractJVMEvidence(evidence), Digest: evidence.Digest}
	}
}

// collectPythonRuntimeSnapshot removes parser-private evidence before the
// parsed file can become a durable file fact.
func collectPythonRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.PythonRuntimeExpected = true
	snapshot.PythonRuntime = make(map[string]pythonRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["python_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "python_runtime_evidence")
		evidence, ok := private.(pythondep.PythonRuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.PythonRuntime[relativePath] = pythonRuntimeSnapshot{
			Extraction: declaration.ExtractPythonEvidence(evidence), Digest: evidence.Digest,
		}
	}
}

// collectRubyRuntimeSnapshot removes private parser evidence before file facts persist.
func collectRubyRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.RubyRuntimeExpected = true
	snapshot.RubyRuntime = make(map[string]rubyRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["ruby_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "ruby_runtime_evidence")
		evidence, ok := private.(rubyparser.RubyRuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.RubyRuntime[relativePath] = rubyRuntimeSnapshot{Extraction: declaration.ExtractRubyEvidence(evidence), Digest: evidence.Digest}
	}
}

func collectRustRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.RustRuntimeExpected = true
	snapshot.RustRuntime = make(map[string]rustRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["rust_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "rust_runtime_evidence")
		evidence, ok := private.(shared.RuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.RustRuntime[relativePath] = rustRuntimeSnapshot{Extraction: declaration.ExtractRustEvidence(evidence), Digest: evidence.Digest}
	}
}

// collectSwiftRuntimeSnapshot removes private Package.swift tools-version
// evidence before file facts persist.
func collectSwiftRuntimeSnapshot(repoPath string, parsedFiles []map[string]any, snapshot *RepositorySnapshot) {
	snapshot.SwiftRuntimeExpected = true
	snapshot.SwiftRuntime = make(map[string]swiftRuntimeSnapshot)
	for _, parsed := range parsedFiles {
		private, present := parsed["swift_runtime_evidence"]
		if !present {
			continue
		}
		delete(parsed, "swift_runtime_evidence")
		evidence, ok := private.(shared.RuntimeEvidence)
		if !ok {
			continue
		}
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(parsed, "path"))
		snapshot.SwiftRuntime[relativePath] = swiftRuntimeSnapshot{Extraction: declaration.ExtractSwiftEvidence(evidence), Digest: evidence.Digest}
	}
}
