package verify

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestHandoffInventoryRetainsExcludedNativeIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-1.jsonl")
	metadata := `{"type":"session_meta","payload":{"id":"fork","cwd":"/checkout","forked_from_id":"parent","git":{"commit_hash":"initial"}}}` + "\n"
	if err := os.WriteFile(path, []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}

	var original, handoff Inventory
	if err := original.AddRoot(context.Background(), "codex", dir); err != nil {
		t.Fatal(err)
	}
	if original.Forks != 1 || len(original.Sources) != 0 {
		t.Fatalf("existing verification inventory changed: %+v", original)
	}
	if err := handoff.AddRootForHandoff(context.Background(), "codex", dir); err != nil {
		t.Fatal(err)
	}
	if len(handoff.Sources) != 1 {
		t.Fatalf("expected retained fork metadata: %+v", handoff)
	}
	source := handoff.Sources[0]
	if source.ID != "fork" || source.Dir != "/checkout" || source.Exclusion != "inherited" ||
		source.InitialCommit != "initial" || !source.Unchanged() {
		t.Fatalf("unexpected source metadata: %+v", source)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	if source.Unchanged() {
		t.Fatal("replacement with identical metadata passed identity check")
	}
}
