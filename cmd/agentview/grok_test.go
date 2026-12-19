package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestGrokOnlyReadsSelectedFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "updates.jsonl")
	data, err := os.ReadFile("../../testdata/grok.synthetic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte(`{"method":"session/update","incomplete":"PRIVATE_TAIL"`)...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "summary.json"), []byte(`{"title":"PRIVATE_SIDECAR"}`), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"inspect", "--agent", "grok", "--file", path, "--format", "jsonl"}, &out, &errOut); code != 0 ||
		!bytes.Contains(out.Bytes(), []byte("record.incomplete")) || bytes.Contains(out.Bytes(), []byte("PRIVATE_")) {
		t.Fatalf("inspect failed: %d %s", code, errOut.String())
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(data, after) {
		t.Fatal("source changed")
	}
	for _, args := range [][]string{
		{"inspect", "--agent", "grok", "--dir", root}, {"follow", "--agent", "grok", "--dir", root},
		{"index", "--agent", "grok", "--store", filepath.Join(root, "store"), "--file", path},
	} {
		out.Reset()
		if code := run(context.Background(), args, &out, &errOut); code != 2 || out.Len() != 0 {
			t.Fatalf("unexpected non-file access: %v %d", args, code)
		}
	}
}
