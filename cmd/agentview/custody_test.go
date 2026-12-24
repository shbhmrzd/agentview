package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func publisherKey(t *testing.T) (string, []byte) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	trust := filepath.Join(t.TempDir(), "trust.pem")
	b, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(trust, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: b}), 0600); err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return trust, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func publishTest(t *testing.T, code int, secret []byte, args ...string) []byte {
	t.Helper()
	var out, errs bytes.Buffer
	got := runCustody(context.Background(), args, bytes.NewReader(secret), &out, &errs)
	if got != code || code != 0 && out.Len() != 0 || code == 0 && errs.Len() != 0 {
		t.Fatalf("unexpected status %d (wanted %d)", got, code)
	}
	if len(secret) > 0 && (bytes.Contains(out.Bytes(), secret) || bytes.Contains(errs.Bytes(), secret)) {
		t.Fatal("exposed key")
	}
	return out.Bytes()
}

func publishArgs(trust, action string) []string {
	return []string{"sign", "--trust", trust, "--receipt", invDir + "receipt.json", "--result", invDir + "result.csv", "--action", action}
}

func TestCustodyPublisher(t *testing.T) {
	trust, key := publisherKey(t)
	args := publishArgs(trust, "published")
	chain := publishTest(t, 0, key, args...)
	if bytes.Count(chain, []byte{'\n'}) != 1 || bytes.Contains(chain, []byte("demo-17")) {
		t.Fatal("unexpected output")
	}
	file := filepath.Join(t.TempDir(), "history.jsonl")
	if err := os.WriteFile(file, chain, 0600); err != nil {
		t.Fatal(err)
	}
	tip := strings.TrimSpace(string(publishTest(t, 0, nil, "checkpoint", "--trust", trust, "--chain", file)))
	if len(tip) != 64 {
		t.Fatal("missing tip")
	}
	next := append(publishArgs(trust, "received"), "--chain", file, "--checkpoint", tip)
	result := publishTest(t, 0, key, next...)
	original, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(original, chain) || !bytes.HasPrefix(result, chain) || bytes.Count(result, []byte{'\n'}) != 2 {
		t.Fatal("append did not preserve history")
	}
	next[len(next)-1] = strings.Repeat("0", 64)
	publishTest(t, 1, key, next...)
	publishTest(t, 2, key, append(args, "--chain", file)...)
	publishTest(t, 2, key, publishArgs(trust, "archived")...)
	publishTest(t, 2, key, append(args, "--action", "published")...)
	publishTest(t, 2, nil, "checkpoint", "--trust", trust)
	publishTest(t, 1, []byte("private-invalid-key"), args...)
	_, other := publisherKey(t)
	publishTest(t, 1, other, args...)
	args[6] = invDir + "query.sql"
	publishTest(t, 1, key, args...)
	publishTest(t, 0, nil, "--help")
}
