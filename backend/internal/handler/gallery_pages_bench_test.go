package handler

import (
	"context"
	"fmt"
	"testing"

	"manga-reader/internal/ident"
	"manga-reader/internal/model"
)

// BenchmarkRunGalleryPagesScrape covers the detached leader's allocations as
// well as the shared stream. Keeping the completion check counter-only avoids
// retaining two extra full-gallery slices until the scrape finishes.
func BenchmarkRunGalleryPagesScrape(b *testing.B) {
	const total = 2000
	mockServer := newMockServer(mockPaginatedGalleryHandler(1, "Memory benchmark", total))
	defer mockServer.Close()
	server := &Server{Client: newMockClient(mockServer.URL)}
	userID := ident.UUID{1}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		stream := newGalleryPagesStream()
		key := fmt.Sprintf("benchmark:%d", i)
		server.runGalleryPagesScrape(context.Background(), key, stream, userID, 1, "tok", server.Client)
		count, err := stream.drain(context.Background(), 0, func(_ int, urls []string, _ []model.GalleryPageThumb) error {
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
		if count != total {
			b.Fatalf("pages = %d, want %d", count, total)
		}
	}
}
