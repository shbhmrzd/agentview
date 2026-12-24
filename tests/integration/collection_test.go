//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The archive is deliberately separate from the files the simulated agent
// can rewrite. Nothing from the local receipt selects an outbound resource.
func TestCollectIndependentRun(t *testing.T) {
	dir := t.TempDir()
	read := func(file string) []byte {
		b, err := os.ReadFile(filepath.Join("../../examples/investigation", file))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	receipt, result := read("receipt.json"), read("result.csv")
	var mu sync.Mutex
	var paths []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.RequestURI())
		mu.Unlock()
		if r.Method != "GET" || r.URL.RawQuery != "" || r.ContentLength != 0 || r.Header.Get("Authorization") != "" {
			t.Error("unexpected evidence request")
			http.Error(w, "invalid", 400)
			return
		}
		switch r.URL.Path {
		case "/runs/demo-17/receipt.json", "/runs/wrong/receipt.json":
			_, _ = w.Write(receipt)
		case "/runs/demo-17/result.csv":
			_, _ = w.Write(result)
		default:
			t.Error("unexpected evidence resource")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ca := write("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	query := write("statement.sql", read("query.sql"))
	plan := write("plan.json", read("plan.json"))
	base := server.URL + "/runs"
	run := func(code int, want string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, append([]string{"investigate", "--query", query, "--plan", plan, "--require-match", "--json"}, args...)...)
		cmd.Dir = dir
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || (err == nil) != (code == 0) {
			t.Fatalf("expected exit %d: %v %s %s", code, err, out.String(), errs.String())
		}
		if code == 1 {
			if out.Len() != 0 || errs.Len() == 0 || strings.Contains(errs.String(), server.URL) {
				t.Fatal("unsafe error response")
			}
			return
		}
		var report struct{ Verdict, Provenance string }
		if json.Unmarshal(out.Bytes(), &report) != nil || report.Verdict != want || errs.Len() != 0 {
			t.Fatalf("unexpected report %s %s", out.String(), errs.String())
		}
		if args[0] == "--collect" && report.Provenance != "collected_https" || args[0] == "--receipt" && report.Provenance != "supplied_unverified" {
			t.Fatal(report)
		}
	}
	remote := []string{"--collect", base, "--run-id", "demo-17", "--ca-file", ca}
	run(0, "consistent", remote...)
	// Rewrite the local claim, CSV and matching local receipt digest together.
	changed := []byte("rejected\n9\n")
	digest := func(b []byte) []byte { return []byte(fmt.Sprintf("%x", sha256.Sum256(b))) }
	forged := bytes.Replace(receipt, digest(result), digest(changed), 1)
	write("plan.json", bytes.Replace(read("plan.json"), []byte(`"claim": "7"`), []byte(`"claim": "9"`), 1))
	run(0, "consistent", "--receipt", write("receipt.json", forged), "--result", write("result.csv", changed))
	run(3, "contradicted", remote...)
	run(1, "", "--collect", base, "--run-id", "wrong", "--ca-file", ca)
	run(1, "", remote[:4]...) // system trust must not accept the private server
	mu.Lock()
	defer mu.Unlock()
	const pair = "/runs/demo-17/receipt.json /runs/demo-17/result.csv "
	if strings.Join(paths, " ") != pair+pair+"/runs/wrong/receipt.json" {
		t.Fatalf("unexpected evidence requests %v", paths)
	}
}
