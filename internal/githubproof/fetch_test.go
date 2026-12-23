package githubproof

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func clientFor(body string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "api.github.com" || r.URL.Path != "/repos/acme/widget/pulls/17" {
			return nil, io.ErrUnexpectedEOF
		}
		return response(http.StatusOK, body), nil
	})}
}

const mergedPull = `{"number":17,"merged":true,"head":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"base":{"repo":{"full_name":"acme/widget"}},"merge_commit_sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","merged_by":{"login":"octocat"},"merged_at":"2025-02-03T04:05:06Z"}`

func TestFetchWithClientMergedSnapshot(t *testing.T) {
	s, err := fetchWithClient(context.Background(), "acme/widget", 17, "secret", clientFor(mergedPull))
	if err != nil {
		t.Fatal(err)
	}
	if s.Repository != "acme/widget" || s.Number != 17 || s.Head != strings.Repeat("a", 40) || !s.Merged || s.MergeCommit != strings.Repeat("b", 40) || s.Actor != "octocat" || s.MergedAt != "2025-02-03T04:05:06Z" {
		t.Fatalf("unexpected snapshot: %#v", s)
	}
}

func TestFetchWithClientOmitsSimulatedUnmergedMergeSHA(t *testing.T) {
	body := `{"number":17,"merged":false,"head":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"base":{"repo":{"full_name":"acme/widget"}},"merge_commit_sha":"cccccccccccccccccccccccccccccccccccccccc","merged_by":null,"merged_at":null}`
	s, err := fetchWithClient(context.Background(), "acme/widget", 17, "", clientFor(body))
	if err != nil {
		t.Fatal(err)
	}
	if s.Merged || s.MergeCommit != "" || s.Actor != "" || s.MergedAt != "" {
		t.Fatalf("unmerged response leaked merge details: %#v", s)
	}
}

func TestFetchWithClientRejectsAmbiguousOrInvalidResponse(t *testing.T) {
	cases := []struct{ name, body string }{
		{"duplicate number", strings.Replace(mergedPull, `"number":17`, `"number":17,"number":17`, 1)},
		{"wrong number", strings.Replace(mergedPull, `"number":17`, `"number":18`, 1)},
		{"wrong repository", strings.Replace(mergedPull, "acme/widget", "other/widget", 1)},
		{"missing actor", strings.Replace(mergedPull, `,"merged_by":{"login":"octocat"}`, "", 1)},
		{"invalid actor", strings.Replace(mergedPull, "octocat", "bad\\u0007actor", 1)},
		{"invalid timestamp", strings.Replace(mergedPull, "2025-02-03T04:05:06Z", "yesterday", 1)},
		{"invalid head", strings.Replace(mergedPull, strings.Repeat("a", 40), "not-a-sha", 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fetchWithClient(context.Background(), "acme/widget", 17, "", clientFor(tc.body)); err == nil {
				t.Fatal("expected response to be rejected")
			}
		})
	}
}

func TestFetchWithClientRejectsTimestampOnUnmergedPull(t *testing.T) {
	body := `{"number":17,"merged":false,"head":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"base":{"repo":{"full_name":"acme/widget"}},"merged_at":"2025-02-03T04:05:06Z"}`
	if _, err := fetchWithClient(context.Background(), "acme/widget", 17, "", clientFor(body)); err == nil {
		t.Fatal("expected conflicting merge timestamp to be rejected")
	}
}

func TestFetchWithClientRejectsNonSuccessStatus(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusFound, "{}"), nil
	})}
	if _, err := fetchWithClient(context.Background(), "acme/widget", 17, "", client); err == nil {
		t.Fatal("expected redirect status to be rejected")
	}
}

func TestTransportBoundaries(t *testing.T) {
	for _, kind := range []string{"redirect", "oversize", "anonymous", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			token := "private-token"
			if kind == "anonymous" {
				token = ""
			}
			client := githubClient()
			client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 || r.URL.Host != "api.github.com" || r.URL.RawQuery != "" || r.Body != nil || r.Header.Get("Authorization") != strings.TrimSpace("Bearer "+token) && token != "" || token == "" && r.Header.Get("Authorization") != "" {
					t.Fatal("unexpected request")
				}
				switch kind {
				case "oversize":
					return response(200, mergedPull+strings.Repeat(" ", maxResponseBytes)), nil
				case "redirect":
					resp := response(302, "")
					resp.Header.Set("Location", "https://example.org/")
					return resp, nil
				case "cancelled":
					return nil, context.Canceled
				}
				return response(200, mergedPull), nil
			})
			_, err := fetchWithClient(context.Background(), "acme/widget", 17, token, client)
			if calls != 1 || (err == nil) != (kind == "anonymous") || err != nil && strings.Contains(err.Error(), "private-token") {
				t.Fatalf("requests %d, error %v", calls, err)
			}
		})
	}
}
