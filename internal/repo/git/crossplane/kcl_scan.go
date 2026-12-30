// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-parser/shared"
	esyaml "github.com/eshu-hq/eshu-parser/yaml"
)

func scanKCLDirResourceNamesWithCaps(
	ctx context.Context,
	realRepoRoot string,
	kclDir string,
	pathRules discovery.PathRules,
	eshuIgnored func(string) bool,
	maxFiles int,
	maxTotalBytes int64,
	logger *slog.Logger,
) ([]string, error) {
	var collected []string
	scannedFiles := 0
	var scannedBytes int64
	capHit := false

	walkErr := filepath.WalkDir(kclDir, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return nil
		}
		name := d.Name()
		lowerName := strings.ToLower(name)
		if d.IsDir() {
			if path != kclDir {
				if strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				if _, excluded := excludedKCLDirSegments[lowerName]; excluded {
					return filepath.SkipDir
				}
			}
			return nil
		}
		// Skip symlinks, FIFOs, sockets, and devices without opening them.
		if !d.Type().IsRegular() {
			return nil
		}
		if !strings.HasSuffix(lowerName, ".k") || strings.HasSuffix(lowerName, "_test.k") {
			return nil
		}
		resolvedFile, relPath, ok := resolvePathInsideRootWithRel(realRepoRoot, path)
		if !ok {
			return nil
		}
		if pathRules.ExcludesFile(relPath) || (eshuIgnored != nil && eshuIgnored(resolvedFile)) {
			return nil
		}
		if scannedFiles >= maxFiles || scannedBytes >= maxTotalBytes {
			capHit = true
			return fs.SkipAll
		}
		scannedFiles++
		remaining := maxTotalBytes - scannedBytes
		fileCap := min(shared.SourceReadCap(), remaining)
		if fileCap <= 0 {
			capHit = true
			return fs.SkipAll
		}
		body, readOK := readBoundedFile(resolvedFile, fileCap)
		if !readOK {
			if info, statErr := os.Stat(resolvedFile); statErr == nil && info.Mode().IsRegular() && info.Size() > fileCap {
				capHit = true
			}
			return nil
		}
		scannedBytes += int64(len(body))
		collected = append(collected, esyaml.ExtractCrossplaneKCLResourceNames(string(body))...)
		return nil
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if walkErr != nil {
		return nil, walkErr
	}
	if capHit && logger != nil {
		logger.WarnContext(
			ctx,
			"Crossplane KCL module scan hit budget cap",
			slog.Int("scanned_files", scannedFiles),
			slog.Int64("scanned_bytes", scannedBytes),
			slog.Int("max_files", maxFiles),
			slog.Int64("max_bytes", maxTotalBytes),
		)
	}
	if len(collected) == 0 {
		return nil, nil
	}
	return mergeSortedUniqueNames(nil, collected), nil
}

func resolvePathInsideRoot(realRepoRoot, targetPath string) (string, bool) {
	resolved, _, ok := resolvePathInsideRootWithRel(realRepoRoot, targetPath)
	return resolved, ok
}

func resolvePathInsideRootWithRel(realRepoRoot, targetPath string) (resolved, relSlash string, ok bool) {
	resolved, err := filepath.EvalSymlinks(filepath.Clean(targetPath))
	if err != nil {
		return "", "", false
	}
	rel, err := filepath.Rel(realRepoRoot, resolved)
	if err != nil {
		return "", "", false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	return resolved, filepath.ToSlash(rel), true
}

// readBoundedFile checks os.Stat before opening so a FIFO or other non-regular
// filesystem entry can never block os.Open, then re-checks f.Stat on the open
// descriptor and reads at most maxBytes bytes.
func readBoundedFile(path string, maxBytes int64) ([]byte, bool) {
	clean := filepath.Clean(path)
	preInfo, err := os.Stat(clean)
	if err != nil || !preInfo.Mode().IsRegular() || preInfo.Size() > maxBytes {
		return nil, false
	}
	f, err := os.Open(clean) // #nosec G304 -- caller verified path resolves inside realRepoRoot and preInfo confirmed regular file
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return nil, false
	}
	return data, true
}

func splitCommaResourceNames(joined string) []string {
	if strings.TrimSpace(joined) == "" {
		return nil
	}
	parts := strings.Split(joined, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func mergeSortedUniqueNames(existing, added []string) []string {
	combined := make([]string, 0, len(existing)+len(added))
	combined = append(combined, existing...)
	combined = append(combined, added...)
	sort.Strings(combined)
	return slices.Compact(combined)
}
