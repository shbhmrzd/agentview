package custody

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const domain = "agentview/custody/v1\n"

// Entry is one signed custody event. Its JSON field names and order are part
// of the v1 wire format.
type Entry struct {
	Version       int    `json:"version"`
	Sequence      int    `json:"sequence"`
	Previous      string `json:"previous"`
	Action        string `json:"action"`
	RecordedAt    string `json:"recorded_at"`
	Signer        string `json:"signer"`
	ReceiptSHA256 string `json:"receipt_sha256"`
	ResultSHA256  string `json:"result_sha256"`
}

type wireRecord struct {
	Entry     Entry  `json:"entry"`
	Signature string `json:"signature"`
}

func KeyID(key ed25519.PublicKey) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:])
}

// Sign validates e, binds it to key's public-key fingerprint, and returns its
// canonical compact JSON wire representation without a trailing newline.
func Sign(e Entry, key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("custody: invalid signing key")
	}
	pub := key.Public().(ed25519.PublicKey)
	if e.Signer != KeyID(pub) {
		return nil, errors.New("custody: signer does not match signing key")
	}
	if err := validate(e); err != nil {
		return nil, err
	}
	body, err := json.Marshal(e)
	if err != nil {
		return nil, errors.New("custody: could not encode entry")
	}
	sig := ed25519.Sign(key, append([]byte(domain), body...))
	raw, err := json.Marshal(wireRecord{Entry: e, Signature: base64.StdEncoding.EncodeToString(sig)})
	if err != nil {
		return nil, errors.New("custody: could not encode record")
	}
	return raw, nil
}

// Verify accepts only the canonical v1 encoding and verifies its signature
// against the public key selected by the entry's signer fingerprint.
func Verify(line []byte, keys map[string]ed25519.PublicKey) (Entry, error) {
	var zero Entry
	var rec wireRecord
	if len(line) == 0 || len(line) > 1024 || json.Unmarshal(line, &rec) != nil {
		return zero, errors.New("custody: invalid record encoding")
	}
	canonical, err := json.Marshal(rec)
	if err != nil || !bytes.Equal(line, canonical) {
		return zero, errors.New("custody: non-canonical record encoding")
	}
	if err := validate(rec.Entry); err != nil {
		return zero, err
	}
	sig, err := base64.StdEncoding.DecodeString(rec.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize || base64.StdEncoding.EncodeToString(sig) != rec.Signature {
		return zero, errors.New("custody: invalid signature encoding")
	}
	key, ok := keys[rec.Entry.Signer]
	if !ok || len(key) != ed25519.PublicKeySize || KeyID(key) != rec.Entry.Signer {
		return zero, errors.New("custody: unknown signer")
	}
	body, err := json.Marshal(rec.Entry)
	if err != nil || !ed25519.Verify(key, append([]byte(domain), body...), sig) {
		return zero, errors.New("custody: signature verification failed")
	}
	return rec.Entry, nil
}

func validate(e Entry) error {
	if e.Version != 1 {
		return errors.New("custody: unsupported version")
	}
	if e.Sequence <= 0 {
		return errors.New("custody: invalid sequence")
	}
	if e.Sequence == 1 {
		if e.Previous != "" {
			return errors.New("custody: invalid previous digest")
		}
	} else if !isDigest(e.Previous) {
		return errors.New("custody: invalid previous digest")
	}
	switch e.Action {
	case "published", "received", "archived":
	default:
		return errors.New("custody: invalid action")
	}
	if !validTime(e.RecordedAt) {
		return errors.New("custody: invalid recorded time")
	}
	if !isDigest(e.Signer) {
		return errors.New("custody: invalid signer")
	}
	if !isDigest(e.ReceiptSHA256) || !isDigest(e.ResultSHA256) {
		return errors.New("custody: invalid content digest")
	}
	return nil
}

func validTime(s string) bool {
	if !strings.HasSuffix(s, "Z") {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return err == nil && t.UTC().Format(time.RFC3339Nano) == s
}

func isDigest(s string) bool {
	if len(s) != 64 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
