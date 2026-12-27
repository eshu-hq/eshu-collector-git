// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package scipprebuilt

import (
	"bufio"
	"io"
	"os"
)

// knownFiles returns line bounds for every known repo file: parsed files
// and caller-supplied line counts first, then disk line counts (read via
// os.Root so repo-relative paths cannot escape the root) for the rest.
func knownFiles(repoPath string, parsedByRel map[string]map[string]any, lineCounts map[string]int, repoFiles []string) map[string]int {
	known := map[string]int{}
	for rel := range parsedByRel {
		known[rel] = lineCounts[rel]
	}
	for rel, count := range lineCounts {
		if _, ok := known[rel]; !ok || count > 0 {
			known[rel] = count
		}
	}
	var needDisk []string
	for _, rel := range repoFiles {
		rel = normalizeDocPath(rel)
		if rel == "" || rel == "." {
			continue
		}
		if count, ok := known[rel]; ok && count > 0 {
			continue
		}
		needDisk = append(needDisk, rel)
	}
	if len(needDisk) == 0 {
		return known
	}
	root, err := os.OpenRoot(canonicalPath(repoPath))
	if err != nil {
		return known
	}
	defer func() { _ = root.Close() }()
	for _, rel := range needDisk {
		if count, ok := diskLineCount(root, rel); ok && count > 0 {
			known[rel] = count
		}
	}
	return known
}

func diskLineCount(root *os.Root, rel string) (int, bool) {
	f, err := root.Open(rel)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	count := 0
	lastByte := byte('\n')
	buf := make([]byte, 32<<10)
	reader := bufio.NewReader(f)
	for {
		n, readErr := reader.Read(buf)
		for _, b := range buf[:n] {
			if b == '\n' {
				count++
			}
			lastByte = b
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return 0, false
		}
		if n == 0 {
			break
		}
	}
	if count == 0 && info.Size() == 0 {
		return 0, true
	}
	if lastByte != '\n' && info.Size() > 0 {
		count++
	}
	return count, true
}
