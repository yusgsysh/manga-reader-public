package gallerycache

import (
	"database/sql"
	"fmt"
	"testing"

	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"

	"manga-reader/internal/ent"
	"manga-reader/internal/model"
)

const (
	benchCacheRows = 1000
	benchTokenLen  = 10
)

func newBenchClient(b *testing.B) *ent.Client {
	b.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		b.Fatalf("open sqlite: %v", err)
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec("PRAGMA foreign_keys=ON"); err != nil {
		b.Fatalf("foreign keys: %v", err)
	}
	drv := entsql.OpenDB("sqlite3", conn)
	client := ent.NewClient(ent.Driver(drv))
	if err := client.Schema.Create(b.Context()); err != nil {
		b.Fatalf("migrate: %v", err)
	}
	b.Cleanup(func() { client.Close() })

	builders := make([]*ent.GalleryCacheCreate, 0, benchCacheRows)
	for i := range benchCacheRows {
		builders = append(builders, client.GalleryCache.Create().
			SetGalleryID(int64(1_000_000+i)).
			SetToken(benchToken(i)).
			SetTitle(fmt.Sprintf("Bench Gallery %d", i)).
			SetPageCount(40).
			SetTags([]model.Tag{{Namespace: "language", Name: "chinese"}}))
	}
	if err := client.GalleryCache.CreateBulk(builders...).Exec(b.Context()); err != nil {
		b.Fatalf("seed: %v", err)
	}
	return client
}

func benchToken(i int) string {
	// 10 hex-ish chars, like an ExHentai gallery token.
	const alphabet = "0123456789abcdef"
	var b [benchTokenLen]byte
	for j := range b {
		b[j] = alphabet[(i*7+j*3)%len(alphabet)]
	}
	return string(b[:])
}

func benchRefs(n int) []Ref {
	refs := make([]Ref, n)
	for i := range n {
		refs[i] = Ref{GalleryID: int64(1_000_000 + i), Token: benchToken(i)}
	}
	return refs
}

func BenchmarkGet(b *testing.B) {
	client := newBenchClient(b)
	ref := benchRefs(1)[0]
	b.ReportAllocs()
	for b.Loop() {
		if _, ok, err := Get(b.Context(), client, ref.GalleryID, ref.Token); err != nil || !ok {
			b.Fatalf("Get: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkGetMany20(b *testing.B) {
	client := newBenchClient(b)
	refs := benchRefs(20)
	b.ReportAllocs()
	for b.Loop() {
		rows, err := GetMany(b.Context(), client, refs)
		if err != nil {
			b.Fatal(err)
		}
		if len(rows) != len(refs) {
			b.Fatalf("got %d rows, want %d", len(rows), len(refs))
		}
	}
}

func BenchmarkGetMany100(b *testing.B) {
	client := newBenchClient(b)
	refs := benchRefs(100)
	b.ReportAllocs()
	for b.Loop() {
		rows, err := GetMany(b.Context(), client, refs)
		if err != nil {
			b.Fatal(err)
		}
		if len(rows) != len(refs) {
			b.Fatalf("got %d rows, want %d", len(rows), len(refs))
		}
	}
}

func BenchmarkUpsertMeta(b *testing.B) {
	client := newBenchClient(b)
	snap := model.GalleryCacheSnapshot{
		Title:     "Updated Gallery",
		Category:  "Manga",
		PageCount: 40,
		Rating:    4.5,
		Tags:      []model.Tag{{Namespace: "language", Name: "chinese"}},
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		gid := int64(1_000_000 + i%benchCacheRows)
		if err := UpsertMeta(b.Context(), client, gid, benchToken(int(gid-1_000_000)), snap); err != nil {
			b.Fatal(err)
		}
	}
}
