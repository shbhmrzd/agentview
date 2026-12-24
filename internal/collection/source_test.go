package collection

import "testing"

func TestNewSourceBuildsArtifactURLs(t *testing.T) {
	s, err := NewSource("https://example.test:8443/evidence/v1", "run_12.a-b")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.ReceiptURL(), "https://example.test:8443/evidence/v1/run_12.a-b/receipt.json"; got != want {
		t.Errorf("ReceiptURL() = %q, want %q", got, want)
	}
	if got, want := s.ResultURL(), "https://example.test:8443/evidence/v1/run_12.a-b/result.csv"; got != want {
		t.Errorf("ResultURL() = %q, want %q", got, want)
	}
	if got := s.RunID(); got != "run_12.a-b" {
		t.Errorf("RunID() = %q", got)
	}
}

func TestNewSourceNormalizesOneTrailingSlash(t *testing.T) {
	for base, want := range map[string]string{
		"https://example.test/evidence/": "https://example.test/evidence/r1/receipt.json",
		"https://example.test/":          "https://example.test/r1/receipt.json",
	} {
		s, err := NewSource(base, "r1")
		if err != nil || s.ReceiptURL() != want {
			t.Errorf("NewSource(%q) returned %q, %v", base, s.ReceiptURL(), err)
		}
	}
}

func TestNewSourceAcceptsIPHostsIncludingLoopback(t *testing.T) {
	for _, base := range []string{"https://127.0.0.1:4443", "https://[::1]:4443", "https://[2001:db8::1]", "https://localhost", "https://example.test/"} {
		if _, err := NewSource(base, "r1"); err != nil {
			t.Errorf("NewSource(%q) failed: %v", base, err)
		}
	}
}

func TestNewSourceRejectsUnsafeBaseAndRunID(t *testing.T) {
	badBases := []string{
		"", "http://example.test", "HTTPS://example.test", "https://user@example.test",
		"https://example.test?x=1", "https://example.test#frag", "https://example.test#", "https://[127.0.0.1]",
		"https://example.test/a//b", "https://example.test/a/../b", "https://example.test/%2e%2e",
		"https://example.test/a%2fb", "https://example.test/path with space", " https://example.test",
		"https://bad_host.test", "https://-bad.test", "https://example.test:0", "https://example.test:65536",
		"https://example.test:abc", "https://example.test:", "https://127.0.0.1:", "https://example.test:443:2",
		"https://[::1", "https://[example.test]", "https://[::1]:", "https://::1",
	}
	for _, base := range badBases {
		if _, err := NewSource(base, "r1"); err == nil {
			t.Errorf("NewSource(%q) unexpectedly succeeded", base)
		}
	}
	badIDs := []string{"", ".", "..", "../x", "a/b", "a\\b", "a b", "é", "_start", "-start", string(make([]byte, 129))}
	for _, id := range badIDs {
		if _, err := NewSource("https://example.test", id); err == nil {
			t.Errorf("NewSource with run ID %q unexpectedly succeeded", id)
		}
	}
}

func TestNewSourceErrorsDoNotRevealInputAndZeroValueIsSafe(t *testing.T) {
	_, err := NewSource("https://private.example/path?secret=token", "r1")
	if err == nil || err.Error() != "invalid collection source" {
		t.Fatalf("error = %v", err)
	}
	var zero Source
	if zero.ReceiptURL() != "" || zero.ResultURL() != "" || zero.RunID() != "" {
		t.Fatal("zero Source should return empty values")
	}
}
