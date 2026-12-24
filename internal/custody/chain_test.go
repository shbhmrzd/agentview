package custody

import (
	"bytes"
	"crypto/ed25519"
	"testing"
	"time"
)

func chainSigner(t *testing.T, p Policy) ed25519.PrivateKey {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Keys[KeyID(pub)] = pub
	return key
}

func TestPinnedHandoff(t *testing.T) {
	p := Policy{Keys: make(map[string]ed25519.PublicKey)}
	one, two := chainSigner(t, p), chainSigner(t, p)
	receipt, result := digest([]byte("receipt")), digest([]byte("result"))
	now := time.Now()
	extend := func(data []byte, action string, key ed25519.PrivateKey) []byte {
		t.Helper()
		b, err := p.Extend(data, receipt, result, action, now, key)
		if err != nil {
			t.Fatal(err)
		}
		h, err := Inspect(b, p.Keys)
		if err != nil {
			t.Fatal(err)
		}
		p.Checkpoint = h.Tip
		return b
	}
	first := extend(nil, "published", one)
	if p.Checkpoint != digest(first[:len(first)-1]) {
		t.Fatal("tip must cover canonical envelope without LF")
	}
	initial := p
	second := extend(first, "received", two)
	beforeArchive := p
	third := extend(second, "archived", two)
	h, err := p.Check(third, receipt, result)
	if err != nil || len(h.Entries) != 3 || h.Entries[1].Signer == h.Entries[0].Signer || h.Entries[2].Previous != beforeArchive.Checkpoint {
		t.Fatal(h, err)
	}
	if _, err := p.Extend(third, receipt, result, "received", now, one); err == nil {
		t.Fatal("allowed activity after archival")
	}
	if _, err := initial.Extend(first, receipt, result, "received", now.Add(-time.Second), two); err == nil {
		t.Fatal("accepted time reversal")
	}
	if _, err := initial.Extend(first, receipt, result, "published", now, one); err == nil {
		t.Fatal("republished")
	}
	fork, err := initial.Extend(first, receipt, result, "archived", now, one)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(fork, p.Keys); err != nil {
		t.Fatal(err)
	}
	if _, err := initial.Check(second, receipt, result); err == nil {
		t.Fatal("unexpected extension")
	}
	for _, bad := range [][]byte{nil, {}, first, second, fork, third[:len(third)-1], append(bytes.Clone(third), '\n'), append(bytes.Clone(first), third[len(second):]...), append(bytes.Clone(second), first...), append(bytes.Clone(second[len(first):]), first...), bytes.Repeat([]byte{'\n'}, 257), bytes.Repeat([]byte{'x'}, MaxChainBytes+1)} {
		if h, err := p.Check(bad, receipt, result); err == nil || h.Tip != "" {
			t.Fatal("accepted damaged history")
		}
	}
	for _, bad := range [][2]string{{result, result}, {receipt, receipt}} {
		if _, err := p.Check(third, bad[0], bad[1]); err == nil {
			t.Fatal("accepted changed artifact")
		}
	}
	delete(p.Keys, h.Entries[1].Signer)
	if _, err := p.Check(third, receipt, result); err == nil {
		t.Fatal("untrusted receiver")
	}
}

func TestValidSignaturesStillRequireChain(t *testing.T) {
	p := Policy{Keys: make(map[string]ed25519.PublicKey)}
	key := chainSigner(t, p)
	receipt, result := digest([]byte("receipt")), digest([]byte("result"))
	now := time.Now()
	chain, err := p.Extend(nil, receipt, result, "published", now, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Check(chain, receipt, result); err == nil {
		t.Fatal("missing pin")
	}
	if _, err := p.Extend(chain, receipt, result, "received", now, key); err == nil {
		t.Fatal("extended without a pin")
	}
	h, err := Inspect(chain, p.Keys)
	if err != nil {
		t.Fatal(err)
	}
	e := h.Entries[0]
	e.Action = "received"
	e.Sequence = 2
	e.Previous = h.Tip
	for _, change := range []func(*Entry){
		func(e *Entry) { e.Sequence++ },
		func(e *Entry) { e.Previous = receipt },
		func(e *Entry) { e.ResultSHA256 = receipt },
		func(e *Entry) { e.ReceiptSHA256 = result },
		func(e *Entry) { e.RecordedAt = now.Add(-time.Hour).UTC().Format(time.RFC3339Nano) },
		func(e *Entry) { e.Action = "published" },
	} {
		bad := e
		change(&bad)
		sig, err := Sign(bad, key)
		if err != nil {
			t.Fatal(err)
		}
		p.Checkpoint = digest(sig)
		if _, err := p.Check(append(append(bytes.Clone(chain), sig...), '\n'), receipt, result); err == nil {
			t.Fatal("invalid signed transition")
		}
	}
}
