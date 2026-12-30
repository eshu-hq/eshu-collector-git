// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import "testing"

func TestParseKCLModPackage(t *testing.T) {
	t.Parallel()

	t.Run("double-quoted package fields ignore dependencies section", func(t *testing.T) {
		t.Parallel()

		mod := `[package]
name = "s3-bucket" # inline comment
version = "v0.0.2"

[dependencies]
name = "other-dep"
version = "9.9.9"
`
		name, version := ParseKCLModPackage(mod)
		if name != "s3-bucket" || version != "v0.0.2" {
			t.Fatalf("ParseKCLModPackage() = (%q, %q), want (%q, %q)", name, version, "s3-bucket", "v0.0.2")
		}
	})

	t.Run("single-quoted fields and malformed quotes", func(t *testing.T) {
		t.Parallel()

		mod := "[package]\r\nname = 'github-oidc-role'\r\nversion = '0.0.4'\r\n"
		name, version := ParseKCLModPackage(mod)
		if name != "github-oidc-role" || version != "0.0.4" {
			t.Fatalf("ParseKCLModPackage() = (%q, %q), want (%q, %q)", name, version, "github-oidc-role", "0.0.4")
		}

		bad := "[package]\nname = \"a\" + \"b\"\nversion = 'x' 'y'\n"
		bName, bVer := ParseKCLModPackage(bad)
		if bName != "" || bVer != "" {
			t.Fatalf("malformed quotes returned (%q, %q), want empty", bName, bVer)
		}
	})

	t.Run("array-of-tables header does not match [package]", func(t *testing.T) {
		t.Parallel()

		name, version := ParseKCLModPackage("[[package]]\nname = \"wrong\"\nversion = \"1.0.0\"\n")
		if name != "" || version != "" {
			t.Fatalf("[[package]] returned (%q, %q), want empty", name, version)
		}
	})

	t.Run("escaped triple quotes, cross-quoted delimiters, and duplicate keys", func(t *testing.T) {
		t.Parallel()

		spoof := "[notes]\ndesc = \"\"\"\nescaped \\\"\\\"\\\"\n[package]\nname = \"spoofed\"\nversion = \"9.9.9\"\n\"\"\"\n"
		if name, ver := ParseKCLModPackage(spoof); name != "" || ver != "" {
			t.Fatalf("escaped triple-quote spoof returned (%q, %q), want empty", name, ver)
		}

		crossQuoted := "[notes]\ndescription = \"avoid ''' inside double quotes\"\n\n[package]\nname = \"real-mod\"\nversion = \"0.2.0\"\n"
		if name, ver := ParseKCLModPackage(crossQuoted); name != "real-mod" || ver != "0.2.0" {
			t.Fatalf("cross-quoted delimiter returned (%q, %q), want (real-mod, 0.2.0)", name, ver)
		}

		dup := "[package]\nname = \"a\"\nname = \"\"\"b\"\"\"\nversion = \"1.0.0\"\n"
		if name, ver := ParseKCLModPackage(dup); name != "" || ver != "" {
			t.Fatalf("duplicate name returned (%q, %q), want empty", name, ver)
		}
	})
}

func TestParseExternalKCLArtifactAndMatching(t *testing.T) {
	t.Parallel()

	cases := []struct {
		ref      string
		wantName string
		wantTag  string
		wantOK   bool
	}{
		{"oci://registry.example.org/platform/kcl-s3-bucket:v0.0.1", "kcl-s3-bucket", "v0.0.1", true},
		{"oci://registry.example.org:5000/platform/kcl-s3-bucket:v1.2.3", "kcl-s3-bucket", "v1.2.3", true},
		{"oci://registry.example.org/platform/kcl-s3-bucket@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "kcl-s3-bucket", "", true},
		{"oci://registry.example.org/platform/kcl-s3-bucket:v0.0.2@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "kcl-s3-bucket", "v0.0.2", true},
		{"git::https://github.com/org/kcl-s3-bucket.git", "kcl-s3-bucket", "", true},
		{"git::https://github.com/org/kcl-s3-bucket.git//kcl", "kcl-s3-bucket", "", true},
		{"git@github.com:org/kcl-s3-bucket.git", "kcl-s3-bucket", "", true},
		{"git::git@github.com:org/kcl-s3-bucket.git", "kcl-s3-bucket", "", true},
		{"oci://registry.example.org", "", "", false},
		{"oci://registry.example.org/org/:v1.0.0", "", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		name, tag, ok := ParseExternalKCLArtifact(tc.ref)
		if ok != tc.wantOK || name != tc.wantName || tag != tc.wantTag {
			t.Errorf("ParseExternalKCLArtifact(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.ref, name, tag, ok, tc.wantName, tc.wantTag, tc.wantOK)
		}
	}

	if HasKCLVersionDrift("v0.0.4", "0.0.4") {
		t.Error("v0.0.4 vs 0.0.4 must not report drift")
	}
	if !HasKCLVersionDrift("v0.0.1", "v0.0.2") {
		t.Error("v0.0.1 vs v0.0.2 must report drift")
	}
	if HasKCLVersionDrift("", "v0.0.2") {
		t.Error("empty ref tag must not report drift")
	}
	if !KCLArtifactMatchesPackage("kcl-s3-bucket", "s3-bucket") {
		t.Error("kcl-s3-bucket must match s3-bucket")
	}
	if !KCLArtifactMatchesPackage("s3-bucket", "s3-bucket") {
		t.Error("exact match must succeed")
	}
	if KCLArtifactMatchesPackage("kcl-other", "s3-bucket") {
		t.Error("mismatched artifact must fail closed")
	}
}
