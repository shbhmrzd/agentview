package custody

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

const MaxChainBytes = 256 << 10
const maxEntries = 256

// Policy comes from the reviewer. Never derive its checkpoint or keys from
// the archive or artifacts under review.
type Policy struct {
	Keys       map[string]ed25519.PublicKey
	Checkpoint string
}

func (p Policy) Validate() error {
	if len(p.Keys) == 0 || !isDigest(p.Checkpoint) {
		return errors.New("custody: trust and an exact checkpoint are required")
	}
	return nil
}

type History struct {
	Entries []Entry
	Tip     string
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Inspect validates a complete candidate history for a publisher. It cannot
// establish freshness. Reviewers must use Policy.Check instead.
func Inspect(data []byte, keys map[string]ed25519.PublicKey) (History, error) {
	if len(data) == 0 || len(data) > MaxChainBytes || data[len(data)-1] != '\n' || bytes.Count(data, []byte{'\n'}) > maxEntries {
		return History{}, errors.New("custody: expected 1 to 256 complete records within 256 KiB")
	}
	var h History
	for _, line := range bytes.Split(data[:len(data)-1], []byte{'\n'}) {
		e, err := Verify(line, keys)
		if err != nil {
			return History{}, err
		}
		if err := h.next(e); err != nil {
			return History{}, err
		}
		h.Entries = append(h.Entries, e)
		h.Tip = digest(line)
	}
	return h, nil
}

func (h History) next(e Entry) error {
	n := len(h.Entries)
	if n >= maxEntries || e.Sequence != n+1 || e.Previous != h.Tip {
		return errors.New("custody: broken sequence or previous digest")
	}
	if n == 0 {
		if e.Action != "published" {
			return errors.New("custody: history must start with publication")
		}
		return nil
	}
	last := h.Entries[n-1]
	if last.Action == "archived" || e.Action == "published" {
		return errors.New("custody: invalid action order")
	}
	if last.ReceiptSHA256 != e.ReceiptSHA256 || last.ResultSHA256 != e.ResultSHA256 {
		return errors.New("custody: artifact changed between entries")
	}
	a, _ := time.Parse(time.RFC3339Nano, last.RecordedAt)
	b, _ := time.Parse(time.RFC3339Nano, e.RecordedAt)
	if b.Before(a) {
		return errors.New("custody: recorded time moved backwards")
	}
	return nil
}

// Check binds the selected history to both actual artifacts and the exact
// independently held tip. An older signed prefix must not pass.
func (p Policy) Check(data []byte, receiptHash, resultHash string) (History, error) {
	if err := p.Validate(); err != nil {
		return History{}, err
	}
	h, err := Inspect(data, p.Keys)
	if err != nil {
		return History{}, err
	}
	if h.Tip != p.Checkpoint {
		return History{}, errors.New("custody: checkpoint mismatch")
	}
	first := h.Entries[0]
	if first.ReceiptSHA256 != receiptHash || first.ResultSHA256 != resultHash {
		return History{}, errors.New("custody: receipt or result digest mismatch")
	}
	return h, nil
}

// Extend returns a new complete history. Only publication can start from
// empty input. An extension must verify the existing checkpoint first.
func (p Policy) Extend(data []byte, receiptHash, resultHash, action string, at time.Time, key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("custody: invalid signing key")
	}
	pub := key.Public().(ed25519.PublicKey)
	id := KeyID(pub)
	if !bytes.Equal(p.Keys[id], pub) {
		return nil, errors.New("custody: signing key is not trusted")
	}
	var h History
	if len(data) != 0 || p.Checkpoint != "" {
		prior, err := p.Check(data, receiptHash, resultHash)
		if err != nil {
			return nil, err
		}
		h = prior
	}
	e := Entry{Version: 1, Sequence: len(h.Entries) + 1, Previous: h.Tip, Action: action, RecordedAt: at.UTC().Format(time.RFC3339Nano), Signer: id, ReceiptSHA256: receiptHash, ResultSHA256: resultHash}
	if err := h.next(e); err != nil {
		return nil, err
	}
	line, err := Sign(e, key)
	if err != nil {
		return nil, err
	}
	if len(data)+len(line)+1 > MaxChainBytes {
		return nil, errors.New("custody: history too large")
	}
	out := append(bytes.Clone(data), line...)
	return append(out, '\n'), nil
}
