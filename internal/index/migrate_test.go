package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradePreservesV1Metadata(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "index.sqlite")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(schema + `
		INSERT INTO sources VALUES(1,'claude','local','/fixture');
		INSERT INTO checkpoints VALUES(1,1,'',4,zeroblob(32));
		INSERT INTO events VALUES(1,1,0,0,2,'message.user','','2026-01-01T00:00:00Z',0,0,NULL,NULL);
		INSERT INTO events VALUES(1,1,2,0,4,'message.assistant','','2026-01-01T00:00:00.01Z',0,0,NULL,NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := openTestStore(t, dir)
	hits, err := s.Search(t.Context(), Query{Limit: 2})
	if err != nil || len(hits) != 2 || hits[0].Kind != "message.assistant" || hits[0].OccurredAt.Nanosecond() != 10000000 || hits[1].Tool != "" {
		t.Fatalf("upgrade: %+v %v", hits, err)
	}
}
