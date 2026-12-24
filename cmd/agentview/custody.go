package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/shbhmrzd/agentview/internal/custody"
	"github.com/shbhmrzd/agentview/internal/investigation"
)

const custodyUsage = "agentview custody sign --action published|received|archived --trust <public.pem> --receipt <run.json> --result <result.csv> [--chain <history.jsonl> --checkpoint <sha256>] < signing-key.pem\n       agentview custody checkpoint --trust <public.pem> --chain <history.jsonl>"

type publisherOptions struct {
	mode, action, trust, receipt, result, chain, checkpoint string
}

func (o *publisherOptions) parse(args []string) error {
	invalid := errors.New("invalid custody options")
	if len(args) == 0 {
		return invalid
	}
	o.mode = args[0]
	fs := flag.NewFlagSet("custody", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for name, ptr := range map[string]*string{"action": &o.action, "trust": &o.trust, "receipt": &o.receipt, "result": &o.result, "chain": &o.chain, "checkpoint": &o.checkpoint} {
		fs.Func(name, "single required value", func(s string) error {
			if s == "" || *ptr != "" {
				return invalid
			}
			*ptr = s
			return nil
		})
	}
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || o.trust == "" {
		return invalid
	}
	switch o.mode {
	case "checkpoint":
		if o.chain == "" || fs.NFlag() != 2 {
			return invalid
		}
	case "sign":
		if o.receipt == "" || o.result == "" {
			return invalid
		}
		switch o.action {
		case "published":
			if o.chain != "" || o.checkpoint != "" {
				return invalid
			}
		case "received", "archived":
			if o.chain == "" || o.checkpoint == "" {
				return invalid
			}
		default:
			return invalid
		}
	default:
		return invalid
	}
	return nil
}

func runCustody(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(out, custodyUsage)
		fmt.Fprintln(out, "Publish from a trusted environment. Signing reads one unencrypted Ed25519 PKCS#8 PEM from standard input and writes a new history. Store the checkpoint independently.")
		return 0
	}
	var o publisherOptions
	if o.parse(args) != nil {
		fmt.Fprintln(errOut, custodyUsage)
		return 2
	}
	data, err := o.build(ctx, in)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	if ctx.Err() != nil {
		return 1
	}
	if n, err := out.Write(data); err != nil || n != len(data) {
		fmt.Fprintln(errOut, "could not write custody output")
		return 1
	}
	return 0
}

func loadPolicy(trust, checkpoint string) (custody.Policy, error) {
	raw, err := evidenceFile(trust, "public trust bundle", 64<<10)
	if err != nil {
		return custody.Policy{}, err
	}
	keys, err := custody.ParseTrust(raw)
	if err != nil {
		return custody.Policy{}, err
	}
	return custody.Policy{Keys: keys, Checkpoint: checkpoint}, nil
}

func (o publisherOptions) build(ctx context.Context, in io.Reader) ([]byte, error) {
	policy, err := loadPolicy(o.trust, o.checkpoint)
	if err != nil {
		return nil, err
	}
	chain, err := evidenceFile(o.chain, "custody history", custody.MaxChainBytes)
	if err != nil {
		return nil, err
	}
	if o.mode == "checkpoint" {
		h, err := custody.Inspect(chain, policy.Keys)
		if err != nil {
			return nil, err
		}
		return []byte(h.Tip + "\n"), nil
	}
	receipt, err := evidenceFile(o.receipt, "receipt", 256<<10)
	if err != nil {
		return nil, err
	}
	run, err := investigation.ParseReceipt(receipt)
	if err != nil {
		return nil, err
	}
	csv, err := evidenceFile(o.result, "result", 8<<20)
	if err != nil {
		return nil, err
	}
	resultHash := investigation.Digest(csv)
	if run.ResultSHA256 != resultHash {
		return nil, errors.New("receipt does not bind this result")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f, ok := in.(*os.File); ok {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return nil, errors.New("supply the private signing key by pipe or redirection")
		}
	}
	raw, err := io.ReadAll(io.LimitReader(in, (64<<10)+1))
	defer clear(raw)
	if err != nil {
		return nil, errors.New("cannot read signing key")
	}
	key, err := custody.ParsePrivate(raw)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return policy.Extend(chain, investigation.Digest(receipt), resultHash, o.action, time.Now(), key)
}
