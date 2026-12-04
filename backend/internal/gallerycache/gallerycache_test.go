package gallerycache

import (
	"database/sql"
	"path/filepath"
	"sync"
	"testing"

	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"

	"manga-reader/internal/ent"
	"manga-reader/internal/model"
)

// newTestClient builds an isolated in-memory gallery cache. The benchmark file
// has its own seed helper because it inserts a thousand rows; tests only need
// the schema.
func newTestClient(t *testing.T) *ent.Client {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec("PRAGMA foreign_keys=ON"); err != nil {
		t.Fatalf("foreign keys: %v", err)
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB("sqlite3", conn)))
	if err := client.Schema.Create(t.Context()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

// TestUpsertMetaConcurrentCreate simulates two instances racing on the first
// write of the same gallery. One INSERT wins; the losers must fall back to an
// update instead of returning a unique-constraint error.
func TestUpsertMetaConcurrentCreate(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "cache.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	open := func() *ent.Client {
		conn, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		conn.SetMaxOpenConns(1)
		client := ent.NewClient(ent.Driver(entsql.OpenDB("sqlite3", conn)))
		t.Cleanup(func() { client.Close() })
		return client
	}
	c1 := open()
	if err := c1.Schema.Create(t.Context()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	clients := []*ent.Client{c1, open(), open(), open()}

	start := make(chan struct{})
	errs := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(client *ent.Client) {
			defer wg.Done()
			<-start
			errs <- UpsertMeta(t.Context(), client, 99, "tokentoken", model.GalleryCacheSnapshot{Title: "raced"})
		}(clients[i%len(clients)])
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("UpsertMeta: %v", err)
		}
	}

	rows, err := c1.GalleryCache.Query().All(t.Context())
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(rows) != 1 || rows[0].Title != "raced" {
		t.Fatalf("rows = %d, title = %q; want 1 raced row", len(rows), rows[0].Title)
	}
}

func TestGetManyMatchesExactRefs(t *testing.T) {
	client := newTestClient(t)
	ctx := t.Context()

	// Two tokens for the same gallery id plus an unrelated row: GetMany must
	// not leak either sibling token or the unrelated row.
	for _, token := range []string{"aaaaaaaaaa", "bbbbbbbbbb"} {
		if err := client.GalleryCache.Create().
			SetGalleryID(42).
			SetToken(token).
			SetTitle(token).
			Exec(ctx); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	if err := client.GalleryCache.Create().
		SetGalleryID(7).
		SetToken("cccccccccc").
		SetTitle("unrelated").
		Exec(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}

	refs := []Ref{
		{GalleryID: 42, Token: "aaaaaaaaaa"},
		{GalleryID: 42, Token: "aaaaaaaaaa"}, // duplicate
		{GalleryID: 42, Token: "missing000"},
		{GalleryID: 7, Token: "cccccccccc"},
		{GalleryID: 99, Token: "dddddddddd"},
	}
	got, err := GetMany(ctx, client, refs)
	if err != nil {
		t.Fatalf("GetMany: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 rows, got %d: %v", len(got), got)
	}
	if row := got[Ref{GalleryID: 42, Token: "aaaaaaaaaa"}]; row == nil || row.Title != "aaaaaaaaaa" {
		t.Fatalf("missing exact match for 42/aaaaaaaaaa: %v", row)
	}
	if row := got[Ref{GalleryID: 7, Token: "cccccccccc"}]; row == nil || row.Title != "unrelated" {
		t.Fatalf("missing exact match for 7/cccccccccc: %v", row)
	}
}

func TestGetManyEmpty(t *testing.T) {
	got, err := GetMany(t.Context(), newTestClient(t), nil)
	if err != nil {
		t.Fatalf("GetMany: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("want empty result, got %v", got)
	}
}
