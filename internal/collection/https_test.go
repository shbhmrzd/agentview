package collection

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testHTTPS(t *testing.T, server *httptest.Server) (*HTTPS, Source) {
	t.Helper()
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	h, err := NewHTTPS("")
	if err != nil {
		t.Fatal(err)
	}
	h, err = h.WithCA(block)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSource(server.URL, "run-123")
	if err != nil {
		t.Fatal(err)
	}
	return h, s
}

func TestHTTPSFetchesReceiptAndResult(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/run-123/receipt.json":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/run-123/result.csv":
			_, _ = w.Write([]byte("name,value\nalpha,1\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h, s := testHTTPS(t, srv)
	got, err := h.Receipt(context.Background(), s)
	if err != nil || string(got) != `{"ok":true}` {
		t.Fatalf("Receipt() = %q, %v", got, err)
	}
	got, err = h.Result(context.Background(), s)
	if err != nil || string(got) != "name,value\nalpha,1\n" {
		t.Fatalf("Result() = %q, %v", got, err)
	}
}

func TestHTTPSRejectsRedirectAndNon200(t *testing.T) {
	var reached atomic.Bool
	dest := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached.Store(true) }))
	defer dest.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/run-123/receipt.json" {
			http.Redirect(w, r, dest.URL, http.StatusFound)
			return
		}
		http.Error(w, "private response detail", http.StatusBadGateway)
	}))
	defer srv.Close()
	h, s := testHTTPS(t, srv)
	if _, err := h.Receipt(context.Background(), s); err == nil || reached.Load() {
		t.Fatalf("redirect result: err=%v destination reached=%v", err, reached.Load())
	}
	if _, err := h.Result(context.Background(), s); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("non-200 error was not private-value-free: %v", err)
	}
}

func TestHTTPSHandlesEmptyAndOversizedBodies(t *testing.T) {
	oversized := strings.Repeat("x", maxResultBytes+1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "receipt.json") {
			return
		}
		_, _ = w.Write([]byte(oversized))
	}))
	defer srv.Close()
	h, s := testHTTPS(t, srv)
	got, err := h.Receipt(context.Background(), s)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty receipt = %q, %v", got, err)
	}
	if _, err := h.Result(context.Background(), s); err == nil || strings.Contains(err.Error(), "xxxxx") {
		t.Fatalf("oversized error = %v", err)
	}
}

func TestHTTPSRejectsPartialAndCompressedResponses(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "receipt.json") {
			w.Header().Set("Content-Range", "bytes 0-1/10")
		} else {
			w.Header().Add("Content-Encoding", "gzip")
		}
		_, _ = w.Write([]byte("data"))
	}))
	defer srv.Close()
	h, s := testHTTPS(t, srv)
	if _, err := h.Receipt(context.Background(), s); err == nil {
		t.Fatal("partial response accepted")
	}
	if _, err := h.Result(context.Background(), s); err == nil {
		t.Fatal("compressed response accepted")
	}
}

func TestHTTPSHandlesCancellationAndTruncatedBody(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Length", "12")
		_, _ = w.Write([]byte("short"))
	}))
	defer srv.Close()
	h, s := testHTTPS(t, srv)
	if _, err := h.Result(context.Background(), s); err == nil {
		t.Fatal("expected truncated response error")
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Receipt(cancelCtx, s); err == nil {
		t.Fatal("expected cancellation error")
	}

	// A live cancellation also interrupts a request after it has started.
	ctx, cancelLater := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelLater()
	if _, err := h.fetch(ctx, strings.TrimSuffix(s.ReceiptURL(), "/receipt.json")+"/cancel", maxReceiptBytes); err == nil {
		t.Fatal("expected timed cancellation error")
	}
}

func TestHTTPSWithCAReplacesSystemRootsAndRejectsInvalidPEM(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	s, err := NewSource(srv.URL, "run-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := new(HTTPS).Receipt(context.Background(), s); err == nil {
		t.Fatal("zero-value transport unexpectedly trusted test server")
	}
	h, err := NewHTTPS("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WithCA([]byte("not a certificate")); err == nil {
		t.Fatal("invalid CA accepted")
	}
	root, err := x509.ParseCertificate(srv.Certificate().Raw)
	if err != nil {
		t.Fatal(err)
	}
	h, err = h.WithCA(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.Receipt(context.Background(), s)
	if err != nil || string(got) != "ok" {
		t.Fatalf("CA-backed request = %q, %v", got, err)
	}
}

func TestHTTPSOnlySendsExplicitBearerCredential(t *testing.T) {
	var seen atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Get("Authorization"))
		if r.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("Accept-Encoding = %q", r.Header.Get("Accept-Encoding"))
		}
		_, _ = fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	_, source := testHTTPS(t, srv)
	h, err := NewHTTPS("manual-token")
	if err != nil {
		t.Fatal(err)
	}
	h, err = h.WithCA(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Receipt(context.Background(), source); err != nil || seen.Load() != "Bearer manual-token" {
		t.Fatalf("request credential=%q err=%v", seen.Load(), err)
	}
	if _, err := NewHTTPS("bad\ntoken"); err == nil {
		t.Fatal("header injection accepted")
	}
}

func TestHTTPSReturnsGenericRequestError(t *testing.T) {
	h := new(HTTPS)
	s, _ := NewSource("https://127.0.0.1:1", "run-123")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := h.Receipt(ctx, s)
	if err == nil || errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("request error leaked details: %v", err)
	}
}
