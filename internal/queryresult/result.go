package queryresult

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"io"
	"regexp"
	"unicode/utf8"
)

const (
	maxBytes = 8 << 20
	maxCols  = 256
	maxRows  = 100_000
	maxValue = 64
)

var decimalValue = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)

// Sample summarizes a CSV result without returning its source rows.
type Sample struct {
	SHA256 string
	Rows   int
	Value  string
	Status string
}

// Inspect validates CSV evidence and extracts one scalar metric, when there is
// exactly one data row and the selected cell is a bounded decimal value.
func Inspect(data []byte, metric string) (Sample, error) {
	if len(data) > maxBytes {
		return Sample{}, errors.New("CSV exceeds size limit")
	}
	if !utf8.Valid(data) {
		return Sample{}, errors.New("CSV is not valid UTF-8")
	}
	if hasBareCR(data) {
		return Sample{}, errors.New("CSV contains ambiguous carriage return")
	}
	if hasTooManyColumns(data) {
		return Sample{}, errors.New("CSV row exceeds column limit")
	}

	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	// Only the selected cell is retained across records.
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil {
		return Sample{}, errors.New("CSV header is invalid or missing")
	}
	if len(header) == 0 || len(header) > maxCols {
		return Sample{}, errors.New("CSV header has invalid column count")
	}
	seen := make(map[string]struct{}, len(header))
	metricIndex := -1
	for i, name := range header {
		if name == "" {
			return Sample{}, errors.New("CSV header has an empty column")
		}
		if _, exists := seen[name]; exists {
			return Sample{}, errors.New("CSV header has duplicate columns")
		}
		seen[name] = struct{}{}
		if name == metric {
			metricIndex = i
		}
	}

	rows := 0
	var selected string
	for {
		record, readErr := r.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return Sample{}, errors.New("CSV data is invalid")
		}
		rows++
		if rows > maxRows {
			return Sample{}, errors.New("CSV exceeds row limit")
		}
		if len(record) != len(header) {
			return Sample{}, errors.New("CSV row width does not match header")
		}
		if rows == 1 && metricIndex >= 0 {
			selected = record[metricIndex]
		}
	}

	sample := Sample{
		SHA256: hex.EncodeToString(sha256Bytes(data)),
		Rows:   rows,
	}
	switch {
	case rows == 0:
		sample.Status = "empty"
	case rows > 1:
		sample.Status = "multiple_rows"
	case metricIndex < 0:
		sample.Status = "missing_metric"
	case len(selected) > maxValue || !decimalValue.MatchString(selected):
		sample.Status = "non_numeric"
	default:
		sample.Status = "observed"
		sample.Value = selected
	}
	return sample, nil
}

func sha256Bytes(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

func hasBareCR(data []byte) bool {
	for i, b := range data {
		if b == '\r' && (i+1 == len(data) || data[i+1] != '\n') {
			return true
		}
	}
	return false
}

// hasTooManyColumns performs a bounded lexical pass before encoding/csv can
// allocate a field slice for a record. Commas and newlines inside quoted fields
// do not count as separators. encoding/csv still performs full syntax checks.
func hasTooManyColumns(data []byte) bool {
	fields := 1
	inQuotes := false
	fieldStart := true
	for i := 0; i < len(data); i++ {
		b := data[i]
		if inQuotes {
			if b == '"' {
				if i+1 < len(data) && data[i+1] == '"' {
					i++
				} else {
					inQuotes = false
				}
			}
			continue
		}
		switch b {
		case '"':
			if fieldStart {
				inQuotes = true
				fieldStart = false
			}
		case ',':
			fields++
			if fields > maxCols {
				return true
			}
			fieldStart = true
		case '\n':
			fields = 1
			fieldStart = true
		default:
			fieldStart = false
		}
	}
	return false
}
