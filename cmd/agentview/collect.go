package main

import (
	"context"
	"errors"
	"os"

	"github.com/shbhmrzd/agentview/internal/collection"
	"github.com/shbhmrzd/agentview/internal/investigation"
)

type collectionOptions struct {
	base, runID, caFile string
	useToken            bool
	source              collection.Source
}

func (o *investigationOptions) validateCollection() error {
	if o.base == "" && o.runID == "" && !o.useToken && o.caFile == "" {
		return nil
	}
	if o.receipt != "" || o.result != "" || o.fingerprints {
		return errors.New("collection cannot use local evidence")
	}
	s, err := collection.NewSource(o.base, o.runID)
	if err != nil {
		return err
	}
	o.source = s
	return nil
}

// Credentials require an explicit opt-in and a separately pinned destination.
// A replacement trust bundle also needs its own pin when using a token.
func (o collectionOptions) client() (*collection.HTTPS, error) {
	ca, err := evidenceFile(o.caFile, "CA bundle", 256<<10)
	if err != nil {
		return nil, err
	}
	var token string
	if o.useToken {
		token = os.Getenv("AGENTVIEW_EVIDENCE_TOKEN")
		expectedCA := os.Getenv("AGENTVIEW_EVIDENCE_CA_SHA256")
		var actualCA string
		if ca != nil {
			actualCA = investigation.Digest(ca)
		}
		if token == "" || o.base == "" || os.Getenv("AGENTVIEW_EVIDENCE_BASE") != o.base || expectedCA != actualCA {
			return nil, errors.New("missing credential or mismatched evidence destination or CA pin")
		}
	}
	h, err := collection.NewHTTPS(token)
	if err != nil {
		return nil, err
	}
	if ca != nil {
		return h.WithCA(ca)
	}
	return h, nil
}

func (o investigationOptions) assess(ctx context.Context, p investigation.Plan, q, data []byte) (investigation.Report, *investigation.Receipt, *collection.Metadata, error) {
	if o.base != "" {
		client, err := o.client()
		if err != nil {
			return investigation.Report{}, nil, nil, err
		}
		assessment, err := client.Review(ctx, o.source, p, q, o.reveal)
		if err != nil {
			return investigation.Report{}, nil, nil, err
		}
		return assessment.Report, &assessment.Receipt, &assessment.Collection, nil
	}
	var run *investigation.Receipt
	if o.receipt != "" {
		input, err := evidenceFile(o.receipt, "receipt", 256<<10)
		if err != nil {
			return investigation.Report{}, nil, nil, err
		}
		parsed, err := investigation.ParseReceipt(input)
		if err != nil {
			return investigation.Report{}, nil, nil, err
		}
		run = &parsed
	}
	report, err := investigation.Review(p, q, run, data, o.reveal)
	return report, run, nil, err
}
