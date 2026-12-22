package sync

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"

	"manga-reader/internal/ent"
	"manga-reader/internal/ident"
)

type queryCountingDriver struct {
	dialect.Driver
	mu    sync.Mutex
	count int
}

func (d *queryCountingDriver) Query(ctx context.Context, query string, args, v any) error {
	d.add(1)
	return d.Driver.Query(ctx, query, args, v)
}

func (d *queryCountingDriver) Exec(ctx context.Context, query string, args, v any) error {
	d.add(1)
	return d.Driver.Exec(ctx, query, args, v)
}

func (d *queryCountingDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if err != nil {
		return nil, err
	}
	return &queryCountingTx{Tx: tx, driver: d}, nil
}

func (d *queryCountingDriver) add(n int) {
	d.mu.Lock()
	d.count += n
	d.mu.Unlock()
}

func (d *queryCountingDriver) snapshot() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.count
}

type queryCountingTx struct {
	dialect.Tx
	driver *queryCountingDriver
}

func (tx *queryCountingTx) Query(ctx context.Context, query string, args, v any) error {
	tx.driver.add(1)
	return tx.Tx.Query(ctx, query, args, v)
}

func (tx *queryCountingTx) Exec(ctx context.Context, query string, args, v any) error {
	tx.driver.add(1)
	return tx.Tx.Exec(ctx, query, args, v)
}

func newCountingTestClient(t *testing.T) (*ent.Client, *queryCountingDriver) {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec("PRAGMA foreign_keys=ON"); err != nil {
		t.Fatalf("enable foreign keys: %v", err)
	}
	if _, err := conn.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatalf("set busy timeout: %v", err)
	}
	drv := &queryCountingDriver{Driver: entsql.OpenDB("sqlite3", conn)}
	client := ent.NewClient(ent.Driver(drv))
	if err := client.Schema.Create(t.Context()); err != nil {
		client.Close()
		t.Fatalf("run migrations: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client, drv
}

func TestReadChangesSinceBatchesRowFetch(t *testing.T) {
	client, drv := newCountingTestClient(t)
	svc := NewService(client, Options{})
	now := time.Now().UTC()

	const n = 10
	for i := range n {
		id := int64(1000 + i)
		tok := fmt.Sprintf("tok%d", i)
		seedProgress(t, client, id, tok, 1, now)
		if _, err := client.Bookshelf.Create().
			SetUserID(testID(1)).
			SetGalleryID(id + 5000).
			SetToken(tok).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Save(t.Context()); err != nil {
			t.Fatalf("seed bookshelf: %v", err)
		}
		if err := svc.RecordUpsert(t.Context(), testID(1), EntityReadingProgress, id, tok); err != nil {
			t.Fatalf("record progress: %v", err)
		}
		if err := svc.RecordUpsert(t.Context(), testID(1), EntityBookshelf, id+5000, tok); err != nil {
			t.Fatalf("record bookshelf: %v", err)
		}
	}
	for i := range n {
		id := int64(3000 + i)
		tok := fmt.Sprintf("cache%d", i)
		seedGalleryCacheRow(t, client, id, tok, now)
		if err := svc.RecordUpsert(t.Context(), ident.Nil(), EntityGalleryCache, id, tok); err != nil {
			t.Fatalf("record gallery cache: %v", err)
		}
	}
	// A vanished row must still be downgraded to a delete tombstone.
	const goneID = 9999
	if err := svc.RecordUpsert(t.Context(), testID(1), EntityReadingProgress, goneID, "gone"); err != nil {
		t.Fatalf("record vanished progress: %v", err)
	}

	before := drv.snapshot()
	changes, _, err := ReadChangesSince(t.Context(), client, 0, testID(1))
	if err != nil {
		t.Fatalf("read changes: %v", err)
	}
	queries := drv.snapshot() - before
	// maxOutboxID + outbox read + one batch query per entity type.
	if queries != 5 {
		t.Fatalf("ReadChangesSince ran %d queries for %d changes, want 5 batched queries", queries, len(changes))
	}

	if len(changes) != 3*n+1 {
		t.Fatalf("changes = %d, want %d", len(changes), 3*n+1)
	}
	upserts := 0
	vanishedDeleted := false
	for _, ch := range changes {
		if ch.GalleryID == goneID {
			if ch.Op != OpDelete || ch.DeletedAt == nil {
				t.Fatalf("vanished row change = %+v, want delete tombstone", ch)
			}
			vanishedDeleted = true
			continue
		}
		if ch.Op != OpUpsert || ch.Row == nil {
			t.Fatalf("change = %+v, want upsert with row", ch)
		}
		if ch.Entity == EntityReadingProgress && ch.Row.CurrentPage != 1 {
			t.Fatalf("progress change = %+v, want current_page 1", ch)
		}
		upserts++
	}
	if !vanishedDeleted {
		t.Fatal("vanished row tombstone missing")
	}
	if upserts != 3*n {
		t.Fatalf("upserts = %d, want %d", upserts, 3*n)
	}
}
