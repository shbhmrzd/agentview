package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shbhmrzd/agentview/internal/investigation"
)

func TestCollectFlags(t *testing.T) {
	extra := []string{"--collect", "https://private.invalid/runs", "--run-id", "demo-17"}
	for _, args := range [][]string{
		extra[:2], extra[2:], {"--ca-file", "x"}, {"--use-token"},
		{"--collect", "http://private.invalid", "--run-id", "demo-17"},
		{"--collect", "https://private.invalid", "--run-id", "../x"},
		append(extra, "--receipt", "receipt.json"), append(extra, "--result", "data.csv"),
		append(extra, "--collect", "https://other.invalid"), append(extra, "--run-id", "other"),
	} {
		if s := invokeInvestigation(t, 2, append(invArgs()[:5:5], args...)...); strings.Contains(s, "private.invalid") {
			t.Fatal("unsafe usage")
		}
	}
	invokeInvestigation(t, 2, append([]string{"investigate", "--query", "x", "--fingerprints"}, extra...)...)
	t.Setenv("AGENTVIEW_EVIDENCE_TOKEN", "ignored")
	if s := invokeInvestigation(t, 0, append(invArgs(), "--json")...); !strings.Contains(s, "supplied_unverified") || strings.Contains(s, `"collection":`) {
		t.Fatal(s)
	}
}

func TestCollectCLI(t *testing.T) {
	var calls atomic.Int32
	var auth atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		expected := ""
		if auth.Load() {
			expected = "Bearer private-token"
		}
		if r.Header.Get("Authorization") != expected || r.Method != "GET" || r.URL.RawQuery != "" || r.ContentLength != 0 {
			t.Error("unexpected request")
			http.Error(w, "private", 400)
			return
		}
		var file string
		switch r.URL.Path {
		case "/runs/demo-17/receipt.json":
			file = "receipt.json"
		case "/runs/demo-17/result.csv":
			file = "result.csv"
		default:
			t.Error("unexpected path")
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile(invDir + file)
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	path := filepath.Join(t.TempDir(), "private-ca.pem")
	if err := os.WriteFile(path, cert, 0600); err != nil {
		t.Fatal(err)
	}
	base := srv.URL + "/runs"
	t.Setenv("AGENTVIEW_EVIDENCE_BASE", base)
	t.Setenv("AGENTVIEW_EVIDENCE_TOKEN", "private-token")
	t.Setenv("AGENTVIEW_EVIDENCE_CA_SHA256", investigation.Digest(cert))
	args := append(invArgs()[:5:5], "--collect", base, "--run-id", "demo-17", "--ca-file", path, "--require-match")
	output := invokeInvestigation(t, 0, args...)
	if !strings.Contains(output, "Collected over HTTPS") || strings.Contains(output, "Supplied artifacts") {
		t.Fatal(output)
	}
	auth.Store(true)
	args = append(args, "--use-token", "--json")
	output = invokeInvestigation(t, 0, append(args, "--agent", "codex", "--session", "demo-investigation", "--file", invDir+"session.jsonl", "--tool", "run_query", "--request", "2")...)
	for _, want := range []string{`"provenance":"collected_https"`, `"result_fetched":true`, `"verdict":"consistent"`, `"status":"matched"`} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %s in %s", want, output)
		}
	}
	for _, secret := range []string{srv.URL, "demo-17", "receipt_sha256", "private-", "rejected", "SELECT", "example-engine"} {
		if strings.Contains(output, secret) {
			t.Fatal("sensitive report")
		}
	}
	if s := invokeInvestigation(t, 3, append(args, "--agent", "codex", "--session", "demo-investigation", "--file", invDir+"session.jsonl", "--tool", "other", "--request", "2")...); !strings.Contains(s, "tool_mismatch") {
		t.Fatal(s)
	}
	for _, key := range []string{"AGENTVIEW_EVIDENCE_TOKEN", "AGENTVIEW_EVIDENCE_BASE", "AGENTVIEW_EVIDENCE_CA_SHA256"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "")
			if s := invokeInvestigation(t, 1, args...); strings.Contains(s, "private-") || strings.Contains(s, base) {
				t.Fatal("secret in error")
			}
		})
	}
	if calls.Load() != 6 {
		t.Errorf("expected only six authorized requests, got %d", calls.Load())
	}
}
