//go:build darwin || linux

package checkledger

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryReadOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if rows := history(t, dir, CI, 1); len(rows) != 0 {
		t.Fatal("unexpected initial history")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("read created ledger directory")
	}
	s := writer(t, dir)
	start(t, s, root, CI)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, filename)
	for name, mode := range map[string]os.FileMode{dir: 0700, path: 0600} {
		info, err := os.Lstat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("wrong permissions on %s", name)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	db, err := connect(t.Context(), dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DELETE FROM attempts"); err == nil {
		t.Fatal("reader allowed a write")
	}
	if rows := history(t, dir, CI, 1); len(rows) != 1 {
		t.Fatal("could not read history with read-only permissions")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("read created sidecars")
	}
	again, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, again) {
		t.Fatal("read changed database bytes")
	}
}

func TestPrivateStorage(t *testing.T) {
	for _, tc := range []string{"public directory", "directory link", "public database", "database link", "hardlink", "journal link", "WAL"} {
		t.Run(tc, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "private")
			path := filepath.Join(dir, filename)
			target := filepath.Join(base, "untouched")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.Mkdir(dir, 0700))
			must(os.WriteFile(target, []byte("untouched"), 0600))
			switch tc {
			case "public directory":
				must(os.Chmod(dir, 0755))
			case "directory link":
				link := filepath.Join(base, "link")
				must(os.Symlink(dir, link))
				dir = link
			case "public database":
				must(os.WriteFile(path, nil, 0600))
				must(os.Chmod(path, 0644))
			case "database link":
				must(os.Symlink(target, path))
			case "hardlink":
				must(os.Link(target, path))
			case "journal link":
				must(os.Symlink(target, path+"-journal"))
			case "WAL":
				must(os.WriteFile(path+"-wal", nil, 0600))
			}
			if _, err := History(t.Context(), dir, root, CI, 1); err != errPrivate {
				t.Fatalf("expected private read failure, got %v", err)
			}
			if s, err := Open(t.Context(), dir); s != nil || err != errPrivate {
				t.Fatalf("expected private write failure, got %v", err)
			}
			data, err := os.ReadFile(target)
			if err != nil || string(data) != "untouched" {
				t.Fatal("modified linked target")
			}
		})
	}
}

func TestIncompatibleLedger(t *testing.T) {
	for _, statement := range []string{
		"CREATE TABLE unrelated (id INTEGER)",
		"PRAGMA application_id=0x4156434b; PRAGMA user_version=2",
		"PRAGMA application_id=1234; PRAGMA user_version=1",
	} {
		dir := filepath.Join(t.TempDir(), "private")
		if err := checkFiles(dir, true); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, filename)
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := History(t.Context(), dir, root, CI, 1); err != errStore {
			t.Fatal("read foreign database as check history")
		}
		if _, err := Open(t.Context(), dir); err != errStore {
			t.Fatal("claimed foreign database")
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, original) {
			t.Fatal("rewrote foreign database")
		}
	}
}
