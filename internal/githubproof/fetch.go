// Package githubproof reads a pull request directly from GitHub's REST API.
package githubproof

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/shbhmrzd/agentview/internal/action"
)

const maxResponseBytes = 1 << 20

// Snapshot contains the pull request state needed to establish its merge result.
type Snapshot struct {
	Repository  string
	Number      int
	Head        string
	Merged      bool
	MergeCommit string
	Actor       string
	MergedAt    string
}

// Fetch retrieves one explicitly identified pull request from GitHub.com.
// The token is used only when supplied by the caller; no ambient credentials are read.
func Fetch(ctx context.Context, repo string, number int, token string) (Snapshot, error) {
	return fetchWithClient(ctx, repo, number, token, githubClient())
}

func githubClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func fetchWithClient(ctx context.Context, repo string, number int, token string, client *http.Client) (Snapshot, error) {
	if !action.ValidRepository(repo) || number <= 0 || client == nil {
		return Snapshot{}, errors.New("invalid pull request target")
	}
	parts := strings.Split(repo, "/")
	u := url.URL{Scheme: "https", Host: "api.github.com", Path: fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(parts[0]), url.PathEscape(parts[1]), number)}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Snapshot{}, errors.New("could not create GitHub request")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return Snapshot{}, errors.New("GitHub pull request lookup failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Snapshot{}, errors.New("GitHub did not return the requested pull request")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes {
		return Snapshot{}, errors.New("GitHub pull request response is invalid")
	}
	return parseSnapshot(body, repo, number)
}

func parseSnapshot(body []byte, repo string, number int) (Snapshot, error) {
	root, err := uniqueObject(body, map[string]bool{"number": true, "head": true, "base": true, "merged": true, "merge_commit_sha": true, "merged_by": true, "merged_at": true})
	if err != nil {
		return Snapshot{}, errors.New("GitHub pull request response is ambiguous or malformed")
	}
	var gotNumber int
	var merged bool
	var headRaw, baseRaw json.RawMessage
	if decodeRequired(root, "number", &gotNumber) != nil || gotNumber != number || decodeRequired(root, "merged", &merged) != nil || decodeRequired(root, "head", &headRaw) != nil || decodeRequired(root, "base", &baseRaw) != nil {
		return Snapshot{}, errors.New("GitHub pull request identity or fields do not match")
	}
	head, err := uniqueObject(headRaw, map[string]bool{"sha": true})
	if err != nil {
		return Snapshot{}, errors.New("GitHub pull request head is malformed")
	}
	var headSHA string
	if decodeRequired(head, "sha", &headSHA) != nil || !validSHA(headSHA) {
		return Snapshot{}, errors.New("GitHub pull request head is malformed")
	}
	base, err := uniqueObject(baseRaw, map[string]bool{"repo": true})
	if err != nil {
		return Snapshot{}, errors.New("GitHub pull request base is malformed")
	}
	var repoRaw json.RawMessage
	if decodeRequired(base, "repo", &repoRaw) != nil {
		return Snapshot{}, errors.New("GitHub pull request repository is missing")
	}
	repoObj, err := uniqueObject(repoRaw, map[string]bool{"full_name": true})
	if err != nil {
		return Snapshot{}, errors.New("GitHub pull request repository is malformed")
	}
	var fullName string
	if decodeRequired(repoObj, "full_name", &fullName) != nil || !strings.EqualFold(fullName, repo) {
		return Snapshot{}, errors.New("GitHub pull request repository does not match")
	}
	snapshot := Snapshot{Repository: repo, Number: number, Head: headSHA, Merged: merged}
	if !merged {
		if raw, ok := root["merged_by"]; ok && !isNull(raw) {
			return Snapshot{}, errors.New("GitHub unmerged pull request has a merge actor")
		}
		if raw, ok := root["merged_at"]; ok && !isNull(raw) {
			return Snapshot{}, errors.New("GitHub unmerged pull request has a merge timestamp")
		}
		return snapshot, nil
	}
	var mergeSHA string
	var mergedAt string
	if decodeRequired(root, "merge_commit_sha", &mergeSHA) != nil || !validSHA(mergeSHA) || decodeRequired(root, "merged_at", &mergedAt) != nil || !validTimestamp(mergedAt) {
		return Snapshot{}, errors.New("GitHub merged pull request is missing valid merge details")
	}
	mergedByRaw, ok := root["merged_by"]
	if !ok {
		return Snapshot{}, errors.New("GitHub merged pull request is missing its actor")
	}
	actorObj, err := uniqueObject(mergedByRaw, map[string]bool{"login": true})
	if err != nil {
		return Snapshot{}, errors.New("GitHub merged pull request actor is malformed")
	}
	var actor string
	if decodeRequired(actorObj, "login", &actor) != nil || strings.TrimSpace(actor) != actor || actor == "" || hasControl(actor) {
		return Snapshot{}, errors.New("GitHub merged pull request actor is malformed")
	}
	snapshot.MergeCommit, snapshot.Actor, snapshot.MergedAt = mergeSHA, actor, mergedAt
	return snapshot, nil
}

// uniqueObject retains only relevant keys and rejects duplicate keys at that level.
func uniqueObject(raw []byte, relevant map[string]bool) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, errors.New("not an object")
	}
	result := make(map[string]json.RawMessage)
	seen := make(map[string]bool)
	for d.More() {
		keyToken, e := d.Token()
		if e != nil {
			return nil, e
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("invalid object key")
		}
		var value json.RawMessage
		if e := d.Decode(&value); e != nil {
			return nil, e
		}
		if relevant[key] {
			if seen[key] {
				return nil, errors.New("duplicate relevant key")
			}
			seen[key] = true
			result[key] = value
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	return result, nil
}

func decodeRequired(fields map[string]json.RawMessage, key string, dst any) error {
	raw, ok := fields[key]
	if !ok || isNull(raw) {
		return errors.New("missing field")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return err
	}
	return nil
}

func isNull(raw json.RawMessage) bool { return strings.TrimSpace(string(raw)) == "null" }

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func validTimestamp(s string) bool {
	if strings.TrimSpace(s) == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}
