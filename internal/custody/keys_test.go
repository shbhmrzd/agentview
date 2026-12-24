package custody

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

func generatedKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("generate Ed25519 key:", err)
	}
	return pub, priv
}

func publicPEM(t *testing.T, key ed25519.PublicKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatal("marshal public key:", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func privatePEM(t *testing.T, key ed25519.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal("marshal private key:", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func TestParseTrustAcceptsBundleAndWhitespace(t *testing.T) {
	pub1, _ := generatedKey(t)
	pub2, _ := generatedKey(t)
	input := append([]byte(" \n\t"), publicPEM(t, pub1)...)
	input = append(input, []byte("\n \r\n")...)
	input = append(input, publicPEM(t, pub2)...)
	input = append(input, []byte("\n\t")...)

	got, err := ParseTrust(input)
	if err != nil {
		t.Fatal("ParseTrust rejected valid bundle:", err)
	}
	if len(got) != 2 || !bytes.Equal(got[KeyID(pub1)], pub1) || !bytes.Equal(got[KeyID(pub2)], pub2) {
		t.Fatal("ParseTrust returned unexpected keys")
	}
}

func TestParseTrustRejectsInvalidBundles(t *testing.T) {
	pub, _ := generatedKey(t)
	valid := publicPEM(t, pub)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal("generate RSA key:", err)
	}
	rsaDER, err := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	if err != nil {
		t.Fatal("marshal RSA key:", err)
	}
	rsaPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rsaDER})
	withHeaders := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Headers: map[string]string{"Comment": "test"}, Bytes: mustPKIX(t, pub)})
	badBase64 := []byte("-----BEGIN PUBLIC KEY-----\nnot base64!\n-----END PUBLIC KEY-----\n")
	badPreamble := append([]byte("-----BEGIN BROKEN-----\nnoise\n"), valid...)
	skippedBlock := append([]byte("-----BEGIN PUBLIC KEY-----\ninvalid header\n\n-----END PUBLIC KEY-----\n"), valid...)
	missingEnd := []byte("-----BEGIN PUBLIC KEY-----\nAAAA\n")
	_, private := generatedKey(t)
	nested := append([]byte("-----BEGIN PUBLIC KEY-----\n"), publicPEM(t, pub)...)
	nested = append(nested, []byte("-----END PUBLIC KEY-----\n")...)
	tooMany := make([]byte, 0)
	for i := 0; i < 33; i++ {
		key, _ := generatedKey(t)
		tooMany = append(tooMany, publicPEM(t, key)...)
	}

	cases := map[string][]byte{
		"empty":                   nil,
		"leading garbage":         append([]byte("junk\n"), valid...),
		"interstitial text":       append(append(append([]byte(nil), valid...), []byte("garbage\n")...), valid...),
		"duplicate":               append(append([]byte(nil), valid...), valid...),
		"wrong type":              privatePEM(t, private),
		"RSA key":                 rsaPEM,
		"headers":                 withHeaders,
		"malformed base64":        badBase64,
		"malformed preamble":      badPreamble,
		"skipped malformed block": skippedBlock,
		"missing end":             missingEnd,
		"nested PEM":              nested,
		"too many keys":           tooMany,
		"too large":               bytes.Repeat([]byte(" "), maxKeyFileBytes+1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := ParseTrust(input); err == nil || got != nil {
				t.Fatalf("ParseTrust accepted invalid input (keys=%d)", len(got))
			}
		})
	}
}

func TestParsePrivateAcceptsExactlyOnePKCS8Ed25519Key(t *testing.T) {
	_, want := generatedKey(t)
	input := append([]byte(" \n\t"), privatePEM(t, want)...)
	input = append(input, []byte("\n \r\n")...)
	got, err := ParsePrivate(input)
	if err != nil {
		t.Fatal("ParsePrivate rejected valid key:", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("ParsePrivate returned a different key")
	}
}

func TestParsePrivateRejectsInvalidInputs(t *testing.T) {
	_, key := generatedKey(t)
	valid := privatePEM(t, key)
	pub, _ := generatedKey(t)
	withHeaders := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Headers: map[string]string{"Comment": "test"}, Bytes: mustPKCS8(t, key)})
	wrongType := publicPEM(t, pub)
	second := append(append([]byte(nil), valid...), valid...)
	garbage := append([]byte("unexpected\n"), valid...)
	badBase64 := []byte("-----BEGIN PRIVATE KEY-----\nnot base64!\n-----END PRIVATE KEY-----\n")
	badPreamble := append([]byte("-----BEGIN BROKEN-----\nnoise\n"), valid...)
	nested := append([]byte("-----BEGIN PRIVATE KEY-----\n"), valid...)
	nested = append(nested, []byte("-----END PRIVATE KEY-----\n")...)

	cases := map[string][]byte{
		"empty":              nil,
		"wrong type":         wrongType,
		"second block":       second,
		"garbage":            garbage,
		"headers":            withHeaders,
		"malformed base64":   badBase64,
		"malformed preamble": badPreamble,
		"nested PEM":         nested,
		"too large":          bytes.Repeat([]byte(" "), maxKeyFileBytes+1),
		"trailing text":      append(append([]byte(nil), valid...), []byte("trailing")...),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := ParsePrivate(input); err == nil || got != nil {
				t.Fatal("ParsePrivate accepted invalid input")
			}
		})
	}
	if strings.Contains(errPrivateInput.Error(), string(key)) {
		t.Fatal("safe error unexpectedly contains key material")
	}
}

func mustPKIX(t *testing.T, key ed25519.PublicKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatal("marshal public key:", err)
	}
	return der
}

func mustPKCS8(t *testing.T, key ed25519.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal("marshal private key:", err)
	}
	return der
}
