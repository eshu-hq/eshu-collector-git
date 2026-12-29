// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadline

import (
	"errors"
	"strings"
	"testing"
)

// TestFirstErrorLineRedactsCredentials proves firstErrorLine never returns
// URL userinfo, tokens, or passwords from either the git stderr text or the
// err.Error() fallback, because its result lands in logs and span events.
func TestFirstErrorLineRedactsCredentials(t *testing.T) {
	const secret = "s3cr3t-canary-value"
	rows := []struct {
		name   string
		stderr string
		err    error
	}{
		{
			"userinfo in fatal stderr line",
			"fatal: unable to access 'https://deploy:" + secret + "@github.com/org/repo.git/': The requested URL returned error: 403",
			errors.New("exit status 128"),
		},
		{
			"token query parameter in stderr line",
			"error: RPC failed for https://github.com/org/repo.git?access_token=" + secret + "&recursive=1",
			errors.New("exit status 128"),
		},
		{
			"bearer token in stderr line",
			"fatal: Authentication failed: Authorization: Bearer " + secret,
			errors.New("exit status 128"),
		},
		{
			"password assignment in stderr line",
			"fatal: could not read Password for 'https://github.com': password=" + secret,
			errors.New("exit status 128"),
		},
		{
			"userinfo only in err fallback",
			"",
			errors.New("git clone https://deploy:" + secret + "@github.com/org/repo.git: exit status 128"),
		},
		{
			"api key only in err fallback",
			"",
			errors.New("request failed api_key=" + secret),
		},
		{
			"basic auth in stderr line",
			"fatal: Authentication failed: Authorization: Basic " + secret,
			errors.New("exit status 128"),
		},
		{
			"token auth in stderr line",
			"fatal: Authentication failed: Authorization: Token " + secret,
			errors.New("exit status 128"),
		},
		{
			"digest auth in stderr line",
			"fatal: Authentication failed: Authorization: Digest " + secret,
			errors.New("exit status 128"),
		},
		{
			"double-quoted password assignment",
			`fatal: auth failed password="` + secret + `"`,
			errors.New("exit status 128"),
		},
		{
			"single-quoted api key assignment",
			"fatal: auth failed api_key='" + secret + "'",
			errors.New("exit status 128"),
		},
		{
			"colon double-quoted api key assignment",
			`fatal: auth failed api_key: "` + secret + `"`,
			errors.New("exit status 128"),
		},
		{
			"json quoted password object",
			`{"password": "` + secret + `"}`,
			errors.New("exit status 128"),
		},
		{
			"json quoted password object with fatal prefix",
			`fatal: {"password": "` + secret + `"}`,
			errors.New("exit status 128"),
		},
		{
			"json quoted api key after non-sensitive prefix",
			`error: "api_key": "` + secret + `"`,
			errors.New("exit status 128"),
		},
		{
			"single-quoted password key assignment",
			`fatal: 'password': '` + secret + `'`,
			errors.New("exit status 128"),
		},
		{
			"bare basic assignment",
			"fatal: auth failed: basic=" + secret,
			errors.New("exit status 128"),
		},
		{
			"bare bearer assignment",
			"fatal: auth failed: bearer=" + secret,
			errors.New("exit status 128"),
		},
		{
			"bare digest assignment",
			"fatal: auth failed: digest=" + secret,
			errors.New("exit status 128"),
		},
		{
			"colon-form bearer auth value",
			"fatal: Bearer:" + secret,
			errors.New("exit status 128"),
		},
		{
			"colon-form basic auth value",
			"fatal: Basic:" + secret,
			errors.New("exit status 128"),
		},
		{
			"colon-form token auth value",
			"fatal: Token:" + secret,
			errors.New("exit status 128"),
		},
		{
			"colon-form digest auth value",
			"fatal: Digest:" + secret,
			errors.New("exit status 128"),
		},
		{
			"uppercase basic assignment in err fallback",
			"",
			errors.New("BASIC=" + secret),
		},
		{
			"bare json password in err fallback",
			"",
			errors.New(`{"password": "` + secret + `"}`),
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got := firstErrorLine(row.stderr, row.err)
			if strings.Contains(got, secret) {
				t.Fatalf("firstErrorLine() leaked credential: %q", got)
			}
			if got == "" {
				t.Fatal("firstErrorLine() = empty, want redacted diagnostic line")
			}
		})
	}
}

// TestAttemptReportAttrsRedactCredentials proves the log and span attribute
// builders that embed firstErrorLine output carry no credential material.
func TestAttemptReportAttrsRedactCredentials(t *testing.T) {
	const secret = "s3cr3t-canary-value"
	report := attemptReport{
		command:    Command{Operation: "fetch", Host: "github.com", Scope: "repository:r_1"},
		attempt:    1,
		err:        errors.New("clone https://deploy:" + secret + "@github.com/org/repo.git failed"),
		stderr:     "fatal: unable to access 'https://deploy:" + secret + "@github.com/org/repo.git/'",
		class:      "auth",
		outcome:    outcomeFailed,
		cleanupErr: errors.New(`cleanup failed Authorization: Basic ` + secret + ` password="` + secret + `"`),
	}
	for _, attr := range report.logAttrs() {
		if s, ok := attr.(interface{ String() string }); ok && strings.Contains(s.String(), secret) {
			t.Fatalf("logAttrs leaked credential: %v", attr)
		}
	}
	for _, kv := range report.spanAttrs() {
		if strings.Contains(kv.Value.AsString(), secret) {
			t.Fatalf("spanAttrs leaked credential in %q", kv.Key)
		}
	}
}
