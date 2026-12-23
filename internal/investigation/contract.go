// Package investigation validates portable, provider-neutral investigation
// plans and execution receipts. It performs no I/O beyond parsing its input.
package investigation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxDocumentBytes = 256 * 1024

type Window struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type Dataset struct {
	Name     string `json:"name"`
	Snapshot string `json:"snapshot,omitempty"`
}

type Plan struct {
	Version     int       `json:"version"`
	Source      string    `json:"source,omitempty"`
	Principal   string    `json:"principal,omitempty"`
	QuerySHA256 string    `json:"query_sha256"`
	Datasets    []Dataset `json:"datasets"`
	Window      Window    `json:"window"`
	Metric      string    `json:"metric"`
	Unit        string    `json:"unit"`
	Claim       string    `json:"claim"`
}

type Receipt struct {
	Version      int       `json:"version"`
	Source       string    `json:"source"`
	RunID        string    `json:"run_id"`
	Principal    string    `json:"principal,omitempty"`
	QuerySHA256  string    `json:"query_sha256,omitempty"`
	Datasets     []Dataset `json:"datasets,omitempty"`
	Window       Window    `json:"window,omitempty"`
	StartedAt    string    `json:"started_at"`
	FinishedAt   string    `json:"finished_at,omitempty"`
	Status       string    `json:"status"`
	ResultSHA256 string    `json:"result_sha256,omitempty"`
	Complete     *bool     `json:"complete,omitempty"`
	Unit         string    `json:"unit,omitempty"`
	SessionID    string    `json:"session_id,omitempty"`
	CallID       string    `json:"call_id,omitempty"`
}

