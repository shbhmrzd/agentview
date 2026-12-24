package main

import (
	"context"
	"errors"
	"os"

	"github.com/shbhmrzd/agentview/internal/collection"
	"github.com/shbhmrzd/agentview/internal/custody"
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

type investigationAssessment struct {
	report  investigation.Report
	run     *investigation.Receipt
	meta    *collection.Metadata
	custody *custodySummary
}

func (o investigationOptions) assess(ctx context.Context, p investigation.Plan, q, data []byte) (investigationAssessment, error) {
	var a investigationAssessment
	policy, err := o.reviewPolicy()
	if err != nil {
		return a, err
	}
	if o.base != "" {
		client, err := o.client()
		if err != nil {
			return a, err
		}
		remote, err := client.Review(ctx, o.source, p, q, o.reveal)
		if err != nil {
			return a, err
		}
		if policy != nil {
			if !remote.Collection.ResultFetched {
				return a, errors.New("custody: receipt checks prevented result collection")
			}
			history, err := client.Custody(ctx, o.source)
			if err != nil {
				return a, errors.New("custody: cannot collect history")
			}
			a.custody, err = checkCustody(*policy, history, remote.ReceiptHash, remote.ResultHash, remote.Receipt.ResultSHA256, o.reveal)
			if err != nil {
				return a, err
			}
		}
		a.report, a.run, a.meta = remote.Report, &remote.Receipt, &remote.Collection
		return a, nil
	}
	if o.receipt != "" {
		raw, err := evidenceFile(o.receipt, "receipt", 256<<10)
		if err != nil {
			return a, err
		}
		run, err := investigation.ParseReceipt(raw)
		if err != nil {
			return a, err
		}
		if policy != nil {
			history, err := evidenceFile(o.chain, "custody history", custody.MaxChainBytes)
			if err != nil {
				return a, err
			}
			a.custody, err = checkCustody(*policy, history, investigation.Digest(raw), investigation.Digest(data), run.ResultSHA256, o.reveal)
			if err != nil {
				return a, err
			}
		}
		a.run = &run
	}
	a.report, err = investigation.Review(p, q, a.run, data, o.reveal)
	if a.custody != nil && err == nil {
		a.report.Provenance = "supplied_signed"
	}
	return a, err
}
