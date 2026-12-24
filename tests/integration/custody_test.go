//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEvidenceCustody(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	fixture := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("../../examples/investigation", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var bundle []byte
	signer := func() []byte {
		pub, key, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		public, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		bundle = append(bundle, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})...)
		private, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})
	}
	first, second := signer(), signer()
	trust := write("public.pem", bundle)
	raw, csv := fixture("receipt.json"), fixture("result.csv")
	receipt, result := write("receipt.json", raw), write("result.csv", csv)
	plan, query := write("plan.json", fixture("plan.json")), write("query.sql", fixture("query.sql"))
	run := func(want int, key []byte, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, args...)
		cmd.Dir = dir
		var out, errs bytes.Buffer
		cmd.Stdin = bytes.NewReader(key)
		cmd.Stdout = &out
		cmd.Stderr = &errs
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || (err == nil) != (want == 0) {
			t.Fatalf("%s: unexpected status %v, wanted %d", args[0], err, want)
		}
		if want == 1 && (out.Len() != 0 || errs.Len() == 0) {
			t.Fatal("integrity failure must stop before verdict")
		}
		if want != 1 && errs.Len() != 0 {
			t.Fatal("unexpected error output")
		}
		if bytes.Contains(out.Bytes(), []byte("PRIVATE KEY")) || bytes.Contains(errs.Bytes(), []byte("PRIVATE KEY")) {
			t.Fatal("key exposed")
		}
		return out.Bytes()
	}
	publish := []string{"custody", "sign", "--trust", trust, "--receipt", receipt, "--result", result, "--action"}
	initial := run(0, first, append(publish, "published")...)
	original := write("initial.jsonl", initial)
	checkpoint := func(path string) string {
		return strings.TrimSpace(string(run(0, nil, "custody", "checkpoint", "--chain", path, "--trust", trust)))
	}
	firstTip := checkpoint(original)
	final := run(0, second, append(publish, "received", "--chain", original, "--checkpoint", firstTip)...)
	history := write("custody.jsonl", final)
	pin := checkpoint(history)
	if firstTip == pin || len(pin) != 64 {
		t.Fatal("missing updated checkpoint")
	}
	review := []string{"investigate", "--query", query, "--plan", plan, "--trust", trust, "--checkpoint", pin, "--json", "--require-match"}
	local := append(review, "--chain", history, "--receipt", receipt, "--result", result)
	check := func(data []byte, verdict, provenance string) {
		t.Helper()
		var got struct {
			Verdict, Provenance string
			Custody             struct {
				Status           string
				Records, Signers int
			}
		}
		if json.Unmarshal(data, &got) != nil || got.Verdict != verdict || got.Provenance != provenance || got.Custody.Status != "verified" || got.Custody.Records != 2 || got.Custody.Signers != 2 || bytes.Contains(data, []byte(pin)) {
			t.Fatal("unexpected custody report")
		}
	}
	check(run(0, nil, local...), "consistent", "supplied_signed")
	write("plan.json", bytes.Replace(fixture("plan.json"), []byte(`"claim": "7"`), []byte(`"claim": "9"`), 1))
	check(run(3, nil, local...), "contradicted", "supplied_signed")
	write("plan.json", fixture("plan.json"))

	var mode atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scenario := mode.Load()
		switch r.URL.RequestURI() {
		case "/demo-17/receipt.json":
			body := raw
			if scenario == 2 {
				hash := func(b []byte) []byte { return []byte(fmt.Sprintf("%x", sha256.Sum256(b))) }
				body = bytes.Replace(raw, hash(csv), hash([]byte("rejected\n9\n")), 1)
			}
			_, _ = w.Write(body)
		case "/demo-17/result.csv":
			if scenario == 2 {
				_, _ = w.Write([]byte("rejected\n9\n"))
				return
			}
			_, _ = w.Write(csv)
		case "/demo-17/custody.jsonl":
			switch scenario {
			case 1:
				_, _ = w.Write(initial) // all remaining signatures still valid
			case 3:
				http.NotFound(w, r)
			default:
				_, _ = w.Write(final)
			}
		default:
			t.Error("unexpected evidence resource")
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ca := write("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	remote := append(review, "--collect", srv.URL, "--run-id", "demo-17", "--ca-file", ca)
	check(run(0, nil, remote...), "consistent", "collected_https")
	for _, m := range []int32{1, 2, 3} {
		mode.Store(m)
		run(1, nil, remote...)
	}
}
