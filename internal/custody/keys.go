package custody

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"unicode"
)

const maxKeyFileBytes = 64 << 10

var (
	errTrustInput   = errors.New("invalid trust key bundle")
	errPrivateInput = errors.New("invalid private signing key")
)

// ParseTrust parses a bundle containing only PKIX Ed25519 public keys.
// The returned keys are indexed by their stable KeyID.
func ParseTrust(data []byte) (map[string]ed25519.PublicKey, error) {
	if len(data) == 0 || len(data) > maxKeyFileBytes {
		return nil, errTrustInput
	}

	keys := make(map[string]ed25519.PublicKey)
	remaining := data
	for {
		remaining = trimPEMWhitespace(remaining)
		if len(remaining) == 0 {
			break
		}
		if !bytes.HasPrefix(remaining, []byte("-----BEGIN ")) {
			return nil, errTrustInput
		}

		block, rest := pem.Decode(remaining)
		if block == nil || len(block.Headers) != 0 || block.Type != "PUBLIC KEY" || !hasExactPEMBegin(remaining, block.Type, len(remaining)-len(rest)) {
			return nil, errTrustInput
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, errTrustInput
		}
		pub, ok := parsed.(ed25519.PublicKey)
		if !ok || len(pub) != ed25519.PublicKeySize {
			return nil, errTrustInput
		}
		id := KeyID(pub)
		if _, exists := keys[id]; exists || len(keys) >= 32 {
			return nil, errTrustInput
		}
		keys[id] = append(ed25519.PublicKey(nil), pub...)
		remaining = rest
	}
	if len(keys) == 0 {
		return nil, errTrustInput
	}
	return keys, nil
}

// ParsePrivate parses exactly one PKCS#8 Ed25519 private key.
func ParsePrivate(data []byte) (ed25519.PrivateKey, error) {
	if len(data) == 0 || len(data) > maxKeyFileBytes {
		return nil, errPrivateInput
	}
	input := trimPEMWhitespace(data)
	if !bytes.HasPrefix(input, []byte("-----BEGIN ")) {
		return nil, errPrivateInput
	}
	block, rest := pem.Decode(input)
	if block == nil || block.Type != "PRIVATE KEY" || len(block.Headers) != 0 || !hasExactPEMBegin(input, block.Type, len(input)-len(rest)) || len(trimPEMWhitespace(rest)) != 0 {
		return nil, errPrivateInput
	}
	var derValue asn1.RawValue
	derRest, err := asn1.Unmarshal(block.Bytes, &derValue)
	if err != nil || len(derRest) != 0 {
		return nil, errPrivateInput
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errPrivateInput
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok || len(key) != ed25519.PrivateKeySize {
		return nil, errPrivateInput
	}
	return append(ed25519.PrivateKey(nil), key...), nil
}

func hasExactPEMBegin(data []byte, blockType string, consumed int) bool {
	line := []byte("-----BEGIN " + blockType + "-----")
	if consumed < 0 || consumed > len(data) || !bytes.HasPrefix(data, line) {
		return false
	}
	// pem.Decode can skip malformed PEM-looking blocks. The consumed region
	// must therefore contain exactly the single block it returned.
	return bytes.Count(data[:consumed], []byte("-----BEGIN ")) == 1
}

func trimPEMWhitespace(data []byte) []byte {
	return bytes.TrimLeftFunc(data, unicode.IsSpace)
}
