package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"manga-reader/internal/database"
	"manga-reader/internal/ent"
	"manga-reader/internal/ident"
)

// benchBookshelfDB seeds rows bookshelf entries for one user. The listing
// endpoint orders by updated_at DESC, so this exercises the cold page query on
// a realistically non-trivial table.
func benchBookshelfDB(b *testing.B, rows int) *database.DB {
	b.Helper()
	client := newTestDB(b)
	ctx := context.Background()
	const batch = 500
	for start := 0; start < rows; start += batch {
		end := min(start+batch, rows)
		builders := make([]*ent.BookshelfCreate, 0, end-start)
		for i := start; i < end; i++ {
			builders = append(builders, client.Bookshelf.Create().
				SetUserID(ident.Nil()).
				SetGalleryID(int64(i+1)).
				SetToken("token"+strconv.Itoa(i+1)))
		}
		if err := client.Bookshelf.CreateBulk(builders...).Exec(ctx); err != nil {
			b.Fatalf("seed bookshelf: %v", err)
		}
	}
	return &database.DB{Client: client}
}

func BenchmarkBookshelfListColdPage(b *testing.B) {
	db := benchBookshelfDB(b, 10000)
	r := setupMockRouter(&Server{DB: db})
	req := httptest.NewRequest(http.MethodGet, "/api/bookshelf?page=0", nil)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
	}
}
