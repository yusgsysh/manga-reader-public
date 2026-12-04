package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkGalleryDetailsEndpoint(b *testing.B) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, mockGalleryDetailHTML(123456, "Bench Gallery", 24))
	}))
	defer upstream.Close()

	s := &Server{Client: newMockClient(upstream.URL)}
	r := setupMockRouter(s)
	req := httptest.NewRequest(http.MethodGet, "/api/gallery/123456/abcdef1234/details", nil)

	// Fill the short-TTL detail cache; the loop then measures the warm path.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		b.Fatalf("warmup = %d: %s", w.Code, w.Body.String())
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
	}
}
