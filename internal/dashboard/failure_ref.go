package dashboard

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// The filtered history and the subsequent investigation have different
// reader IDs. Bind the selected occurrence to the observer generation, the
// entire prefix through that native record, and its block within the row.
// Appending preserves the reference. A different prefix invalidates it.
type failureRead struct {
	key, source, reader string
	generation          int64
	records             recordFingerprint
}

func (r *failureRead) reference(e observe.Event) string {
	if !recordedFailure(e) || e.PartialRecord || r.records == (recordFingerprint{}) {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(r.key))
	fmt.Fprintf(mac, "%s/%s/%d/%d/%d/%s/", r.source, r.reader, r.generation, e.Source.Offset, e.Source.BlockIndex, e.Kind)
	mac.Write(r.records[:])
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// Reveal equality of the exact native input bytes within this one read only.
// A fresh, unexported key prevents stable tags across sources or later reads.
// No arguments, per-request dictionary or raw input digests are retained.
func privateInputGroups() func(string, []byte) string {
	key := []byte(rand.Text())
	return func(tool string, input []byte) string {
		if len(tool) == 0 || len(tool) > 256 || len(input) == 0 || len(input) > 256*1024 ||
			bytes.Equal(input, []byte("null")) || bytes.Equal(input, []byte(`""`)) {
			return ""
		}
		mac := hmac.New(sha256.New, key)
		fmt.Fprintf(mac, "%d:%s", len(tool), tool)
		mac.Write(input)
		return hex.EncodeToString(mac.Sum(nil)[:16])
	}
}
