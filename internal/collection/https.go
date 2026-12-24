package collection

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/custody"
)

const (
	maxReceiptBytes = 256 << 10
	maxResultBytes  = 8 << 20
)

// HTTPS reads collection artifacts over HTTPS. Its zero value is ready to use.
// Credentials are sent only when explicitly supplied to NewHTTPS.
type HTTPS struct {
	token string
	roots *x509.CertPool
}

// NewHTTPS constructs an HTTPS reader with an optional explicit bearer token.
func NewHTTPS(token string) (*HTTPS, error) {
	if len(token) > 8<<10 {
		return nil, errors.New("invalid collection transport credential")
	}
	for _, c := range token {
		if c < 0x21 || c > 0x7e {
			return nil, errors.New("invalid collection transport credential")
		}
	}
	return &HTTPS{token: token}, nil
}

// WithCA returns a copy configured to trust the supplied PEM certificates.
// Specifying a CA replaces system roots for this transport.
func (h *HTTPS) WithCA(pem []byte) (*HTTPS, error) {
	if h == nil {
		return nil, errors.New("invalid collection transport")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid collection transport CA")
	}
	copy := *h
	copy.roots = roots
	return &copy, nil
}

// Receipt fetches a run's receipt JSON, subject to a strict size limit.
func (h *HTTPS) Receipt(ctx context.Context, source Source) ([]byte, error) {
	return h.fetch(ctx, source.ReceiptURL(), maxReceiptBytes)
}

// Result fetches a run's result CSV, subject to a strict size limit.
func (h *HTTPS) Result(ctx context.Context, source Source) ([]byte, error) {
	return h.fetch(ctx, source.ResultURL(), maxResultBytes)
}

// Custody retrieves the optional history with the same trust and limits
// as the receipt. The expected checkpoint must come from elsewhere.
func (h *HTTPS) Custody(ctx context.Context, source Source) ([]byte, error) {
	return h.fetch(ctx, source.CustodyURL(), custody.MaxChainBytes)
}

func (h *HTTPS) fetch(ctx context.Context, artifactURL string, limit int64) ([]byte, error) {
	if h == nil || ctx == nil || artifactURL == "" {
		return nil, errors.New("invalid collection request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, artifactURL, nil)
	if err != nil {
		return nil, errors.New("invalid collection request")
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Cache-Control", "no-cache")
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	transport := &http.Transport{
		Proxy:                  nil,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 16 << 10,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: h.roots},
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer transport.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("collection request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("collection response was not successful")
	}
	if len(resp.Header.Values("Content-Range")) != 0 {
		return nil, errors.New("collection response was not complete")
	}
	for _, encoding := range resp.Header.Values("Content-Encoding") {
		if encoding != "" && !strings.EqualFold(strings.TrimSpace(encoding), "identity") {
			return nil, errors.New("collection response encoding is unsupported")
		}
	}
	if resp.ContentLength > limit {
		return nil, errors.New("collection response exceeds size limit")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New("collection response could not be read")
	}
	if int64(len(body)) > limit {
		return nil, errors.New("collection response exceeds size limit")
	}
	return body, nil
}
