package collection

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Source identifies the two artifacts for one collection run.
type Source struct {
	base  string
	runID string
}

// NewSource validates an HTTPS base URL and a single safe run ID.
func NewSource(base, runID string) (Source, error) {
	if !validBase(base) || !validRunID(runID) {
		return Source{}, errors.New("invalid collection source")
	}
	return Source{base: strings.TrimSuffix(base, "/"), runID: runID}, nil
}

// ReceiptURL returns the receipt artifact URL, or an empty string for a zero Source.
func (s Source) ReceiptURL() string {
	if s.base == "" || s.runID == "" {
		return ""
	}
	return s.base + "/" + s.runID + "/receipt.json"
}

// ResultURL returns the result artifact URL, or an empty string for a zero Source.
func (s Source) ResultURL() string {
	if s.base == "" || s.runID == "" {
		return ""
	}
	return s.base + "/" + s.runID + "/result.csv"
}

// CustodyURL is fixed by the reviewer's source, never by the receipt.
func (s Source) CustodyURL() string {
	if s.base == "" || s.runID == "" {
		return ""
	}
	return s.base + "/" + s.runID + "/custody.jsonl"
}

// RunID returns the validated run ID, or an empty string for a zero Source.
func (s Source) RunID() string { return s.runID }

func validBase(base string) bool {
	if len(base) == 0 || len(base) > 2048 || !strings.HasPrefix(base, "https://") || strings.TrimSpace(base) != base || strings.ContainsAny(base, "\\%#?") {
		return false
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return false
	}
	host := u.Hostname()
	if host == "" || strings.HasSuffix(u.Host, ":") || !validHost(host) {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	// Reject malformed host:port forms that net/url can leave in Host.
	if strings.HasPrefix(u.Host, "[") && !strings.Contains(host, ":") {
		return false
	}
	if strings.Contains(u.Host, ":") && u.Port() == "" && net.ParseIP(host) == nil {
		return false
	}
	if strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return false
	}
	if u.Path != "" && u.Path != "/" {
		if u.Path == "/" {
			return true
		}
		path := strings.TrimSuffix(u.Path, "/")
		if !strings.HasPrefix(path, "/") || path == "" {
			return false
		}
		for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
			if !validPathSegment(segment) {
				return false
			}
		}
	}
	return true
}

func validHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) > 253 || host == "" {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func validPathSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	for _, c := range segment {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._~-", c)) {
			return false
		}
	}
	return true
}

func validRunID(id string) bool {
	if len(id) == 0 || len(id) > 128 || !isASCIIAlphaNum(id[0]) {
		return false
	}
	for i := 1; i < len(id); i++ {
		c := id[i]
		if !isASCIIAlphaNum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func isASCIIAlphaNum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
