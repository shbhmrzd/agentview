package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shbhmrzd/agentview/internal/custody"
)

func (o investigationOptions) validateCustody() error {
	if o.trust == "" && o.chain == "" && o.checkpoint == "" {
		return nil
	}
	if o.fingerprints || o.trust == "" || o.checkpoint == "" ||
		o.base == "" && (o.chain == "" || o.receipt == "" || o.result == "") ||
		o.base != "" && o.chain != "" {
		return errors.New("incomplete or mixed custody options")
	}
	return nil
}

func (o investigationOptions) reviewPolicy() (*custody.Policy, error) {
	if o.trust == "" {
		return nil, nil
	}
	p, err := loadPolicy(o.trust, o.checkpoint)
	if err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

type custodySummary struct {
	Status     string          `json:"status"`
	Records    int             `json:"records"`
	Signers    int             `json:"signers"`
	LastAction string          `json:"last_action"`
	Checkpoint string          `json:"checkpoint,omitempty"`
	Entries    []custody.Entry `json:"entries,omitempty"`
}

func checkCustody(p custody.Policy, history []byte, receipt, result, declared string, reveal bool) (*custodySummary, error) {
	if declared != result {
		return nil, errors.New("custody: receipt does not bind this result")
	}
	h, err := p.Check(history, receipt, result)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]bool)
	for _, e := range h.Entries {
		keys[e.Signer] = true
	}
	n := len(h.Entries)
	s := &custodySummary{Status: "verified", Records: n, Signers: len(keys), LastAction: h.Entries[n-1].Action}
	if reveal {
		s.Entries = h.Entries
		s.Checkpoint = h.Tip
	}
	return s, nil
}

func (s custodySummary) write(b *strings.Builder) {
	fmt.Fprintf(b, "Custody verified · %d records · %d signing keys · last action %s\n", s.Records, s.Signers, s.LastAction)
	for _, e := range s.Entries {
		fmt.Fprintf(b, "  #%d %s · %s · key %s\n", e.Sequence, e.Action, e.RecordedAt, e.Signer)
	}
	if s.Checkpoint != "" {
		fmt.Fprintln(b, "Checkpoint", s.Checkpoint)
	}
	fmt.Fprintln(b, "Signatures cover the receipt and result through the pinned checkpoint. The timestamps are signer assertions.")
}
