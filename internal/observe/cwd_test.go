package observe

import (
	"strings"
	"testing"
)

func TestRecordCWD(t *testing.T) {
	for _, dir := range []string{"", "relative", "/a/../b", "/a//b", "/a/.", "/a\x00b", "/a\nb", "/a\u202eb", "/a\\b", "/" + strings.Repeat("é", 256)} {
		if got := recordCWD(dir); got != "" {
			t.Errorf("kept ambiguous or overlong path %q", got)
		}
	}
	for _, dir := range []string{"/", "/a b/démo", "/" + strings.Repeat("x", 511)} {
		if got := recordCWD(dir); got != dir {
			t.Errorf("changed recorded path %q to %q", dir, got)
		}
	}
}
