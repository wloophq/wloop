package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVersion17KeepsWhoDrivesASession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	frozen, err := os.ReadFile(filepath.Join("testdata", "schema-v16.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := storeAt(t, schemaSet{16, string(frozen), nil})
	rawExec(t, path,
		`INSERT INTO sessions (session_id, typed_at, typed_line, user_prompt_at, prompt_seen_at) VALUES
		 ('taken', '2026-11-04T10:00:00Z', '/review', '2026-11-04T09:00:00Z', '2026-11-04T10:00:05Z'),
		 ('queued', '2026-11-04T10:00:00Z', '/review', '2026-11-04T09:00:00Z', '2026-11-04T09:00:00Z'),
		 ('driven', '2026-11-04T10:00:00Z', '/review', '2026-11-04T10:30:00Z', '2026-11-04T10:30:00Z'),
		 ('manual', '', '', '2026-11-04T10:00:05Z', '2026-11-04T10:00:05Z')`,
	)
	if _, err := current.migrate(ctx, path, migrateOpts(path)); err != nil {
		t.Fatal(err)
	}
	db, err := current.open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	typed := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	for id, want := range map[string]struct {
		taken  time.Time
		driven bool
	}{"taken": {typed, false}, "queued": {time.Time{}, false}, "driven": {time.Time{}, true}, "manual": {time.Time{}, true}} {
		got, ok, err := New(db).Session(ctx, id)
		if err != nil || !ok || !got.TypedTakenAt.Equal(want.taken) || got.UserDriven() != want.driven {
			t.Errorf("%s: taken at %v, driven %v, %v %v, want %+v", id, got.TypedTakenAt, got.UserDriven(), ok, err, want)
		}
	}
}
