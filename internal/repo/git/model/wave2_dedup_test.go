// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package model

import "testing"

// TestFirstNonEmptyStringTrimsAndPrefersFirst verifies that surrounding
// whitespace is trimmed, the first value with non-blank content wins, and
// all-blank input yields "".
func TestFirstNonEmptyStringTrimsAndPrefersFirst(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input []string
		want  string
	}{
		{name: "no values", input: nil, want: ""},
		{name: "single empty", input: []string{""}, want: ""},
		{name: "whitespace only", input: []string{"", "   ", "\t\n\r "}, want: ""},
		{name: "first wins", input: []string{"alpha", "beta"}, want: "alpha"},
		{name: "blank skipped", input: []string{"", " \t\n ", "beta", "alpha"}, want: "beta"},
		{name: "trims winner", input: []string{" ", "  padded\t\n", "fallback"}, want: "padded"},
		{name: "last value fallback", input: []string{"", " ", "last"}, want: "last"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := FirstNonEmptyString(tc.input...); got != tc.want {
				t.Fatalf("FirstNonEmptyString(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}
