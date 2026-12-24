package collection

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shbhmrzd/agentview/internal/investigation"
)

func TestCustodyHistoryResource(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/prefix/r1/custody.jsonl" || r.Method != "GET" {
			t.Error("unexpected history URL")
		}
		_, _ = w.Write([]byte("test\n"))
	}))
	defer server.Close()
	client, _ := testHTTPS(t, server)
	s, err := NewSource(server.URL+"/prefix", "r1")
	if err != nil {
		t.Fatal(err)
	}
	data, err := client.Custody(context.Background(), s)
	if err != nil || string(data) != "test\n" || (Source{}).CustodyURL() != "" {
		t.Fatal(err)
	}
}

func TestCollectedDigestsUseActualBytes(t *testing.T) {
	s, p, q, a := example(t)
	a.result = []byte("rejected\n10\n")
	v, err := collect(context.Background(), a, s, p, q, false)
	if err != nil || v.ResultHash != investigation.Digest(a.result) || v.ResultHash == v.Receipt.ResultSHA256 || v.ReceiptHash != investigation.Digest(a.receipt) {
		t.Fatal("incorrect artifact fingerprints")
	}
	data, _ := json.Marshal(v)
	if bytes.Contains(data, []byte(v.ResultHash)) || bytes.Contains(data, []byte(v.ReceiptHash)) {
		t.Fatal("private fingerprints serialized")
	}
}
