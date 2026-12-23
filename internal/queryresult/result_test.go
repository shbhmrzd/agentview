package queryresult

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestInspectStatusesAndDigest(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		metric string
		status string
		value  string
		rows   int
	}{
		{"observed", "score,label\n-12.50,x\n", "score", "observed", "-12.50", 1},
		{"empty", "score,label\n", "score", "empty", "", 0},
		{"multiple", "score\n1\n2\n", "score", "multiple_rows", "", 2},
		{"missing", "score\n1\n", "absent", "missing_metric", "", 1},
		{"leading zero", "score\n001\n", "score", "non_numeric", "", 1},
		{"quoted newline", "key,score\n\"a\nb\",5\n", "score", "observed", "5", 1},
		{"non numeric", "score\n1e2\n", "score", "non_numeric", "", 1},
		{"long numeric", "score\n" + strings.Repeat("1", 65) + "\n", "score", "non_numeric", "", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Inspect([]byte(tc.input), tc.metric)
			if err != nil {
				t.Fatalf("Inspect returned error: %v", err)
			}
			if got.Status != tc.status || got.Value != tc.value || got.Rows != tc.rows {
				t.Fatalf("got %+v; want status=%q value=%q rows=%d", got, tc.status, tc.value, tc.rows)
			}
			digest := sha256.Sum256([]byte(tc.input))
			if got.SHA256 != hex.EncodeToString(digest[:]) {
				t.Fatalf("unexpected digest: %s", got.SHA256)
			}
		})
	}
}

func TestInspectCSVValidation(t *testing.T) {
	invalid := []struct {
		name string
		data []byte
	}{
		{"empty input", nil},
		{"empty header", []byte(",x\n1,2\n")},
		{"duplicate header", []byte("x,x\n1,2\n")},
		{"invalid utf8", []byte{'x', '\n', 0xff}},
		{"bad quote", []byte("x\n\"bad\n")},
		{"wrong width", []byte("x,y\n1\n")},
		{"bare carriage return", []byte("x\n1\r2\n")},
		{"too many columns", []byte(strings.Repeat("x,", maxCols) + "x\n")},
		{"comma-heavy row", []byte("x\n" + strings.Repeat(",", 1<<20) + "\n")},
		{"too many bytes", make([]byte, maxBytes+1)},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Inspect(tc.data, "x"); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestInspectAllowsCRLF(t *testing.T) {
	got, err := Inspect([]byte("x\r\n3\r\n"), "x")
	if err != nil || got.Status != "observed" || got.Value != "3" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestInspectCountsQuotedCommasAsOneColumn(t *testing.T) {
	got, err := Inspect([]byte("x,y\n\"a,b,c\",4\n"), "y")
	if err != nil || got.Status != "observed" || got.Value != "4" {
		t.Fatalf("got %+v, %v", got, err)
	}
}
