package audit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// Review inputs are assertions supplied by the reviewer. Matching a receipt
// does not authenticate its producer or create a trusted authority grant.
type reviewBundle struct {
	Version  int         `json:"version"`
	Agent    string      `json:"agent"`
	Sources  []string    `json:"sources"`
	Scopes   []ScopeRule `json:"scopes"`
	Bindings []binding   `json:"bindings"`
	Receipts []receipt   `json:"receipts"`
}
type operation struct {
	Service   string `json:"service"`
	Operation string `json:"operation"`
	Principal string `json:"principal"`
	Account   string `json:"account"`
	Resource  string `json:"resource"`
	Effect    string `json:"effect"`
}
type binding struct {
	Position
	CallID string `json:"call_id"`
	operation
}
type receipt struct {
	operation
	Result string `json:"result"`
}

func (op operation) valid() bool {
	for _, v := range []string{op.Service, op.Operation, op.Principal, op.Account, op.Resource, op.Effect} {
		if v == "" || len(v) > 512 || strings.TrimSpace(v) != v || strings.ContainsRune(v, 0) {
			return false
		}
	}
	return true
}

func readBundle(path string) (reviewBundle, error) {
	var b reviewBundle
	if path == "" {
		return b, nil
	}
	bad := errors.New("expected a regular evidence file up to 256 KiB")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPolicyBytes {
		return b, bad
	}
	f, err := os.Open(path)
	if err != nil {
		return b, bad
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPolicyBytes+1))
	if err != nil || int64(len(data)) != info.Size() {
		return b, bad
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	bad = errors.New("invalid evidence JSON, version or source positions")
	if !utf8.Valid(data) || !validValue(json.NewDecoder(bytes.NewReader(data)), 0) || d.Decode(&b) != nil || d.Decode(new(any)) != io.EOF || b.Version != 1 || len(b.Sources) < 2 || len(b.Sources) > 33 {
		return reviewBundle{}, bad
	}
	// Zero is a meaningful source number. An omitted source must not silently
	// attach a boundary to the root.
	var fields struct {
		Scopes, Bindings []struct {
			Source *int `json:"source"`
		}
	}
	if json.Unmarshal(data, &fields) != nil {
		return reviewBundle{}, bad
	}
	for _, p := range append(fields.Scopes, fields.Bindings...) {
		if p.Source == nil {
			return reviewBundle{}, bad
		}
	}
	return b, nil
}

type operationKey struct{ service, id string }

// Attribute an imported outcome only after both the local call and the
// supplied remote identity match. IDs have meaning within a service.
func (b reviewBundle) evaluate(agent string, digests []string, launches map[Position]bool, calls map[Position]string) (*ScopeIndex, map[Position]string, error) {
	if b.Version != 0 && (b.Agent != agent || !slices.Equal(b.Sources, digests)) {
		return nil, nil, errors.New("evidence does not match the provider and ordered source snapshots")
	}
	idx, err := NewScopeIndex(b.Scopes)
	if err != nil {
		return nil, nil, err
	}
	for _, rule := range b.Scopes {
		if !launches[rule.Position] {
			return nil, nil, errors.New("scope must identify a linked launch request")
		}
	}
	outcomes := map[Position]string{}
	byOperation := map[operationKey]binding{}
	for _, v := range b.Bindings {
		key := operationKey{v.Service, v.Operation}
		if !v.valid() || v.CallID == "" || calls[v.Position] != v.CallID || outcomes[v.Position] != "" || byOperation[key].CallID != "" {
			return nil, nil, errors.New("binding must uniquely identify a linked action and service operation")
		}
		byOperation[key] = v
		outcomes[v.Position] = "missing_receipt"
	}
	for _, r := range b.Receipts {
		match, ok := byOperation[operationKey{r.Service, r.Operation}]
		if !ok || !r.valid() || outcomes[match.Position] != "missing_receipt" {
			return nil, nil, errors.New("unmatched, duplicate or incomplete service receipt")
		}
		switch r.Result {
		case "accepted", "rejected", "changed", "failed":
		default:
			return nil, nil, errors.New("unknown service result")
		}
		if r.operation != match.operation {
			outcomes[match.Position] = "identity_mismatch"
		} else {
			outcomes[match.Position] = "reported_" + r.Result
		}
	}
	return idx, outcomes, nil
}