var (
	digestPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	decimalPattern   = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)
	timestampPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$`)
)

// ValidDecimal reports whether s is a simple base-10 integer or decimal with
// no exponent, leading plus sign, or excessive length.
func ValidDecimal(s string) bool { return len(s) > 0 && len(s) <= 64 && decimalPattern.MatchString(s) }

// ParsePlan parses and validates a version 1 investigation plan.
func ParsePlan(data []byte) (Plan, error) {
	var p Plan
	root, err := decodeStrict(data)
	if err != nil {
		return p, err
	}
	m, ok := root.(map[string]any)
	if !ok {
		return p, errors.New("plan must be a JSON object")
	}
	if err := allowedKeys(m, "version", "source", "principal", "query_sha256", "datasets", "window", "metric", "unit", "claim"); err != nil {
		return p, errors.New("invalid plan: unknown field")
	}
	for _, k := range []string{"version", "query_sha256", "datasets", "window", "metric", "unit", "claim"} {
		if _, ok := m[k]; !ok {
			return p, fmt.Errorf("invalid plan: missing field %q", k)
		}
	}
	if err := checkNested(m, true); err != nil {
		return p, fmt.Errorf("invalid plan: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, errors.New("invalid plan fields")
	}
	if p.Version != 1 {
		return Plan{}, errors.New("plan version must be 1")
	}
	if _, ok := m["source"]; ok && !validLabel(p.Source) {
		return Plan{}, errors.New("plan source must be a nonempty string of at most 256 bytes")
	}
	if _, ok := m["principal"]; ok && !validLabel(p.Principal) {
		return Plan{}, errors.New("plan principal must be a nonempty string of at most 256 bytes")
	}
	if !digestPattern.MatchString(p.QuerySHA256) {
		return Plan{}, errors.New("plan query_sha256 must be a lowercase SHA-256 digest")
	}
	if err := validateDatasets(p.Datasets, false, true); err != nil {
		return Plan{}, fmt.Errorf("invalid plan datasets: %w", err)
	}
	if err := validateWindow(p.Window); err != nil {
		return Plan{}, fmt.Errorf("invalid plan window: %w", err)
	}
	if !validLabel(p.Metric) || !validLabel(p.Unit) {
		return Plan{}, errors.New("plan metric and unit must be nonempty strings of at most 256 bytes")
	}
	if !ValidDecimal(p.Claim) {
		return Plan{}, errors.New("plan claim must be a simple decimal string of at most 64 characters")
	}
	return p, nil
}

// ParseReceipt parses and validates a version 1 execution receipt. Optional
// evidence fields may be absent to represent an incomplete receipt.
func ParseReceipt(data []byte) (Receipt, error) {
	var r Receipt
	root, err := decodeStrict(data)
	if err != nil {
		return r, err
	}
	m, ok := root.(map[string]any)
	if !ok {
		return r, errors.New("receipt must be a JSON object")
	}
	if err := allowedKeys(m, "version", "source", "run_id", "principal", "query_sha256", "datasets", "window", "started_at", "finished_at", "status", "result_sha256", "complete", "unit", "session_id", "call_id"); err != nil {
		return r, errors.New("invalid receipt: unknown field")
	}
	for _, k := range []string{"source", "run_id", "started_at", "status"} {
		if _, ok := m[k]; !ok {
			return r, fmt.Errorf("receipt is missing required field %q", k)
		}
	}
	if _, ok := m["version"]; !ok {
		return r, errors.New("receipt is missing required field version")
	}
	if err := checkNested(m, false); err != nil {
		return r, fmt.Errorf("invalid receipt: %w", err)
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return Receipt{}, errors.New("invalid receipt fields")
	}
	if r.Version != 1 {
		return Receipt{}, errors.New("receipt version must be 1")
	}
	if !validLabel(r.Source) || !validLabel(r.RunID) {
		return Receipt{}, errors.New("receipt source and run_id must be nonempty strings of at most 256 bytes")
	}
	if _, ok := m["principal"]; ok && !validLabel(r.Principal) {
		return Receipt{}, errors.New("receipt principal must be a nonempty string of at most 256 bytes")
	}
	if _, ok := m["session_id"]; ok && !validLabel(r.SessionID) {
		return Receipt{}, errors.New("receipt session_id must be a nonempty string of at most 256 bytes")
	}
	if _, ok := m["call_id"]; ok && !validLabel(r.CallID) {
		return Receipt{}, errors.New("receipt call_id must be a nonempty string of at most 256 bytes")
	}
	if r.Status != "succeeded" && r.Status != "failed" && r.Status != "cancelled" && r.Status != "running" {
		return Receipt{}, errors.New("receipt status must be succeeded, failed, cancelled, or running")
	}
	if s, ok := m["query_sha256"]; ok {
		value, valid := s.(string)
		if !valid || !digestPattern.MatchString(value) {
			return Receipt{}, errors.New("receipt query_sha256 must be a lowercase SHA-256 digest")
		}
	}
	if s, ok := m["result_sha256"]; ok {
		value, valid := s.(string)
		if !valid || !digestPattern.MatchString(value) {
			return Receipt{}, errors.New("receipt result_sha256 must be a lowercase SHA-256 digest")
		}
	}
	if _, ok := m["datasets"]; ok {
		if err := validateDatasets(r.Datasets, true, false); err != nil {
			return Receipt{}, fmt.Errorf("invalid receipt datasets: %w", err)
		}
	}
	if _, ok := m["window"]; ok {
		if err := validateWindow(r.Window); err != nil {
			return Receipt{}, fmt.Errorf("invalid receipt window: %w", err)
		}
	}
	if _, ok := m["unit"]; ok && !validLabel(r.Unit) {
		return Receipt{}, errors.New("receipt unit must be a nonempty string of at most 256 bytes")
	}
	started, err := parseTimestamp(r.StartedAt)
	if err != nil {
		return Receipt{}, fmt.Errorf("invalid receipt started_at: %w", err)
	}
	if _, ok := m["finished_at"]; ok {
		finished, e := parseTimestamp(r.FinishedAt)
		if e != nil {
			return Receipt{}, fmt.Errorf("invalid receipt finished_at: %w", e)
		}
		if finished.Before(started) {
			return Receipt{}, errors.New("receipt finished_at must not precede started_at")
		}
	}
	return r, nil
}

func decodeStrict(data []byte) (any, error) {
	if len(data) > maxDocumentBytes {
		return nil, errors.New("JSON document exceeds 256 KiB")
	}
	if !utf8.Valid(data) {
		return nil, errors.New("invalid JSON document")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	v, err := readValue(d, 0)
	if err != nil {
		return nil, errors.New("invalid JSON document")
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errors.New("invalid JSON document: trailing data")
	}
	return v, nil
}

// readValue uses Decoder.Token so duplicate object keys are rejected instead
// of silently taking the final value as encoding/json's map decoder does.
func readValue(d *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, errors.New("excessive JSON nesting")
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		if x == '{' {
			m := make(map[string]any)
			for d.More() {
				kt, e := d.Token()
				if e != nil {
					return nil, e
				}
				k, ok := kt.(string)
				if !ok {
					return nil, errors.New("invalid key")
				}
				if _, exists := m[k]; exists {
					return nil, errors.New("duplicate key")
				}
				v, e := readValue(d, depth+1)
				if e != nil {
					return nil, e
				}
				m[k] = v
			}
			end, e := d.Token()
			if e != nil || end != json.Delim('}') {
				return nil, errors.New("invalid object")
			}
			return m, nil
		}
		if x == '[' {
			a := []any{}
			for d.More() {
				v, e := readValue(d, depth+1)
				if e != nil {
					return nil, e
				}
				a = append(a, v)
			}
			end, e := d.Token()
			if e != nil || end != json.Delim(']') {
				return nil, errors.New("invalid array")
			}
			return a, nil
		}
		return nil, errors.New("unexpected delimiter")
	default:
		if t == nil {
			return nil, errors.New("null is not allowed")
		}
		return t, nil
	}
}

func exactKeys(m map[string]any, keys ...string) error {
	if err := allowedKeys(m, keys...); err != nil {
		return err
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return fmt.Errorf("missing field %q", k)
		}
	}
	return nil
}
func allowedKeys(m map[string]any, keys ...string) error {
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	for k := range m {
		if !allowed[k] {
			return errors.New("unknown field")
		}
	}
	return nil
}
func checkNested(root map[string]any, plan bool) error {
	if value, ok := root["window"]; ok {
		w, valid := value.(map[string]any)
		if !valid {
			return errors.New("window must be an object")
		}
		if err := exactKeys(w, "start", "end"); err != nil {
			return fmt.Errorf("window: %w", err)
		}
	}
	if value, ok := root["datasets"]; ok {
		a, valid := value.([]any)
		if !valid {
			return errors.New("datasets must be an array")
		}
		for i, value := range a {
			d, valid := value.(map[string]any)
			if !valid {
				return fmt.Errorf("dataset %d must be an object", i)
			}
			if plan {
				if err := exactKeys(d, "name", "snapshot"); err != nil {
					return fmt.Errorf("dataset %d: %w", i, err)
				}
			} else if err := allowedKeys(d, "name", "snapshot"); err != nil {
				return fmt.Errorf("dataset %d: %w", i, err)
			}
			if _, ok := d["name"]; !ok {
				return fmt.Errorf("dataset %d is missing name", i)
			}
		}
	}
	return nil
}
func validLabel(s string) bool {
	if strings.TrimSpace(s) != s || s == "" || len(s) > 256 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return false
		}
	}
	return true
}
func validateDatasets(ds []Dataset, snapshotOptional, required bool) error {
	if required && len(ds) == 0 {
		return errors.New("must contain at least one dataset")
	}
	seen := map[string]bool{}
	for _, d := range ds {
		if !validLabel(d.Name) {
			return errors.New("dataset name must be nonempty and at most 256 bytes")
		}
		if seen[d.Name] {
			return errors.New("dataset names must be unique")
		}
		seen[d.Name] = true
		if !snapshotOptional && !validLabel(d.Snapshot) {
			return errors.New("dataset snapshot must be nonempty and at most 256 bytes")
		}
		if snapshotOptional && d.Snapshot != "" && !validLabel(d.Snapshot) {
			return errors.New("dataset snapshot must be nonempty and at most 256 bytes")
		}
	}
	return nil
}
func validateWindow(w Window) error {
	a, err := parseTimestamp(w.Start)
	if err != nil {
		return fmt.Errorf("invalid start: %w", err)
	}
	b, err := parseTimestamp(w.End)
	if err != nil {
		return fmt.Errorf("invalid end: %w", err)
	}
	if !a.Before(b) {
		return errors.New("start must precede end")
	}
	return nil
}
func parseTimestamp(s string) (time.Time, error) {
	if !timestampPattern.MatchString(s) {
		return time.Time{}, errors.New("must be an RFC3339 timestamp with an explicit timezone")
	}
	if !strings.HasSuffix(s, "Z") {
		offset := s[len(s)-6:]
		hh, _ := strconv.Atoi(offset[1:3])
		mm, _ := strconv.Atoi(offset[4:6])
		if hh > 23 || mm > 59 {
			return time.Time{}, errors.New("must use a valid timezone offset")
		}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, errors.New("must be a valid RFC3339 timestamp")
	}
	return t, nil
}
