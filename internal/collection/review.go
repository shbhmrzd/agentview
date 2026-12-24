package collection

import (
	"context"
	"errors"
	"time"

	"github.com/shbhmrzd/agentview/internal/investigation"
)

// Metadata records how the evidence was obtained. ReceiptSHA256 identifies
// the exact downloaded receipt for private comparison with an archive.
type Metadata struct {
	CollectedAt   string `json:"collected_at"`
	ResultFetched bool   `json:"result_fetched"`
	ReceiptSHA256 string `json:"receipt_sha256,omitempty"`
}

// Assessment keeps the receipt available for transcript matching without
// bypassing the investigation report's disclosure settings.
type Assessment struct {
	investigation.Report
	Collection Metadata              `json:"collection"`
	Receipt    investigation.Receipt `json:"-"`
	// Digests cover the actual downloads, independent of declared hashes and display options.
	ReceiptHash string `json:"-"`
	ResultHash  string `json:"-"`
}

// Review checks an explicit run using only the two fixed HTTPS resources.
// The caller supplies a validated plan. No plan, query or transcript is sent.
func (h *HTTPS) Review(ctx context.Context, source Source, plan investigation.Plan, query []byte, reveal bool) (Assessment, error) {
	return collect(ctx, h, source, plan, query, reveal)
}

type reader interface {
	Receipt(context.Context, Source) ([]byte, error)
	Result(context.Context, Source) ([]byte, error)
}

func collect(ctx context.Context, client reader, source Source, plan investigation.Plan, query []byte, reveal bool) (Assessment, error) {
	if ctx == nil || source.RunID() == "" || plan.Source == "" || plan.Principal == "" {
		return Assessment{}, errors.New("collection requires a selected run and a plan with source and principal")
	}
	if len(query) == 0 || len(query) > 1<<20 || investigation.Digest(query) != plan.QuerySHA256 {
		return Assessment{}, errors.New("local query does not match the review plan")
	}
	if err := ctx.Err(); err != nil {
		return Assessment{}, err
	}
	raw, err := client.Receipt(ctx, source)
	if err != nil {
		return Assessment{}, errors.New("could not collect receipt")
	}
	run, err := investigation.ParseReceipt(raw)
	if err != nil {
		return Assessment{}, errors.New("invalid collected receipt")
	}
	if run.RunID != source.RunID() {
		return Assessment{}, errors.New("receipt belongs to a different run")
	}

	// Reuse the offline comparison first. Only a missing export may be
	// resolved by another request. Do not retrieve results for unrelated,
	// incomplete or failed runs.
	report, err := investigation.Review(plan, query, &run, nil, reveal)
	if err != nil {
		return Assessment{}, err
	}
	var meta Metadata
	var resultHash string
	if len(report.Issues) == 1 && report.Issues[0] == "result_missing" {
		if err := ctx.Err(); err != nil {
			return Assessment{}, err
		}
		data, err := client.Result(ctx, source)
		if err != nil {
			return Assessment{}, errors.New("could not collect result")
		}
		report, err = investigation.Review(plan, query, &run, data, reveal)
		if err != nil {
			return Assessment{}, err
		}
		meta.ResultFetched = true
		resultHash = investigation.Digest(data)
	}
	if err := ctx.Err(); err != nil {
		return Assessment{}, err
	}
	report.Provenance = "collected_https"
	meta.CollectedAt = time.Now().UTC().Format(time.RFC3339Nano)
	receiptHash := investigation.Digest(raw)
	if reveal {
		meta.ReceiptSHA256 = receiptHash
	}
	return Assessment{Report: report, Collection: meta, Receipt: run, ReceiptHash: receiptHash, ResultHash: resultHash}, nil
}
