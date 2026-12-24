package custody

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func testKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("generate test key")
	}
	return pub, priv
}

func sampleEntry(pub ed25519.PublicKey) Entry {
	return Entry{
		Version: 1, Sequence: 1, Action: "published",
		RecordedAt: "2026-04-01T12:34:56.123Z", Signer: KeyID(pub),
		ReceiptSHA256: strings.Repeat("a", 64), ResultSHA256: strings.Repeat("b", 64),
	}
}

func TestSignVerifyRoundTripAndCanonicalWire(t *testing.T) {
	pub, priv := testKeys(t)
	e := sampleEntry(pub)
	line, err := Sign(e, priv)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(string(line), '\n') {
		t.Fatal("wire record has a newline")
	}
	wantPrefix := `{"entry":{"version":1,"sequence":1,"previous":"","action":"published","recorded_at":"2026-04-01T12:34:56.123Z","signer":"` + e.Signer + `","receipt_sha256":"` + e.ReceiptSHA256 + `","result_sha256":"` + e.ResultSHA256 + `"},"signature":"`
	if !strings.HasPrefix(string(line), wantPrefix) {
		t.Fatalf("unexpected wire format: %s", line)
	}
	got, err := Verify(line, map[string]ed25519.PublicKey{KeyID(pub): pub})
	if err != nil {
		t.Fatal(err)
	}
	if got != e {
		t.Fatalf("round trip mismatch: got %#v want %#v", got, e)
	}
}

func TestKeyID(t *testing.T) {
	pub, _ := testKeys(t)
	got := KeyID(pub)
	if len(got) != 64 || strings.ToLower(got) != got {
		t.Fatalf("invalid key id %q", got)
	}
}

func TestSignRejectsInvalidEntriesAndKey(t *testing.T) {
	pub, priv := testKeys(t)
	base := sampleEntry(pub)
	cases := []struct {
		name string
		edit func(*Entry)
	}{
		{"version", func(e *Entry) { e.Version = 2 }},
		{"sequence", func(e *Entry) { e.Sequence = 0 }},
		{"first previous", func(e *Entry) { e.Previous = strings.Repeat("c", 64) }},
		{"later previous", func(e *Entry) { e.Sequence = 2 }},
		{"previous uppercase", func(e *Entry) { e.Sequence = 2; e.Previous = strings.Repeat("C", 64) }},
		{"action", func(e *Entry) { e.Action = "deleted" }},
		{"time offset", func(e *Entry) { e.RecordedAt = "2026-04-01T12:34:56+00:00" }},
		{"time not canonical", func(e *Entry) { e.RecordedAt = "2026-04-01T12:34:56.100Z" }},
		{"time invalid", func(e *Entry) { e.RecordedAt = "yesterday" }},
		{"signer", func(e *Entry) { e.Signer = strings.Repeat("0", 64) }},
		{"receipt digest", func(e *Entry) { e.ReceiptSHA256 = "bad" }},
		{"result digest uppercase", func(e *Entry) { e.ResultSHA256 = strings.Repeat("A", 64) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := base
			tc.edit(&e)
			if _, err := Sign(e, priv); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if _, err := Sign(base, priv[:len(priv)-1]); err == nil {
		t.Fatal("expected invalid key error")
	}
}

func TestVerifyRejectsCorruptionUnknownKeyAndNoncanonicalJSON(t *testing.T) {
	pub, priv := testKeys(t)
	line, err := Sign(sampleEntry(pub), priv)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]ed25519.PublicKey{KeyID(pub): pub}
	for _, bad := range [][]byte{
		{}, append(append([]byte(nil), line...), '\n'),
		[]byte(strings.Replace(string(line), `"version":1`, `"version":2`, 1)),
		[]byte(strings.Replace(string(line), `"signature":"`, `"signature":"A`, 1)),
	} {
		if _, err := Verify(bad, keys); err == nil {
			t.Fatalf("accepted malformed record: %q", bad)
		}
	}
	var rec wireRecord
	if err := json.Unmarshal(line, &rec); err != nil {
		t.Fatal(err)
	}
	sig, _ := base64.StdEncoding.DecodeString(rec.Signature)
	sig[0] ^= 0x80
	rec.Signature = base64.StdEncoding.EncodeToString(sig)
	corrupt, _ := json.Marshal(rec)
	if _, err := Verify(corrupt, keys); err == nil {
		t.Fatal("accepted corrupted signature")
	}
	if _, err := Verify(line, nil); err == nil {
		t.Fatal("accepted unknown signer")
	}
	wrongPub, _ := testKeys(t)
	if _, err := Verify(line, map[string]ed25519.PublicKey{KeyID(pub): wrongPub}); err == nil {
		t.Fatal("accepted mismatched key binding")
	}
}

func TestVerifyRejectsDuplicateAndUnknownFields(t *testing.T) {
	pub, priv := testKeys(t)
	line, err := Sign(sampleEntry(pub), priv)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]ed25519.PublicKey{KeyID(pub): pub}
	for _, bad := range [][]byte{
		[]byte(strings.Replace(string(line), `{"entry":`, `{"entry":{},"entry":`, 1)),
		[]byte(strings.Replace(string(line), `{"entry":`, `{"extra":0,"entry":`, 1)),
	} {
		if _, err := Verify(bad, keys); err == nil {
			t.Fatalf("accepted non-canonical record: %s", bad)
		}
	}
}
